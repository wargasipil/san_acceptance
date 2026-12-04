// Package config reads and writes a project's san_acceptance.yaml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// FileName is the project file's name, in the project's root folder.
const FileName = "san_acceptance.yaml"

// DefaultScenarios is the scenario folder when the file names none.
const DefaultScenarios = "acceptance"

// The automated test types, in the order runs take them.
const (
	Unit        = "unit"
	Integration = "integration"
	E2E         = "e2e"
	// Manual is the type of a test session's marks; it has no command.
	Manual = "manual"
)

// Types are the automated types in run order.
var Types = []string{Unit, Integration, E2E}

// ErrNotFound is returned by Find when no folder up from the start holds
// san_acceptance.yaml.
var ErrNotFound = errors.New(FileName + " not found")

// Config is a project's san_acceptance.yaml.
type Config struct {
	// Name is the project's display name.
	Name string `yaml:"name"`
	// Prefix starts every scenario ID: SA gives SA-001, SA-002, ...
	Prefix string `yaml:"prefix"`
	// Scenarios is the folder holding the scenario files, relative to the
	// project folder (default "acceptance").
	Scenarios string `yaml:"scenarios,omitempty"`
	// URLs are the tab URLs the side panel matches to this project; * matches
	// anything.
	URLs []string `yaml:"urls,omitempty"`
	// Tests has one command per type (unit, integration, e2e).
	Tests map[string]Test `yaml:"tests,omitempty"`
	// Watch says what Watch re-runs and ignores.
	Watch Watch `yaml:"watch,omitempty"`
	// Tags gives tags a colour (amber, #f59e0b, ...).
	Tags map[string]string `yaml:"tags,omitempty"`
}

// Test is one type's command. Every command must print `go test -json`
// on its standard output (e2e tests are Go tests too, e.g. behind a build
// tag); a narrowed run adds `-run <pattern>` to it.
type Test struct {
	// Command runs in the project folder. It is split into words like a
	// shell would (quotes group words); a command using &&, |, ; or
	// redirection runs through the system shell.
	Command string `yaml:"command"`
}

// removedKeys were the JUnit keys of tests.<type>; a file that still has
// one gets an error naming it rather than yaml's "field not found".
var removedKeys = []string{"format", "report", "filter"}

// Watch is the watch section.
type Watch struct {
	// Types Watch re-runs (default: unit).
	Types []string `yaml:"types,omitempty"`
	// Ignore are extra folder names Watch ignores.
	Ignore []string `yaml:"ignore,omitempty"`
}

var prefixRE = regexp.MustCompile(`^[A-Z][A-Z0-9]*$`)

// Parse reads a file's contents and checks it, filling the defaults.
func Parse(data []byte) (*Config, error) {
	if err := checkRemoved(data); err != nil {
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, err
	}
	if err := c.check(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) check() error {
	c.Name = strings.TrimSpace(c.Name)
	c.Prefix = strings.TrimSpace(c.Prefix)
	if c.Prefix == "" {
		return errors.New("prefix is required (e.g. prefix: SA)")
	}
	if !prefixRE.MatchString(c.Prefix) {
		return fmt.Errorf("prefix %q: use capital letters and digits, starting with a letter", c.Prefix)
	}
	if c.Name == "" {
		c.Name = c.Prefix
	}
	if c.Scenarios == "" {
		c.Scenarios = DefaultScenarios
	}
	if filepath.IsAbs(c.Scenarios) || strings.HasPrefix(filepath.ToSlash(filepath.Clean(c.Scenarios)), "../") {
		return fmt.Errorf("scenarios %q: must be a folder inside the project", c.Scenarios)
	}
	for typ, t := range c.Tests {
		if !slices.Contains(Types, typ) {
			return fmt.Errorf("tests.%s: the types are unit, integration and e2e", typ)
		}
		t.Command = strings.TrimSpace(t.Command)
		if t.Command == "" {
			return fmt.Errorf("tests.%s.command is empty", typ)
		}
		if isGoTest(t.Command) && !hasJSONFlag(t.Command) {
			return fmt.Errorf("tests.%s.command: add -json (go test -json ...): san_acceptance reads go test -json", typ)
		}
		c.Tests[typ] = t
	}
	if len(c.Watch.Types) == 0 {
		c.Watch.Types = []string{Unit}
	}
	for _, typ := range c.Watch.Types {
		if !slices.Contains(Types, typ) {
			return fmt.Errorf("watch.types: %q is not unit, integration or e2e", typ)
		}
	}
	for _, u := range c.URLs {
		if strings.TrimSpace(u) == "" {
			return errors.New("urls: an empty pattern")
		}
	}
	return nil
}

// checkRemoved refuses the JUnit keys (format, report, filter) under
// tests.<type>, naming the first one found.
func checkRemoved(data []byte) error {
	var loose struct {
		Tests map[string]map[string]any `yaml:"tests"`
	}
	if yaml.Unmarshal(data, &loose) != nil {
		return nil // the strict decode reports what is wrong
	}
	types := make([]string, 0, len(loose.Tests))
	for typ := range loose.Tests {
		types = append(types, typ)
	}
	sort.Strings(types)
	for _, typ := range types {
		for _, k := range removedKeys {
			if _, ok := loose.Tests[typ][k]; ok {
				return fmt.Errorf("tests.%s.%s: JUnit is not supported; commands must print go test -json (remove the %s key)", typ, k, k)
			}
		}
	}
	return nil
}

// isGoTest says whether a command is a plain `go test ...`.
func isGoTest(command string) bool {
	f := strings.Fields(command)
	return len(f) >= 2 && f[0] == "go" && f[1] == "test" && !strings.ContainsAny(command, "&|;<>")
}

func hasJSONFlag(command string) bool {
	return slices.ContainsFunc(strings.Fields(command), func(s string) bool {
		return s == "-json" || s == "--json" || strings.HasPrefix(s, "-json=") || strings.HasPrefix(s, "--json=")
	})
}

// Configured lists the automated types that have a command, in run order.
func (c *Config) Configured() []string {
	var out []string
	for _, t := range Types {
		if _, ok := c.Tests[t]; ok {
			out = append(out, t)
		}
	}
	return out
}

// ScenarioDir is the scenario folder's absolute path for a project folder.
func (c *Config) ScenarioDir(projectDir string) string {
	return filepath.Join(projectDir, filepath.FromSlash(c.Scenarios))
}

// Load reads dir/san_acceptance.yaml.
func Load(dir string) (*Config, error) {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.ToSlash(filepath.Join(dir, FileName)), err)
	}
	return c, nil
}

// Find returns the folder holding san_acceptance.yaml: start or the nearest
// parent.
func Find(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if st, err := os.Stat(filepath.Join(dir, FileName)); err == nil && !st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("%w in %s or a parent folder", ErrNotFound, filepath.ToSlash(start))
		}
		dir = parent
	}
}
