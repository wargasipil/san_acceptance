package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/urfave/cli/v3"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/runner"
	"github.com/wargasipil/san_acceptance/internal/scenario"
)

func runCommand() *cli.Command {
	return &cli.Command{
		Name:  "run",
		Usage: "run the current project's tests with live counts; exits 1 when anything fails",
		Flags: []cli.Flag{
			&cli.StringSliceFlag{Name: "type", Usage: "unit, integration or e2e (repeat; default: every type with a command)"},
			&cli.StringFlag{Name: "tag", Usage: "only the tests of scenarios with this tag"},
			&cli.StringSliceFlag{Name: "scenario", Usage: "only the tests of this scenario (repeat)"},
			&cli.BoolFlag{Name: "failing", Usage: "only the scenarios failing now"},
			&cli.BoolFlag{Name: "local", Usage: "run here without the server and store nothing (for CI)"},
			&cli.BoolFlag{Name: "verbose", Usage: "print the commands' output too"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Bool("local") {
				return runLocal(ctx, cmd)
			}
			return runRemote(ctx, cmd)
		},
	}
}

// live prints a run's counts as they change: one line rewritten in place on
// a terminal, a line at most every 2 s otherwise. Failures print as they
// come.
type live struct {
	w        io.Writer
	terminal bool
	mu       sync.Mutex
	last     time.Time
	lastText string
	open     bool // a counts line is on screen without its line end
}

func newLive(w io.Writer) *live {
	l := &live{w: w}
	if f, ok := w.(*os.File); ok {
		if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
			l.terminal = true
		}
	}
	return l
}

func (l *live) counts(c *v1.Counters, force bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := counts(c)
	if text == l.lastText && !force {
		return
	}
	every := 2 * time.Second
	if l.terminal {
		every = 100 * time.Millisecond
	}
	if !force && time.Since(l.last) < every {
		return
	}
	l.last, l.lastText = time.Now(), text
	if l.terminal {
		fmt.Fprintf(l.w, "\r\033[K%s", text)
		l.open = true
	} else {
		fmt.Fprintln(l.w, text)
	}
}

func (l *live) line(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open {
		fmt.Fprint(l.w, "\r\033[K")
		l.open = false
		l.lastText = ""
	}
	fmt.Fprintf(l.w, format+"\n", args...)
}

func (l *live) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open {
		fmt.Fprintln(l.w)
		l.open = false
	}
}

func runRemote(ctx context.Context, cmd *cli.Command) error {
	c, p, err := currentProject(ctx, cmd)
	if err != nil {
		return err
	}
	req := &v1.StartRunRequest{ProjectId: p.GetProject().GetProject().GetId(), Trigger: v1.Trigger_TRIGGER_CLI,
		Selection: &v1.Selection{Tag: cmd.String("tag"), ScenarioIds: cmd.StringSlice("scenario"), OnlyFailing: cmd.Bool("failing")}}
	for _, t := range cmd.StringSlice("type") {
		te, err := typeEnum(t)
		if err != nil {
			return err
		}
		req.Types = append(req.Types, te)
	}
	l := newLive(out(cmd))
	verbose := cmd.Bool("verbose")
	var runID int64
	res, err := c.RunAndWait(ctx, req, verbose, func(e *v1.WatchResponse) {
		switch {
		case e.GetRunStarted() != nil:
			r := e.GetRunStarted().GetRun()
			runID = r.GetId()
			l.line("Run %d started · %s · commit %s", r.GetId(), typesText(r.GetTypes()), commitText(r))
		case e.GetTestStarted() != nil:
			l.counts(e.GetTestStarted().GetCounters(), false)
		case e.GetTestEnded() != nil:
			l.counts(e.GetTestEnded().GetCounters(), false)
		case e.GetTestFinished() != nil:
			r := e.GetTestFinished().GetResult()
			if r.GetOutcome() == v1.Outcome_OUTCOME_FAIL || r.GetOutcome() == v1.Outcome_OUTCOME_ERROR {
				l.line("FAIL %s %s%s", typeWord(r.GetType()), r.GetTestName(), idText(r.GetScenarioId()))
			}
			l.counts(e.GetTestFinished().GetCounters(), false)
		case e.GetRunUpdated() != nil:
			l.counts(e.GetRunUpdated().GetRun().GetCounters(), false)
		case e.GetOutput() != nil:
			for _, line := range e.GetOutput().GetLines() {
				l.line("%s", line)
			}
		}
	})
	if err != nil {
		if b := client.Busy(err); b != 0 {
			return fmt.Errorf("run %d is still running for this project (see san_acceptance run-show %d)", b, b)
		}
		if ctx.Err() != nil && runID != 0 {
			// Ctrl+C: stop the run too.
			sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			c.Runs.StopRun(sctx, connect.NewRequest(&v1.StopRunRequest{RunId: runID}))
			l.end()
			fmt.Fprintf(out(cmd), "Stopped run %d.\n", runID)
			return exitCode(1)
		}
		return c.Explain(err)
	}
	l.end()
	printRunEnd(out(cmd), res)
	if res.GetRun().GetState() != v1.RunState_RUN_STATE_PASSED {
		return exitCode(1)
	}
	return nil
}

func typesText(types []v1.TestType) string {
	var w []string
	for _, t := range types {
		w = append(w, typeWord(t))
	}
	return strings.Join(w, " + ")
}

func commitText(r *v1.Run) string {
	if r.GetCommit() == "" {
		return "none (not git)"
	}
	if r.GetDirty() {
		return r.GetCommit() + " + uncommitted changes"
	}
	return r.GetCommit()
}

func idText(id string) string {
	if id == "" {
		return ""
	}
	return " (" + id + ")"
}

// printRunEnd prints a finished run's summary and its failures' output.
func printRunEnd(w io.Writer, res *v1.GetRunResponse) {
	r := res.GetRun()
	took := ""
	if r.GetFinishedAt() != nil && r.GetStartedAt() != nil {
		took = " · " + r.GetFinishedAt().AsTime().Sub(r.GetStartedAt().AsTime()).Round(100*time.Millisecond).String()
	}
	fmt.Fprintf(w, "Run %d %s%s\n", r.GetId(), stateWord(r.GetState()), took)
	c := r.GetCounters()
	fmt.Fprintf(w, "passed %d · failed %d · skipped %d\n", c.GetPassed(), c.GetFailed(), c.GetSkipped())
	if r.GetMessage() != "" {
		fmt.Fprintf(w, "%s\n", r.GetMessage())
	}
	var failures []*v1.Result
	for _, x := range res.GetResults() {
		if x.GetOutcome() == v1.Outcome_OUTCOME_FAIL || x.GetOutcome() == v1.Outcome_OUTCOME_ERROR {
			failures = append(failures, x)
		}
	}
	if len(failures) > 0 {
		fmt.Fprintf(w, "\nFailures\n")
		for _, x := range failures {
			fmt.Fprintf(w, "--- %s %s %s%s\n", outcomeWord(x.GetOutcome()), typeWord(x.GetType()), x.GetTestName(), idText(x.GetScenarioId()))
			if o := strings.TrimRight(x.GetOutput(), "\n"); o != "" {
				fmt.Fprintf(w, "%s\n", o)
			}
		}
	}
}

// ---- run --local ------------------------------------------------------------------------

// localSink prints a local run's progress.
type localSink struct {
	l       *live
	verbose bool
	mu      sync.Mutex
	results []runner.Result
}

func (s *localSink) Started(t runner.Test, c runner.Counters) { s.l.counts(localCounters(c), false) }
func (s *localSink) Ended(t runner.Test, c runner.Counters)   { s.l.counts(localCounters(c), false) }
func (s *localSink) Progress(c runner.Counters)               { s.l.counts(localCounters(c), false) }
func (s *localSink) Output(typ, line string) {
	if s.verbose {
		s.l.line("[%s] %s", typ, line)
	}
}

func (s *localSink) Finished(r runner.Result, c runner.Counters) {
	s.mu.Lock()
	s.results = append(s.results, r)
	s.mu.Unlock()
	if r.Outcome == runner.Fail || r.Outcome == runner.Error {
		s.l.line("FAIL %s %s%s", r.Type, r.Name, idText(r.ScenarioID))
	}
	s.l.counts(localCounters(c), false)
}

func localCounters(c runner.Counters) *v1.Counters {
	return &v1.Counters{Running: int32(c.Running), Passed: int32(c.Passed), Failed: int32(c.Failed), Skipped: int32(c.Skipped),
		Pending: int32(c.Pending), Done: int32(c.Done), Total: int32(c.Total())}
}

// runLocal runs the commands here, prints the summary and stores nothing.
func runLocal(ctx context.Context, cmd *cli.Command) error {
	if cmd.Bool("failing") {
		return errors.New("--failing needs the server's history; run without --local")
	}
	dir, err := projectDir(cmd)
	if err != nil {
		return err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	types := cmd.StringSlice("type")
	if len(types) == 0 {
		types = cfg.Configured()
	}
	if len(types) == 0 {
		return fmt.Errorf("%s has no test commands", config.FileName)
	}
	spec := runner.Spec{Dir: dir, Prefix: cfg.Prefix}
	for _, t := range types {
		tc, ok := cfg.Tests[t]
		if !ok {
			return fmt.Errorf("%s has no %s command", config.FileName, t)
		}
		spec.Types = append(spec.Types, runner.TypeSpec{Type: t, Command: tc.Command})
	}
	ids := cmd.StringSlice("scenario")
	if tag := cmd.String("tag"); tag != "" {
		scens, _, err := scenario.List(cfg.ScenarioDir(dir))
		if err != nil {
			return err
		}
		var tagged []string
		for _, s := range scens {
			if slices.Contains(s.Tags, tag) && (len(ids) == 0 || slices.Contains(ids, s.ID)) {
				tagged = append(tagged, s.ID)
			}
		}
		if len(tagged) == 0 {
			return fmt.Errorf("no scenario has the tag %q", tag)
		}
		ids = tagged
	}
	if len(ids) > 0 {
		spec.IDs = ids
	}
	w := out(cmd)
	commit, dirty := runner.Head(ctx, dir)
	r := &v1.Run{Commit: commit, Dirty: dirty}
	fmt.Fprintf(w, "Local run · %s · %s · commit %s\n", cfg.Name, strings.Join(types, " + "), commitText(r))
	sink := &localSink{l: newLive(w), verbose: cmd.Bool("verbose")}
	start := time.Now()
	sum := runner.New(spec).Run(ctx, sink)
	sink.l.end()
	state := "passed"
	switch {
	case sum.Stopped:
		state = "stopped"
	case sum.Counters.Failed > 0:
		state = "failed"
	}
	fmt.Fprintf(w, "Local run %s · %s\n", state, time.Since(start).Round(100*time.Millisecond))
	fmt.Fprintf(w, "passed %d · failed %d · skipped %d\n", sum.Counters.Passed, sum.Counters.Failed, sum.Counters.Skipped)
	for _, e := range sum.Errors {
		fmt.Fprintf(w, "%s\n", e)
	}
	failed := false
	for _, x := range sink.results {
		if x.Outcome != runner.Fail && x.Outcome != runner.Error {
			continue
		}
		if !failed {
			fmt.Fprintf(w, "\nFailures\n")
			failed = true
		}
		fmt.Fprintf(w, "--- %s %s %s%s\n", x.Outcome, x.Type, x.Name, idText(x.ScenarioID))
		if o := strings.TrimRight(x.Output, "\n"); o != "" {
			fmt.Fprintf(w, "%s\n", o)
		}
	}
	if state != "passed" {
		return exitCode(1)
	}
	return nil
}

// ---- runs / run-show -------------------------------------------------------------------------

func runsCommand() *cli.Command {
	return &cli.Command{
		Name:  "runs",
		Usage: "the current project's runs, newest first",
		Flags: []cli.Flag{&cli.IntFlag{Name: "limit", Value: 20, Usage: "how many"}},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			c, p, err := currentProject(ctx, cmd)
			if err != nil {
				return err
			}
			res, err := c.Runs.ListRuns(ctx, connect.NewRequest(&v1.ListRunsRequest{ProjectId: p.GetProject().GetProject().GetId(), Limit: int32(cmd.Int("limit"))}))
			if err != nil {
				return c.Explain(err)
			}
			tw := tabwriter.NewWriter(out(cmd), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "RUN\tKIND\tSTATE\tTYPES\tPASSED\tFAILED\tSKIPPED\tCOMMIT\tSTARTED\tBY")
			for _, r := range res.Msg.GetRuns() {
				c := r.GetCounters()
				commit := r.GetCommit()
				if r.GetDirty() {
					commit += "+"
				}
				kind := strings.ToLower(strings.TrimPrefix(r.GetKind().String(), "RUN_KIND_"))
				by := strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(r.GetTrigger().String(), "TRIGGER_")), "_", " ")
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\t%s\n", r.GetId(), kind, stateWord(r.GetState()), typesText(r.GetTypes()),
					c.GetPassed(), c.GetFailed(), c.GetSkipped(), commit, ago(r.GetStartedAt().AsTime()), by)
			}
			return tw.Flush()
		},
	}
}

func runShowCommand() *cli.Command {
	return &cli.Command{
		Name:      "run-show",
		Usage:     "a run with its results",
		ArgsUsage: "ID",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "output", Usage: "print the run's whole output (a finished run keeps up to 5 MB of it)"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			id, err := strconv.ParseInt(cmd.Args().First(), 10, 64)
			if err != nil {
				return errors.New("give a run ID")
			}
			c := newClient(cmd)
			res, err := c.Runs.GetRun(ctx, connect.NewRequest(&v1.GetRunRequest{RunId: id}))
			if err != nil {
				return c.Explain(err)
			}
			m := res.Msg
			r := m.GetRun()
			w := out(cmd)
			fmt.Fprintf(w, "Run %d · %s · %s · commit %s · started %s\n", r.GetId(), stateWord(r.GetState()), typesText(r.GetTypes()), commitText(r), ago(r.GetStartedAt().AsTime()))
			if sel := r.GetSelection(); sel != nil {
				fmt.Fprintf(w, "Selection: tag %q · scenarios %v · only failing %v\n", sel.GetTag(), sel.GetScenarioIds(), sel.GetOnlyFailing())
			}
			fmt.Fprintf(w, "%s\n", counts(r.GetCounters()))
			titles := map[string]string{}
			for _, s := range m.GetScenarios() {
				titles[s.GetId()] = s.GetTitle()
			}
			tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "\nRESULT\tTYPE\tSCENARIO\tTEST\tTIME")
			for _, x := range append(slices.Clone(m.GetResults()), m.GetLive()...) {
				sc := x.GetScenarioId()
				if t := titles[sc]; t != "" {
					sc += " " + t
				}
				if sc == "" {
					sc = "(other)"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", outcomeWord(x.GetOutcome()), typeWord(x.GetType()), sc, x.GetTestName(), (time.Duration(x.GetDurationMs()) * time.Millisecond).String())
			}
			tw.Flush()
			for _, x := range m.GetResults() {
				if (x.GetOutcome() == v1.Outcome_OUTCOME_FAIL || x.GetOutcome() == v1.Outcome_OUTCOME_ERROR) && x.GetOutput() != "" {
					fmt.Fprintf(w, "\n--- %s %s%s\n%s\n", typeWord(x.GetType()), x.GetTestName(), idText(x.GetScenarioId()), strings.TrimRight(x.GetOutput(), "\n"))
				}
			}
			if lines := m.GetOutput(); len(lines) > 0 {
				switch {
				case cmd.Bool("output"):
					fmt.Fprintf(w, "\nOutput\n%s\n", strings.Join(lines, "\n"))
				case r.GetState() == v1.RunState_RUN_STATE_RUNNING:
					fmt.Fprintf(w, "\nOutput (latest lines)\n%s\n", strings.Join(lines, "\n"))
				default:
					const tail = 40
					if len(lines) > tail {
						fmt.Fprintf(w, "\nOutput (last %d of %d lines; --output prints them all)\n", tail, len(lines))
						lines = lines[len(lines)-tail:]
					} else {
						fmt.Fprintf(w, "\nOutput\n")
					}
					fmt.Fprintf(w, "%s\n", strings.Join(lines, "\n"))
				}
			}
			return nil
		},
	}
}
