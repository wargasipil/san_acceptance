package runner

import (
	"strings"
	"time"
)

// The outcomes of a result.
const (
	Pass = "pass"
	Fail = "fail"
	Skip = "skip"
	// Error is a failure outside any test: a package that did not build, a
	// package that failed with no test failing, a command that failed
	// without reporting a test. It counts as failed.
	Error = "error"
)

// MaxOutput is how much output a result keeps: the tail when longer.
const MaxOutput = 64 << 10

// Test names a test in a run.
type Test struct {
	// Type is unit, integration or e2e.
	Type string
	// Package is the Go package.
	Package string
	// Name is the full test name (TestAcceptance/SA-004_run_tests).
	Name string
	// ScenarioID is the scenario the name belongs to, or "".
	ScenarioID string
	// Parent is set on Sink.Started for a test known to have subtests
	// (one of them is expected from the last complete run): it never
	// counts as running.
	Parent bool
}

// Result is a test's result.
type Result struct {
	Test
	Outcome  string
	Duration time.Duration
	// Output is kept for failed, skipped and errored tests.
	Output string
}

// events is what a parser reports.
type events interface {
	started(t Test)
	finished(r Result)
	// ended: a test that ended without a result of its own.
	ended(t Test)
	output(line string)
}

// tail keeps the last MaxOutput bytes written to it.
type tail struct {
	b   strings.Builder
	cut bool
}

func (t *tail) WriteString(s string) {
	t.b.WriteString(s)
	if t.b.Len() > 2*MaxOutput {
		keep := t.b.String()[t.b.Len()-MaxOutput:]
		t.b.Reset()
		t.b.WriteString(keep)
		t.cut = true
	}
}

func (t *tail) String() string {
	s := t.b.String()
	if len(s) > MaxOutput {
		s = s[len(s)-MaxOutput:]
		t.cut = true
	}
	if t.cut {
		return "…(earlier output cut)\n" + s
	}
	return s
}

func (t *tail) Len() int { return t.b.Len() }
