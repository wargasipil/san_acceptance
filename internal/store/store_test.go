package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func sid(s string) *string { return &s }

func TestOpenTwiceKeepsData(t *testing.T) {
	t.Run("SA-022 data survives a reopen", testOpenTwiceKeepsData)
}

func testOpenTwiceKeepsData(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddProject(&Project{Path: "C:/p", Name: "P", Prefix: "PP"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir, nil)
	if err != nil {
		t.Fatalf("second open (migrations again): %v", err)
	}
	defer s.Close()
	ps, err := s.Projects()
	if err != nil || len(ps) != 1 || ps[0].Prefix != "PP" {
		t.Fatalf("projects = %+v %v", ps, err)
	}
	if _, err := os.Stat(filepath.Join(dir, File)); err != nil {
		t.Error(err)
	}
}

func TestProjects(t *testing.T) {
	t.Run("SA-001 projects are stored by path", testProjects)
}

func testProjects(t *testing.T) {
	s := open(t)
	a := &Project{Path: "C:/a", Name: "beta", Prefix: "B"}
	b := &Project{Path: "C:/b", Name: "Alpha", Prefix: "A"}
	for _, p := range []*Project{a, b} {
		if err := s.AddProject(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddProject(&Project{Path: "C:/a"}); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate path: %v", err)
	}
	ps, _ := s.Projects()
	if len(ps) != 2 || ps[0].Name != "Alpha" {
		t.Errorf("order: %+v", ps)
	}
	if p, err := s.ProjectByPath("C:/b"); err != nil || p.ID != b.ID {
		t.Errorf("by path: %+v %v", p, err)
	}
	if _, err := s.Project(999); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	p, err := s.SetWatch(a.ID, true)
	if err != nil || !p.Watch {
		t.Errorf("watch: %+v %v", p, err)
	}
	if _, err := s.SetWatch(999, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("watch missing: %v", err)
	}
	if err := s.CacheProject(a.ID, "Beta 2", "B2"); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Project(a.ID)
	if p.Name != "Beta 2" || p.Prefix != "B2" || !p.Watch || p.AddedAt.IsZero() {
		t.Errorf("after cache: %+v", p)
	}
}

func TestRunsResultsAndRemove(t *testing.T) {
	t.Run("SA-022 runs and results are kept", testRunsResultsAndRemove)
}

func testRunsResultsAndRemove(t *testing.T) {
	s := open(t)
	p := &Project{Path: "C:/p", Name: "P", Prefix: "SA"}
	s.AddProject(p)
	other := &Project{Path: "C:/q", Name: "Q", Prefix: "SA"}
	s.AddProject(other)

	mkRun := func(projectID int64, types, state string) *Run {
		r := &Run{ProjectID: projectID, Kind: KindAutomated, Types: types, State: StateRunning, Trigger: "cli", Commit: "abc1234"}
		if err := s.CreateRun(r); err != nil {
			t.Fatal(err)
		}
		r.State = state
		fin := time.Now().UTC()
		r.FinishedAt = &fin
		if err := s.SaveRun(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	add := func(r *Run, typ, name, scen, outcome string) *Result {
		res := &Result{RunID: r.ID, Type: typ, Package: "pkg", TestName: name, Outcome: outcome}
		if scen != "" {
			res.ScenarioID = sid(scen)
		}
		if err := s.AddResult(res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	r1 := mkRun(p.ID, "unit,integration", StateFailed)
	add(r1, "unit", "TestA/SA-001_x", "SA-001", Pass)
	add(r1, "unit", "TestA/SA-002_y", "SA-002", Fail)
	add(r1, "integration", "TestI/SA-001_z", "SA-001", Pass)
	add(r1, "unit", "TestOther", "", Pass)
	r2 := mkRun(p.ID, "unit", StatePassed)
	add(r2, "unit", "TestA/SA-002_y", "SA-002", Pass)
	add(r2, "unit", "TestA/SA-002_y2", "SA-002", Pass)
	r3 := mkRun(p.ID, "unit", StateStopped)
	add(r3, "unit", "TestA/SA-001_x", "SA-001", Fail)
	q := mkRun(other.ID, "unit", StatePassed)
	add(q, "unit", "TestA/SA-001_x", "SA-001", Pass)

	latest, err := s.LatestScenarioResults(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, r := range latest {
		got[r.Type+" "+r.Scenario()+" "+r.TestName+" "+r.Outcome] = r.RunID
		if r.RunCommit != "abc1234" || r.RunStarted.IsZero() || r.RunKind != KindAutomated {
			t.Errorf("row run facts: %+v", r)
		}
	}
	want := map[string]int64{
		"unit SA-001 TestA/SA-001_x fail":        r3.ID,
		"unit SA-002 TestA/SA-002_y pass":        r2.ID,
		"unit SA-002 TestA/SA-002_y2 pass":       r2.ID,
		"integration SA-001 TestI/SA-001_z pass": r1.ID,
	}
	if len(got) != len(want) {
		t.Errorf("latest = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("latest[%s] = %d, want %d (all %v)", k, got[k], v, got)
		}
	}

	if r, _ := s.LastRunWithType(p.ID, "integration", true); r == nil || r.ID != r1.ID {
		t.Errorf("last integration = %+v", r)
	}
	if r, _ := s.LastRunWithType(p.ID, "unit", true); r == nil || r.ID != r2.ID {
		t.Errorf("last complete unit = %+v", r)
	}
	if r, _ := s.LastRunWithType(p.ID, "unit", false); r == nil || r.ID != r3.ID {
		t.Errorf("last unit = %+v", r)
	}
	if r, _ := s.LastRunWithType(p.ID, "e2e", false); r != nil {
		t.Errorf("last e2e = %+v", r)
	}
	// A narrowed run is never the full run new runs expect.
	narrowed := mkRun(p.ID, "unit", StatePassed)
	narrowed.Selection = `{"ids":["SA-001"]}`
	s.SaveRun(narrowed)
	if r, _ := s.LastFullRun(p.ID, "unit"); r == nil || r.ID != r2.ID {
		t.Errorf("last full unit = %+v", r)
	}
	if r, _ := s.LastFullRun(p.ID, "integration"); r == nil || r.ID != r1.ID {
		t.Errorf("last full integration = %+v", r)
	}

	known, err := s.KnownTests(p.ID, "unit", []string{"SA-002"})
	if err != nil || len(known) != 2 {
		t.Errorf("known = %+v %v", known, err)
	}
	counts, _ := s.TypeCounts(r1.ID, "unit")
	if counts[Pass] != 2 || counts[Fail] != 1 {
		t.Errorf("counts = %v", counts)
	}
	hist, _ := s.ScenarioResults(p.ID, "SA-001", 10)
	if len(hist) != 3 || hist[0].RunID != r3.ID {
		t.Errorf("history = %+v", hist)
	}
	runs, _ := s.Runs(p.ID, "", 2, 0)
	if len(runs) != 2 || runs[0].ID != narrowed.ID || runs[1].ID != r3.ID {
		t.Errorf("runs page 1 = %+v", runs)
	}
	runs, _ = s.Runs(p.ID, KindAutomated, 10, r2.ID)
	if len(runs) != 1 || runs[0].ID != r1.ID {
		t.Errorf("runs before r2 = %+v", runs)
	}
	if r, _ := s.ResultIn(r1.ID, "unit", "TestOther"); r == nil || r.Scenario() != "" {
		t.Errorf("ResultIn = %+v", r)
	}

	// A manual session with a screenshot.
	sess := &Run{ProjectID: p.ID, Kind: KindManual, Types: "manual", State: StateRunning}
	s.CreateRun(sess)
	if open, _ := s.OpenSession(p.ID); open == nil || open.ID != sess.ID {
		t.Errorf("open session = %+v", open)
	}
	mark := add(sess, "manual", "SA-001", "SA-001", Pass)
	sh, err := s.AddShot(mark.ID, []byte("\x89PNG fake"))
	if err != nil {
		t.Fatal(err)
	}
	_, file, err := s.Shot(sh.ID)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "\x89PNG fake" {
		t.Errorf("shot file: %q %v", data, err)
	}
	if shots, _ := s.ScenarioShots(p.ID, "SA-001"); len(shots) != 1 {
		t.Errorf("scenario shots = %+v", shots)
	}
	if m, _ := s.ShotsOf([]int64{mark.ID}); len(m[mark.ID]) != 1 {
		t.Errorf("shots of = %+v", m)
	}
	if _, err := s.AddShot(9999, []byte("x")); !errors.Is(err, ErrNotFound) {
		t.Errorf("shot for a missing result: %v", err)
	}

	// A running automated run left by a dead server ends as error.
	left := &Run{ProjectID: p.ID, Kind: KindAutomated, Types: "unit", State: StateRunning}
	s.CreateRun(left)
	if n, err := s.AbandonRunning("server stopped"); err != nil || n != 1 {
		t.Errorf("abandon: %d %v", n, err)
	}
	left, _ = s.Run(left.ID)
	if left.State != StateError || left.FinishedAt == nil {
		t.Errorf("left run = %+v", left)
	}
	if open, _ := s.OpenSession(p.ID); open == nil {
		t.Error("the manual session was closed too")
	}

	// Removing the project removes its rows and files, not the other's.
	if err := s.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("shot file left: %v", err)
	}
	if _, err := s.Run(r1.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("run left: %v", err)
	}
	if res, _ := s.Results(r1.ID); len(res) != 0 {
		t.Errorf("results left: %d", len(res))
	}
	if res, _ := s.Results(q.ID); len(res) != 1 {
		t.Errorf("other project's results: %d", len(res))
	}
	if err := s.RemoveProject(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second remove: %v", err)
	}
}
