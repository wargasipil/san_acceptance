// Package server is san_acceptance's server, constructable from Go: the
// Connect services (projects, scenarios, runs, manual sessions, the change
// feed), the read-only screenshot files, and the runs it starts. `serve`
// runs it on 127.0.0.1:7485; tests and other programs can run it on any
// loopback listener.
//
//	srv, err := server.New(server.Config{DataDir: dir})
//	...
//	http.Serve(listener, srv.Handler())
//	srv.Close()
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/gen/san/acceptance/v1/acceptancev1connect"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/events"
	"github.com/wargasipil/san_acceptance/internal/runner"
	"github.com/wargasipil/san_acceptance/internal/store"
)

// DefaultAddr is where `san_acceptance serve` listens.
const DefaultAddr = "127.0.0.1:7485"

// DefaultHeartbeat is how often Watch sends a heartbeat.
const DefaultHeartbeat = 15 * time.Second

// Config sets up a Server.
type Config struct {
	// DataDir holds san_acceptance.db and shots/ (required; created).
	DataDir string
	// Log gets the server's log lines (default: discarded).
	Log *slog.Logger
	// Version is reported by Watch's Ready event.
	Version string
	// Heartbeat is Watch's heartbeat interval (default 15 s).
	Heartbeat time.Duration
	// Watcher, when set, is told which project folders to watch (the file
	// watcher, phase 1B). It calls back Server.ConfigChanged,
	// Server.ScenariosChanged and Server.StartRun.
	Watcher Watcher
	// DevOrigins are extra web origins allowed to call the API, for
	// running the extension's pages from a dev server (Vite) while
	// developing it, e.g. "http://127.0.0.1:5173". Each must be an http(s)
	// origin on a loopback host; New refuses anything else.
	DevOrigins []string
}

// Watcher watches project folders (implemented in phase 1B).
type Watcher interface {
	// Watch starts or updates watching a project: its scenario folder
	// always, its whole folder for Watch runs when p.Watch is on.
	Watch(p WatchedProject)
	// Unwatch stops watching a removed project.
	Unwatch(projectID int64)
}

// WatchedProject is what the watcher needs to know about a project.
type WatchedProject struct {
	ID int64
	// Dir is the project folder; ScenarioDir its scenario folder.
	Dir         string
	ScenarioDir string
	// Watch is the project's Watch switch.
	Watch bool
	// Types are what a Watch run runs (watch.types), Ignore the extra
	// folder names to ignore (watch.ignore).
	Types  []string
	Ignore []string
}

// Server is a running san_acceptance server.
type Server struct {
	cfg     Config
	log     *slog.Logger
	store   *store.Store
	hub     *events.Hub
	runs    *runManager
	started time.Time
	// fileMu serialises writes to scenario and project files.
	fileMu sync.Mutex
}

// New opens the data folder and prepares the server. Automated runs a
// previous server left running are marked as errors.
func New(cfg Config) (*Server, error) {
	if cfg.DataDir == "" {
		return nil, errors.New("server: DataDir is required")
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = DefaultHeartbeat
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	for i, o := range cfg.DevOrigins {
		if err := checkDevOrigin(o); err != nil {
			return nil, err
		}
		// Browsers send an origin without a trailing slash.
		cfg.DevOrigins[i] = strings.TrimSuffix(o, "/")
	}
	st, err := store.Open(cfg.DataDir, cfg.Log)
	if err != nil {
		return nil, err
	}
	if n, err := st.AbandonRunning("the server stopped while this run was going"); err != nil {
		st.Close()
		return nil, err
	} else if n > 0 {
		cfg.Log.Warn("runs left running by a previous server marked as errors", "runs", n)
	}
	s := &Server{cfg: cfg, log: cfg.Log, store: st, hub: events.New(), started: time.Now()}
	s.runs = newRunManager(s)
	if cfg.Watcher != nil {
		for _, p := range s.WatchedProjects() {
			cfg.Watcher.Watch(p)
		}
	}
	return s, nil
}

// Handler serves the API and the screenshots, to loopback hosts only and
// to no web page (see guard).
func (s *Server) Handler() http.Handler {
	opts := []connect.HandlerOption{connect.WithReadMaxBytes(32 << 20)}
	mux := http.NewServeMux()
	mux.Handle(acceptancev1connect.NewProjectServiceHandler(&projectService{s}, opts...))
	mux.Handle(acceptancev1connect.NewScenarioServiceHandler(&scenarioService{s}, opts...))
	mux.Handle(acceptancev1connect.NewRunServiceHandler(&runService{s}, opts...))
	mux.Handle(acceptancev1connect.NewSessionServiceHandler(&sessionService{s}, opts...))
	mux.Handle(acceptancev1connect.NewEventServiceHandler(&eventService{s}, opts...))
	mux.HandleFunc("GET /shots/{file}", s.serveShot)
	return guard(mux, s.cfg.DevOrigins)
}

// Close stops the runs going (killing their processes), ends the Watch
// streams and closes the database.
func (s *Server) Close() error {
	s.runs.stopAll("the server stopped")
	s.hub.Close()
	return s.store.Close()
}

// Store gives Go callers in this module the store (tests, the watcher).
func (s *Server) Store() *store.Store { return s.store }

// ---- security ---------------------------------------------------------------

// connect's request and response headers, for an extension's preflight.
const (
	allowHeaders  = "Content-Type, Connect-Protocol-Version, Connect-Timeout-Ms, Connect-Accept-Encoding, Connect-Content-Encoding, Accept-Encoding, Content-Encoding, Grpc-Timeout, X-Grpc-Web, X-User-Agent"
	exposeHeaders = "Grpc-Status, Grpc-Message, Grpc-Status-Details-Bin, Connect-Content-Encoding, Content-Encoding"
)

// guard keeps the server to this machine and away from web pages. There is
// no token: a process of the user's can read the scenario files anyway, so
// what has to be kept out is web pages.
//   - Host must be a loopback name (localhost, 127.0.0.1, [::1]), against
//     DNS rebinding.
//   - A request with an Origin is refused unless it comes from a Chrome
//     extension; browsers send an Origin on every cross-site call, the CLI
//     never does. CORS headers are only ever sent to chrome-extension://
//     origins, and to the loopback dev origins the server was started with
//     (Config.DevOrigins).
func guard(next http.Handler, devOrigins []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsLoopback(r.Host) {
			http.Error(w, "san_acceptance only answers on a loopback address", http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !strings.HasPrefix(origin, "chrome-extension://") && !slices.Contains(devOrigins, origin) {
				http.Error(w, "san_acceptance does not take calls from web pages", http.StatusForbidden)
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Expose-Headers", exposeHeaders)
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST")
				h.Set("Access-Control-Allow-Headers", allowHeaders)
				h.Set("Access-Control-Max-Age", "7200")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// checkDevOrigin accepts an exact http(s) origin on a loopback host.
func checkDevOrigin(o string) error {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("dev origin %q: want an origin such as http://127.0.0.1:5173", o)
	}
	if strings.TrimSuffix(o, "/") != u.Scheme+"://"+u.Host {
		return fmt.Errorf("dev origin %q: want an origin such as http://127.0.0.1:5173", o)
	}
	if !IsLoopback(u.Host) {
		return fmt.Errorf("dev origin %q: only loopback origins (localhost, 127.0.0.1, [::1]) are allowed", o)
	}
	return nil
}

// IsLoopback says whether a host or host:port is localhost or a loopback IP.
func IsLoopback(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// serveShot serves a screenshot read-only: GET /shots/<id>.png.
func (s *Server) serveShot(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutSuffix(r.PathValue("file"), ".png")
	id, err := strconv.ParseInt(name, 10, 64)
	if !ok || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	_, path, err := s.store.Shot(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// ---- projects as the services see them --------------------------------------

// project is a registered project with its file read now.
type project struct {
	p      *store.Project
	dir    string // native path
	cfg    *config.Config
	cfgErr error
	text   string // the file's text
}

// loadProject reads a project and its san_acceptance.yaml, refreshing the
// cached name and prefix.
func (s *Server) loadProject(id int64) (*project, error) {
	p, err := s.store.Project(id)
	if err != nil {
		return nil, storeErr(err)
	}
	return s.readProject(p), nil
}

func (s *Server) readProject(p *store.Project) *project {
	pr := &project{p: p, dir: filepath.FromSlash(p.Path)}
	data, err := os.ReadFile(filepath.Join(pr.dir, config.FileName))
	if err == nil {
		pr.text = string(data)
		pr.cfg, err = config.Parse(data)
	}
	if err != nil {
		pr.cfgErr = fmt.Errorf("%s: %w", config.FileName, err)
		return pr
	}
	if pr.cfg.Name != p.Name || pr.cfg.Prefix != p.Prefix {
		if err := s.store.CacheProject(p.ID, pr.cfg.Name, pr.cfg.Prefix); err == nil {
			p.Name, p.Prefix = pr.cfg.Name, pr.cfg.Prefix
		}
	}
	return pr
}

// needConfig is the error for a call that needs the project's file.
func (pr *project) needConfig() error {
	if pr.cfg == nil {
		return connect.NewError(connect.CodeFailedPrecondition, pr.cfgErr)
	}
	return nil
}

func (pr *project) scenarioDir() string { return pr.cfg.ScenarioDir(pr.dir) }

// ---- seams for the watcher and MCP (phase 1B) -------------------------------

// WatchedProjects lists every project as a Watcher needs it.
func (s *Server) WatchedProjects() []WatchedProject {
	ps, err := s.store.Projects()
	if err != nil {
		return nil
	}
	var out []WatchedProject
	for i := range ps {
		out = append(out, s.watched(s.readProject(&ps[i])))
	}
	return out
}

func (s *Server) watched(pr *project) WatchedProject {
	w := WatchedProject{ID: pr.p.ID, Dir: pr.dir, Watch: pr.p.Watch, Types: []string{config.Unit}}
	if pr.cfg != nil {
		w.ScenarioDir = pr.scenarioDir()
		w.Types = pr.cfg.Watch.Types
		w.Ignore = pr.cfg.Watch.Ignore
	} else {
		w.ScenarioDir = filepath.Join(pr.dir, config.DefaultScenarios)
	}
	return w
}

// tellWatcher passes a project's current state to the Watcher.
func (s *Server) tellWatcher(id int64) {
	if s.cfg.Watcher == nil {
		return
	}
	pr, err := s.loadProject(id)
	if err != nil {
		return
	}
	s.cfg.Watcher.Watch(s.watched(pr))
}

// ConfigChanged tells the server a project's san_acceptance.yaml changed
// on disk: it re-reads it and tells every page.
func (s *Server) ConfigChanged(projectID int64) {
	if _, err := s.loadProject(projectID); err != nil {
		return
	}
	s.publishProject(projectID, false)
	s.tellWatcher(projectID)
}

// ScenariosChanged tells the server scenario files changed on disk (ids
// empty: unknown which); every page reloads them.
func (s *Server) ScenariosChanged(projectID int64, ids []string) {
	s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_ScenarioChanged{ScenarioChanged: &v1.ScenarioChanged{ProjectId: projectID, ScenarioIds: ids}}})
}

// StartRun starts an automated run as the StartRun RPC does; Watch and MCP
// call it from Go. A Watch trigger replaces a Watch run still going.
func (s *Server) StartRun(ctx context.Context, req *v1.StartRunRequest) (*v1.Run, error) {
	return s.runs.start(ctx, req)
}

func (s *Server) publishProject(id int64, removed bool) {
	s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_ProjectChanged{ProjectChanged: &v1.ProjectChanged{ProjectId: id, Removed: removed}}})
}

// ---- errors -----------------------------------------------------------------

// storeErr turns the store's errors into Connect codes.
func storeErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, store.ErrExists):
		return connect.NewError(connect.CodeAlreadyExists, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

func invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}

func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

func precondition(format string, args ...any) error {
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(format, args...))
}

// pathKey compares paths (case-insensitive on Windows).
func pathKey(p string) string { return runner.PathKey(p) }

func today() string { return time.Now().Format("2006-01-02") }
