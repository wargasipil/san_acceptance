package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// Spec is one automated run: the commands of some types, in order, run in
// the project folder.
type Spec struct {
	// Dir is the project folder.
	Dir string
	// Prefix is the project's scenario ID prefix (SA).
	Prefix string
	Types  []TypeSpec
	// IDs narrows the run to these scenarios; nil runs every test. Results
	// of other scenarios and of tests without an ID are dropped (errors,
	// such as a package that did not build, are kept).
	IDs []string
}

// TypeSpec is one type's command and what earlier runs know about it.
// Every command prints `go test -json`.
type TypeSpec struct {
	// Type is unit, integration or e2e.
	Type    string
	Command string
	// Expected are the tests of the last complete run of this type: they
	// are pending until they start or end.
	Expected []Expected
	// Known are the tests that held scenarios in earlier runs, to build
	// the -run pattern of a narrowed run.
	Known []Known
}

// Sink receives a run's progress. The runner calls it from one goroutine
// at a time.
type Sink interface {
	// Started: a test began.
	Started(t Test, c Counters)
	// Finished: a test's result.
	Finished(r Result, c Counters)
	// Ended: a test that ended without a result of its own (a parent of
	// subtests, a test outside a narrowed run, a test cut by Stop).
	Ended(t Test, c Counters)
	// Output: a line of a command's output; a command's first line is
	// "$ <command line>".
	Output(typ, line string)
	// Progress: the counters changed without a test event (a type ended).
	Progress(c Counters)
}

// Summary is how a run ended.
type Summary struct {
	Counters Counters
	// Stopped: the context was cancelled before every command ended.
	Stopped bool
	// Errors are commands that could not run or failed without reporting
	// a failed test (each also became an error result).
	Errors []string
}

// Runner runs one Spec.
type Runner struct {
	spec    Spec
	m       *Matcher
	tracker *Tracker
	ids     map[string]bool
}

// New prepares a run. Its counters start with the expected tests pending.
func New(spec Spec) *Runner {
	var expected []Expected
	r := &Runner{spec: spec, m: NewMatcher(spec.Prefix)}
	if spec.IDs != nil {
		r.ids = map[string]bool{}
		for _, id := range spec.IDs {
			r.ids[id] = true
		}
	}
	for _, ts := range spec.Types {
		for _, e := range ts.Expected {
			if r.ids != nil && !r.ids[r.m.Match(e.Name)] {
				continue
			}
			e.Type = ts.Type
			expected = append(expected, e)
		}
	}
	r.tracker = NewTracker(expected)
	return r
}

// Counters are the run's numbers now.
func (r *Runner) Counters() Counters { return r.tracker.Counters() }

// Live lists the tests running now and those still pending.
func (r *Runner) Live() (running, pending []Test) {
	running, pending = r.tracker.Live()
	for i := range running {
		running[i].ScenarioID = r.m.Match(running[i].Name)
	}
	for i := range pending {
		pending[i].ScenarioID = r.m.Match(pending[i].Name)
	}
	return running, pending
}

// Run runs the types' commands one after another until they end or ctx is
// cancelled (Stop: the command's whole process tree is killed).
func (r *Runner) Run(ctx context.Context, sink Sink) Summary {
	var sum Summary
	for _, ts := range r.spec.Types {
		if ctx.Err() != nil {
			break
		}
		e := &emitter{typ: ts.Type, sink: sink, tr: r.tracker, ids: r.ids}
		if err := r.runType(ctx, ts, e); err != "" {
			sum.Errors = append(sum.Errors, ts.Type+": "+err)
		}
		e.progress(r.tracker.TypeDone(ts.Type))
	}
	sum.Stopped = ctx.Err() != nil
	sum.Counters = r.tracker.Close()
	sink.Progress(sum.Counters)
	return sum
}

// emitter passes a type's events to the sink and the tracker, dropping
// what a narrowed run does not keep. Its methods are serialised.
type emitter struct {
	mu       sync.Mutex
	typ      string
	sink     Sink
	tr       *Tracker
	ids      map[string]bool
	failures int
	results  int
}

func (e *emitter) other(id string) bool { return e.ids != nil && id != "" && !e.ids[id] }

func (e *emitter) started(t Test) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.other(t.ScenarioID) {
		return
	}
	c := e.tr.Start(t)
	t.Parent = e.tr.Parent(t)
	e.sink.Started(t, c)
}

func (e *emitter) finished(r Result) {
	e.mu.Lock()
	defer e.mu.Unlock()
	// Failures outside a narrowed run still explain a command's exit code.
	if r.Outcome == Fail || r.Outcome == Error {
		e.failures++
	}
	if e.other(r.ScenarioID) {
		return
	}
	if e.ids != nil && r.ScenarioID == "" && r.Outcome != Error {
		e.sink.Ended(r.Test, e.tr.End(r.Test))
		return
	}
	e.results++
	e.sink.Finished(r, e.tr.Finish(r))
}

func (e *emitter) ended(t Test) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.other(t.ScenarioID) {
		return
	}
	e.sink.Ended(t, e.tr.End(t))
}

func (e *emitter) output(line string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sink.Output(e.typ, line)
}

func (e *emitter) progress(c Counters) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sink.Progress(c)
}

// failure records an error result for the type's command.
func (e *emitter) failure(name, output string) {
	e.finished(Result{Test: Test{Type: e.typ, Name: name}, Outcome: Error, Output: output})
}

// runType runs one type's command; it returns why the command failed
// without a failed test, or "".
func (r *Runner) runType(ctx context.Context, ts TypeSpec, e *emitter) string {
	var extra []string
	if r.spec.IDs != nil {
		if p, ok := RunPattern(r.m, r.spec.IDs, ts.Known); ok {
			extra = []string{"-run", p}
		}
	}
	e.output("$ " + commandText(ts.Command, extra))
	cmd, err := command(ctx, r.spec.Dir, ts.Command, extra)
	if err != nil {
		e.output(err.Error())
		e.failure("[command failed]", "$ "+commandText(ts.Command, extra)+"\n"+err.Error()+"\n")
		return err.Error()
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		e.failure("[command failed]", err.Error()+"\n")
		return err.Error()
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		e.failure("[command failed]", err.Error()+"\n")
		return err.Error()
	}
	if err := cmd.Start(); err != nil {
		msg := err.Error()
		e.output(msg)
		e.failure("[command failed]", "$ "+commandText(ts.Command, extra)+"\n"+msg+"\n")
		return msg
	}
	var errTail tail
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		readLines(stderr, func(l string) {
			errTail.WriteString(l + "\n")
			e.output(l)
		})
	}()
	gj := newGoJSON(ts.Type, r.m, e)
	readLines(stdout, gj.line)
	wg.Wait()
	waitErr := cmd.Wait()
	stopped := ctx.Err() != nil
	gj.close()
	if stopped {
		return ""
	}
	if waitErr != nil && e.failures == 0 && !gj.failed() {
		msg := exitText(waitErr)
		out := "$ " + commandText(ts.Command, extra) + "\n" + msg + "\n"
		out += gj.strayOutput()
		out += errTail.String()
		e.failure("[command failed]", out)
		return msg
	}
	return ""
}

func exitText(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Sprintf("the command exited with code %d", ee.ExitCode())
	}
	return err.Error()
}

// readLines calls fn for each line of r (any length), without line ends.
func readLines(r io.Reader, fn func(string)) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			fn(strings.TrimRight(line, "\r\n"))
		}
		if err != nil {
			return
		}
	}
}
