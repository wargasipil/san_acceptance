package runner

import (
	"regexp"
	"slices"
	"strings"
)

// Known is a test that held a scenario in an earlier run.
type Known struct {
	Package    string
	Name       string
	ScenarioID string
}

// RunPattern builds the value of go test's -run that narrows a run to the
// scenarios ids: the top-level tests that held them in earlier runs, then
// at the second level ^<ID> (followed by a non-alphanumeric character or
// the end) for subtests named with the ID, or the exact second-level name
// when the ID sits deeper. ok is false when some ID has no known test:
// then the whole command runs and only the matching results are kept.
func RunPattern(m *Matcher, ids []string, known []Known) (pattern string, ok bool) {
	if len(ids) == 0 {
		return "", false
	}
	seen := map[string]bool{}
	var tops, level2IDs, level2Names []string
	anyLevel2 := true
	for _, k := range known {
		if !slices.Contains(ids, k.ScenarioID) {
			continue
		}
		levels := strings.Split(k.Name, "/")
		at := -1
		for i := len(levels) - 1; i >= 0; i-- {
			if m.matchStart(levels[i]) == k.ScenarioID {
				at = i
				break
			}
		}
		if at < 0 {
			continue
		}
		seen[k.ScenarioID] = true
		tops = appendNew(tops, levels[0])
		switch {
		case at == 0:
			// The top-level name holds the ID: its subtests all belong.
			anyLevel2 = false
		case at == 1:
			level2IDs = appendNew(level2IDs, k.ScenarioID)
		default:
			level2Names = appendNew(level2Names, levels[1])
		}
	}
	for _, id := range ids {
		if !seen[id] {
			return "", false
		}
	}
	slices.Sort(tops)
	slices.Sort(level2IDs)
	slices.Sort(level2Names)
	pattern = "^(?:" + quoteAll(tops) + ")$"
	if anyLevel2 && (len(level2IDs) > 0 || len(level2Names) > 0) {
		var alts []string
		if len(level2IDs) > 0 {
			alts = append(alts, "(?:"+quoteAll(level2IDs)+")(?:[^0-9A-Za-z]|$)")
		}
		for _, n := range level2Names {
			alts = append(alts, regexp.QuoteMeta(n)+"$")
		}
		pattern += "/^(?:" + strings.Join(alts, "|") + ")"
	}
	return pattern, true
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

func quoteAll(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = regexp.QuoteMeta(s)
	}
	return strings.Join(q, "|")
}

// withArgs adds args to a go test command line's words, before an -args
// whose words go to the test binary.
func withArgs(words, extra []string) []string {
	if i := slices.Index(words, "-args"); i >= 0 {
		out := slices.Clone(words[:i])
		out = append(out, extra...)
		return append(out, words[i:]...)
	}
	return append(slices.Clone(words), extra...)
}
