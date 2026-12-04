package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const full = `name: San Acceptance
prefix: SA                 # scenario IDs are SA-001, SA-002, ...
scenarios: acceptance
urls:
  - http://127.0.0.1:5173/*
tests:
  unit:
    command: go test -json -count=1 ./...
  integration:
    command: go test -json -count=1 -tags integration ./...
  e2e:
    command: go test -json -count=1 -tags e2e ./e2e/...
watch:
  types: [unit]
  ignore: [node_modules, dist, .git]
tags:
  smoke: amber
`

func TestParse(t *testing.T) {
	t.Run("SA-003 read san_acceptance.yaml with defaults and checks", testParse)
}

func testParse(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		wantErr string
		check   func(t *testing.T, c *Config)
	}{
		{name: "full", text: full, check: func(t *testing.T, c *Config) {
			if c.Name != "San Acceptance" || c.Prefix != "SA" || c.Scenarios != "acceptance" {
				t.Errorf("got %q %q %q", c.Name, c.Prefix, c.Scenarios)
			}
			if got := c.Configured(); strings.Join(got, ",") != "unit,integration,e2e" {
				t.Errorf("Configured = %v", got)
			}
			if e := c.Tests[E2E]; e.Command != "go test -json -count=1 -tags e2e ./e2e/..." {
				t.Errorf("e2e = %+v", e)
			}
			if c.Tags["smoke"] != "amber" || len(c.Watch.Ignore) != 3 {
				t.Errorf("tags/watch = %v %v", c.Tags, c.Watch)
			}
		}},
		{name: "defaults", text: "prefix: AB\n", check: func(t *testing.T, c *Config) {
			if c.Name != "AB" || c.Scenarios != DefaultScenarios || strings.Join(c.Watch.Types, ",") != Unit {
				t.Errorf("defaults: %+v", c)
			}
			if len(c.Configured()) != 0 {
				t.Errorf("no tests expected, got %v", c.Configured())
			}
		}},
		{name: "a script printing go test -json", text: "prefix: AB\ntests:\n  e2e:\n    command: ./scripts/e2e.sh\n", check: func(t *testing.T, c *Config) {
			if c.Tests[E2E].Command != "./scripts/e2e.sh" {
				t.Errorf("e2e = %+v", c.Tests[E2E])
			}
		}},
		{name: "empty", text: "", wantErr: "empty"},
		{name: "no prefix", text: "name: X\n", wantErr: "prefix is required"},
		{name: "bad prefix", text: "prefix: sa\n", wantErr: "capital letters"},
		{name: "unknown key", text: "prefix: SA\ncolour: red\n", wantErr: "colour"},
		{name: "unknown type", text: "prefix: SA\ntests:\n  smoke:\n    command: x\n", wantErr: "tests.smoke"},
		{name: "empty command", text: "prefix: SA\ntests:\n  unit:\n    command: \"\"\n", wantErr: "command is empty"},
		{name: "junit format", text: "prefix: SA\ntests:\n  e2e:\n    command: npx playwright test\n    format: junit\n", wantErr: "tests.e2e.format: JUnit is not supported; commands must print go test -json"},
		{name: "go-json format", text: "prefix: SA\ntests:\n  unit:\n    command: go test -json ./...\n    format: go-json\n", wantErr: "tests.unit.format: JUnit is not supported"},
		{name: "report", text: "prefix: SA\ntests:\n  e2e:\n    command: x\n    report: out/junit.xml\n", wantErr: "tests.e2e.report: JUnit is not supported"},
		{name: "filter", text: "prefix: SA\ntests:\n  unit:\n    command: go test -json ./...\n    filter: x\n", wantErr: "tests.unit.filter: JUnit is not supported"},
		{name: "go test without -json", text: "prefix: SA\ntests:\n  unit:\n    command: go test ./...\n", wantErr: "tests.unit.command: add -json"},
		{name: "scenarios outside", text: "prefix: SA\nscenarios: ../x\n", wantErr: "inside the project"},
		{name: "watch type", text: "prefix: SA\nwatch:\n  types: [manual]\n", wantErr: "watch.types"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Parse([]byte(tt.text))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, c)
		})
	}
}

func TestFind(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(deep); err == nil {
		t.Fatal("found a file that is not there")
	}
	if err := os.WriteFile(filepath.Join(root, FileName), []byte("prefix: SA\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Find(deep)
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Errorf("Find = %s, want %s", got, root)
	}
}

func TestInit(t *testing.T) {
	t.Run("SA-002 init writes a starter file", testInit)
}

func testInit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Init(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "my-app" || c.Prefix != "MA" || c.Tests[Unit].Command != "go test -json -count=1 ./..." {
		t.Errorf("init config = %+v", c)
	}
	if _, err := os.Stat(filepath.Join(dir, "acceptance", ".gitkeep")); err != nil {
		t.Error(err)
	}
	if _, err := Load(dir); err != nil {
		t.Errorf("the starter file does not load: %v", err)
	}
	if _, err := Init(dir, "", ""); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("second Init: %v", err)
	}
}

func TestDefaultPrefix(t *testing.T) {
	t.Run("SA-002 a prefix from the name", testDefaultPrefix)
}

func testDefaultPrefix(t *testing.T) {
	for in, want := range map[string]string{
		"San Acceptance": "SA",
		"san_tower":      "ST",
		"justmart":       "JU",
		"my-app 2":       "MA2",
		"":               "SC",
		"42":             "SC",
	} {
		if got := DefaultPrefix(in); got != want {
			t.Errorf("DefaultPrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchURL(t *testing.T) {
	t.Run("SA-023 match a tab URL to a project", testMatchURL)
}

func testMatchURL(t *testing.T) {
	pats := []string{"http://127.0.0.1:5173/*", "https://shop.example.com/admin*"}
	tests := []struct {
		url, want string
	}{
		{"http://127.0.0.1:5173/workflows", pats[0]},
		{"http://127.0.0.1:5173/", pats[0]},
		{"http://127.0.0.1:5174/", ""},
		{"https://shop.example.com/admin/products?x=1", pats[1]},
		{"https://shop.example.com/", ""},
	}
	for _, tt := range tests {
		got, ok := MatchURL(pats, tt.url)
		if got != tt.want || ok != (tt.want != "") {
			t.Errorf("MatchURL(%q) = %q %v, want %q", tt.url, got, ok, tt.want)
		}
	}
}

func TestAddURL(t *testing.T) {
	t.Run("SA-023 add a URL pattern to the file", testAddURL)
}

func testAddURL(t *testing.T) {
	for _, crlf := range []bool{false, true} {
		dir := t.TempDir()
		text := full
		if crlf {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		c, err := AddURL(dir, "http://localhost:3000/*")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(c.URLs, " ") != "http://127.0.0.1:5173/* http://localhost:3000/*" {
			t.Errorf("urls = %v", c.URLs)
		}
		data, _ := os.ReadFile(filepath.Join(dir, FileName))
		if !strings.Contains(string(data), "# scenario IDs are SA-001") {
			t.Errorf("comment lost:\n%s", data)
		}
		if crlf != strings.Contains(string(data), "\r\n") {
			t.Errorf("line endings changed (crlf=%v)", crlf)
		}
		// Twice is once.
		c, err = AddURL(dir, "http://localhost:3000/*")
		if err != nil || len(c.URLs) != 2 {
			t.Errorf("second add: %v %v", c.URLs, err)
		}
	}
	// A file without urls gets the key.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, FileName), []byte("prefix: SA\n"), 0o644)
	c, err := AddURL(dir, "http://x/*")
	if err != nil || len(c.URLs) != 1 {
		t.Fatalf("add to a file without urls: %v %v", c, err)
	}
	// The starter's empty flow list too.
	dir = t.TempDir()
	if _, err := Init(dir, "X", "XX"); err != nil {
		t.Fatal(err)
	}
	if c, err := AddURL(dir, "http://y/*"); err != nil || len(c.URLs) != 1 {
		t.Fatalf("add to the starter: %v %v", c, err)
	}
}
