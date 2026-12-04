package server

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/runner"
	"github.com/wargasipil/san_acceptance/internal/scenario"
	"github.com/wargasipil/san_acceptance/internal/store"
)

// outputKeep is how many output lines a live run keeps for GetRun.
const outputKeep = 1000

// flushEvery is how often a live run publishes its new output lines and
// saves its counters.
const flushEvery = 250 * time.Millisecond

// runManager holds the automated runs going: at most one per project.
type runManager struct {
	s      *Server
	mu     sync.Mutex
	active map[int64]*activeRun // by project
	byRun  map[int64]*activeRun // by run ID
}

func newRunManager(s *Server) *runManager {
	return &runManager{s: s, active: map[int64]*activeRun{}, byRun: map[int64]*activeRun{}}
}

// activeRun is a run going. It is the runner's Sink.
type activeRun struct {
	s       *Server
	project int64
	trigger string
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}

	mu         sync.Mutex
	run        *store.Run // nil while the run is being set up
	runner     *runner.Runner
	stopMsg    string
	out        []string
	pendingOut []string
	changed    bool
	// log keeps the whole output (up to MaxRunLog) in <data>/logs; nil
	// when the file could not be made, and after the run ended.
	log *runLog
}

// claim reserves the project for a new run. A Watch run replaces a Watch
// run going; anything else going refuses the claim with RunBusy.
func (m *runManager) claim(ctx context.Context, projectID int64, trigger string) (*activeRun, error) {
	for {
		m.mu.Lock()
		cur := m.active[projectID]
		if cur == nil {
			a := &activeRun{s: m.s, project: projectID, trigger: trigger, done: make(chan struct{})}
			a.ctx, a.cancel = context.WithCancel(context.Background())
			m.active[projectID] = a
			m.mu.Unlock()
			return a, nil
		}
		m.mu.Unlock()
		if trigger != "watch" || cur.trigger != "watch" {
			return nil, busyError(cur.id())
		}
		cur.stop("replaced by a newer change")
		select {
		case <-cur.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func busyError(runID int64) error {
	err := connect.NewError(connect.CodeFailedPrecondition, errorf("run %d is still running for this project; stop it first", runID))
	if d, e := connect.NewErrorDetail(&v1.RunBusy{RunId: runID}); e == nil {
		err.AddDetail(d)
	}
	return err
}

// release forgets a run and wakes whoever waits for it.
func (m *runManager) release(a *activeRun) {
	m.mu.Lock()
	if m.active[a.project] == a {
		delete(m.active, a.project)
	}
	if id := a.id(); id != 0 && m.byRun[id] == a {
		delete(m.byRun, id)
	}
	m.mu.Unlock()
	a.cancel()
	close(a.done)
}

func (m *runManager) byID(runID int64) *activeRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.byRun[runID]
}

// activeRun returns the project's run going, or nil.
func (m *runManager) activeRun(projectID int64) *v1.Run {
	m.mu.Lock()
	a := m.active[projectID]
	m.mu.Unlock()
	if a == nil {
		return nil
	}
	return a.snapshot()
}

// stopProject stops the project's run and waits for it.
func (m *runManager) stopProject(projectID int64, msg string) {
	m.mu.Lock()
	a := m.active[projectID]
	m.mu.Unlock()
	if a != nil {
		a.stop(msg)
		a.wait(time.Minute)
	}
}

// stopAll stops every run and waits for them.
func (m *runManager) stopAll(msg string) {
	m.mu.Lock()
	var all []*activeRun
	for _, a := range m.active {
		all = append(all, a)
	}
	m.mu.Unlock()
	for _, a := range all {
		a.stop(msg)
	}
	for _, a := range all {
		a.wait(time.Minute)
	}
}

func (a *activeRun) id() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run == nil {
		return 0
	}
	return a.run.ID
}

func (a *activeRun) stop(msg string) {
	a.mu.Lock()
	if a.stopMsg == "" {
		a.stopMsg = msg
	}
	a.mu.Unlock()
	a.cancel()
}

func (a *activeRun) wait(d time.Duration) bool {
	select {
	case <-a.done:
		return true
	case <-time.After(d):
		return false
	}
}

// snapshot is the run as it is now (nil while it is set up).
func (a *activeRun) snapshot() *v1.Run {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run == nil {
		return nil
	}
	return runMsg(a.run)
}

func (a *activeRun) setCounters(c runner.Counters) {
	r := a.run
	r.Running, r.Passed, r.Failed, r.Skipped, r.Pending, r.Done = c.Running, c.Passed, c.Failed, c.Skipped, c.Pending, c.Done
	a.changed = true
}

func countersMsg(c runner.Counters) *v1.Counters {
	return &v1.Counters{Running: int32(c.Running), Passed: int32(c.Passed), Failed: int32(c.Failed), Skipped: int32(c.Skipped),
		Pending: int32(c.Pending), Done: int32(c.Done), Total: int32(c.Total())}
}

// ---- runner.Sink --------------------------------------------------------------

func (a *activeRun) Started(t runner.Test, c runner.Counters) {
	a.mu.Lock()
	a.setCounters(c)
	runID := a.run.ID
	a.mu.Unlock()
	a.s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_TestStarted{TestStarted: &v1.TestStarted{
		RunId: runID, ProjectId: a.project, Type: TypeOf(t.Type), PackageName: t.Package, TestName: t.Name, ScenarioId: t.ScenarioID, Counters: countersMsg(c),
		Parent: t.Parent,
	}}})
}

func (a *activeRun) Finished(r runner.Result, c runner.Counters) {
	a.mu.Lock()
	a.setCounters(c)
	runID := a.run.ID
	a.mu.Unlock()
	res := &store.Result{RunID: runID, Type: r.Type, Package: r.Package, TestName: r.Name, Outcome: r.Outcome,
		DurationMS: r.Duration.Milliseconds(), Output: r.Output}
	if r.ScenarioID != "" {
		id := r.ScenarioID
		res.ScenarioID = &id
	}
	if err := a.s.store.AddResult(res); err != nil {
		a.s.log.Error("store a result", "run", runID, "test", r.Name, "err", err)
		return
	}
	a.s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_TestFinished{TestFinished: &v1.TestFinished{
		ProjectId: a.project, Result: resultMsg(res, nil), Counters: countersMsg(c),
	}}})
}

func (a *activeRun) Ended(t runner.Test, c runner.Counters) {
	a.mu.Lock()
	a.setCounters(c)
	runID := a.run.ID
	a.mu.Unlock()
	a.s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_TestEnded{TestEnded: &v1.TestEnded{
		RunId: runID, ProjectId: a.project, Type: TypeOf(t.Type), PackageName: t.Package, TestName: t.Name, Counters: countersMsg(c),
	}}})
}

func (a *activeRun) Output(typ, line string) {
	l := "[" + typ + "] " + line
	a.mu.Lock()
	a.out = append(a.out, l)
	if len(a.out) > 2*outputKeep {
		a.out = slices.Clone(a.out[len(a.out)-outputKeep:])
	}
	a.pendingOut = append(a.pendingOut, l)
	if a.log != nil {
		a.log.line(l)
	}
	a.mu.Unlock()
}

func (a *activeRun) Progress(c runner.Counters) {
	a.mu.Lock()
	a.setCounters(c)
	m := runMsg(a.run)
	a.mu.Unlock()
	a.s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_RunUpdated{RunUpdated: &v1.RunUpdated{Run: m}}})
}

// flush publishes new output lines and saves changed counters.
func (a *activeRun) flush() {
	a.mu.Lock()
	lines := a.pendingOut
	a.pendingOut = nil
	var save *store.Run
	if a.changed {
		cp := *a.run
		save = &cp
		a.changed = false
	}
	if a.log != nil {
		a.log.flush()
	}
	runID := a.run.ID
	a.mu.Unlock()
	if len(lines) > 0 {
		a.s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_Output{Output: &v1.OutputLines{RunId: runID, Lines: lines}}})
	}
	if save != nil {
		if err := a.s.store.SaveRun(save); err != nil {
			a.s.log.Error("save run counters", "run", runID, "err", err)
		}
	}
}

// live returns the tests running and pending and the latest output lines.
func (a *activeRun) live() (running, pending []runner.Test, out []string) {
	a.mu.Lock()
	rn := a.runner
	out = slices.Clone(a.out)
	a.mu.Unlock()
	if len(out) > outputKeep {
		out = out[len(out)-outputKeep:]
	}
	if rn != nil {
		running, pending = rn.Live()
	}
	return running, pending, out
}

// execute runs the commands and records how the run ended.
func (a *activeRun) execute() {
	m := a.s.runs
	defer m.release(a)
	stopFlush := make(chan struct{})
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		t := time.NewTicker(flushEvery)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				a.flush()
			case <-stopFlush:
				return
			}
		}
	}()
	sum := a.runner.Run(a.ctx, a)
	close(stopFlush)
	<-flushed
	a.flush()

	a.mu.Lock()
	if a.log != nil {
		// Closed before the run is saved as finished, so GetRun reads the
		// whole log as soon as RunFinished is out.
		if err := a.log.close(); err != nil {
			a.s.log.Error("close the run's log", "run", a.run.ID, "err", err)
		}
		a.log = nil
	}
	r := a.run
	c := sum.Counters
	a.setCounters(c)
	now := time.Now().UTC()
	r.FinishedAt = &now
	r.Running, r.Pending = 0, 0
	r.Message = strings.Join(sum.Errors, "; ")
	switch {
	case sum.Stopped:
		r.State = store.StateStopped
		r.Message = a.stopMsg
		if r.Message == "" {
			r.Message = "stopped"
		}
	case len(sum.Errors) > 0 && c.Passed+c.Skipped == 0 && c.Failed == len(sum.Errors):
		r.State = store.StateError
	case c.Failed > 0:
		r.State = store.StateFailed
	default:
		r.State = store.StatePassed
	}
	final := *r
	a.mu.Unlock()
	if err := a.s.store.SaveRun(&final); err != nil {
		a.s.log.Error("save the finished run", "run", final.ID, "err", err)
	}
	a.s.log.Info("run finished", "run", final.ID, "project", final.ProjectID, "state", final.State,
		"passed", final.Passed, "failed", final.Failed, "skipped", final.Skipped)
	a.s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_RunFinished{RunFinished: &v1.RunFinished{Run: runMsg(&final)}}})
}

// ---- starting a run -------------------------------------------------------------

// start validates a StartRun request, claims the project and starts the run.
func (m *runManager) start(ctx context.Context, req *v1.StartRunRequest) (*v1.Run, error) {
	s := m.s
	pr, err := s.loadProject(req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := pr.needConfig(); err != nil {
		return nil, err
	}
	var types []string
	for _, t := range req.GetTypes() {
		name := TypeName(t)
		if name == "" || name == config.Manual {
			return nil, invalid("type %s cannot run: use unit, integration or e2e", t)
		}
		if _, ok := pr.cfg.Tests[name]; !ok {
			return nil, precondition("%s has no %s command in %s", pr.cfg.Name, name, config.FileName)
		}
		if !slices.Contains(types, name) {
			types = append(types, name)
		}
	}
	if len(types) == 0 {
		types = pr.cfg.Configured()
	}
	if len(types) == 0 {
		return nil, precondition("%s has no test commands in %s", pr.cfg.Name, config.FileName)
	}
	trigger := triggerName(req.GetTrigger())
	if trigger == "" {
		trigger = "page"
	}
	sel := selection{Tag: strings.TrimSpace(req.GetSelection().GetTag()), OnlyFailing: req.GetSelection().GetOnlyFailing()}
	for _, id := range req.GetSelection().GetScenarioIds() {
		id = strings.TrimSpace(id)
		if p, _, ok := scenario.SplitID(id); !ok || p != pr.cfg.Prefix {
			return nil, invalid("%q is not a scenario ID of this project (%s-001)", id, pr.cfg.Prefix)
		}
		if !slices.Contains(sel.ScenarioIDs, id) {
			sel.ScenarioIDs = append(sel.ScenarioIDs, id)
		}
	}
	ids, err := s.selectIDs(pr, types, sel)
	if err != nil {
		return nil, err
	}

	a, err := m.claim(ctx, pr.p.ID, trigger)
	if err != nil {
		return nil, err
	}
	spec, err := s.buildSpec(pr, types, ids)
	if err != nil {
		m.release(a)
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	commit, dirty := runner.Head(ctx, pr.dir)
	rn := runner.New(spec)
	c := rn.Counters()
	row := &store.Run{ProjectID: pr.p.ID, Kind: store.KindAutomated, Types: strings.Join(types, ","), Selection: sel.encode(),
		Trigger: trigger, Commit: commit, Dirty: dirty, State: store.StateRunning, Pending: c.Pending}
	if err := s.store.CreateRun(row); err != nil {
		m.release(a)
		return nil, storeErr(err)
	}
	lg, err := createRunLog(s.store.LogPath(row.ID), MaxRunLog)
	if err != nil {
		s.log.Error("create the run's log; its output is kept in memory only", "run", row.ID, "err", err)
	}
	a.mu.Lock()
	a.run, a.runner, a.log = row, rn, lg
	msg := runMsg(row)
	a.mu.Unlock()
	m.mu.Lock()
	m.byRun[row.ID] = a
	m.mu.Unlock()
	s.log.Info("run started", "run", row.ID, "project", pr.p.ID, "types", row.Types, "trigger", trigger, "selection", row.Selection)
	s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_RunStarted{RunStarted: &v1.RunStarted{Run: msg}}})
	go a.execute()
	return msg, nil
}

// selectIDs turns a selection into scenario IDs (nil: everything). Several
// parts narrow together: a tag, IDs and only failing.
func (s *Server) selectIDs(pr *project, types []string, sel selection) ([]string, error) {
	if sel.empty() {
		return nil, nil
	}
	var ids []string
	narrowed := false
	narrow := func(set []string) {
		if !narrowed {
			ids, narrowed = set, true
			return
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(set, id) })
	}
	var a *analysis
	if sel.Tag != "" || sel.OnlyFailing {
		var err error
		a, _, err = s.analyzeProject(pr)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}
	if sel.Tag != "" {
		var set []string
		for _, sc := range a.scenarios {
			if slices.Contains(sc.Tags, sel.Tag) {
				set = append(set, sc.ID)
			}
		}
		if len(set) == 0 {
			return nil, invalid("no scenario has the tag %q", sel.Tag)
		}
		narrow(set)
	}
	if len(sel.ScenarioIDs) > 0 {
		narrow(sel.ScenarioIDs)
	}
	if sel.OnlyFailing {
		set := a.failingIDs(types)
		if len(set) == 0 {
			return nil, precondition("no scenario is failing in %s", strings.Join(types, ", "))
		}
		narrow(set)
	}
	if len(ids) == 0 {
		return nil, invalid("the selection holds no scenario")
	}
	return ids, nil
}

// buildSpec gathers what the runner needs per type: the command, the tests
// expected (from the last complete run of the type) and the tests known to
// hold the selected scenarios.
func (s *Server) buildSpec(pr *project, types, ids []string) (runner.Spec, error) {
	spec := runner.Spec{Dir: pr.dir, Prefix: pr.cfg.Prefix, IDs: ids}
	for _, t := range types {
		tc := pr.cfg.Tests[t]
		ts := runner.TypeSpec{Type: t, Command: tc.Command}
		last, err := s.store.LastFullRun(pr.p.ID, t)
		if err != nil {
			return spec, err
		}
		if last != nil {
			results, err := s.store.Results(last.ID)
			if err != nil {
				return spec, err
			}
			for _, r := range results {
				if r.Type == t && r.Outcome != store.Error {
					ts.Expected = append(ts.Expected, runner.Expected{Package: r.Package, Name: r.TestName})
				}
			}
		}
		if ids != nil {
			known, err := s.store.KnownTests(pr.p.ID, t, ids)
			if err != nil {
				return spec, err
			}
			for _, k := range known {
				ts.Known = append(ts.Known, runner.Known{Package: k.Package, Name: k.TestName, ScenarioID: k.ScenarioID})
			}
		}
		spec.Types = append(spec.Types, ts)
	}
	return spec, nil
}

// ---- RunService ---------------------------------------------------------------

type runService struct{ s *Server }

func (h *runService) StartRun(ctx context.Context, req *connect.Request[v1.StartRunRequest]) (*connect.Response[v1.StartRunResponse], error) {
	run, err := h.s.runs.start(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.StartRunResponse{Run: run}), nil
}

func (h *runService) StopRun(ctx context.Context, req *connect.Request[v1.StopRunRequest]) (*connect.Response[v1.StopRunResponse], error) {
	s := h.s
	row, err := s.store.Run(req.Msg.GetRunId())
	if err != nil {
		return nil, storeErr(err)
	}
	if row.Kind == store.KindManual {
		sess, err := s.endSession(row.ID)
		if err != nil {
			return nil, err
		}
		return connect.NewResponse(&v1.StopRunResponse{Run: sess}), nil
	}
	if a := s.runs.byID(row.ID); a != nil {
		a.stop("stopped by the user")
		select {
		case <-a.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if row, err = s.store.Run(row.ID); err != nil {
			return nil, storeErr(err)
		}
	}
	return connect.NewResponse(&v1.StopRunResponse{Run: runMsg(row)}), nil
}

func (h *runService) ListRuns(ctx context.Context, req *connect.Request[v1.ListRunsRequest]) (*connect.Response[v1.ListRunsResponse], error) {
	s := h.s
	if _, err := s.store.Project(req.Msg.GetProjectId()); err != nil {
		return nil, storeErr(err)
	}
	kind := ""
	switch req.Msg.GetKind() {
	case v1.RunKind_RUN_KIND_AUTOMATED:
		kind = store.KindAutomated
	case v1.RunKind_RUN_KIND_MANUAL:
		kind = store.KindManual
	}
	limit := int(req.Msg.GetLimit())
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	runs, err := s.store.Runs(req.Msg.GetProjectId(), kind, limit, req.Msg.GetBeforeId())
	if err != nil {
		return nil, storeErr(err)
	}
	out := &v1.ListRunsResponse{}
	for i := range runs {
		m := runMsg(&runs[i])
		if a := s.runs.byID(runs[i].ID); a != nil {
			if live := a.snapshot(); live != nil {
				m = live
			}
		}
		out.Runs = append(out.Runs, m)
	}
	return connect.NewResponse(out), nil
}

func (h *runService) GetRun(ctx context.Context, req *connect.Request[v1.GetRunRequest]) (*connect.Response[v1.GetRunResponse], error) {
	s := h.s
	row, err := s.store.Run(req.Msg.GetRunId())
	if err != nil {
		return nil, storeErr(err)
	}
	out := &v1.GetRunResponse{Run: runMsg(row)}
	ids := map[string]bool{}
	if a := s.runs.byID(row.ID); a != nil {
		if live := a.snapshot(); live != nil {
			out.Run = live
		}
		running, pending, lines := a.live()
		for _, t := range running {
			out.Live = append(out.Live, liveMsg(row.ID, t, v1.Outcome_OUTCOME_RUNNING))
			ids[t.ScenarioID] = true
		}
		for _, t := range pending {
			out.Live = append(out.Live, liveMsg(row.ID, t, v1.Outcome_OUTCOME_PENDING))
			ids[t.ScenarioID] = true
		}
		out.Output = lines
	}
	// A finished run (also one still held for a moment after it ended):
	// its whole kept output. The log is closed before the state leaves
	// RUNNING.
	if row.Kind == store.KindAutomated && out.Run.GetState() != v1.RunState_RUN_STATE_RUNNING {
		if lines, err := readRunLog(s.store.LogPath(row.ID)); err == nil {
			out.Output = lines
		}
	}
	results, err := s.store.Results(row.ID)
	if err != nil {
		return nil, storeErr(err)
	}
	var resultIDs []int64
	for _, r := range results {
		resultIDs = append(resultIDs, r.ID)
	}
	shots, err := s.store.ShotsOf(resultIDs)
	if err != nil {
		return nil, storeErr(err)
	}
	for i := range results {
		out.Results = append(out.Results, resultMsg(&results[i], shots[results[i].ID]))
		ids[results[i].Scenario()] = true
	}
	if pr, err := s.loadProject(row.ProjectID); err == nil && pr.cfg != nil {
		if scens, _, err := scenario.List(pr.scenarioDir()); err == nil {
			for _, sc := range scens {
				if ids[sc.ID] {
					out.Scenarios = append(out.Scenarios, &v1.ScenarioTitle{Id: sc.ID, Title: sc.Title})
				}
			}
		}
	}
	return connect.NewResponse(out), nil
}

func liveMsg(runID int64, t runner.Test, o v1.Outcome) *v1.Result {
	return &v1.Result{RunId: runID, Type: TypeOf(t.Type), PackageName: t.Package, TestName: t.Name, ScenarioId: t.ScenarioID, Outcome: o}
}
