package scenario

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Problem is a file in the scenario folder that could not be read as a
// scenario.
type Problem struct {
	File string
	Err  error
}

func (p Problem) Error() string { return filepath.ToSlash(p.File) + ": " + p.Err.Error() }

// List reads every scenario file (*.md with a frontmatter) in dir, sorted by
// ID. A markdown file without a frontmatter (a README) is not a scenario
// and is skipped; files that look like scenarios but do not read, or repeat
// an ID, are returned as problems. A missing folder holds no scenarios.
func List(dir string) ([]*Scenario, []Problem, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var out []*Scenario
	var problems []Problem
	seen := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			problems = append(problems, Problem{path, err})
			continue
		}
		if !looksLikeScenario(data) {
			continue
		}
		s, err := Parse(data)
		if err != nil {
			problems = append(problems, Problem{path, err})
			continue
		}
		s.File = path
		if s.ID == "" {
			// Named by its file; a rewrite adds the id to the frontmatter.
			s.ID = strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		}
		if first, dup := seen[s.ID]; dup {
			problems = append(problems, Problem{path, fmt.Errorf("id %s is also in %s", s.ID, filepath.Base(first))})
			continue
		}
		seen[s.ID] = path
		out = append(out, s)
	}
	SortByID(out)
	return out, problems, nil
}

func looksLikeScenario(data []byte) bool {
	t := strings.TrimPrefix(string(data), "\ufeff")
	return strings.HasPrefix(t, "---\n") || strings.HasPrefix(t, "---\r\n")
}

var idRE = regexp.MustCompile(`^([A-Z][A-Z0-9]*)-(\d+)$`)

// SplitID splits SA-004 into SA and 4.
func SplitID(id string) (prefix string, n int, ok bool) {
	m := idRE.FindStringSubmatch(id)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1], n, true
}

// SortByID sorts by prefix, then number (SA-9 before SA-10), then text.
func SortByID(list []*Scenario) {
	slices.SortStableFunc(list, func(a, b *Scenario) int { return CompareIDs(a.ID, b.ID) })
}

// CompareIDs orders IDs by prefix, then number, then text.
func CompareIDs(a, b string) int {
	pa, na, oka := SplitID(a)
	pb, nb, okb := SplitID(b)
	if oka && okb {
		if c := strings.Compare(pa, pb); c != 0 {
			return c
		}
		if na != nb {
			return na - nb
		}
	}
	return strings.Compare(a, b)
}

// Find returns the scenario with this ID in dir.
func Find(dir, id string) (*Scenario, error) {
	// The usual file name first, then every file (a renamed file keeps its
	// id in the frontmatter).
	path := filepath.Join(dir, id+".md")
	if data, err := os.ReadFile(path); err == nil && looksLikeScenario(data) {
		if s, err := Parse(data); err == nil && (s.ID == id || s.ID == "") {
			s.File = path
			if s.ID == "" {
				s.ID = id
			}
			return s, nil
		}
	}
	list, _, err := List(dir)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		if s.ID == id {
			return s, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
}

// NextID returns the next free ID with this prefix in dir: one more than the
// highest number in use (by a file's id or its name), three digits at
// least. A deleted scenario's number is never given out again, so old
// results cannot attach to a new scenario.
func NextID(dir, prefix string) (string, error) {
	highest := 0
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		if p, n, ok := SplitID(name); ok && p == prefix && n > highest {
			highest = n
		}
	}
	list, _, err := List(dir)
	if err != nil {
		return "", err
	}
	for _, s := range list {
		if p, n, ok := SplitID(s.ID); ok && p == prefix && n > highest {
			highest = n
		}
	}
	return FormatID(prefix, highest+1), nil
}

// FormatID formats an ID: SA, 4 -> SA-004.
func FormatID(prefix string, n int) string { return fmt.Sprintf("%s-%03d", prefix, n) }

// New is what a new scenario starts with.
type New struct {
	Title     string
	Tags      []string
	Situation string
	Action    string
	Expected  string
	// Status defaults to proposed.
	Status string
}

// Create writes a new scenario file in dir with the next free ID, its log
// starting with "<date> created".
func Create(dir, prefix string, n New, date string) (*Scenario, error) {
	if strings.TrimSpace(n.Title) == "" {
		return nil, errors.New("the title is empty")
	}
	if n.Status == "" {
		n.Status = Proposed
	}
	n.Status = strings.ToLower(strings.TrimSpace(n.Status))
	if !slices.Contains(Statuses, n.Status) {
		return nil, fmt.Errorf("status %q: use one of %s", n.Status, strings.Join(Statuses, ", "))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for range 100 {
		id, err := NextID(dir, prefix)
		if err != nil {
			return nil, err
		}
		s := &Scenario{
			ID: id, Title: strings.TrimSpace(n.Title), Status: n.Status, Tags: CleanTags(n.Tags),
			Situation: strings.TrimSpace(n.Situation), Action: strings.TrimSpace(n.Action), Expected: strings.TrimSpace(n.Expected),
			nl: "\n", File: filepath.Join(dir, id+".md"),
		}
		s.addDecision(decisionText(date, "", "", "created"))
		data := s.Bytes()
		f, err := os.OpenFile(s.File, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue // taken meanwhile: the next number
		}
		if err != nil {
			return nil, err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			os.Remove(s.File)
			return nil, werr
		}
		if err := s.reset(data); err != nil {
			return nil, err
		}
		return s, nil
	}
	return nil, errors.New("no free ID found")
}
