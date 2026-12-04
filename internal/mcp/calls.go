package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
)

// Call runs one tool and returns its text.
func (s *Server) Call(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	t := findTool(name)
	if t == nil {
		var names []string
		for _, t := range tools {
			names = append(names, t.name)
		}
		return "", fmt.Errorf("no tool %q (the tools: %s)", name, strings.Join(names, ", "))
	}
	a, err := parseArgs(t, raw)
	if err != nil {
		return "", err
	}
	text, err := s.call(ctx, name, a)
	if err != nil {
		return "", s.explain(err)
	}
	return text, nil
}

// explain makes an error readable: the server not running, a Connect
// error's message, a busy project.
func (s *Server) explain(err error) error {
	if b := client.Busy(err); b != 0 {
		return fmt.Errorf("run %d is still running for this project: wait for it (get_run with run_id %d) and try again", b, b)
	}
	var ue userError
	if errors.As(err, &ue) {
		return err
	}
	return s.Client.Explain(err)
}

// userError is an error this package wrote for the agent, passed on as is.
type userError struct{ msg string }

func (e userError) Error() string { return e.msg }

func userErr(format string, args ...any) error { return userError{fmt.Sprintf(format, args...)} }

func (s *Server) call(ctx context.Context, name string, a args) (string, error) {
	switch name {
	case "list_projects":
		return s.listProjects(ctx)
	case "get_run":
		return s.getRun(ctx, a)
	}
	p, err := s.resolve(ctx, string(a.Project))
	if err != nil {
		return "", err
	}
	pid := p.GetProject().GetId()
	switch name {
	case "project_status":
		return s.projectStatus(ctx, pid)
	case "list_scenarios":
		return s.listScenarios(ctx, pid, a)
	case "get_scenario":
		return s.getScenario(ctx, pid, a)
	case "create_scenario":
		return s.createScenario(ctx, pid, a)
	case "update_scenario":
		return s.updateScenario(ctx, pid, a)
	case "set_status":
		return s.setStatus(ctx, pid, a)
	case "add_decision":
		return s.addDecision(ctx, pid, a)
	case "run_tests":
		return s.runTests(ctx, p, a)
	case "list_runs":
		return s.listRuns(ctx, pid, a)
	case "set_watch":
		return s.setWatch(ctx, p, a)
	}
	return "", userErr("no tool %q", name)
}

// ---- the project argument -----------------------------------------------------------

// resolve finds the project an argument names: an ID, a prefix, a name or
// a folder (the project holding it). Empty: the project holding Dir, else
// the only project.
func (s *Server) resolve(ctx context.Context, arg string) (*v1.ProjectSummary, error) {
	arg = strings.TrimSpace(arg)
	res, err := s.Client.Projects.ListProjects(ctx, connect.NewRequest(&v1.ListProjectsRequest{}))
	if err != nil {
		return nil, err
	}
	all := res.Msg.GetProjects()
	if len(all) == 0 {
		return nil, userErr("no project is added to the server yet (san_acceptance add, in the project's folder)")
	}
	if arg == "" {
		if s.Dir != "" {
			if p, err := s.byPath(ctx, s.Dir); err == nil {
				return p, nil
			}
		}
		if len(all) == 1 {
			return all[0], nil
		}
		return nil, userErr("say which project (the project argument): %s", projectList(all))
	}
	if id, err := strconv.ParseInt(arg, 10, 64); err == nil {
		for _, p := range all {
			if p.GetProject().GetId() == id {
				return p, nil
			}
		}
		return nil, userErr("no project has the ID %d: %s", id, projectList(all))
	}
	var named []*v1.ProjectSummary
	for _, p := range all {
		if strings.EqualFold(p.GetProject().GetPrefix(), arg) || strings.EqualFold(p.GetProject().GetName(), arg) {
			named = append(named, p)
		}
	}
	if len(named) == 1 {
		return named[0], nil
	}
	if len(named) > 1 {
		return nil, userErr("%q names several projects; give the ID: %s", arg, projectList(named))
	}
	if strings.ContainsAny(arg, `/\`) || arg == "." || arg == ".." || filepath.IsAbs(arg) {
		path := arg
		if !filepath.IsAbs(path) && s.Dir != "" {
			path = filepath.Join(s.Dir, path)
		}
		if p, err := s.byPath(ctx, path); err == nil {
			return p, nil
		}
		return nil, userErr("no project is added at %s or a folder holding it: %s", filepath.ToSlash(path), projectList(all))
	}
	return nil, userErr("no project %q: %s", arg, projectList(all))
}

func (s *Server) byPath(ctx context.Context, path string) (*v1.ProjectSummary, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	res, err := s.Client.Projects.GetProject(ctx, connect.NewRequest(&v1.GetProjectRequest{Path: filepath.ToSlash(abs)}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetProject(), nil
}

func projectList(ps []*v1.ProjectSummary) string {
	var out []string
	for _, p := range ps {
		pr := p.GetProject()
		out = append(out, fmt.Sprintf("%d %s %q (%s)", pr.GetId(), pr.GetPrefix(), pr.GetName(), pr.GetPath()))
	}
	return strings.Join(out, "; ")
}

// ---- projects -----------------------------------------------------------------------

func (s *Server) listProjects(ctx context.Context) (string, error) {
	res, err := s.Client.Projects.ListProjects(ctx, connect.NewRequest(&v1.ListProjectsRequest{}))
	if err != nil {
		return "", err
	}
	ps := res.Msg.GetProjects()
	if len(ps) == 0 {
		return "No project is added yet (san_acceptance add, in the project's folder).", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d project(s)\n", len(ps))
	for _, p := range ps {
		writeProjectLine(&b, p)
	}
	return b.String(), nil
}

func writeProjectLine(b *strings.Builder, p *v1.ProjectSummary) {
	pr := p.GetProject()
	fmt.Fprintf(b, "\n%d %s %s · %s\n", pr.GetId(), pr.GetPrefix(), pr.GetName(), pr.GetPath())
	if pr.GetConfigError() != "" {
		fmt.Fprintf(b, "  file error: %s\n", pr.GetConfigError())
	}
	fmt.Fprintf(b, "  %d scenarios · failing %d (approved %d) · no test %d · tests without a scenario %d · Watch %s\n",
		p.GetScenarios(), p.GetFailing(), p.GetApprovedFailing(), p.GetNoTest(), p.GetUnknownTests(), onOff(pr.GetWatch()))
	for _, t := range p.GetTypes() {
		if line := typeLine(t); line != "" {
			fmt.Fprintf(b, "  %s\n", line)
		}
	}
	if r := p.GetActiveRun(); r != nil {
		fmt.Fprintf(b, "  running: run %d (%s)\n", r.GetId(), counts(r.GetCounters()))
	}
}

func typeLine(t *v1.TypeSummary) string {
	if !t.GetConfigured() && t.GetLastRunId() == 0 {
		return ""
	}
	line := typeWord(t.GetType()) + ": "
	if t.GetLastRunId() == 0 {
		line += "no run yet"
	} else {
		line += fmt.Sprintf("run %d %s, %d/%d passed, %d failed, %s, commit %s", t.GetLastRunId(), stateWord(t.GetLastRunState()),
			t.GetPassed(), t.GetTests(), t.GetFailed(), ago(t.GetLastRunAt().AsTime()), commitShort(t.GetCommit(), t.GetDirty()))
	}
	return line + fmt.Sprintf(" · %d scenarios covered", t.GetScenarios())
}

func (s *Server) projectStatus(ctx context.Context, pid int64) (string, error) {
	res, err := s.Client.Projects.GetProject(ctx, connect.NewRequest(&v1.GetProjectRequest{ProjectId: pid}))
	if err != nil {
		return "", err
	}
	p := res.Msg.GetProject()
	var b strings.Builder
	writeProjectLine(&b, p)
	var parts []string
	for _, st := range p.GetStatuses() {
		parts = append(parts, fmt.Sprintf("%d %s", st.GetCount(), statusWord(st.GetStatus())))
	}
	if len(parts) > 0 {
		fmt.Fprintf(&b, "  statuses: %s\n", strings.Join(parts, " · "))
	}
	if len(p.GetTags()) > 0 {
		var tags []string
		for _, t := range p.GetTags() {
			x := fmt.Sprintf("%s %d", t.GetTag(), t.GetCount())
			if t.GetFailing() > 0 {
				x += fmt.Sprintf(" (%d failing)", t.GetFailing())
			}
			tags = append(tags, x)
		}
		fmt.Fprintf(&b, "  tags: %s\n", strings.Join(tags, " · "))
	}
	if r := p.GetActiveSession(); r != nil {
		fmt.Fprintf(&b, "  open test session: run %d (%d marked)\n", r.GetId(), r.GetCounters().GetDone())
	}
	if c := res.Msg.GetConfig(); c != nil {
		fmt.Fprintf(&b, "\nsan_acceptance.yaml (%s)\n", c.GetFile())
		fmt.Fprintf(&b, "  scenarios folder: %s\n", c.GetScenarios())
		for _, t := range c.GetTests() {
			fmt.Fprintf(&b, "  %s: %s\n", typeWord(t.GetType()), t.GetCommand())
		}
		var wt []string
		for _, t := range c.GetWatchTypes() {
			wt = append(wt, typeWord(t))
		}
		fmt.Fprintf(&b, "  Watch runs: %s", strings.Join(wt, " + "))
		if len(c.GetWatchIgnore()) > 0 {
			fmt.Fprintf(&b, " · ignores %s", strings.Join(c.GetWatchIgnore(), ", "))
		}
		b.WriteString("\n")
	}
	return strings.TrimLeft(b.String(), "\n"), nil
}

// ---- scenarios ----------------------------------------------------------------------

func (s *Server) listScenarios(ctx context.Context, pid int64, a args) (string, error) {
	req := &v1.ListScenariosRequest{ProjectId: pid, Tag: strings.TrimSpace(a.Tag), WarningsOnly: a.WarningsOnly, Search: strings.TrimSpace(a.Search)}
	for _, st := range a.Statuses {
		e, err := statusEnum(st)
		if err != nil {
			return "", err
		}
		req.Statuses = append(req.Statuses, e)
	}
	if a.Failing {
		req.Result = v1.ResultFilter_RESULT_FILTER_FAILING
	}
	if a.Type != "" {
		e, err := typeEnum(a.Type, true)
		if err != nil {
			return "", err
		}
		req.Type = e
	}
	res, err := s.Client.Scenarios.ListScenarios(ctx, connect.NewRequest(req))
	if err != nil {
		return "", err
	}
	m := res.Msg
	var b strings.Builder
	cn := m.GetCounts()
	fmt.Fprintf(&b, "%d of %d scenarios · failing %d (approved %d) · no test %d\n", len(m.GetScenarios()), cn.GetTotal(), cn.GetFailing(), cn.GetApprovedFailing(), cn.GetNoTest())
	b.WriteString("(U I E M = unit, integration, e2e, manual: + passed, x failed, s skipped, - none; * uncommitted file)\n\n")
	for _, sc := range m.GetScenarios() {
		title := sc.GetTitle()
		if sc.GetUncommitted() {
			title += " *"
		}
		fmt.Fprintf(&b, "%s  %-8s  %s  %s", sc.GetId(), statusWord(sc.GetStatus()), pills(sc.GetCoverage()), title)
		if len(sc.GetTags()) > 0 {
			fmt.Fprintf(&b, "  [%s]", strings.Join(sc.GetTags(), ", "))
		}
		if len(sc.GetWarnings()) > 0 {
			var w []string
			for _, x := range sc.GetWarnings() {
				w = append(w, warningWord(x))
			}
			fmt.Fprintf(&b, "  ! %s", strings.Join(w, ", "))
		}
		b.WriteString("\n")
	}
	for _, u := range m.GetUnknownTests() {
		fmt.Fprintf(&b, "warning: %s test %s names %s, which has no scenario file\n", typeWord(u.GetType()), u.GetTestName(), u.GetScenarioId())
	}
	for _, p := range m.GetProblems() {
		fmt.Fprintf(&b, "warning: %s\n", p)
	}
	return b.String(), nil
}

func (s *Server) getScenario(ctx context.Context, pid int64, a args) (string, error) {
	res, err := s.Client.Scenarios.GetScenario(ctx, connect.NewRequest(&v1.GetScenarioRequest{ProjectId: pid, ScenarioId: strings.TrimSpace(a.ID)}))
	if err != nil {
		return "", err
	}
	m := res.Msg
	sc := m.GetScenario()
	var b strings.Builder
	writeScenario(&b, sc)
	for _, w := range m.GetWarnings() {
		fmt.Fprintf(&b, "warning: %s", warningWord(w))
		if m.GetFailingSinceRunId() != 0 && w != v1.Warning_WARNING_NO_TEST {
			fmt.Fprintf(&b, " since run %d", m.GetFailingSinceRunId())
		}
		b.WriteString("\n")
	}
	var cov []string
	for _, t := range m.GetCoverage() {
		x := typeWord(t.GetType()) + " "
		if t.GetOutcome() == v1.Outcome_OUTCOME_UNSPECIFIED {
			x += "none"
		} else {
			x += fmt.Sprintf("%s %d/%d (run %d)", outcomeWord(t.GetOutcome()), t.GetPassed(), t.GetPassed()+t.GetFailed()+t.GetSkipped(), t.GetRunId())
		}
		cov = append(cov, x)
	}
	fmt.Fprintf(&b, "\nCoverage: %s\n", strings.Join(cov, " · "))
	if len(m.GetTests()) > 0 {
		b.WriteString("\nTests\n")
		for _, t := range m.GetTests() {
			fmt.Fprintf(&b, "  %-5s %-11s %s", outcomeWord(t.GetOutcome()), typeWord(t.GetType()), t.GetTestName())
			if t.GetPackageName() != "" {
				fmt.Fprintf(&b, " (%s)", t.GetPackageName())
			}
			fmt.Fprintf(&b, " · run %d\n", t.GetRunId())
		}
	} else {
		fmt.Fprintf(&b, "\nNo test yet: name a test or subtest with %s, e.g. t.Run(%q, ...).\n", sc.GetId(), sc.GetId()+" "+strings.ToLower(firstWords(sc.GetTitle(), 4)))
	}
	if f := m.GetLatestFailure(); f != nil {
		fmt.Fprintf(&b, "\nLatest failure · %s · run %d · %s\n%s\n", typeWord(f.GetType()), f.GetRunId(), f.GetTestName(), trimOutput(f.GetOutput(), 80, 6000))
	}
	if len(m.GetHistory()) > 0 {
		b.WriteString("\nHistory (newest first)\n")
		for i, h := range m.GetHistory() {
			if i == 10 {
				fmt.Fprintf(&b, "  ... %d more\n", len(m.GetHistory())-10)
				break
			}
			fmt.Fprintf(&b, "  %-5s %-11s run %d · %s · %s", outcomeWord(h.GetOutcome()), typeWord(h.GetType()), h.GetRunId(), ago(h.GetAt().AsTime()), commitShort(h.GetCommit(), h.GetDirty()))
			if h.GetNote() != "" {
				fmt.Fprintf(&b, " · %s", h.GetNote())
			}
			b.WriteString("\n")
		}
	}
	if n := len(m.GetScreenshots()); n > 0 {
		fmt.Fprintf(&b, "\nScreenshots: %d (in the extension)\n", n)
	}
	return b.String(), nil
}

// writeScenario writes a scenario's file contents as text.
func writeScenario(b *strings.Builder, sc *v1.Scenario) {
	fmt.Fprintf(b, "%s  %s\nstatus %s", sc.GetId(), sc.GetTitle(), statusWord(sc.GetStatus()))
	if len(sc.GetTags()) > 0 {
		fmt.Fprintf(b, " · tags %s", strings.Join(sc.GetTags(), ", "))
	}
	state := "committed"
	if sc.GetUncommitted() {
		state = "uncommitted changes"
	}
	fmt.Fprintf(b, " · file %s (%s)\n", sc.GetFile(), state)
	fmt.Fprintf(b, "\nSituation\n%s\n\nAction\n%s\n\nExpected result\n%s\n", orEmpty(sc.GetSituation()), orEmpty(sc.GetAction()), orEmpty(sc.GetExpected()))
	b.WriteString("\nDecisions\n")
	for _, d := range sc.GetDecisions() {
		fmt.Fprintf(b, "- %s\n", d.GetText())
	}
}

func (s *Server) createScenario(ctx context.Context, pid int64, a args) (string, error) {
	req := &v1.CreateScenarioRequest{ProjectId: pid, Title: deref(a.Title), Situation: deref(a.Situation), Action: deref(a.Action), Expected: deref(a.Expected)}
	if a.Tags != nil {
		req.Tags = *a.Tags
	}
	if a.Status != nil {
		e, err := statusEnum(*a.Status)
		if err != nil {
			return "", err
		}
		req.Status = e
	}
	res, err := s.Client.Scenarios.CreateScenario(ctx, connect.NewRequest(req))
	if err != nil {
		return "", err
	}
	sc := res.Msg.GetScenario()
	var b strings.Builder
	fmt.Fprintf(&b, "Created %s in %s. Name its tests %s ..., e.g. t.Run(%q, ...).\n\n", sc.GetId(), sc.GetFile(), sc.GetId(), sc.GetId()+" "+strings.ToLower(firstWords(sc.GetTitle(), 4)))
	writeScenario(&b, sc)
	return b.String(), nil
}

func (s *Server) updateScenario(ctx context.Context, pid int64, a args) (string, error) {
	req := &v1.UpdateScenarioRequest{ProjectId: pid, ScenarioId: strings.TrimSpace(a.ID), Title: a.Title, Situation: a.Situation,
		Action: a.Action, Expected: a.Expected, Note: a.Note}
	if a.Tags != nil {
		req.Tags = &v1.TagList{Tags: *a.Tags}
	}
	if a.Status != nil {
		e, err := statusEnum(*a.Status)
		if err != nil {
			return "", err
		}
		req.Status = &e
	}
	if req.Title == nil && req.Tags == nil && req.Situation == nil && req.Action == nil && req.Expected == nil && req.Status == nil {
		return "", userErr("nothing to change: give title, tags, situation, action, expected or status")
	}
	res, err := s.Client.Scenarios.UpdateScenario(ctx, connect.NewRequest(req))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Saved %s.\n\n", res.Msg.GetScenario().GetId())
	writeScenario(&b, res.Msg.GetScenario())
	return b.String(), nil
}

func (s *Server) setStatus(ctx context.Context, pid int64, a args) (string, error) {
	e, err := statusEnum(deref(a.Status))
	if err != nil {
		return "", err
	}
	res, err := s.Client.Scenarios.SetStatus(ctx, connect.NewRequest(&v1.SetStatusRequest{ProjectId: pid, ScenarioId: strings.TrimSpace(a.ID), Status: e, Note: a.Note}))
	if err != nil {
		return "", err
	}
	sc := res.Msg.GetScenario()
	return fmt.Sprintf("%s is %s. Decision log: %s", sc.GetId(), statusWord(sc.GetStatus()), firstDecision(sc)), nil
}

func (s *Server) addDecision(ctx context.Context, pid int64, a args) (string, error) {
	if strings.TrimSpace(a.Note) == "" {
		return "", userErr("note is empty")
	}
	res, err := s.Client.Scenarios.AddDecision(ctx, connect.NewRequest(&v1.AddDecisionRequest{ProjectId: pid, ScenarioId: strings.TrimSpace(a.ID), Note: a.Note}))
	if err != nil {
		return "", err
	}
	sc := res.Msg.GetScenario()
	return fmt.Sprintf("%s decision log: %s", sc.GetId(), firstDecision(sc)), nil
}

func firstDecision(sc *v1.Scenario) string {
	if len(sc.GetDecisions()) == 0 {
		return "(empty)"
	}
	return sc.GetDecisions()[0].GetText()
}

// ---- runs ------------------------------------------------------------------------------

// defaultWait and maxWait bound how long run_tests waits for the end.
const (
	defaultWait = 15 * time.Minute
	maxWait     = time.Hour
)

func (s *Server) runTests(ctx context.Context, p *v1.ProjectSummary, a args) (string, error) {
	req := &v1.StartRunRequest{ProjectId: p.GetProject().GetId(), Trigger: v1.Trigger_TRIGGER_MCP,
		Selection: &v1.Selection{Tag: strings.TrimSpace(a.Tag), ScenarioIds: a.ScenarioIDs, OnlyFailing: a.OnlyFailing}}
	for _, t := range a.Types {
		e, err := typeEnum(t, false)
		if err != nil {
			return "", err
		}
		req.Types = append(req.Types, e)
	}
	wait := defaultWait
	if a.WaitSeconds > 0 {
		wait = min(time.Duration(a.WaitSeconds)*time.Second, maxWait)
	}
	wctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var runID int64
	var last time.Time
	res, err := s.Client.RunAndWait(wctx, req, false, func(e *v1.WatchResponse) {
		var c *v1.Counters
		switch {
		case e.GetRunStarted() != nil:
			runID = e.GetRunStarted().GetRun().GetId()
			c = e.GetRunStarted().GetRun().GetCounters()
		case e.GetTestFinished() != nil:
			c = e.GetTestFinished().GetCounters()
		case e.GetRunUpdated() != nil:
			c = e.GetRunUpdated().GetRun().GetCounters()
		}
		if c != nil && time.Since(last) >= time.Second {
			last = time.Now()
			progress(ctx, int(c.GetDone()), int(c.GetTotal()), fmt.Sprintf("run %d: %s", runID, counts(c)))
		}
	})
	if err != nil {
		switch {
		case client.Busy(err) != 0:
			return "", err
		case runID != 0 && ctx.Err() != nil:
			// The agent cancelled the call: stop the run too, as Ctrl+C does.
			sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer scancel()
			s.Client.Runs.StopRun(sctx, connect.NewRequest(&v1.StopRunRequest{RunId: runID}))
			return "", userErr("cancelled; run %d was stopped", runID)
		case runID != 0 && wctx.Err() != nil:
			g, gerr := s.Client.Runs.GetRun(context.WithoutCancel(ctx), connect.NewRequest(&v1.GetRunRequest{RunId: runID}))
			c := ""
			if gerr == nil {
				c = " (" + counts(g.Msg.GetRun().GetCounters()) + ")"
			}
			return fmt.Sprintf("Run %d is still running after %s%s. It goes on: read it later with get_run (run_id %d).", runID, wait, c, runID), nil
		}
		return "", err
	}
	return formatRun(res, false, 20, 40000), nil
}

func (s *Server) setWatch(ctx context.Context, p *v1.ProjectSummary, a args) (string, error) {
	res, err := s.Client.Projects.SetWatch(ctx, connect.NewRequest(&v1.SetWatchRequest{ProjectId: p.GetProject().GetId(), On: a.On}))
	if err != nil {
		return "", err
	}
	name := p.GetProject().GetName()
	if !res.Msg.GetProject().GetWatch() {
		return fmt.Sprintf("Watch is off for %s.", name), nil
	}
	var words []string
	for _, t := range p.GetWatchTypes() {
		words = append(words, typeWord(t))
	}
	if len(words) == 0 {
		words = []string{"unit"}
	}
	return fmt.Sprintf("Watch is on for %s: its %s tests re-run 2 s after files stop changing (list_runs shows the runs).", name, strings.Join(words, " + ")), nil
}

func (s *Server) listRuns(ctx context.Context, pid int64, a args) (string, error) {
	req := &v1.ListRunsRequest{ProjectId: pid, Limit: 20}
	if a.Limit > 0 {
		req.Limit = int32(min(a.Limit, 500))
	}
	switch strings.ToLower(strings.TrimSpace(a.Kind)) {
	case "":
	case "automated":
		req.Kind = v1.RunKind_RUN_KIND_AUTOMATED
	case "manual":
		req.Kind = v1.RunKind_RUN_KIND_MANUAL
	default:
		return "", userErr("kind %q: use automated or manual", a.Kind)
	}
	res, err := s.Client.Runs.ListRuns(ctx, connect.NewRequest(req))
	if err != nil {
		return "", err
	}
	if len(res.Msg.GetRuns()) == 0 {
		return "No runs yet.", nil
	}
	var b strings.Builder
	for _, r := range res.Msg.GetRuns() {
		c := r.GetCounters()
		fmt.Fprintf(&b, "run %d · %s %s · %s · passed %d, failed %d, skipped %d · commit %s · %s by %s\n", r.GetId(), kindWord(r.GetKind()),
			stateWord(r.GetState()), typesText(r.GetTypes()), c.GetPassed(), c.GetFailed(), c.GetSkipped(), commitShort(r.GetCommit(), r.GetDirty()),
			ago(r.GetStartedAt().AsTime()), triggerWord(r.GetTrigger()))
	}
	return b.String(), nil
}

func (s *Server) getRun(ctx context.Context, a args) (string, error) {
	if a.RunID <= 0 {
		return "", userErr("run_id is required")
	}
	res, err := s.Client.Runs.GetRun(ctx, connect.NewRequest(&v1.GetRunRequest{RunId: int64(a.RunID)}))
	if err != nil {
		return "", err
	}
	return formatRun(res.Msg, a.AllResults, 50, 80000), nil
}
