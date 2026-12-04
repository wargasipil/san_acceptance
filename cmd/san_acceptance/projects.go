package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/urfave/cli/v3"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/watch"
	"github.com/wargasipil/san_acceptance/server"
)

// ---- serve ----------------------------------------------------------------------

func defaultDataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "san_acceptance-data"
	}
	return filepath.Join(dir, "san_acceptance")
}

func serveCommand() *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "run the server (one per PC, for every project)",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "listen", Value: server.DefaultAddr, Usage: "address to listen on (loopback only)"},
			&cli.StringFlag{Name: "data", Value: defaultDataDir(), Usage: "folder for san_acceptance.db and screenshots"},
			&cli.StringFlag{Name: "log-level", Value: "info", Usage: "debug, info, warn or error"},
			&cli.StringSliceFlag{Name: "dev-origin", Usage: "also allow this loopback web origin, for the extension's pages on a dev server (e.g. http://127.0.0.1:5173)"},
		},
		Action: runServe,
	}
}

func runServe(ctx context.Context, cmd *cli.Command) error {
	var level slog.Level
	if err := level.UnmarshalText([]byte(cmd.String("log-level"))); err != nil {
		return fmt.Errorf("bad --log-level %q", cmd.String("log-level"))
	}
	log := slog.New(slog.NewTextHandler(cmd.Root().ErrWriter, &slog.HandlerOptions{Level: level}))
	addr := cmd.String("listen")
	if !server.IsLoopback(addr) {
		return fmt.Errorf("--listen %s: san_acceptance only listens on a loopback address (127.0.0.1)", addr)
	}
	dataDir, err := filepath.Abs(cmd.String("data"))
	if err != nil {
		return err
	}
	// The watcher: scenario files and san_acceptance.yaml of every project,
	// and the whole folder of projects with Watch on. The data folder is
	// never a change, should it sit inside a project.
	w := watch.New(watch.Options{Log: log.With("part", "watch"), Ignore: []string{dataDir}})
	srv, err := server.New(server.Config{DataDir: dataDir, Log: log, Version: version, DevOrigins: cmd.StringSlice("dev-origin"), Watcher: w})
	if err != nil {
		w.Close()
		return err
	}
	w.Attach(srv)
	stop := func() {
		w.Close() // no new Watch runs, then the server stops the runs going
		srv.Close()
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		stop()
		return err
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Info("san_acceptance serving", "addr", ln.Addr().String(), "data", cmd.String("data"), "version", version)
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case <-ctx.Done():
		log.Info("stopping")
	case err := <-errc:
		stop()
		return err
	}
	// Close first: it ends the Watch streams, which Shutdown would wait on.
	stop()
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

// ---- init / add / projects / remove ----------------------------------------------

func initCommand() *cli.Command {
	return &cli.Command{
		Name:  "init",
		Usage: "write a starter san_acceptance.yaml and the scenario folder here (or in --project)",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "name", Usage: "the project's name (default: the folder's name)"},
			&cli.StringFlag{Name: "prefix", Usage: "scenario ID prefix, e.g. SA (default: the name's initials)"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			dir := cmd.String("project")
			if dir == "" {
				dir = "."
			}
			c, err := config.Init(dir, cmd.String("name"), cmd.String("prefix"))
			if err != nil {
				return err
			}
			abs, _ := filepath.Abs(dir)
			printf(cmd, "Wrote %s (name %s, prefix %s) and %s/.\n", filepath.ToSlash(filepath.Join(abs, config.FileName)), c.Name, c.Prefix, c.Scenarios)
			printf(cmd, "Next: check the test commands in it, then `san_acceptance add` and `san_acceptance scenario new --title ...`.\n")
			return nil
		},
	}
}

func addCommand() *cli.Command {
	return &cli.Command{
		Name:      "add",
		Usage:     "register a project folder with the server",
		ArgsUsage: "[PATH]",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			var dir string
			var err error
			if cmd.Args().Present() {
				dir, err = filepath.Abs(cmd.Args().First())
			} else {
				dir, err = projectDir(cmd)
			}
			if err != nil {
				return err
			}
			c := newClient(cmd)
			res, err := c.Projects.AddProject(ctx, connect.NewRequest(&v1.AddProjectRequest{Path: filepath.ToSlash(dir)}))
			if err != nil {
				return c.Explain(err)
			}
			p := res.Msg.GetProject().GetProject()
			printf(cmd, "Added %s (%s, id %d) at %s: %d scenarios.\n", p.GetName(), p.GetPrefix(), p.GetId(), p.GetPath(), res.Msg.GetProject().GetScenarios())
			return nil
		},
	}
}

func projectsCommand() *cli.Command {
	return &cli.Command{
		Name:  "projects",
		Usage: "list the registered projects",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			c := newClient(cmd)
			res, err := c.Projects.ListProjects(ctx, connect.NewRequest(&v1.ListProjectsRequest{}))
			if err != nil {
				return c.Explain(err)
			}
			if len(res.Msg.GetProjects()) == 0 {
				printf(cmd, "No projects yet: run `san_acceptance add` in a project folder.\n")
				return nil
			}
			tw := tabwriter.NewWriter(out(cmd), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tPREFIX\tNAME\tSCENARIOS\tFAILING\tWATCH\tPATH")
			for _, s := range res.Msg.GetProjects() {
				p := s.GetProject()
				watch := "off"
				if p.GetWatch() {
					watch = "on"
				}
				name := p.GetName()
				if p.GetConfigError() != "" {
					name += " (file error)"
				}
				fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%d\t%s\t%s\n", p.GetId(), p.GetPrefix(), name, s.GetScenarios(), s.GetFailing(), watch, p.GetPath())
			}
			return tw.Flush()
		},
	}
}

func removeCommand() *cli.Command {
	return &cli.Command{
		Name:      "remove",
		Usage:     "forget a project with its runs and screenshots (its files stay)",
		ArgsUsage: "PATH|ID",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if !cmd.Args().Present() {
				return errors.New("give the project's path or id")
			}
			c := newClient(cmd)
			arg := cmd.Args().First()
			id, err := strconv.ParseInt(arg, 10, 64)
			if err != nil {
				abs, err := filepath.Abs(arg)
				if err != nil {
					return err
				}
				p, err := c.Projects.GetProject(ctx, connect.NewRequest(&v1.GetProjectRequest{Path: filepath.ToSlash(abs)}))
				if err != nil {
					return c.Explain(err)
				}
				if !strings.EqualFold(p.Msg.GetProject().GetProject().GetPath(), filepath.ToSlash(abs)) {
					return fmt.Errorf("%s is not a project folder (the project there is %s)", filepath.ToSlash(abs), p.Msg.GetProject().GetProject().GetPath())
				}
				id = p.Msg.GetProject().GetProject().GetId()
			}
			if _, err := c.Projects.RemoveProject(ctx, connect.NewRequest(&v1.RemoveProjectRequest{ProjectId: id})); err != nil {
				return c.Explain(err)
			}
			printf(cmd, "Removed project %d.\n", id)
			return nil
		},
	}
}

// ---- status -------------------------------------------------------------------------

func statusCommand() *cli.Command {
	return &cli.Command{
		Name:  "status",
		Usage: "the current project's summary",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			_, res, err := currentProject(ctx, cmd)
			if err != nil {
				return err
			}
			s := res.GetProject()
			p := s.GetProject()
			watch := "off"
			if p.GetWatch() {
				watch = "on"
			}
			printf(cmd, "%s (%s) · %s · Watch %s\n", p.GetName(), p.GetPrefix(), p.GetPath(), watch)
			if p.GetConfigError() != "" {
				printf(cmd, "File error: %s\n", p.GetConfigError())
			}
			var parts []string
			for _, st := range s.GetStatuses() {
				parts = append(parts, fmt.Sprintf("%d %s", st.GetCount(), statusWord(st.GetStatus())))
			}
			printf(cmd, "%d scenarios: %s\n", s.GetScenarios(), strings.Join(parts, " · "))
			printf(cmd, "Failing %d (approved %d) · no test %d · tests without a scenario %d\n", s.GetFailing(), s.GetApprovedFailing(), s.GetNoTest(), s.GetUnknownTests())
			for _, t := range s.GetTypes() {
				if !t.GetConfigured() && t.GetLastRunId() == 0 {
					continue
				}
				line := fmt.Sprintf("  %-12s", typeWord(t.GetType()))
				if t.GetLastRunId() == 0 {
					line += "no run yet"
				} else {
					commit := t.GetCommit()
					if commit == "" {
						commit = "no git"
					} else if t.GetDirty() {
						commit += "+"
					}
					line += fmt.Sprintf("run %d %s: %d/%d passed, %d failed · %s · %s", t.GetLastRunId(), stateWord(t.GetLastRunState()),
						t.GetPassed(), t.GetTests(), t.GetFailed(), ago(t.GetLastRunAt().AsTime()), commit)
				}
				line += fmt.Sprintf(" · %d scenarios covered", t.GetScenarios())
				printf(cmd, "%s\n", line)
			}
			if len(s.GetTags()) > 0 {
				var tags []string
				for _, t := range s.GetTags() {
					x := fmt.Sprintf("%s %d", t.GetTag(), t.GetCount())
					if t.GetFailing() > 0 {
						x += fmt.Sprintf(" (%d failing)", t.GetFailing())
					}
					tags = append(tags, x)
				}
				printf(cmd, "Tags: %s\n", strings.Join(tags, " · "))
			}
			if r := s.GetActiveRun(); r != nil {
				printf(cmd, "Running: run %d (%s)\n", r.GetId(), counts(r.GetCounters()))
			}
			if r := s.GetActiveSession(); r != nil {
				printf(cmd, "Open test session: %d (%d marked)\n", r.GetId(), r.GetCounters().GetDone())
			}
			return nil
		},
	}
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return t.Local().Format("2006-01-02 15:04")
}

func counts(c *v1.Counters) string {
	return fmt.Sprintf("running %d · passed %d · failed %d · skipped %d · pending %d · done %d/%d",
		c.GetRunning(), c.GetPassed(), c.GetFailed(), c.GetSkipped(), c.GetPending(), c.GetDone(), c.GetTotal())
}

// ---- watch ----------------------------------------------------------------------------

func watchCommand() *cli.Command {
	return &cli.Command{
		Name:      "watch",
		Usage:     "switch Watch on or off for the current project, or show it (status)",
		ArgsUsage: "on|off|status",
		Description: "With Watch on, the server re-runs the project's watch types (watch.types in san_acceptance.yaml,\n" +
			"unit by default) 2 s after files stop changing, cancelling a Watch run still going.\n" +
			"The switch is kept by the server on this PC, not in the file.",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			arg := strings.ToLower(strings.TrimSpace(cmd.Args().First()))
			if arg == "" {
				arg = "status"
			}
			if cmd.Args().Len() > 1 || arg != "on" && arg != "off" && arg != "status" {
				return errors.New("use: san_acceptance watch on|off|status")
			}
			c, res, err := currentProject(ctx, cmd)
			if err != nil {
				return err
			}
			s := res.GetProject()
			p := s.GetProject()
			on := p.GetWatch()
			if arg != "status" {
				r, err := c.Projects.SetWatch(ctx, connect.NewRequest(&v1.SetWatchRequest{ProjectId: p.GetId(), On: arg == "on"}))
				if err != nil {
					return c.Explain(err)
				}
				on = r.Msg.GetProject().GetWatch()
			}
			printf(cmd, "%s\n", watchText(p.GetName(), on, s.GetWatchTypes()))
			return nil
		},
	}
}

// watchText says whether Watch is on and what it re-runs.
func watchText(name string, on bool, types []v1.TestType) string {
	if !on {
		return fmt.Sprintf("Watch is off for %s.", name)
	}
	var words []string
	for _, t := range types {
		words = append(words, typeWord(t))
	}
	if len(words) == 0 {
		words = []string{"unit"}
	}
	return fmt.Sprintf("Watch is on for %s: %s tests re-run 2 s after files stop changing.", name, strings.Join(words, " + "))
}
