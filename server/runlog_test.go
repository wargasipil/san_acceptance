package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/fixture"
)

func TestRunLogCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "1.log")
	l, err := createRunLog(path, 30)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"[unit] first", "[unit] second", "[unit] third", "[unit] fourth"} {
		l.line(s)
	}
	if err := l.close(); err != nil {
		t.Fatal(err)
	}
	got, err := readRunLog(path)
	if err != nil {
		t.Fatal(err)
	}
	// 13 + 14 bytes fit in 30; the third would pass it, and nothing after a
	// cut is kept even if it would fit.
	want := []string{"[unit] first", "[unit] second", "[san_acceptance] the output passed 30 bytes here: 2 more lines were not kept"}
	if !slices.Equal(got, want) {
		t.Errorf("log:\n got %q\nwant %q", got, want)
	}
	if n := cutNote(MaxRunLog, 1); n != "[san_acceptance] the output passed 5 MB here: 1 more line was not kept" {
		t.Errorf("note = %q", n)
	}
	if _, err := readRunLog(filepath.Join(t.TempDir(), "none.log")); err == nil {
		t.Error("a missing log reads without an error")
	}
}

// TestFinishedRunOutput: a finished run keeps its whole output in
// <data>/logs/<run id>.log, served by GetRun and by Watch with
// output_run_id; removing the project removes it. Also the summary's Watch
// types and TestStarted's parent flag.
func TestFinishedRunOutput(t *testing.T) {
	t.Run("SA-031 a finished run keeps its full output", testFinishedRunOutput)
}

func testFinishedRunOutput(t *testing.T) {
	c := ctx(t)
	srv, _, cl := start(t, Config{})
	dir := t.TempDir()
	fixture.Project(t, dir)
	added, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: dir}))
	if err != nil {
		t.Fatal(err)
	}
	pid := added.Msg.GetProject().GetProject().GetId()
	if wt := added.Msg.GetProject().GetWatchTypes(); !slices.Equal(wt, []v1.TestType{v1.TestType_TEST_TYPE_UNIT}) {
		t.Errorf("watch types = %v, want [unit] (the default)", wt)
	}
	unit := []v1.TestType{v1.TestType_TEST_TYPE_UNIT}
	res, err := cl.RunAndWait(c, &v1.StartRunRequest{ProjectId: pid, Types: unit}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetRun().GetId()
	logPath := srv.Store().LogPath(id)
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("no log file: %v", err)
	}

	// GetRun of the finished run: the whole output, not only the latest.
	g, err := cl.Runs.GetRun(c, connect.NewRequest(&v1.GetRunRequest{RunId: id}))
	if err != nil {
		t.Fatal(err)
	}
	lines := g.Msg.GetOutput()
	text := strings.Join(lines, "\n")
	for _, want := range []string{"[unit] ", "SA-001_passes", "--- FAIL: TestX/SA-002_fails", "want 1, got 2"} {
		if !strings.Contains(text, want) {
			t.Errorf("finished run's output lacks %q:\n%s", want, text)
		}
	}
	data, _ := os.ReadFile(logPath)
	if strings.TrimSuffix(string(data), "\n") != text {
		t.Errorf("GetRun's output is not the log file's text")
	}

	// Watch with output_run_id of the finished run: the log right after Ready.
	stream, err := cl.Events.Watch(c, connect.NewRequest(&v1.WatchRequest{OutputRunId: id}))
	if err != nil {
		t.Fatal(err)
	}
	if !stream.Receive() || stream.Msg().GetReady() == nil {
		t.Fatalf("no Ready: %v", stream.Err())
	}
	var streamed []string
	for len(streamed) < len(lines) && stream.Receive() {
		o := stream.Msg().GetOutput()
		if o == nil || o.GetRunId() != id {
			t.Fatalf("after Ready: %v, want the run's log", stream.Msg())
		}
		streamed = append(streamed, o.GetLines()...)
	}
	stream.Close()
	if !slices.Equal(streamed, lines) {
		t.Errorf("Watch sent %d log lines, GetRun has %d", len(streamed), len(lines))
	}

	// The second run knows TestX has subtests: its TestStarted says parent.
	var parents, others []string
	if _, err := cl.RunAndWait(c, &v1.StartRunRequest{ProjectId: pid, Types: unit}, false, func(e *v1.WatchResponse) {
		if ts := e.GetTestStarted(); ts != nil {
			if ts.GetParent() {
				parents = append(parents, ts.GetTestName())
			} else {
				others = append(others, ts.GetTestName())
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(others)
	if !slices.Equal(parents, []string{"TestX"}) || !slices.Equal(others, []string{"TestUntagged", "TestX/SA-001_passes", "TestX/SA-002_fails"}) {
		t.Errorf("TestStarted parents %v, others %v", parents, others)
	}

	// Removing the project removes its logs.
	if _, err := cl.Projects.RemoveProject(c, connect.NewRequest(&v1.RemoveProjectRequest{ProjectId: pid})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("the log is still there after RemoveProject: %v", err)
	}
}
