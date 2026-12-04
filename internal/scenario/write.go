package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Bytes renders the scenario as file contents, keeping what did not change
// as it was read (see the package comment).
func (s *Scenario) Bytes() []byte {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(s.frontText())
	b.WriteString("---\n")
	if s.front == nil && s.preamble == "" {
		b.WriteString("\n")
	}
	b.WriteString(s.preamble)

	secs := s.withMissingSections()
	seen := map[kind]bool{}
	for i, sec := range secs {
		last := i == len(secs)-1
		first := !seen[sec.kind]
		seen[sec.kind] = true
		body := sec.body
		switch {
		case sec.kind == other || !first:
			// Kept as written.
		case sec.kind == decisions:
			if len(s.added) > 0 {
				body = insertTop(body, s.added)
				if sec.heading == "" && !last {
					body += "\n"
				}
			}
		default:
			if v := *s.field(sec.kind); sec.heading == "" || v != sec.value {
				body = textBody(v, last)
			}
		}
		heading := sec.heading
		if heading == "" {
			heading = headings[sec.kind]
			// An added section starts after a blank line.
			out := b.String()
			if !strings.HasSuffix(out, "\n\n") {
				if strings.HasSuffix(out, "\n") {
					b.WriteString("\n")
				} else {
					b.WriteString("\n\n")
				}
			}
		}
		b.WriteString(heading)
		b.WriteString("\n")
		b.WriteString(body)
	}
	out := b.String()
	if s.nl == "\r\n" {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return []byte(out)
}

func textBody(v string, last bool) string {
	v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
	if v == "" {
		if last {
			return ""
		}
		return "\n"
	}
	if last {
		return v + "\n"
	}
	return v + "\n\n"
}

// insertTop puts lines (newest first) as list items before the log's first
// item, so the newest entry stays on top.
func insertTop(body string, lines []string) string {
	var add strings.Builder
	for _, l := range lines {
		add.WriteString("- " + l + "\n")
	}
	ls := strings.SplitAfter(body, "\n")
	for i, l := range ls {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
			return strings.Join(ls[:i], "") + add.String() + strings.Join(ls[i:], "")
		}
	}
	// No item yet: after any blank lines that open the section.
	i := 0
	for i < len(ls) && strings.TrimSpace(ls[i]) == "" && ls[i] != "" {
		i++
	}
	return strings.Join(ls[:i], "") + add.String() + strings.Join(ls[i:], "")
}

// withMissingSections returns the sections with the known ones that are
// missing but now have a value added in their usual order. A new file gets
// all four.
func (s *Scenario) withMissingSections() []*section {
	secs := slices.Clone(s.sections)
	has := func(k kind) bool {
		return slices.ContainsFunc(secs, func(x *section) bool { return x.kind == k })
	}
	for _, k := range []kind{situation, action, expected, decisions} {
		if has(k) {
			continue
		}
		need := s.front == nil && len(s.sections) == 0
		if k == decisions {
			need = need || len(s.added) > 0
		} else {
			need = need || *s.field(k) != ""
		}
		if !need {
			continue
		}
		at := len(secs)
		if i := slices.IndexFunc(secs, func(x *section) bool { return x.kind > k }); i >= 0 {
			at = i
		}
		for i := len(secs) - 1; i >= 0; i-- {
			if secs[i].kind != other && secs[i].kind < k {
				at = i + 1
				break
			}
		}
		secs = slices.Insert(secs, at, &section{kind: k})
	}
	return secs
}

func (s *Scenario) frontChanged() bool {
	return s.ID != s.orig.id || s.Title != s.orig.title || s.Status != s.orig.status || !slices.Equal(s.Tags, s.orig.tags)
}

// frontText returns the frontmatter. A file's frontmatter is edited line by
// line: only the lines of the keys that changed are replaced (a missing key
// is added at the end), so unknown keys, comments and formatting stay as
// they were.
func (s *Scenario) frontText() string {
	if s.front != nil && !s.frontChanged() {
		return s.frontRaw
	}
	type kv struct {
		key     string
		value   *yaml.Node
		changed bool
	}
	tags := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, t := range s.Tags {
		tags.Content = append(tags.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: t})
	}
	keys := []kv{
		{"id", scalar(s.ID), s.ID != s.orig.id},
		{"title", scalar(s.Title), s.Title != s.orig.title},
		{"status", scalar(s.Status), s.Status != s.orig.status},
		{"tags", tags, !slices.Equal(s.Tags, s.orig.tags)},
	}
	if s.front == nil {
		var b strings.Builder
		for _, k := range keys {
			b.WriteString(encodeKey(k.key, k.value))
		}
		return b.String()
	}
	lines := strings.SplitAfter(s.frontRaw, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	replace := map[int]string{} // first line -> new text
	drop := map[int]bool{}
	var appendText strings.Builder
	for _, k := range keys {
		if !k.changed {
			continue
		}
		keyNode, old := lookup(s.front, k.key)
		if keyNode == nil || keyNode.Line < 1 || keyNode.Line > len(lines) {
			appendText.WriteString(encodeKey(k.key, k.value))
			continue
		}
		if old != nil {
			k.value.LineComment = old.LineComment
			if old.Kind == yaml.SequenceNode && k.value.Kind == yaml.SequenceNode && len(k.value.Content) > 0 {
				k.value.Style = old.Style
			}
		}
		start := keyNode.Line - 1
		end := start + 1
		for end < len(lines) && continues(lines[end]) {
			end++
		}
		replace[start] = encodeKey(k.key, k.value)
		for i := start + 1; i < end; i++ {
			drop[i] = true
		}
	}
	var b strings.Builder
	for i, l := range lines {
		if r, ok := replace[i]; ok {
			b.WriteString(r)
			continue
		}
		if drop[i] {
			continue
		}
		b.WriteString(l)
		if !strings.HasSuffix(l, "\n") {
			b.WriteString("\n")
		}
	}
	b.WriteString(appendText.String())
	return b.String()
}

// continues says whether a frontmatter line belongs to the value of the
// top-level key above it (an indented line or a block-sequence item).
func continues(line string) bool {
	return strings.HasPrefix(line, " ") || strings.HasPrefix(line, "	") || strings.HasPrefix(line, "- ") || strings.TrimRight(line, "\r\n") == "-"
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func lookup(m *yaml.Node, key string) (k, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// encodeKey renders "key: value\n" (more lines for a long value).
func encodeKey(key string, v *yaml.Node) string {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{scalar(key), v}}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return key + ": \"\"\n"
	}
	enc.Close()
	return buf.String()
}

// SetStatus changes the status and puts the change at the top of the
// decision log, with an optional note. It returns false, changing nothing,
// when the status is already that one.
func (s *Scenario) SetStatus(status, note, date string) (bool, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if !slices.Contains(Statuses, status) {
		return false, fmt.Errorf("status %q: use one of %s", status, strings.Join(Statuses, ", "))
	}
	if status == s.Status {
		return false, nil
	}
	from := s.Status
	if from == "" {
		from = "none"
	}
	s.addDecision(decisionText(date, from, status, note))
	s.Status = status
	return true, nil
}

// AddDecision puts a note at the top of the decision log.
func (s *Scenario) AddDecision(note, date string) error {
	if strings.TrimSpace(note) == "" {
		return errors.New("the note is empty")
	}
	s.addDecision(decisionText(date, "", "", note))
	return nil
}

func (s *Scenario) addDecision(text string) {
	s.added = append([]string{text}, s.added...)
	s.Decisions = append([]Decision{ParseDecision(text)}, s.Decisions...)
}

// Save writes the scenario to s.File (through a temporary file, so a reader
// never sees half a file) and takes what it wrote as the new state.
func (s *Scenario) Save() error {
	if s.File == "" {
		return errors.New("the scenario has no file")
	}
	if err := s.Check(); err != nil {
		return err
	}
	data := s.Bytes()
	if err := writeFile(s.File, data); err != nil {
		return err
	}
	return s.reset(data)
}

// reset re-reads data so later changes compare against what is on disk.
func (s *Scenario) reset(data []byte) error {
	n, err := Parse(data)
	if err != nil {
		return err
	}
	n.File = s.File
	*s = *n
	return nil
}

// Check reports what makes the scenario invalid.
func (s *Scenario) Check() error {
	if s.ID == "" {
		return errors.New("the id is empty")
	}
	if strings.TrimSpace(s.Title) == "" {
		return fmt.Errorf("%s: the title is empty", s.ID)
	}
	if !slices.Contains(Statuses, s.Status) {
		return fmt.Errorf("%s: status %q: use one of %s", s.ID, s.Status, strings.Join(Statuses, ", "))
	}
	return nil
}

func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".scenario-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
