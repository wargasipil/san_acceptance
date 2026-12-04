package watch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/server"
)

// The test timings: a run 300 ms after the last change, scenario and
// config news after 50 ms.
const (
	quiet  = 300 * time.Millisecond
	settle = 50 * time.Millisecond
	// wait is how long an expected call may take to come.
	wait = 5 * time.Second
	// calm is how long "nothing happens" is watched for.
	calm = 4 * quiet
)

// fake is a Target that reports every call on a channel.
type fake struct {
	calls chan string
	mu    sync.Mutex
	busy  int // StartRun answers "busy" this many times
	reqs  []*v1.StartRunRequest
}

func newFake() *fake { return &fake{calls: make(chan string, 100)} }

func (f *fake) ConfigChanged(id int64) { f.calls <- fmt.Sprintf("config %d", id) }

func (f *fake) ScenariosChanged(id int64, ids []string) {
	if ids == nil {
		f.calls <- fmt.Sprintf("scenarios %d all", id)
		return
	}
	f.calls <- fmt.Sprintf("scenarios %d %s", id, strings.Join(ids, ","))
}

func (f *fake) StartRun(ctx context.Context, req *v1.StartRunRequest) (*v1.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy > 0 {
		f.busy--
		f.calls <- fmt.Sprintf("busy %d", req.GetProjectId())
		err := connect.NewError(connect.CodeFailedPrecondition, errors.New("run 9 is still running"))
		if d, e := connect.NewErrorDetail(&v1.RunBusy{RunId: 9}); e == nil {
			err.AddDetail(d)
		}
		return nil, err
	}
	f.reqs = append(f.reqs, req)
	f.calls <- fmt.Sprintf("run %d %v %v", req.GetProjectId(), req.GetTypes(), req.GetTrigger())
	return &v1.Run{Id: int64(len(f.reqs)), ProjectId: req.GetProjectId()}, nil
}

// expect waits for the next call and checks it starts with want.
func (f *fake) expect(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-f.calls:
		if !strings.HasPrefix(got, want) {
			t.Fatalf("call %q, want %q", got, want)
		}
	case <-time.After(wait):
		t.Fatalf("no call, want %q", want)
	}
}

// none checks that nothing is called for a while.
func (f *fake) none(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case got := <-f.calls:
		t.Fatalf("unexpected call %q", got)
	case <-time.After(d):
	}
}

// backends runs a test with every way of watching that works here.
func backends(t *testing.T, test func(t *testing.T, nt newTreeFunc, name string)) {
	t.Helper()
	t.Run("fsnotify", func(t *testing.T) { test(t, newFSTree, "fsnotify") })
	if runtime.GOOS == "windows" {
		t.Run("windows", func(t *testing.T) { test(t, newTree, "windows") })
	}
}

// newProject writes a small project and returns its WatchedProject.
func newProject(t *testing.T, watchOn bool) server.WatchedProject {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{
		"san_acceptance.yaml", "acceptance/SA-001.md", "a/a.go", ".git/HEAD", "node_modules/x/index.js",
		"dist/out.js", "gen/x.go", "web/build/app.js", "web/src/app.go",
	} {
		write(t, filepath.Join(dir, f), "x")
	}
	return server.WatchedProject{ID: 7, Dir: dir, ScenarioDir: filepath.Join(dir, "acceptance"), Watch: watchOn,
		Types: []string{"unit"}, Ignore: []string{"gen", "./web/build/"}}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// start makes a watcher with the test timings on a project. The project's
// folder must exist before, so the watcher closes before it is removed.
func start(t *testing.T, nt newTreeFunc, p server.WatchedProject) (*Watcher, *fake) {
	t.Helper()
	f := newFake()
	w := New(Options{Quiet: quiet, Settle: settle, newTree: nt})
	w.Attach(f)
	t.Cleanup(func() { w.Close() })
	w.Watch(p)
	time.Sleep(100 * time.Millisecond) // the watch is set up
	return w, f
}

func TestScenarioAndConfigEvents(t *testing.T) {
	t.Run("SA-019 scenario and config edits on disk are passed on", func(t *testing.T) {
		backends(t, func(t *testing.T, nt newTreeFunc, _ string) {
			p := newProject(t, false)
			_, f := start(t, nt, p)
			// A scenario edit names its ID; several edits in a row are one call.
			write(t, filepath.Join(p.Dir, "acceptance", "SA-001.md"), "edited")
			write(t, filepath.Join(p.Dir, "acceptance", "SA-002.md"), "new")
			f.expect(t, "scenarios 7 SA-001,SA-002")
			// A file that is not named with an ID: every scenario reloads.
			write(t, filepath.Join(p.Dir, "acceptance", "README.md"), "x")
			f.expect(t, "scenarios 7 all")
			// Not a scenario: other files and editors' temporary files.
			write(t, filepath.Join(p.Dir, "acceptance", ".gitkeep"), "")
			write(t, filepath.Join(p.Dir, "acceptance", ".SA-001.md.swp"), "")
			f.none(t, calm)
			os.Remove(filepath.Join(p.Dir, "acceptance", "SA-002.md"))
			f.expect(t, "scenarios 7 SA-002")
			write(t, filepath.Join(p.Dir, "san_acceptance.yaml"), "prefix: SA\n")
			f.expect(t, "config 7")
			// Watch is off: code changes start nothing.
			write(t, filepath.Join(p.Dir, "a", "a.go"), "changed")
			f.none(t, calm)
		})
	})
}

func TestDebounce(t *testing.T) {
	t.Run("SA-018 a Watch run starts after the changes stop", func(t *testing.T) {
		backends(t, func(t *testing.T, nt newTreeFunc, _ string) {
			p := newProject(t, true)
			_, f := start(t, nt, p)
			var last time.Time
			for i := range 4 {
				if i > 0 {
					time.Sleep(quiet / 2)
				}
				write(t, filepath.Join(p.Dir, "a", "a.go"), fmt.Sprint(i))
				last = time.Now()
			}
			f.expect(t, "run 7 [TEST_TYPE_UNIT] TRIGGER_WATCH")
			if waited := time.Since(last); waited < quiet*8/10 {
				t.Errorf("the run came %s after the last change, want at least about %s", waited, quiet)
			}
			f.none(t, calm) // one run for the burst
			write(t, filepath.Join(p.Dir, "web", "src", "app.go"), "again")
			f.expect(t, "run 7")
		})
	})
}

func TestIgnoreRules(t *testing.T) {
	t.Run("SA-018 ignored folders start no run", testIgnoreRules)
}

func testIgnoreRules(t *testing.T) {
	backends(t, func(t *testing.T, nt newTreeFunc, _ string) {
		p := newProject(t, true)
		_, f := start(t, nt, p)
		for _, rel := range []string{".git/index", "node_modules/x/index.js", "dist/out.js", "gen/x.go", "web/build/app.js",
			"a/.a.go.swp", "a/4913", "a/a.go~"} {
			write(t, filepath.Join(p.Dir, rel), "ignored")
		}
		f.none(t, calm)
		// The scenario folder and the config file are not code changes.
		write(t, filepath.Join(p.Dir, "acceptance", "SA-001.md"), "edited")
		f.expect(t, "scenarios 7 SA-001")
		write(t, filepath.Join(p.Dir, "san_acceptance.yaml"), "edited")
		f.expect(t, "config 7")
		f.none(t, calm)
		write(t, filepath.Join(p.Dir, "a", "a.go"), "seen")
		f.expect(t, "run 7")
	})
}

func TestNewSubfolder(t *testing.T) {
	t.Run("SA-018 a new folder is watched too", func(t *testing.T) {
		backends(t, func(t *testing.T, nt newTreeFunc, name string) {
			p := newProject(t, true)
			_, f := start(t, nt, p)
			if err := os.MkdirAll(filepath.Join(p.Dir, "pkg", "deep"), 0o755); err != nil {
				t.Fatal(err)
			}
			f.expect(t, "run 7") // the new folders are a change
			write(t, filepath.Join(p.Dir, "pkg", "deep", "x.go"), "in the new folder")
			f.expect(t, "run 7")
			if name == "fsnotify" && runtime.GOOS == "windows" {
				// A folder holding a watched folder cannot be renamed on
				// Windows: why the Windows tree watches recursively.
				return
			}
			if err := os.Rename(filepath.Join(p.Dir, "pkg"), filepath.Join(p.Dir, "lib")); err != nil {
				t.Fatalf("rename a folder in a watched project: %v", err)
			}
			f.expect(t, "run 7")
			write(t, filepath.Join(p.Dir, "lib", "deep", "y.go"), "in the renamed folder")
			f.expect(t, "run 7")
			os.RemoveAll(filepath.Join(p.Dir, "lib"))
			f.expect(t, "run 7")
		})
	})
}

func TestSwitchOff(t *testing.T) {
	t.Run("SA-018 switching Watch off stops Watch runs", func(t *testing.T) {
		backends(t, func(t *testing.T, nt newTreeFunc, _ string) {
			p := newProject(t, true)
			w, f := start(t, nt, p)
			write(t, filepath.Join(p.Dir, "a", "a.go"), "pending")
			time.Sleep(quiet / 3)
			p.Watch = false
			w.Watch(p) // before the quiet period ended
			f.none(t, calm)
			write(t, filepath.Join(p.Dir, "a", "a.go"), "after")
			f.none(t, calm)
			// Scenario news go on.
			write(t, filepath.Join(p.Dir, "acceptance", "SA-001.md"), "edited")
			f.expect(t, "scenarios 7 SA-001")
			// On again.
			p.Watch = true
			w.Watch(p)
			time.Sleep(100 * time.Millisecond)
			write(t, filepath.Join(p.Dir, "a", "a.go"), "on again")
			f.expect(t, "run 7")
		})
	})
}

func TestUnwatch(t *testing.T) {
	t.Run("SA-018 a removed project is not watched", testUnwatch)
}

func testUnwatch(t *testing.T) {
	backends(t, func(t *testing.T, nt newTreeFunc, _ string) {
		p := newProject(t, true)
		w, f := start(t, nt, p)
		write(t, filepath.Join(p.Dir, "a", "a.go"), "pending")
		w.Unwatch(p.ID)
		write(t, filepath.Join(p.Dir, "a", "a.go"), "after")
		write(t, filepath.Join(p.Dir, "acceptance", "SA-001.md"), "after")
		write(t, filepath.Join(p.Dir, "san_acceptance.yaml"), "after")
		f.none(t, calm)
		w.Unwatch(p.ID) // twice is fine
	})
}

func TestBusyWaits(t *testing.T) {
	t.Run("SA-018 a Watch run waits for a run by hand", testBusyWaits)
}

func testBusyWaits(t *testing.T) {
	p := newProject(t, true)
	_, f := start(t, newTree, p)
	f.mu.Lock()
	f.busy = 1
	f.mu.Unlock()
	write(t, filepath.Join(p.Dir, "a", "a.go"), "x")
	f.expect(t, "busy 7")
	f.expect(t, "run 7") // tried again after another quiet period
}

func TestOverflowRereads(t *testing.T) {
	t.Run("SA-019 lost events re-read everything", testOverflowRereads)
}

func testOverflowRereads(t *testing.T) {
	p := newProject(t, true)
	w, f := start(t, newTree, p)
	w.mu.Lock()
	gen := w.projects[7].gen
	w.mu.Unlock()
	w.overflowed(7, gen)
	got := []string{<-f.calls, <-f.calls}
	slices.Sort(got)
	if got[0] != "config 7" || got[1] != "scenarios 7 all" {
		t.Errorf("calls = %q", got)
	}
	f.expect(t, "run 7")
	// An old tree's news are dropped.
	w.overflowed(7, gen-1)
	f.none(t, calm)
}

func TestTypesAndClose(t *testing.T) {
	t.Run("SA-018 watch.types are run", testTypesAndClose)
}

func testTypesAndClose(t *testing.T) {
	p := newProject(t, true)
	p.Types = []string{"unit", "integration"}
	w, f := start(t, newTree, p)
	write(t, filepath.Join(p.Dir, "a", "a.go"), "x")
	f.expect(t, "run 7 [TEST_TYPE_UNIT TEST_TYPE_INTEGRATION] TRIGGER_WATCH")
	w.Close()
	write(t, filepath.Join(p.Dir, "a", "a.go"), "after close")
	f.none(t, calm)
	w.Watch(p) // after Close: nothing
	if len(w.projects) != 0 {
		t.Error("Watch after Close kept a project")
	}
}

func TestRules(t *testing.T) {
	t.Run("SA-018 which paths count", testRules)
}

func testRules(t *testing.T) {
	root := t.TempDir()
	wp := server.WatchedProject{Dir: root, ScenarioDir: filepath.Join(root, "docs", "acceptance"),
		Ignore: []string{"gen", "web/build", " ./tmp/ ", ""}}
	r := newRules(normalize(wp), []string{filepath.Join(root, "data"), filepath.Join(filepath.Dir(root), "elsewhere")})
	tests := []struct {
		rel     string
		created bool
		want    kind
	}{
		{"san_acceptance.yaml", false, kindConfig},
		{"docs/acceptance/SA-004.md", false, kindScenario},
		{"docs/acceptance/README.md", false, kindScenario},
		{"docs/acceptance/notes.txt", false, 0},
		{"docs/acceptance/sub/SA-004.md", false, 0},
		{"docs/acceptance", true, kindScenario},
		{"docs", true, kindScenario | kindCode},
		{"docs/readme.md", false, kindCode},
		{"main.go", false, kindCode},
		{"pkg/a/a_test.go", false, kindCode},
		{".git/index", false, 0},
		{"web/node_modules/x/y.js", false, 0},
		{"dist", true, 0},
		{"gen/x.pb.go", false, 0},
		{"web/build/app.js", false, 0},
		{"web/buildx/app.js", false, kindCode},
		{"tmp/x", false, 0},
		{"data/san_acceptance.db", false, 0},
		{"a/.a.go.swp", false, 0},
		{"", false, 0},
	}
	for _, tt := range tests {
		if got := r.classify(change{rel: tt.rel, created: tt.created}); got != tt.want {
			t.Errorf("classify(%q) = %b, want %b", tt.rel, got, tt.want)
		}
	}
	if runtime.GOOS == "windows" && r.classify(change{rel: "SAN_ACCEPTANCE.YAML"}) != kindConfig {
		t.Error("names compare without case on Windows")
	}
	for rel, want := range map[string][2]bool{ // {Watch off, Watch on}
		"":                    {true, true},
		"docs":                {true, true},
		"docs/acceptance":     {true, true},
		"docs/acceptance/sub": {false, false},
		"docs/other":          {false, true},
		"pkg":                 {false, true},
		".git":                {false, false},
		"web/node_modules":    {false, false},
		"web/build":           {false, false},
		"data":                {false, false},
		"tmp":                 {false, false},
	} {
		if got := [2]bool{r.keepDir(rel, false), r.keepDir(rel, true)}; got != want {
			t.Errorf("keepDir(%q) = %v, want %v", rel, got, want)
		}
	}
	for name, want := range map[string]string{"SA-004.md": "SA-004", "acceptance/SA-12.md": "SA-12", "README.md": "", "sa-004.md": "", "SA-004.txt": ""} {
		if got := r.scenarioID(name); got != want {
			t.Errorf("scenarioID(%q) = %q, want %q", name, got, want)
		}
	}
}
