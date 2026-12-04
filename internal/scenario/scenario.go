// Package scenario reads and writes scenario files: markdown with a YAML
// frontmatter (id, title, status, tags), sections for the situation, the
// action and the expected result, and a decision log, newest first.
//
// A rewrite keeps everything it does not understand as it is: unknown
// frontmatter keys, text before the first section, unknown sections, and
// hand-written lines in the decision log. A section whose value did not
// change keeps its original text byte for byte, and the file keeps its line
// endings.
package scenario

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The statuses, in their usual order.
const (
	Proposed = "proposed"
	Agreed   = "agreed"
	Built    = "built"
	Approved = "approved"
	Rejected = "rejected"
)

// Statuses are the valid statuses in order.
var Statuses = []string{Proposed, Agreed, Built, Approved, Rejected}

// ErrNotFound is returned when no file holds the scenario.
var ErrNotFound = errors.New("scenario not found")

// Decision is one entry of the decision log.
type Decision struct {
	// Date is YYYY-MM-DD; empty for a hand-written line without one.
	Date string
	// From and To are set on a status change.
	From, To string
	// Note is the free text (after the colon of a status change).
	Note string
	// Text is the entry as written, without the leading "- ".
	Text string
}

// Scenario is one scenario file.
type Scenario struct {
	ID        string
	Title     string
	Status    string
	Tags      []string
	Situation string
	Action    string
	Expected  string
	// Decisions are the log's entries as in the file, newest first.
	Decisions []Decision
	// File is the file's path ("" until it is saved or read).
	File string

	nl       string     // "\n" or "\r\n"
	front    *yaml.Node // the frontmatter's mapping (nil for a new file)
	frontRaw string     // the frontmatter text between the --- lines
	orig     fields     // values as read, to tell what changed
	preamble string     // text between the frontmatter and the first section
	sections []*section
	added    []string // decision lines added since reading, newest first
}

type fields struct {
	id, title, status string
	tags              []string
}

type kind int

const (
	other kind = iota
	situation
	action
	expected
	decisions
)

// headings are the known sections' headings as new files write them.
var headings = map[kind]string{
	situation: "## Situation",
	action:    "## Action",
	expected:  "## Expected result",
	decisions: "## Decisions",
}

type section struct {
	kind    kind
	heading string // the heading line as written, without its line end
	body    string // the text after the heading line, "\n" line ends
	value   string // the parsed value of a known text section
}

func kindOf(heading string) kind {
	h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(heading, "##")))
	h = strings.TrimRight(h, ":")
	switch h {
	case "situation":
		return situation
	case "action":
		return action
	case "expected result", "expected", "expected results":
		return expected
	case "decisions", "decision log":
		return decisions
	}
	return other
}

// Parse reads a scenario file's contents.
func Parse(data []byte) (*Scenario, error) {
	text := string(data)
	s := &Scenario{nl: "\n"}
	if strings.Contains(text, "\r\n") {
		s.nl = "\r\n"
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	text = strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		return nil, errors.New("no frontmatter: the file must start with a --- line")
	}
	end := strings.Index(text[4:], "\n---\n")
	var rest string
	switch {
	case end >= 0:
		s.frontRaw = text[4 : 4+end+1]
		rest = text[4+end+5:]
	case strings.HasSuffix(text, "\n---"):
		s.frontRaw = text[4 : len(text)-3]
	default:
		return nil, errors.New("the frontmatter has no closing --- line")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(s.frontRaw), &doc); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("frontmatter: not a mapping")
	}
	s.front = doc.Content[0]
	var fm struct {
		ID     string `yaml:"id"`
		Title  string `yaml:"title"`
		Status string `yaml:"status"`
		Tags   any    `yaml:"tags"`
	}
	if err := s.front.Decode(&fm); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	s.ID = strings.TrimSpace(fm.ID)
	s.Title = strings.TrimSpace(fm.Title)
	s.Status = strings.TrimSpace(fm.Status)
	s.Tags = tagsOf(fm.Tags)
	s.orig = fields{s.ID, s.Title, s.Status, slices.Clone(s.Tags)}
	s.parseBody(rest)
	return s, nil
}

// tagsOf accepts a list or a comma-separated string.
func tagsOf(v any) []string {
	var raw []string
	switch t := v.(type) {
	case string:
		raw = strings.Split(t, ",")
	case []any:
		for _, x := range t {
			raw = append(raw, fmt.Sprint(x))
		}
	}
	return CleanTags(raw)
}

// CleanTags trims tags, drops empty ones and duplicates, keeping the order.
func CleanTags(tags []string) []string {
	var out []string
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Scenario) parseBody(rest string) {
	lines := strings.SplitAfter(rest, "\n")
	var cur *section
	var pre strings.Builder
	for _, l := range lines {
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "## ") || strings.TrimRight(l, "\n") == "##" {
			cur = &section{heading: strings.TrimRight(l, "\n")}
			cur.kind = kindOf(cur.heading)
			s.sections = append(s.sections, cur)
			continue
		}
		if cur == nil {
			pre.WriteString(l)
		} else {
			cur.body += l
		}
	}
	s.preamble = pre.String()
	for _, sec := range s.sections {
		switch sec.kind {
		case situation, action, expected:
			sec.value = strings.TrimSpace(sec.body)
			if p := s.field(sec.kind); *p == "" {
				*p = sec.value
			}
		case decisions:
			s.Decisions = append(s.Decisions, parseDecisions(sec.body)...)
		}
	}
}

func (s *Scenario) field(k kind) *string {
	switch k {
	case situation:
		return &s.Situation
	case action:
		return &s.Action
	case expected:
		return &s.Expected
	}
	return nil
}

var (
	dateRE   = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\s*(.*)$`)
	changeRE = regexp.MustCompile(`^([A-Za-z]+)\s*(?:→|->)\s*([A-Za-z]+)\s*(?::\s*(.*))?$`)
)

func parseDecisions(body string) []Decision {
	var out []Decision
	for _, l := range strings.Split(body, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
			out = append(out, ParseDecision(strings.TrimSpace(t[2:])))
		} else if t != "" && len(out) > 0 && strings.HasPrefix(l, " ") {
			// A continuation line of the entry above.
			d := &out[len(out)-1]
			d.Text += " " + t
			d.Note = strings.TrimSpace(d.Note + " " + t)
		}
	}
	return out
}

// ParseDecision reads one log entry (without its "- ").
func ParseDecision(text string) Decision {
	d := Decision{Text: text}
	m := dateRE.FindStringSubmatch(text)
	if m == nil {
		d.Note = text
		return d
	}
	d.Date = m[1]
	rest := strings.TrimSpace(m[2])
	if c := changeRE.FindStringSubmatch(rest); c != nil && slices.Contains(Statuses, strings.ToLower(c[1])) && slices.Contains(Statuses, strings.ToLower(c[2])) {
		d.From, d.To, d.Note = strings.ToLower(c[1]), strings.ToLower(c[2]), strings.TrimSpace(c[3])
		return d
	}
	d.Note = rest
	return d
}

// decisionText formats a new log entry.
func decisionText(date, from, to, note string) string {
	note = strings.Join(strings.Fields(note), " ")
	switch {
	case from != "" || to != "":
		t := fmt.Sprintf("%s %s → %s", date, from, to)
		if note != "" {
			t += ": " + note
		}
		return t
	case note != "":
		return date + " " + note
	}
	return date
}
