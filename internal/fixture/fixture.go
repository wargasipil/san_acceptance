// Package fixture writes tiny test projects for san_acceptance's own tests:
// a Go module whose tests are named with scenario IDs.
package fixture

import (
	"os"
	"path/filepath"
	"testing"
)

// The fixture's tests: in ./a, TestX/SA-001_passes passes, TestX/SA-002_fails
// fails, TestUntagged passes; in ./sleep, TestSleep/SA-003_sleeps writes its
// process ID to $SA_PID_FILE and sleeps for minutes (for Stop).
const (
	aTest = `package a

import "testing"

func TestX(t *testing.T) {
	t.Run("SA-001 passes", func(t *testing.T) { t.Log("fine") })
	t.Run("SA-002 fails", func(t *testing.T) { t.Fatal("want 1, got 2") })
}

func TestUntagged(t *testing.T) {}
`
	sleepTest = `package sleep

import (
	"os"
	"strconv"
	"testing"
	"time"
)

func TestSleep(t *testing.T) {
	t.Run("SA-003 sleeps", func(t *testing.T) {
		if f := os.Getenv("SA_PID_FILE"); f != "" {
			os.WriteFile(f, []byte(strconv.Itoa(os.Getpid())), 0o644)
		}
		time.Sleep(3 * time.Minute)
	})
}
`
)

// GoModule writes the fixture module in dir.
func GoModule(t testing.TB, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, "go.mod"), "module fixture\n\ngo 1.21\n")
	write(t, filepath.Join(dir, "a", "a_test.go"), aTest)
	write(t, filepath.Join(dir, "sleep", "sleep_test.go"), sleepTest)
}

// Project writes the fixture module plus san_acceptance.yaml (prefix SA,
// unit = ./a, integration = ./sleep) and an acceptance folder with
// SA-001..SA-003 (SA-001 built, the rest agreed).
func Project(t testing.TB, dir string) {
	t.Helper()
	GoModule(t, dir)
	write(t, filepath.Join(dir, "san_acceptance.yaml"), `name: Fixture
prefix: SA
tests:
  unit:
    command: go test -json -count=1 ./a/
  integration:
    command: go test -json -count=1 ./sleep/
`)
	for _, s := range []struct{ id, title, status, tags string }{
		{"SA-001", "It passes", "built", "[smoke]"},
		{"SA-002", "It fails", "approved", "[smoke, runs]"},
		{"SA-003", "It sleeps", "agreed", "[]"},
	} {
		write(t, filepath.Join(dir, "acceptance", s.id+".md"), "---\nid: "+s.id+"\ntitle: "+s.title+"\nstatus: "+s.status+
			"\ntags: "+s.tags+"\n---\n\n## Situation\nA fixture.\n\n## Action\nRun it.\n\n## Expected result\nIt does what its title says.\n\n## Decisions\n- 2026-12-03 created\n")
	}
}

func write(t testing.TB, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
