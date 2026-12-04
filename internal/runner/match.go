// Package runner runs a project's test commands and turns their output into
// results: an incremental `go test -json` parser (every command prints go
// test -json), the match of test names to scenario IDs, the -run pattern
// that narrows a run, the live counters, git facts, and the process
// handling (Windows .cmd/.bat through cmd /C, Stop killing the whole
// process tree).
package runner

import (
	"regexp"
	"strings"
)

// Matcher finds the scenario ID a test name belongs to. A test belongs to a
// scenario when the name, at any level, starts with the scenario's ID
// followed by anything but a letter or digit: TestAcceptance/SA-004_run
// is SA-004; SA-0041 is not SA-004.
type Matcher struct {
	re *regexp.Regexp
}

// NewMatcher matches IDs with this prefix (SA matches SA-1, SA-004, ...).
func NewMatcher(prefix string) *Matcher {
	return &Matcher{re: regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-[0-9]+`)}
}

// Levels splits a go test name into its levels (TestX/SA-004_run ->
// TestX, SA-004_run).
func Levels(name string) []string { return strings.Split(name, "/") }

// Match returns the scenario ID of a test name, or "". With IDs at several
// levels, the deepest wins.
func (m *Matcher) Match(name string) string {
	id, _ := m.MatchLevel(name)
	return id
}

// MatchLevel returns the scenario ID and the level (0 = top) it was found
// at, or "" and -1.
func (m *Matcher) MatchLevel(name string) (string, int) {
	if m == nil {
		return "", -1
	}
	levels := Levels(name)
	for i := len(levels) - 1; i >= 0; i-- {
		if id := m.matchStart(strings.TrimSpace(levels[i])); id != "" {
			return id, i
		}
	}
	return "", -1
}

func (m *Matcher) matchStart(s string) string {
	loc := m.re.FindStringIndex(s)
	if loc == nil {
		return ""
	}
	if loc[1] < len(s) && isAlnum(s[loc[1]]) {
		return ""
	}
	return s[:loc[1]]
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
