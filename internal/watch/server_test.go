package watch

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/fixture"
	"github.com/wargasipil/san_acceptance/server"
)

// TestWithServer: the watcher wired to a real server, as `serve` does it.
func TestWithServer(t *testing.T) {
	t.Run("SA-018 Watch on: a change runs the unit tests", func(t *testing.T) {
		dir := t.TempDir()
		fixture.Project(t, dir)
		w := New(Options{Quiet: quiet, Settle: settle})
		srv, err := server.New(server.Config{DataDir: t.TempDir(), Watcher: w})
		if err != nil {
			t.Fatal(err)
		}
		w.Attach(srv)
		hs := httptest.NewServer(srv.Handler()) // 127.0.0.1 only
		t.Cleanup(func() {
			w.Close()
			srv.Close()
			hs.Close()
		})
		c, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		cl := client.New(hs.URL)
		added, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: dir}))
		if err != nil {
			t.Fatal(err)
		}
		pid := added.Msg.GetProject().GetProject().GetId()
		stream, err := cl.Events.Watch(c, connect.NewRequest(&v1.WatchRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		events := make(chan *v1.WatchResponse, 256)
		go func() {
			for stream.Receive() {
				events <- stream.Msg()
			}
			close(events)
		}()
		next := func(what string, ok func(*v1.WatchResponse) bool) *v1.WatchResponse {
			t.Helper()
			deadline := time.After(2 * time.Minute)
			for {
				select {
				case e, open := <-events:
					if !open {
						t.Fatalf("the event stream closed while waiting for %s", what)
					}
					if ok(e) {
						return e
					}
				case <-deadline:
					t.Fatalf("no %s", what)
				}
			}
		}

		// Watch off: an edited scenario file reaches the pages; code changes
		// start nothing.
		write(t, filepath.Join(dir, "acceptance", "SA-001.md"), strings.Replace(read(t, filepath.Join(dir, "acceptance", "SA-001.md")), "It passes", "It passes still", 1))
		e := next("ScenarioChanged", func(e *v1.WatchResponse) bool { return e.GetScenarioChanged() != nil })
		if got := e.GetScenarioChanged(); got.GetProjectId() != pid || strings.Join(got.GetScenarioIds(), ",") != "SA-001" {
			t.Errorf("ScenarioChanged = %v", got)
		}
		// The config file changed on disk: the project is re-read.
		write(t, filepath.Join(dir, "san_acceptance.yaml"), read(t, filepath.Join(dir, "san_acceptance.yaml"))+"tags:\n  smoke: amber\n")
		next("ProjectChanged", func(e *v1.WatchResponse) bool { return e.GetProjectChanged().GetProjectId() == pid })
		got, err := cl.Projects.GetProject(c, connect.NewRequest(&v1.GetProjectRequest{ProjectId: pid}))
		if err != nil || got.Msg.GetConfig().GetTagColors()["smoke"] != "amber" {
			t.Errorf("config after the edit: %v %v", got, err)
		}

		// Watch on: a new Go file runs the unit tests (watch.types default).
		if _, err := cl.Projects.SetWatch(c, connect.NewRequest(&v1.SetWatchRequest{ProjectId: pid, On: true})); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		write(t, filepath.Join(dir, "a", "extra.go"), "package a\n")
		started := next("RunStarted", func(e *v1.WatchResponse) bool { return e.GetRunStarted() != nil }).GetRunStarted().GetRun()
		if started.GetTrigger() != v1.Trigger_TRIGGER_WATCH || len(started.GetTypes()) != 1 || started.GetTypes()[0] != v1.TestType_TEST_TYPE_UNIT {
			t.Errorf("run = %v", started)
		}
		fin := next("RunFinished", func(e *v1.WatchResponse) bool {
			return e.GetRunFinished().GetRun().GetId() == started.GetId()
		}).GetRunFinished().GetRun()
		if fin.GetState() != v1.RunState_RUN_STATE_FAILED || fin.GetCounters().GetFailed() != 1 {
			t.Errorf("finished run = %v", fin)
		}

		// Off again: nothing runs; removing the project unwatches it.
		if _, err := cl.Projects.SetWatch(c, connect.NewRequest(&v1.SetWatchRequest{ProjectId: pid, On: false})); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		write(t, filepath.Join(dir, "a", "extra.go"), "package a\n\n// changed\n")
		time.Sleep(3 * quiet)
		runs, err := cl.Runs.ListRuns(c, connect.NewRequest(&v1.ListRunsRequest{ProjectId: pid}))
		if err != nil || len(runs.Msg.GetRuns()) != 1 {
			t.Errorf("runs after Watch off = %v %v", runs, err)
		}
		if _, err := cl.Projects.RemoveProject(c, connect.NewRequest(&v1.RemoveProjectRequest{ProjectId: pid})); err != nil {
			t.Fatal(err)
		}
		w.mu.Lock()
		n := len(w.projects)
		w.mu.Unlock()
		if n != 0 {
			t.Errorf("still watching %d projects after RemoveProject", n)
		}
	})
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
