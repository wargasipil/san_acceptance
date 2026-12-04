package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Starter is the text Init writes, with the name, the prefix and the test
// section filled in.
func Starter(name, prefix, tests string) string {
	return fmt.Sprintf(`name: %s
prefix: %s                 # scenario IDs are %s-001, %s-002, ...
scenarios: acceptance      # folder with the scenario files
urls: []                   # tabs the side panel matches to this project, e.g. http://127.0.0.1:5173/*
%s
watch:
  types: [unit]            # what Watch re-runs
`, quoteIfNeeded(name), prefix, prefix, prefix, tests)
}

// Every command must print go test -json.
const goTests = `tests:                     # every command must print go test -json
  unit:
    command: go test -json -count=1 ./...
#  integration:
#    command: go test -json -count=1 -tags integration ./...
#  e2e:
#    command: go test -json -count=1 -tags e2e ./e2e/...`

// otherTests is for a folder without go.mod (yet).
const otherTests = `tests: {}                  # every command must print go test -json, e.g.:
#  unit:
#    command: go test -json -count=1 ./...
#  e2e:
#    command: go test -json -count=1 -tags e2e ./e2e/...`

func quoteIfNeeded(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return s
	}
	return strings.TrimSpace(string(out))
}

// DefaultPrefix makes a prefix from a name: the initials of its words
// ("San Acceptance" -> SA), or its first two letters for one word.
func DefaultPrefix(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var b strings.Builder
	if len(words) >= 2 {
		for _, w := range words {
			b.WriteRune(unicode.ToUpper([]rune(w)[0]))
		}
	} else if len(words) == 1 {
		for i, r := range []rune(words[0]) {
			if i == 2 {
				break
			}
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	p := b.String()
	for p != "" && !(p[0] >= 'A' && p[0] <= 'Z') {
		p = p[1:]
	}
	if !prefixRE.MatchString(p) {
		return "SC"
	}
	return p
}

// Init writes a starter san_acceptance.yaml and the scenario folder in dir.
// name defaults to the folder's name and prefix to its initials. It refuses
// to overwrite an existing file.
func Init(dir, name, prefix string) (*Config, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, FileName)
	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("%s already exists", filepath.ToSlash(path))
	}
	if name == "" {
		name = filepath.Base(dir)
	}
	if prefix == "" {
		prefix = DefaultPrefix(name)
	}
	prefix = strings.ToUpper(prefix)
	if !prefixRE.MatchString(prefix) {
		return nil, fmt.Errorf("prefix %q: use capital letters and digits, starting with a letter", prefix)
	}
	tests := otherTests
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
		tests = goTests
	}
	text := Starter(name, prefix, tests)
	c, err := Parse([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("starter file: %w", err)
	}
	if err := os.MkdirAll(c.ScenarioDir(dir), 0o755); err != nil {
		return nil, err
	}
	keep := filepath.Join(c.ScenarioDir(dir), ".gitkeep")
	if _, err := os.Stat(keep); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(keep, nil, 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return nil, err
	}
	return c, nil
}

// MatchURL returns the first pattern that matches url. In a pattern, *
// matches any run of characters; the rest must match exactly.
func MatchURL(patterns []string, url string) (string, bool) {
	for _, p := range patterns {
		if globRE(p).MatchString(url) {
			return p, true
		}
	}
	return "", false
}

func globRE(pattern string) *regexp.Regexp {
	parts := strings.Split(strings.TrimSpace(pattern), "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*") + "$")
}

// AddURL adds a URL pattern to dir's san_acceptance.yaml, keeping the rest
// of the file (comments included) as it is. A pattern already there is not
// added twice.
func AddURL(dir, pattern string) (*Config, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return nil, errors.New("the pattern is empty")
	}
	path := filepath.Join(dir, FileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.ToSlash(path), err)
	}
	if slices.Contains(c.URLs, pattern) {
		return c, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: not a mapping", filepath.ToSlash(path))
	}
	m := doc.Content[0]
	item := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: pattern}
	added := false
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "urls" {
			seq := m.Content[i+1]
			if seq.Kind != yaml.SequenceNode {
				seq.Kind, seq.Tag, seq.Value, seq.Content = yaml.SequenceNode, "!!seq", "", nil
			}
			if len(seq.Content) == 0 {
				seq.Style = 0
			}
			seq.Content = append(seq.Content, item)
			added = true
			break
		}
	}
	if !added {
		key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "urls"}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{item}}
		m.Content = append(m.Content, key, seq)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	enc.Close()
	out := buf.Bytes()
	if bytes.Contains(data, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	c2, err := Parse(out)
	if err != nil {
		return nil, fmt.Errorf("the changed file does not read back: %w", err)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return nil, err
	}
	return c2, nil
}
