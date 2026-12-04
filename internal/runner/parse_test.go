package runner

import (
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

// rec records what a parser or a run reports.
type rec struct {
	mu       sync.Mutex
	started  []Test
	results  []Result
	ended    []Test
	lines    []string
	progress []Counters
	last     Counters
}

func (r *rec) Started(t Test, c Counters) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = append(r.started, t)
	r.last = c
}

func (r *rec) Finished(res Result, c Counters) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results = append(r.results, res)
	r.last = c
}

func (r *rec) Ended(t Test, c Counters) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ended = append(r.ended, t)
	r.last = c
}

func (r *rec) Output(typ, line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, "["+typ+"] "+line)
}

func (r *rec) Progress(c Counters) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progress = append(r.progress, c)
	r.last = c
}

// parserRec adapts rec to the parsers' events.
type parserRec struct{ *rec }

func (p parserRec) started(t Test)     { p.Started(t, Counters{}) }
func (p parserRec) finished(r Result)  { p.Finished(r, Counters{}) }
func (p parserRec) ended(t Test)       { p.Ended(t, Counters{}) }
func (p parserRec) output(line string) { p.Output("unit", line) }

func feedGoJSON(t *testing.T, file string) (*rec, *goJSON) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	r := &rec{}
	p := newGoJSON("unit", NewMatcher("SA"), parserRec{r})
	// Feed it in odd chunks, as a pipe would, through readLines.
	readLines(strings.NewReader(string(data)), p.line)
	p.close()
	return r, p
}

func outcomes(results []Result) map[string]string {
	m := map[string]string{}
	for _, r := range results {
		m[r.Package+" "+r.Name] = r.Outcome + " " + r.ScenarioID
	}
	return m
}

func TestGoJSONMixed(t *testing.T) {
	t.Run("SA-007 parse go test -json", testGoJSONMixed)
}

func testGoJSONMixed(t *testing.T) {
	r, p := feedGoJSON(t, "gotest_mixed.json")
	got := outcomes(r.results)
	want := map[string]string{
		"fx/b fx/b [build failed]":    "error ",
		"fx/c TestOK":                 "pass ",
		"fx/a TestX/SA-001_passes":    "pass SA-001",
		"fx/a TestX/SA-002_fails":     "fail SA-002",
		"fx/a TestX/SA-003_skipped":   "skip SA-003",
		"fx/a TestUntagged":           "pass ",
		"fx/a TestPanics/SA-005_boom": "fail SA-005",
		"fx/a TestPanics":             "fail ",
	}
	if len(got) != len(want) {
		t.Errorf("results = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	// TestX is the sum of its subtests: it ends without a result.
	var ended []string
	for _, e := range r.ended {
		ended = append(ended, e.Name)
	}
	if !slices.Equal(ended, []string{"TestX"}) {
		t.Errorf("ended = %v", ended)
	}
	for _, res := range r.results {
		switch res.Name {
		case "TestX/SA-002_fails":
			if !strings.Contains(res.Output, "want 1, got 2") {
				t.Errorf("fail output: %q", res.Output)
			}
		case "TestX/SA-003_skipped":
			if !strings.Contains(res.Output, "not yet") {
				t.Errorf("skip output: %q", res.Output)
			}
		case "TestX/SA-001_passes", "TestOK":
			if res.Output != "" {
				t.Errorf("a pass keeps no output: %q", res.Output)
			}
		case "fx/b [build failed]":
			if !strings.Contains(res.Output, `cannot use "no"`) {
				t.Errorf("build output: %q", res.Output)
			}
		case "TestPanics":
			if !strings.Contains(res.Output, "assignment to entry in nil map") {
				t.Errorf("panic output: %q", res.Output)
			}
		}
	}
	if !p.failed() {
		t.Error("failed() = false")
	}
	if len(r.started) != 8 {
		t.Errorf("started %d tests", len(r.started))
	}
	if !slices.ContainsFunc(r.lines, func(l string) bool { return strings.Contains(l, "--- FAIL: TestX/SA-002_fails") }) {
		t.Error("output lines not forwarded")
	}
}

func TestGoJSONTimeout(t *testing.T) {
	t.Run("SA-007 a package that timed out", testGoJSONTimeout)
}

func testGoJSONTimeout(t *testing.T) {
	r, _ := feedGoJSON(t, "gotest_timeout.json")
	if len(r.results) != 1 {
		t.Fatalf("results = %+v", r.results)
	}
	res := r.results[0]
	if res.Name != "TestSlow/SA-009_waits" || res.Outcome != Fail || res.ScenarioID != "SA-009" || !strings.Contains(res.Output, "test timed out after 2s") {
		t.Errorf("timeout result = %+v", res)
	}
	if len(r.ended) != 1 || r.ended[0].Name != "TestSlow" {
		t.Errorf("ended = %+v", r.ended)
	}
}

func TestGoJSONEdgeCases(t *testing.T) {
	t.Run("SA-007 go test -json edge cases", testGoJSONEdgeCases)
}

func testGoJSONEdgeCases(t *testing.T) {
	lines := []string{
		`go: downloading example.com/x v1.0.0`,
		`{"Action":"start","Package":"p"}`,
		`{"Action":"run","Package":"p","Test":"TestMain-ish"}`,
		`{"Action":"pass","Package":"p","Test":"TestMain-ish","Elapsed":0.5}`,
		`{"Action":"output","Package":"p","Output":"TestMain exited 3\n"}`,
		`{"Action":"fail","Package":"p","Elapsed":1}`,
		`{"Action":"start","Package":"q"}`,
		`{"Action":"run","Package":"q","Test":"TestCut"}`,
		`{"Action":"run","Package":"q","Test":"TestCut/SA-007_x"}`,
		`{not json`,
	}
	r := &rec{}
	p := newGoJSON("unit", NewMatcher("SA"), parserRec{r})
	for _, l := range lines {
		p.line(l + "\n")
	}
	p.close()
	got := outcomes(r.results)
	if got["p TestMain-ish"] != "pass " || got["p p [package failed]"] != "error " || len(got) != 2 {
		t.Errorf("results = %v", got)
	}
	for _, res := range r.results {
		if res.Outcome == Error && !strings.Contains(res.Output, "TestMain exited 3") {
			t.Errorf("package output = %q", res.Output)
		}
		if res.Name == "TestMain-ish" && res.Duration.Milliseconds() != 500 {
			t.Errorf("duration = %v", res.Duration)
		}
	}
	// The stream ended while q ran (stopped): its tests end without results.
	if len(r.ended) != 2 || r.ended[0].Name != "TestCut/SA-007_x" {
		t.Errorf("ended = %+v", r.ended)
	}
	if !strings.Contains(p.strayOutput(), "go: downloading") || !strings.Contains(p.strayOutput(), "{not json") {
		t.Errorf("stray = %q", p.strayOutput())
	}
}
