package server

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"
)

// MaxRunLog is how much of an automated run's output is kept in
// <data>/logs/<run id>.log. Past it, lines are counted, not kept, and the
// log's last line says how many were left out.
const MaxRunLog = 5 << 20

// runLog writes a run's output lines to its log file while the run goes.
// It is not safe for concurrent use (activeRun holds its lock).
type runLog struct {
	f       *os.File
	w       *bufio.Writer
	size    int
	max     int
	dropped int
}

func createRunLog(path string, max int) (*runLog, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &runLog{f: f, w: bufio.NewWriterSize(f, 64<<10), max: max}, nil
}

// line appends one output line, or counts it once the log is full.
func (l *runLog) line(s string) {
	if l.dropped > 0 || l.size+len(s)+1 > l.max {
		l.dropped++
		return
	}
	l.size += len(s) + 1
	l.w.WriteString(s)
	l.w.WriteByte('\n')
}

// flush writes what is buffered, so a crash loses little.
func (l *runLog) flush() { l.w.Flush() }

// close notes the cut, if any, and closes the file.
func (l *runLog) close() error {
	if l.dropped > 0 {
		fmt.Fprintf(l.w, "%s\n", cutNote(l.max, l.dropped))
	}
	err := l.w.Flush()
	if e := l.f.Close(); err == nil {
		err = e
	}
	return err
}

// cutNote is the log's last line when the output passed the cap.
func cutNote(max, dropped int) string {
	lines := "lines were"
	if dropped == 1 {
		lines = "line was"
	}
	return fmt.Sprintf("[san_acceptance] the output passed %s here: %d more %s not kept", sizeText(max), dropped, lines)
}

func sizeText(n int) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

// readRunLog reads a finished run's log as lines (an error when it has
// none, e.g. a run from before logs were kept).
func readRunLog(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimSuffix(data, []byte("\n"))
	if len(data) == 0 {
		return nil, nil
	}
	return strings.Split(string(data), "\n"), nil
}
