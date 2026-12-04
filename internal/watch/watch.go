// Package watch is san_acceptance's file watcher, the server's Watcher.
//
// For every project it always watches the scenario folder (an edit in an
// editor, a git pull or a branch switch reaches every open page through
// Server.ScenariosChanged) and san_acceptance.yaml (Server.ConfigChanged).
// When the project's Watch switch is on it also watches the whole project
// folder, except .git, node_modules, dist, the scenario folder,
// san_acceptance.yaml, the names in watch.ignore and editors' temporary
// files, and after 2 s without changes it starts a Watch run of
// watch.types (default unit). A Watch run still going when the next one
// starts is stopped by the server ("replaced by a newer change").
//
//	w := watch.New(watch.Options{Log: log})
//	srv, err := server.New(server.Config{DataDir: dir, Watcher: w})
//	...
//	w.Attach(srv)
//	defer srv.Close()
//	defer w.Close()
package watch

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/server"
)

// DefaultQuiet is how long Watch waits without changes before a run.
const DefaultQuiet = 2 * time.Second

// DefaultSettle is how long scenario and config changes wait for the
// writes that come with them (an editor's save is several events).
const DefaultSettle = 200 * time.Millisecond

// Target is what the watcher tells about changes: *server.Server.
type Target interface {
	ConfigChanged(projectID int64)
	ScenariosChanged(projectID int64, ids []string)
	StartRun(ctx context.Context, req *v1.StartRunRequest) (*v1.Run, error)
}

// Options set up a Watcher.
type Options struct {
	// Log gets the watcher's log lines (default: discarded).
	Log *slog.Logger
	// Quiet is the time without changes before a Watch run (default 2 s).
	Quiet time.Duration
	// Settle is the pause before scenario and config changes are passed
	// on (default 200 ms).
	Settle time.Duration
	// Ignore are absolute folders no Watch run looks at, such as the
	// server's data folder when it sits inside a project.
	Ignore []string

	// newTree picks the way folders are watched (tests use both).
	newTree newTreeFunc
}

// Watcher watches the projects the server tells it about. It implements
// server.Watcher.
type Watcher struct {
	opts   Options
	log    *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc

	// setMu serialises Watch, Unwatch and Close; it is never held by the
	// trees' callbacks, so closing a tree under it cannot deadlock.
	setMu sync.Mutex

	mu       sync.Mutex
	target   Target
	projects map[int64]*project
	closed   bool
}

var _ server.Watcher = (*Watcher)(nil)

// New makes a Watcher; Attach gives it the server.
func New(opts Options) *Watcher {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	if opts.Quiet <= 0 {
		opts.Quiet = DefaultQuiet
	}
	if opts.Settle <= 0 {
		opts.Settle = DefaultSettle
	}
	if opts.newTree == nil {
		opts.newTree = newTree
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Watcher{opts: opts, log: opts.Log, ctx: ctx, cancel: cancel, projects: map[int64]*project{}}
}

// Attach sets the server the changes go to. server.New already calls
// Watch for every project; changes before Attach are dropped.
func (w *Watcher) Attach(t Target) {
	w.mu.Lock()
	w.target = t
	w.mu.Unlock()
}

// project is one watched project.
type project struct {
	id   int64
	cfg  server.WatchedProject
	r    *rules
	tree tree
	// gen tells the current tree's callbacks from an old tree's.
	gen uint64

	codeSeq   uint64
	codeTimer *time.Timer
	scenSeq   uint64
	scenTimer *time.Timer
	scenIDs   map[string]bool
	scenAll   bool
	cfgSeq    uint64
	cfgTimer  *time.Timer
}

// Watch starts or updates watching a project (server.Watcher).
func (w *Watcher) Watch(wp server.WatchedProject) {
	w.setMu.Lock()
	defer w.setMu.Unlock()
	wp = normalize(wp)
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	p := w.projects[wp.ID]
	if p != nil && sameTree(p.cfg, wp) {
		p.cfg = wp // the types may have changed
		w.mu.Unlock()
		return
	}
	var old tree
	if p == nil {
		p = &project{id: wp.ID}
		w.projects[wp.ID] = p
	} else {
		old, p.tree = p.tree, nil
	}
	p.gen++
	gen := p.gen
	p.cfg = wp
	p.r = newRules(wp, w.opts.Ignore)
	if !wp.Watch {
		p.stopCode()
	}
	r := p.r
	w.mu.Unlock()

	if old != nil {
		old.Close()
	}
	t, err := w.opts.newTree(wp.Dir, func(rel string) bool { return r.keepDir(rel, wp.Watch) }, &treeSink{w: w, id: wp.ID, gen: gen})
	if err != nil {
		w.log.Warn("cannot watch a project folder", "project", wp.ID, "dir", wp.Dir, "err", err)
		return
	}
	w.mu.Lock()
	if w.closed || w.projects[wp.ID] != p || p.gen != gen {
		w.mu.Unlock()
		t.Close()
		return
	}
	p.tree = t
	w.mu.Unlock()
	w.log.Debug("watching a project", "project", wp.ID, "dir", wp.Dir, "watch", wp.Watch, "types", wp.Types)
}

// Unwatch stops watching a project (server.Watcher).
func (w *Watcher) Unwatch(projectID int64) {
	w.setMu.Lock()
	defer w.setMu.Unlock()
	w.mu.Lock()
	p := w.projects[projectID]
	if p == nil {
		w.mu.Unlock()
		return
	}
	delete(w.projects, projectID)
	p.stopTimers()
	t := p.tree
	p.tree = nil
	w.mu.Unlock()
	if t != nil {
		t.Close()
	}
	w.log.Debug("stopped watching a project", "project", projectID)
}

// Close stops watching everything; runs it started go on.
func (w *Watcher) Close() error {
	w.setMu.Lock()
	defer w.setMu.Unlock()
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	var trees []tree
	for _, p := range w.projects {
		p.stopTimers()
		if p.tree != nil {
			trees = append(trees, p.tree)
		}
	}
	w.projects = map[int64]*project{}
	w.mu.Unlock()
	w.cancel()
	for _, t := range trees {
		t.Close()
	}
	return nil
}

func normalize(wp server.WatchedProject) server.WatchedProject {
	if abs, err := filepath.Abs(wp.Dir); err == nil {
		wp.Dir = abs
	}
	wp.Dir = filepath.Clean(wp.Dir)
	if wp.ScenarioDir == "" {
		wp.ScenarioDir = filepath.Join(wp.Dir, config.DefaultScenarios)
	}
	if abs, err := filepath.Abs(wp.ScenarioDir); err == nil {
		wp.ScenarioDir = abs
	}
	wp.ScenarioDir = filepath.Clean(wp.ScenarioDir)
	if len(wp.Types) == 0 {
		wp.Types = []string{config.Unit}
	}
	return wp
}

// sameTree says whether two states of a project watch the same folders.
func sameTree(a, b server.WatchedProject) bool {
	return a.Dir == b.Dir && a.ScenarioDir == b.ScenarioDir && a.Watch == b.Watch && slices.Equal(a.Ignore, b.Ignore)
}

func (p *project) stopCode() {
	p.codeSeq++
	if p.codeTimer != nil {
		p.codeTimer.Stop()
		p.codeTimer = nil
	}
}

func (p *project) stopTimers() {
	p.stopCode()
	p.scenSeq++
	p.cfgSeq++
	for _, t := range []*time.Timer{p.scenTimer, p.cfgTimer} {
		if t != nil {
			t.Stop()
		}
	}
	p.scenTimer, p.cfgTimer = nil, nil
}
