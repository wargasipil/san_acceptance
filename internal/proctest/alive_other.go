//go:build !windows

package proctest

import (
	"os"
	"syscall"
)

// Alive says whether a process with this ID runs.
func Alive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}
