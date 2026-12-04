package runner

import (
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	t.Run("SA-008 a test belongs to the ID its name starts with", testMatch)
}

func testMatch(t *testing.T) {
	m := NewMatcher("SA")
	tests := []struct {
		name, id string
		level    int
	}{
		{"TestAcceptance/SA-004_run_tests", "SA-004", 1},
		{"TestAcceptance/SA-004", "SA-004", 1},
		{"TestRunner/group/SA-012_deep", "SA-012", 2},
		{"TestRunner/SA-001_outer/SA-002_inner", "SA-002", 2},
		{"TestRunner/SA-001_outer/case_1", "SA-001", 1},
		{"SA-004_run_tests", "SA-004", 0},
		{"TestX/a_>_SA-005", "", -1},
		{"TestAcceptance/SA-0041_other", "SA-0041", 1},
		{"TestAcceptance/SA-004x", "", -1},
		{"TestSA-004", "", -1},
		{"TestAcceptance/a_SA-004", "", -1},
		{"TestAcceptance/sa-004", "", -1},
		{"TestAcceptance/ST-004", "", -1},
		{"TestUntagged", "", -1},
	}
	for _, tt := range tests {
		id, level := m.MatchLevel(tt.name)
		if id != tt.id || level != tt.level {
			t.Errorf("MatchLevel(%q) = %q %d, want %q %d", tt.name, id, level, tt.id, tt.level)
		}
	}
	var nilM *Matcher
	if nilM.Match("SA-001") != "" {
		t.Error("a nil matcher matched")
	}
}

func TestRunPattern(t *testing.T) {
	t.Run("SA-009 the -run pattern selects the scenarios' tests", testRunPattern)
}

func testRunPattern(t *testing.T) {
	m := NewMatcher("SA")
	known := []Known{
		{Name: "TestRunner/SA-001_starts", ScenarioID: "SA-001"},
		{Name: "TestRunner/SA-001_records", ScenarioID: "SA-001"},
		{Name: "TestAcceptance/SA-004_page", ScenarioID: "SA-004"},
		{Name: "TestStore/group/SA-007_deep", ScenarioID: "SA-007"},
		{Name: "TestOther/SA-009_x", ScenarioID: "SA-009"},
	}
	tests := []struct {
		ids  []string
		want string
		ok   bool
	}{
		{[]string{"SA-001"}, `^(?:TestRunner)$/^(?:(?:SA-001)(?:[^0-9A-Za-z]|$))`, true},
		{[]string{"SA-004", "SA-001"}, `^(?:TestAcceptance|TestRunner)$/^(?:(?:SA-001|SA-004)(?:[^0-9A-Za-z]|$))`, true},
		{[]string{"SA-001", "SA-007"}, `^(?:TestRunner|TestStore)$/^(?:(?:SA-001)(?:[^0-9A-Za-z]|$)|group$)`, true},
		{[]string{"SA-001", "SA-404"}, "", false}, // never seen: run everything
		{nil, "", false},
	}
	for _, tt := range tests {
		got, ok := RunPattern(m, tt.ids, known)
		if got != tt.want || ok != tt.ok {
			t.Errorf("RunPattern(%v) = %q %v, want %q %v", tt.ids, got, ok, tt.want, tt.ok)
		}
	}
	// The pattern selects what go test would: check it against names the
	// way testing does, one level per element.
	p, _ := RunPattern(m, []string{"SA-001", "SA-007"}, known)
	elems := strings.Split(p, "/")
	matches := func(name string) bool {
		levels := strings.Split(name, "/")
		for i, e := range elems {
			if i >= len(levels) {
				break
			}
			if !mustMatch(e, levels[i]) {
				return false
			}
		}
		return true
	}
	for name, want := range map[string]bool{
		"TestRunner/SA-001_starts":    true,
		"TestRunner/SA-0011_other":    false,
		"TestRunner/SA-002_x":         false,
		"TestStore/group/SA-007_deep": true,
		"TestStore/other":             false,
		"TestAcceptance/SA-001_x":     false,
	} {
		if matches(name) != want {
			t.Errorf("pattern %q on %s = %v, want %v", p, name, !want, want)
		}
	}
	// A top-level name holding the ID drops the second-level filter.
	got, _ := RunPattern(m, []string{"SA-003"}, []Known{{Name: "SA-003_top/sub", ScenarioID: "SA-003"}})
	if got != `^(?:SA-003_top)$` {
		t.Errorf("top-level pattern = %q", got)
	}
}

func TestWithArgs(t *testing.T) {
	t.Run("SA-009 -run goes before -args", testWithArgs)
}

func testWithArgs(t *testing.T) {
	w := withArgs([]string{"go", "test", "-json", "./...", "-args", "-x"}, []string{"-run", "P"})
	if strings.Join(w, " ") != "go test -json ./... -run P -args -x" {
		t.Errorf("withArgs = %v", w)
	}
}

func TestSplitCommand(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{`go test -json -count=1 ./...`, []string{"go", "test", "-json", "-count=1", "./..."}},
		{`go test -json -run "SA-001|SA-004" ./e2e/`, []string{"go", "test", "-json", "-run", "SA-001|SA-004", "./e2e/"}},
		{`run 'it''s' "a \"b\" c\\d" e\f`, []string{"run", "its", `a "b" c\d`, `e\f`}},
		{`.\scripts\test.cmd  -x  ""`, []string{`.\scripts\test.cmd`, "-x", ""}},
	}
	for _, tt := range tests {
		got, err := SplitCommand(tt.in)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("SplitCommand(%q) = %q %v, want %q", tt.in, got, err, tt.want)
		}
	}
	for _, bad := range []string{"", "   ", `go "test`, `go 'x`} {
		if _, err := SplitCommand(bad); err == nil {
			t.Errorf("SplitCommand(%q) accepted", bad)
		}
	}
}

func TestNeedsShell(t *testing.T) {
	for line, want := range map[string]bool{
		`go test -json ./...`:            false,
		`go test -json -run "a|b" ./...`: false,
		`cd e2e && go test -json ./...`:  true,
		`go test ./... | tee out.txt`:    true,
		`go test ./... > out.txt`:        true,
		`echo 'a;b'`:                     false,
		`make test; true`:                true,
	} {
		if got := needsShell(line); got != want {
			t.Errorf("needsShell(%q) = %v", line, got)
		}
	}
	if runtime.GOOS == "windows" && !needsShell(`set X=%PATH%`) {
		t.Error("%VAR% not seen as shell")
	}
}

func TestQuoteFor(t *testing.T) {
	if q := quoteFor("plain", true); q != "plain" {
		t.Errorf("plain = %s", q)
	}
	if q := quoteFor("^(?:A|B)$", true); q != `"^(?:A|B)$"` {
		t.Errorf("windows pattern = %s", q)
	}
	if q := quoteFor(`a "b"\`, true); q != `"a \"b\"\\"` {
		t.Errorf("windows quotes = %s", q)
	}
	if q := quoteFor("it's", false); q != `'it'\''s'` {
		t.Errorf("sh quote = %s", q)
	}
}

func TestTracker(t *testing.T) {
	t.Run("SA-010 live counters", testTracker)
}

func testTracker(t *testing.T) {
	exp := []Expected{
		{Type: "unit", Package: "p", Name: "TestA/SA-001_x"},
		{Type: "unit", Package: "p", Name: "TestA/SA-002_y"},
		{Type: "unit", Package: "p", Name: "TestB"},
		{Type: "integration", Package: "p", Name: "TestI/SA-001_z"},
	}
	tr := NewTracker(exp)
	check := func(step string, c Counters, running, passed, failed, skipped, pending, done, total int) {
		t.Helper()
		want := Counters{Running: running, Passed: passed, Failed: failed, Skipped: skipped, Pending: pending, Done: done}
		if c != want || c.Total() != total {
			t.Errorf("%s: %+v (total %d), want %+v (total %d)", step, c, c.Total(), want, total)
		}
	}
	check("start", tr.Counters(), 0, 0, 0, 0, 4, 0, 4)
	ta := Test{Type: "unit", Package: "p", Name: "TestA"}
	// TestA holds expected subtests: a parent, never counted running.
	check("TestA runs", tr.Start(ta), 0, 0, 0, 0, 4, 0, 4)
	x := Test{Type: "unit", Package: "p", Name: "TestA/SA-001_x", ScenarioID: "SA-001"}
	check("subtest runs", tr.Start(x), 1, 0, 0, 0, 3, 0, 4)
	check("subtest passes", tr.Finish(Result{Test: x, Outcome: Pass}), 0, 1, 0, 0, 3, 1, 4)
	y := Test{Type: "unit", Package: "p", Name: "TestA/SA-002_y"}
	tr.Start(y)
	check("y fails", tr.Finish(Result{Test: y, Outcome: Fail}), 0, 1, 1, 0, 2, 2, 4)
	check("parent ends", tr.End(ta), 0, 1, 1, 0, 2, 2, 4)
	nw := Test{Type: "unit", Package: "p", Name: "TestNew"}
	check("a new test appears", tr.Start(nw), 1, 1, 1, 0, 2, 2, 5)
	// A new test becomes a parent when its first subtest starts.
	sub := Test{Type: "unit", Package: "p", Name: "TestNew/case"}
	check("its subtest runs", tr.Start(sub), 1, 1, 1, 0, 2, 2, 5)
	check("subtest skips", tr.Finish(Result{Test: sub, Outcome: Skip}), 0, 1, 1, 1, 2, 3, 5)
	check("new parent ends", tr.End(nw), 0, 1, 1, 1, 2, 3, 5)
	check("error counts as failed", tr.Finish(Result{Test: Test{Type: "unit", Name: "p [build failed]"}, Outcome: Error}), 0, 1, 2, 1, 2, 4, 6)
	running, pending := tr.Live()
	if len(running) != 0 || len(pending) != 2 {
		t.Errorf("live = %v / %v", running, pending)
	}
	check("unit done drops TestB", tr.TypeDone("unit"), 0, 1, 2, 1, 1, 4, 5)
	tr.Start(Test{Type: "integration", Package: "p", Name: "TestI"})
	check("close", tr.Close(), 0, 1, 2, 1, 0, 4, 4)
}

// mustMatch compiles a -run element as testing does and matches it.
func mustMatch(expr, s string) bool {
	return regexp.MustCompile(expr).MatchString(s)
}
