package runner

import (
	"encoding/json"
	"strings"
	"time"
)

// goEvent is one line of `go test -json` (test2json, plus the build
// events go 1.24+ adds).
type goEvent struct {
	Action      string
	Package     string
	Test        string
	Elapsed     float64
	Output      string
	ImportPath  string
	FailedBuild string
}

// goJSON parses `go test -json` output line by line as it arrives.
type goJSON struct {
	typ    string
	m      *Matcher
	ev     events
	pkgs   map[string]*goPkg
	builds map[string]*tail // ImportPath -> build output
	stray  tail             // lines that are not JSON events
}

type goPkg struct {
	tests     map[string]*goTest
	order     []string // start order
	anyFailed bool     // a test of the package failed
	out       tail     // package-level output
	ended     bool
}

type goTest struct {
	name           string
	out            tail
	children       int
	failedChildren int
	ownOutput      bool // output other than the run/result lines
	done           bool
}

func newGoJSON(typ string, m *Matcher, ev events) *goJSON {
	return &goJSON{typ: typ, m: m, ev: ev, pkgs: map[string]*goPkg{}, builds: map[string]*tail{}}
}

func (p *goJSON) pkg(name string) *goPkg {
	k := p.pkgs[name]
	if k == nil {
		k = &goPkg{tests: map[string]*goTest{}}
		p.pkgs[name] = k
	}
	return k
}

func (p *goJSON) test(pkg, name string) Test {
	return Test{Type: p.typ, Package: pkg, Name: name, ScenarioID: p.m.Match(name)}
}

// line takes one line of output (with or without its line end).
func (p *goJSON) line(raw string) {
	l := strings.TrimRight(raw, "\r\n")
	if !strings.HasPrefix(strings.TrimSpace(l), "{") {
		if strings.TrimSpace(l) != "" {
			p.stray.WriteString(l + "\n")
			p.ev.output(l)
		}
		return
	}
	var e goEvent
	if err := json.Unmarshal([]byte(l), &e); err != nil {
		p.stray.WriteString(l + "\n")
		p.ev.output(l)
		return
	}
	switch e.Action {
	case "build-output":
		b := p.builds[e.ImportPath]
		if b == nil {
			b = &tail{}
			p.builds[e.ImportPath] = b
		}
		b.WriteString(e.Output)
		p.ev.output(strings.TrimRight(e.Output, "\r\n"))
	case "start":
		p.pkg(e.Package)
	case "run":
		if e.Test == "" {
			return
		}
		k := p.pkg(e.Package)
		if _, ok := k.tests[e.Test]; ok {
			return
		}
		k.tests[e.Test] = &goTest{name: e.Test}
		k.order = append(k.order, e.Test)
		if parent := k.tests[parentName(e.Test)]; parent != nil {
			parent.children++
		}
		p.ev.started(p.test(e.Package, e.Test))
	case "output":
		k := p.pkg(e.Package)
		if e.Test != "" {
			if t := k.tests[e.Test]; t != nil {
				t.out.WriteString(e.Output)
				if significant(e.Output) {
					t.ownOutput = true
				}
			} else {
				k.out.WriteString(e.Output)
			}
		} else {
			k.out.WriteString(e.Output)
		}
		p.ev.output(strings.TrimRight(e.Output, "\r\n"))
	case "pass", "fail", "skip":
		if e.Test != "" {
			p.finish(e.Package, e.Test, e.Action, e.Elapsed)
		} else {
			p.endPackage(e.Package, e.Action, e.Elapsed, e.FailedBuild)
		}
	}
}

func parentName(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[:i]
	}
	return ""
}

// significant says whether an output line is the test's own (a log, an
// error, a panic) rather than one of go test's run/result lines.
func significant(out string) bool {
	t := strings.TrimSpace(out)
	if t == "" {
		return false
	}
	for _, p := range []string{"=== RUN", "=== PAUSE", "=== CONT", "=== NAME", "--- PASS", "--- FAIL", "--- SKIP"} {
		if strings.HasPrefix(t, p) {
			return false
		}
	}
	return true
}

func (p *goJSON) finish(pkg, name, action string, elapsed float64) {
	k := p.pkg(pkg)
	t := k.tests[name]
	if t == nil {
		// A result without its run event: take it as a test of its own.
		t = &goTest{name: name}
		k.tests[name] = t
		k.order = append(k.order, name)
		p.ev.started(p.test(pkg, name))
	}
	if t.done {
		return
	}
	t.done = true
	if action == "fail" {
		k.anyFailed = true
		if parent := k.tests[parentName(name)]; parent != nil {
			parent.failedChildren++
		}
	}
	// A parent of subtests is their sum, not a test of its own, unless it
	// failed by itself: no subtest failed, or it has output of its own (a
	// panic in a subtest prints under the parent).
	if t.children > 0 && !(action == "fail" && (t.failedChildren == 0 || t.ownOutput)) {
		p.ev.ended(p.test(pkg, name))
		return
	}
	r := Result{Test: p.test(pkg, name), Outcome: action, Duration: seconds(elapsed)}
	if action != "pass" {
		r.Output = t.out.String()
	}
	p.ev.finished(r)
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// endPackage handles a package's own pass/fail/skip: the tests still
// running when it failed (a timeout, a panic, os.Exit) fail with their
// output, parents end without a result; a failure with no failed test (a
// build failure, TestMain, a crash outside tests) becomes an error result.
func (p *goJSON) endPackage(pkg, action string, elapsed float64, failedBuild string) {
	k := p.pkg(pkg)
	if k.ended {
		return
	}
	k.ended = true
	for i := len(k.order) - 1; i >= 0; i-- {
		t := k.tests[k.order[i]]
		if t.done {
			continue
		}
		t.done = true
		test := p.test(pkg, t.name)
		if action != "fail" || (t.children > 0 && !t.ownOutput) {
			p.ev.ended(test)
			continue
		}
		k.anyFailed = true
		p.ev.finished(Result{Test: test, Outcome: Fail, Output: t.out.String() + "(the package failed while this test was running)\n"})
	}
	if action != "fail" || k.anyFailed {
		return
	}
	name := pkg + " [package failed]"
	out := k.out.String()
	if failedBuild != "" {
		name = pkg + " [build failed]"
		if b := p.builds[failedBuild]; b != nil {
			out = b.String() + out
		}
	}
	p.ev.finished(Result{Test: Test{Type: p.typ, Package: pkg, Name: name}, Outcome: Error, Duration: seconds(elapsed), Output: out})
}

// close ends the stream: tests of packages that never ended (the command
// was stopped or died) end without a result.
func (p *goJSON) close() {
	for name, k := range p.pkgs {
		if k.ended {
			continue
		}
		for i := len(k.order) - 1; i >= 0; i-- {
			t := k.tests[k.order[i]]
			if !t.done {
				t.done = true
				p.ev.ended(p.test(name, t.name))
			}
		}
	}
}

// failed says whether the output reported any failure.
func (p *goJSON) failed() bool {
	for _, k := range p.pkgs {
		if k.anyFailed {
			return true
		}
	}
	return false
}

// strayOutput is what came on stdout that was not a JSON event.
func (p *goJSON) strayOutput() string { return p.stray.String() }
