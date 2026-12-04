package runner

import (
	"strings"
	"sync"
)

// Counters are a run's live numbers. Done is passed + failed + skipped
// (errors count as failed).
type Counters struct {
	Running int
	Passed  int
	Failed  int
	Skipped int
	Pending int
	Done    int
}

// Total is done + running + pending: the "9" of "5/9".
func (c Counters) Total() int { return c.Done + c.Running + c.Pending }

type key struct{ typ, pkg, name string }

func (k key) parent() (key, bool) {
	i := strings.LastIndex(k.name, "/")
	if i < 0 {
		return key{}, false
	}
	return key{k.typ, k.pkg, k.name[:i]}, true
}

// Tracker keeps the counters of a run as tests start and finish.
//
//   - Running: tests started and not ended, except parents of subtests (a
//     test is a parent once a subtest of it starts, or from the start when
//     an expected test is its subtest), so a parent waiting for its
//     subtests is not counted.
//   - Pending: the expected tests (those of the selected types seen in the
//     last complete run of their type) that have neither started nor ended
//     in this run. New tests appear when they start.
//
// It is safe for concurrent use.
type Tracker struct {
	mu       sync.Mutex
	expected map[key]bool
	running  map[key]bool
	parents  map[key]bool
	c        Counters
}

// Expected is a test expected in a run (from the last complete run).
type Expected struct {
	Type    string
	Package string
	Name    string
}

// NewTracker starts the counters with these tests pending.
func NewTracker(expected []Expected) *Tracker {
	t := &Tracker{expected: map[key]bool{}, running: map[key]bool{}, parents: map[key]bool{}}
	for _, e := range expected {
		k := key{e.Type, e.Package, e.Name}
		t.expected[k] = true
		for p, ok := k.parent(); ok; p, ok = p.parent() {
			t.parents[p] = true
		}
	}
	return t
}

// Start records a test that began.
func (t *Tracker) Start(test Test) Counters {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := key{test.Type, test.Package, test.Name}
	delete(t.expected, k)
	t.running[k] = true
	for p, ok := k.parent(); ok; p, ok = p.parent() {
		t.parents[p] = true
	}
	return t.counters()
}

// Parent says whether a test is known to have subtests (an expected or
// started test is its subtest).
func (t *Tracker) Parent(test Test) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.parents[key{test.Type, test.Package, test.Name}]
}

// Finish records a test's result.
func (t *Tracker) Finish(r Result) Counters {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.end(key{r.Type, r.Package, r.Name})
	switch r.Outcome {
	case Pass:
		t.c.Passed++
	case Skip:
		t.c.Skipped++
	default:
		t.c.Failed++
	}
	return t.counters()
}

// End records a test that ended without a result of its own (a parent of
// subtests, or a test left out of a narrowed run).
func (t *Tracker) End(test Test) Counters {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.end(key{test.Type, test.Package, test.Name})
	return t.counters()
}

func (t *Tracker) end(k key) {
	delete(t.expected, k)
	delete(t.running, k)
}

// TypeDone drops what is still pending or running of a type whose command
// ended.
func (t *Tracker) TypeDone(typ string) Counters {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.expected {
		if k.typ == typ {
			delete(t.expected, k)
		}
	}
	for k := range t.running {
		if k.typ == typ {
			delete(t.running, k)
		}
	}
	return t.counters()
}

// Close ends the run: nothing pending or running is left.
func (t *Tracker) Close() Counters {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.expected)
	clear(t.running)
	return t.counters()
}

// Counters returns the current numbers.
func (t *Tracker) Counters() Counters {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.counters()
}

func (t *Tracker) counters() Counters {
	c := t.c
	c.Running = 0
	for k := range t.running {
		if !t.parents[k] {
			c.Running++
		}
	}
	c.Pending = len(t.expected)
	c.Done = c.Passed + c.Failed + c.Skipped
	return c
}

// Live lists the tests running now (parents of subtests left out) and
// those still pending.
func (t *Tracker) Live() (running, pending []Test) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.running {
		if !t.parents[k] {
			running = append(running, Test{Type: k.typ, Package: k.pkg, Name: k.name})
		}
	}
	for k := range t.expected {
		pending = append(pending, Test{Type: k.typ, Package: k.pkg, Name: k.name})
	}
	return running, pending
}
