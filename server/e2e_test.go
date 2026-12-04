package server

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/fixture"
	"github.com/wargasipil/san_acceptance/internal/proctest"
)

// feed collects a Watch stream's events in the background.
type feed struct {
	mu     sync.Mutex
	events []*v1.WatchResponse
}

func watch(t *testing.T, c context.Context, cl *client.Client, outputRun int64) *feed {
	t.Helper()
	f := &feed{}
	stream, err := cl.Events.Watch(c, connect.NewRequest(&v1.WatchRequest{OutputRunId: outputRun}))
	if err != nil {
		t.Fatal(err)
	}
	if !stream.Receive() || stream.Msg().GetReady() == nil {
		t.Fatalf("no Ready: %v", stream.Err())
	}
	go func() {
		defer stream.Close()
		for stream.Receive() {
			f.mu.Lock()
			f.events = append(f.events, stream.Msg())
			f.mu.Unlock()
		}
	}()
	return f
}

// of returns the events of a run.
func (f *feed) of(runID int64) []*v1.WatchResponse {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*v1.WatchResponse
	for _, e := range f.events {
		if client.RunID(e) == runID {
			out = append(out, e)
		}
	}
	return out
}

func (f *feed) waitFinished(t *testing.T, runID int64) []*v1.WatchResponse {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		evs := f.of(runID)
		if len(evs) > 0 && evs[len(evs)-1].GetRunFinished() != nil {
			return evs
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run %d did not finish", runID)
	return nil
}

func results(res *v1.GetRunResponse) map[string]string {
	m := map[string]string{}
	for _, r := range res.GetResults() {
		m[r.GetTestName()] = strings.ToLower(strings.TrimPrefix(r.GetOutcome().String(), "OUTCOME_")) + " " + r.GetScenarioId()
	}
	return m
}

// TestEndToEnd runs a real Go module's tests through the server: results,
// counters, the event stream, narrowing, the busy refusal and Stop.
func TestEndToEnd(t *testing.T) {
	t.Run("SA-007 run a real Go module through the server", testEndToEnd)
}

func testEndToEnd(t *testing.T) {
	c := ctx(t)
	_, _, cl := start(t, Config{Heartbeat: time.Second})
	dir := t.TempDir()
	fixture.Project(t, dir)
	added, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: dir}))
	if err != nil {
		t.Fatal(err)
	}
	pid := added.Msg.GetProject().GetProject().GetId()
	f := watch(t, c, cl, 0)
	unit := []v1.TestType{v1.TestType_TEST_TYPE_UNIT}

	// 1. The unit tests, through RunAndWait.
	var seen []*v1.WatchResponse
	res, err := cl.RunAndWait(c, &v1.StartRunRequest{ProjectId: pid, Types: unit, Trigger: v1.Trigger_TRIGGER_CLI}, false, func(e *v1.WatchResponse) {
		seen = append(seen, e)
	})
	if err != nil {
		t.Fatal(err)
	}
	run := res.GetRun()
	if run.GetState() != v1.RunState_RUN_STATE_FAILED || run.GetTrigger() != v1.Trigger_TRIGGER_CLI || run.GetKind() != v1.RunKind_RUN_KIND_AUTOMATED {
		t.Errorf("run = %v", run)
	}
	want := map[string]string{"TestX/SA-001_passes": "pass SA-001", "TestX/SA-002_fails": "fail SA-002", "TestUntagged": "pass "}
	if got := results(res); len(got) != 3 || got["TestX/SA-001_passes"] != want["TestX/SA-001_passes"] || got["TestX/SA-002_fails"] != want["TestX/SA-002_fails"] || got["TestUntagged"] != want["TestUntagged"] {
		t.Errorf("results = %v", got)
	}
	if cn := run.GetCounters(); cn.GetPassed() != 2 || cn.GetFailed() != 1 || cn.GetDone() != 3 || cn.GetPending() != 0 || cn.GetRunning() != 0 || cn.GetTotal() != 3 {
		t.Errorf("counters = %v", cn)
	}
	for _, r := range res.GetResults() {
		if r.GetTestName() == "TestX/SA-002_fails" && !strings.Contains(r.GetOutput(), "want 1, got 2") {
			t.Errorf("failure output = %q", r.GetOutput())
		}
	}
	if len(res.GetScenarios()) != 2 {
		t.Errorf("titles = %v", res.GetScenarios())
	}
	// The events: started, tests started and finished with counters, finished.
	var kinds []string
	finished := 0
	for _, e := range seen {
		switch {
		case e.GetRunStarted() != nil:
			kinds = append(kinds, "started")
		case e.GetTestStarted() != nil:
			kinds = append(kinds, "test")
		case e.GetTestFinished() != nil:
			finished++
			if e.GetTestFinished().GetCounters().GetDone() != int32(finished) {
				t.Errorf("TestFinished %d counters = %v", finished, e.GetTestFinished().GetCounters())
			}
		case e.GetRunFinished() != nil:
			kinds = append(kinds, "finished")
		}
	}
	if kinds[0] != "started" || kinds[len(kinds)-1] != "finished" || finished != 3 || !slices.Contains(kinds, "test") {
		t.Errorf("events: %v, %d finished", kinds, finished)
	}
	// The other subscriber saw the same run.
	if evs := f.waitFinished(t, run.GetId()); len(evs) < 5 {
		t.Errorf("feed: %d events", len(evs))
	}

	// The project now shows coverage and warnings.
	gs, err := cl.Scenarios.GetScenario(c, connect.NewRequest(&v1.GetScenarioRequest{ProjectId: pid, ScenarioId: "SA-002"}))
	if err != nil {
		t.Fatal(err)
	}
	if gs.Msg.GetCoverage()[0].GetOutcome() != v1.Outcome_OUTCOME_FAIL || gs.Msg.GetWarnings()[0] != v1.Warning_WARNING_APPROVED_BUT_FAILING ||
		gs.Msg.GetFailingSinceRunId() != run.GetId() || !strings.Contains(gs.Msg.GetLatestFailure().GetOutput(), "want 1, got 2") {
		t.Errorf("SA-002 = %v", gs.Msg)
	}
	sum, _ := cl.FindProject(c, dir)
	if s := sum.GetProject(); s.GetFailing() != 1 || s.GetApprovedFailing() != 1 || s.GetNoTest() != 0 || s.GetTypes()[0].GetTests() != 3 || s.GetTypes()[0].GetScenarios() != 2 {
		t.Errorf("summary = %v", s)
	}

	// 2. Again: the three tests are pending at the start.
	started, err := cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: pid, Types: unit}))
	if err != nil {
		t.Fatal(err)
	}
	if cn := started.Msg.GetRun().GetCounters(); cn.GetPending() != 3 || cn.GetTotal() != 3 {
		t.Errorf("second run starts with %v", cn)
	}
	f.waitFinished(t, started.Msg.GetRun().GetId())

	// 3. Narrowed: one scenario, a tag, only failing.
	for name, tt := range map[string]struct {
		sel  *v1.Selection
		want string
	}{
		"scenario": {&v1.Selection{ScenarioIds: []string{"SA-001"}}, "TestX/SA-001_passes"},
		"tag":      {&v1.Selection{Tag: "runs"}, "TestX/SA-002_fails"},
		"failing":  {&v1.Selection{OnlyFailing: true}, "TestX/SA-002_fails"},
	} {
		res, err := cl.RunAndWait(c, &v1.StartRunRequest{ProjectId: pid, Types: unit, Selection: tt.sel}, true, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var names []string
		for _, r := range res.GetResults() {
			names = append(names, r.GetTestName())
		}
		if strings.Join(names, ",") != tt.want {
			t.Errorf("%s: results %v", name, names)
		}
		if res.GetRun().GetSelection() == nil {
			t.Errorf("%s: selection not recorded", name)
		}
	}
	if _, err := cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: pid, Selection: &v1.Selection{Tag: "nope"}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("unknown tag: %v", err)
	}
	// The narrowed runs do not change what a full run expects.
	full, err := cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: pid, Types: unit}))
	if err != nil {
		t.Fatal(err)
	}
	if cn := full.Msg.GetRun().GetCounters(); cn.GetPending() != 3 {
		t.Errorf("full run after narrowed ones starts with %v", cn)
	}
	f.waitFinished(t, full.Msg.GetRun().GetId())
	if _, err := cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: pid, Types: []v1.TestType{v1.TestType_TEST_TYPE_E2E}})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("e2e without a command: %v", err)
	}

	// 4. The long test: a second start is refused with the running run's
	// ID, and Stop kills the test binary with its process tree.
	pidFile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("SA_PID_FILE", pidFile)
	long, err := cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: pid, Types: []v1.TestType{v1.TestType_TEST_TYPE_INTEGRATION}}))
	if err != nil {
		t.Fatal(err)
	}
	longID := long.Msg.GetRun().GetId()
	out := watch(t, c, cl, longID)
	_, err = cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: pid, Types: unit}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || client.Busy(err) != longID {
		t.Errorf("second start: %v (busy %d)", err, client.Busy(err))
	}
	proc := proctest.WaitPID(t, pidFile, 2*time.Minute)
	// While it runs: GetRun shows it running, and the project's active run.
	deadline := time.Now().Add(30 * time.Second)
	for {
		g, err := cl.Runs.GetRun(c, connect.NewRequest(&v1.GetRunRequest{RunId: longID}))
		if err != nil {
			t.Fatal(err)
		}
		running := slices.ContainsFunc(g.Msg.GetLive(), func(r *v1.Result) bool {
			return r.GetOutcome() == v1.Outcome_OUTCOME_RUNNING && r.GetTestName() == "TestSleep/SA-003_sleeps"
		})
		if running && g.Msg.GetRun().GetCounters().GetRunning() == 1 && len(g.Msg.GetOutput()) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("live run = %v", g.Msg)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if s, _ := cl.FindProject(c, dir); s.GetProject().GetActiveRun().GetId() != longID {
		t.Errorf("active run = %v", s.GetProject().GetActiveRun())
	}
	stopAt := time.Now()
	stopped, err := cl.Runs.StopRun(c, connect.NewRequest(&v1.StopRunRequest{RunId: longID}))
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(stopAt); took > 20*time.Second {
		t.Errorf("Stop took %s", took)
	}
	if r := stopped.Msg.GetRun(); r.GetState() != v1.RunState_RUN_STATE_STOPPED || r.GetMessage() != "stopped by the user" || r.GetFinishedAt() == nil {
		t.Errorf("stopped run = %v", r)
	}
	if !proctest.WaitGone(proc, 15*time.Second) {
		t.Errorf("the test binary (pid %d) still runs after Stop", proc)
	}
	evs := out.waitFinished(t, longID)
	var lines int
	var ended bool
	for _, e := range evs {
		lines += len(e.GetOutput().GetLines())
		if e.GetTestEnded().GetTestName() == "TestSleep/SA-003_sleeps" {
			ended = true
		}
	}
	if lines == 0 || !ended {
		t.Errorf("output lines %d, ended %v", lines, ended)
	}
	if last := evs[len(evs)-1].GetRunFinished().GetRun(); last.GetCounters().GetRunning() != 0 {
		t.Errorf("finished counters = %v", last.GetCounters())
	}
	// The project is free again.
	if _, err := cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: pid, Types: unit})); err != nil {
		t.Errorf("start after stop: %v", err)
	}

	runs, err := cl.Runs.ListRuns(c, connect.NewRequest(&v1.ListRunsRequest{ProjectId: pid, Limit: 3}))
	if err != nil || len(runs.Msg.GetRuns()) != 3 || runs.Msg.GetRuns()[1].GetId() != longID {
		t.Errorf("runs = %v %v", runs, err)
	}
}

// TestWatchRunReplacesWatchRun: a Watch run cancels the Watch run going,
// while a run by hand is refused.
func TestWatchRunReplacesWatchRun(t *testing.T) {
	t.Run("SA-012 one automated run per project", testWatchRunReplacesWatchRun)
}

func testWatchRunReplacesWatchRun(t *testing.T) {
	c := ctx(t)
	srv, _, cl := start(t, Config{})
	dir := t.TempDir()
	fixture.Project(t, dir)
	added, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: dir}))
	if err != nil {
		t.Fatal(err)
	}
	pid := added.Msg.GetProject().GetProject().GetId()
	t.Setenv("SA_PID_FILE", filepath.Join(t.TempDir(), "pid"))
	integ := []v1.TestType{v1.TestType_TEST_TYPE_INTEGRATION}
	first, err := srv.StartRun(c, &v1.StartRunRequest{ProjectId: pid, Types: integ, Trigger: v1.Trigger_TRIGGER_WATCH})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.StartRun(c, &v1.StartRunRequest{ProjectId: pid, Types: integ, Trigger: v1.Trigger_TRIGGER_PAGE}); client.Busy(err) != first.GetId() {
		t.Errorf("by hand during a watch run: %v", err)
	}
	second, err := srv.StartRun(c, &v1.StartRunRequest{ProjectId: pid, Types: integ, Trigger: v1.Trigger_TRIGGER_WATCH})
	if err != nil {
		t.Fatal(err)
	}
	g, err := cl.Runs.GetRun(c, connect.NewRequest(&v1.GetRunRequest{RunId: first.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if r := g.Msg.GetRun(); r.GetState() != v1.RunState_RUN_STATE_STOPPED || r.GetMessage() != "replaced by a newer change" {
		t.Errorf("first watch run = %v", r)
	}
	if _, err := cl.Runs.StopRun(c, connect.NewRequest(&v1.StopRunRequest{RunId: second.GetId()})); err != nil {
		t.Fatal(err)
	}
}
