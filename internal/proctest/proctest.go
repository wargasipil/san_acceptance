// Package proctest helps tests check processes: whether one is still
// alive after a Stop.
package proctest

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// WaitPID waits for a file holding a process ID (written by a test
// program) and returns the ID.
func WaitPID(t testing.TB, file string, timeout time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(file); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no process id in %s after %s", file, timeout)
	return 0
}

// WaitGone waits until the process is gone; it reports whether it went.
func WaitGone(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !Alive(pid) {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return !Alive(pid)
}
