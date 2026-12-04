package runner

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wargasipil/san_acceptance/internal/fixture"
	"github.com/wargasipil/san_acceptance/internal/proctest"
)

func TestRunGoModule(t *testing.T) {
	t.Run("SA-007 run a Go module's tests", testRunGoModule)
}

func testRunGoModule(t *testing.T) {
	dir := t.TempDir()
	fixture.GoModule(t, dir)
	unit := TypeSpec{Type: "unit", Command: "go test -json -count=1 ./a/"}

	// A full run.
	first := &rec{}
	sum := New(Spec{Dir: dir, Prefix: "SA", Types: []TypeSpec{unit}}).Run(context.Background(), first)
	got := outcomes(first.results)
	want := map[string]string{
		"fixture/a TestX/SA-001_passes": "pass SA-001",
		"fixture/a TestX/SA-002_fails":  "fail SA-002",
		"fixture/a TestUntagged":        "pass ",
	}
	if len(got) != len(want) {
		t.Fatalf("results = %v\noutput:\n%s", got, strings.Join(first.lines, "\n"))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if sum.Stopped || len(sum.Errors) != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if c := sum.Counters; c.Passed != 2 || c.Failed != 1 || c.Done != 3 || c.Pending != 0 || c.Running != 0 {
		t.Errorf("counters = %+v", c)
	}
	if !strings.HasPrefix(first.lines[0], "[unit] $ go test -json -count=1 ./a/") {
		t.Errorf("first line = %q", first.lines[0])
	}

	// The next run expects those tests: pending until they start.
	var expected []Expected
	var known []Known
	for _, r := range first.results {
		expected = append(expected, Expected{Package: r.Package, Name: r.Name})
		if r.ScenarioID != "" {
			known = append(known, Known{Package: r.Package, Name: r.Name, ScenarioID: r.ScenarioID})
		}
	}
	unit.Expected, unit.Known = expected, known
	run := New(Spec{Dir: dir, Prefix: "SA", Types: []TypeSpec{unit}})
	if c := run.Counters(); c.Pending != 3 || c.Total() != 3 {
		t.Errorf("before the run: %+v", c)
	}
	_, pending := run.Live()
	if len(pending) != 3 {
		t.Errorf("pending = %v", pending)
	}
	second := &rec{}
	run.Run(context.Background(), second)
	if c := second.last; c.Pending != 0 || c.Done != 3 {
		t.Errorf("after: %+v", c)
	}

	// Narrowed to SA-001: go test gets a -run pattern, only SA-001 is kept,
	// and only it was pending.
	narrow := New(Spec{Dir: dir, Prefix: "SA", Types: []TypeSpec{unit}, IDs: []string{"SA-001"}})
	if c := narrow.Counters(); c.Pending != 1 {
		t.Errorf("narrowed pending = %+v", c)
	}
	third := &rec{}
	narrow.Run(context.Background(), third)
	if got := outcomes(third.results); len(got) != 1 || got["fixture/a TestX/SA-001_passes"] != "pass SA-001" {
		t.Errorf("narrowed results = %v", got)
	}
	if !strings.Contains(third.lines[0], "-run") || !strings.Contains(third.lines[0], "SA-001") {
		t.Errorf("narrowed command = %q", third.lines[0])
	}
	// The untagged test did not even run.
	if slices.ContainsFunc(third.started, func(x Test) bool { return x.Name == "TestUntagged" || x.Name == "TestX/SA-002_fails" }) {
		t.Errorf("started = %+v", third.started)
	}

	// A narrowing with an ID never seen runs everything and keeps the match.
	fourth := &rec{}
	New(Spec{Dir: dir, Prefix: "SA", Types: []TypeSpec{unit}, IDs: []string{"SA-002", "SA-404"}}).Run(context.Background(), fourth)
	if got := outcomes(fourth.results); len(got) != 1 || got["fixture/a TestX/SA-002_fails"] != "fail SA-002" {
		t.Errorf("unknown-ID results = %v", got)
	}
	if strings.Contains(fourth.lines[0], "-run") {
		t.Errorf("ran with a pattern: %q", fourth.lines[0])
	}

	// Narrowed with no history (run --local): the whole command runs, and
	// its exit code 1 from the dropped SA-002 failure is no command error.
	fifth := &rec{}
	unit.Known, unit.Expected = nil, nil
	sum = New(Spec{Dir: dir, Prefix: "SA", Types: []TypeSpec{unit}, IDs: []string{"SA-001"}}).Run(context.Background(), fifth)
	if got := outcomes(fifth.results); len(got) != 1 || got["fixture/a TestX/SA-001_passes"] != "pass SA-001" || len(sum.Errors) != 0 {
		t.Errorf("narrowed without history: %v %v", got, sum.Errors)
	}
}

func TestRunStopKillsTree(t *testing.T) {
	t.Run("SA-011 Stop kills the test binary", testRunStopKillsTree)
}

func testRunStopKillsTree(t *testing.T) {
	dir := t.TempDir()
	fixture.GoModule(t, dir)
	pidFile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("SA_PID_FILE", pidFile)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &rec{}
	done := make(chan Summary, 1)
	go func() {
		done <- New(Spec{Dir: dir, Prefix: "SA", Types: []TypeSpec{
			{Type: "integration", Command: "go test -json -count=1 ./sleep/"},
			{Type: "e2e", Command: "go version"},
		}}).Run(ctx, r)
	}()
	pid := proctest.WaitPID(t, pidFile, 2*time.Minute)
	if !proctest.Alive(pid) {
		t.Fatal("the test binary is not running")
	}
	stopAt := time.Now()
	cancel()
	var sum Summary
	select {
	case sum = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if took := time.Since(stopAt); took > 15*time.Second {
		t.Errorf("stop took %s", took)
	}
	if !sum.Stopped {
		t.Errorf("summary = %+v", sum)
	}
	if !proctest.WaitGone(pid, 10*time.Second) {
		t.Errorf("the test binary (pid %d) still runs after Stop", pid)
	}
	if len(r.results) != 0 {
		t.Errorf("results after stop = %+v", r.results)
	}
	// The cut test ended without a result, and the next type never ran.
	if !slices.ContainsFunc(r.ended, func(x Test) bool { return x.Name == "TestSleep/SA-003_sleeps" }) {
		t.Errorf("ended = %+v", r.ended)
	}
	if slices.ContainsFunc(r.lines, func(l string) bool { return strings.HasPrefix(l, "[e2e]") }) {
		t.Error("the e2e command ran after Stop")
	}
	if r.last.Running != 0 || r.last.Pending != 0 {
		t.Errorf("last counters = %+v", r.last)
	}
}

func TestRunCommandErrors(t *testing.T) {
	t.Run("SA-007 a command that cannot run is an error result", testRunCommandErrors)
}

func testRunCommandErrors(t *testing.T) {
	dir := t.TempDir()
	r := &rec{}
	sum := New(Spec{Dir: dir, Prefix: "SA", Types: []TypeSpec{
		{Type: "unit", Command: "definitely-not-a-program-sa ./..."},
		{Type: "integration", Command: "go test -json -badflag"},
	}}).Run(context.Background(), r)
	if len(sum.Errors) != 2 || len(r.results) != 2 {
		t.Fatalf("errors = %v results = %+v", sum.Errors, r.results)
	}
	for _, res := range r.results {
		if res.Outcome != Error || res.Name != "[command failed]" || res.Output == "" {
			t.Errorf("result = %+v", res)
		}
	}
	if !strings.Contains(r.results[0].Output, "not found") {
		t.Errorf("not-found output = %q", r.results[0].Output)
	}
	if !strings.Contains(r.results[1].Output, "exited with code") {
		t.Errorf("bad-flag output = %q", r.results[1].Output)
	}
	if sum.Counters.Failed != 2 {
		t.Errorf("counters = %+v", sum.Counters)
	}
}
