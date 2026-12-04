package main

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wargasipil/san_acceptance/internal/fixture"
	"github.com/wargasipil/san_acceptance/server"
)

// runCLI runs the CLI with args and returns its output and error.
func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	err := root(&out, &errOut).Run(ctx, append([]string{"san_acceptance"}, args...))
	return out.String() + errOut.String(), err
}

func TestCLI(t *testing.T) {
	srv, err := server.New(server.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler()) // 127.0.0.1 only
	t.Cleanup(func() {
		srv.Close()
		hs.Close()
	})
	dir := t.TempDir()
	fixture.Project(t, dir)
	base := []string{"--server", hs.URL, "--project", dir}
	run := func(args ...string) (string, error) { return runCLI(t, append(base, args...)...) }

	t.Run("SA-016 work from the terminal against the server", func(t *testing.T) {
		// Not added yet.
		if _, err := run("status"); err == nil || !strings.Contains(err.Error(), "san_acceptance add") {
			t.Errorf("status before add: %v", err)
		}
		if out, err := run("add"); err != nil || !strings.Contains(out, "Added Fixture (SA") || !strings.Contains(out, "3 scenarios") {
			t.Fatalf("add: %q %v", out, err)
		}
		if out, err := run("projects"); err != nil || !strings.Contains(out, "Fixture") {
			t.Errorf("projects: %q %v", out, err)
		}
		out, err := run("scenario", "new", "--title", "Show the status", "--tag", "cli", "--tag", "smoke")
		if err != nil || !strings.Contains(out, "Created SA-004 in acceptance/SA-004.md") {
			t.Errorf("scenario new: %q %v", out, err)
		}
		if out, err := run("scenario", "status", "SA-004", "agreed", "--note", "Fine."); err != nil || !strings.Contains(out, "proposed → agreed: Fine.") {
			t.Errorf("scenario status: %q %v", out, err)
		}
		if out, err := run("scenario", "decide", "SA-004", "Keep", "it", "short."); err != nil || !strings.Contains(out, "Keep it short.") {
			t.Errorf("scenario decide: %q %v", out, err)
		}

		// A run with a failure exits 1 and prints the failure.
		out, err = run("run", "--type", "unit")
		var ec exitCode
		if !errors.As(err, &ec) || ec != 1 {
			t.Errorf("run: err %v", err)
		}
		for _, want := range []string{"Run 1 started · unit", "FAIL unit TestX/SA-002_fails (SA-002)", "Run 1 failed", "passed 2 · failed 1", "want 1, got 2"} {
			if !strings.Contains(out, want) {
				t.Errorf("run output lacks %q:\n%s", want, out)
			}
		}
		// Narrowed to the passing scenario: exit 0.
		if out, err := run("run", "--type", "unit", "--scenario", "SA-001"); err != nil || !strings.Contains(out, "passed 1 · failed 0") {
			t.Errorf("run SA-001: %q %v", out, err)
		}
		if out, err := run("runs"); err != nil || !strings.Contains(out, "failed") || !strings.Contains(out, "passed") {
			t.Errorf("runs: %q %v", out, err)
		}
		if out, err := run("run-show", "1"); err != nil || !strings.Contains(out, "TestX/SA-002_fails") || !strings.Contains(out, "SA-001 It passes") {
			t.Errorf("run-show: %q %v", out, err)
		}
		if out, err := run("scenarios"); err != nil || !strings.Contains(out, "SA-002  approved") || !strings.Contains(out, "approved but failing") {
			t.Errorf("scenarios: %q %v", out, err)
		}
		if out, err := run("scenarios", "--failing"); err != nil || !strings.Contains(out, "1 of 4 shown") {
			t.Errorf("scenarios --failing: %q %v", out, err)
		}
		if out, err := run("scenario", "show", "SA-002"); err != nil || !strings.Contains(out, "warning: approved but failing since run 1") || !strings.Contains(out, "Failure · unit · run 1") {
			t.Errorf("scenario show: %q %v", out, err)
		}
		if out, err := run("status"); err != nil || !strings.Contains(out, "Failing 1 (approved 1)") || !strings.Contains(out, "unit") {
			t.Errorf("status: %q %v", out, err)
		}

		// init refuses an existing file and writes a new one elsewhere.
		if _, err := runCLI(t, "--project", dir, "init"); err == nil {
			t.Error("init over an existing file")
		}
		fresh := filepath.Join(t.TempDir(), "my-tool")
		os.MkdirAll(fresh, 0o755)
		if out, err := runCLI(t, "--project", fresh, "init", "--prefix", "MT"); err != nil || !strings.Contains(out, "prefix MT") {
			t.Errorf("init: %q %v", out, err)
		}
		if out, err := run("remove", dir); err != nil || !strings.Contains(out, "Removed project") {
			t.Errorf("remove: %q %v", out, err)
		}
	})
	t.Run("SA-033 switch Watch from the terminal", func(t *testing.T) {
		if _, err := run("add"); err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct{ args, want string }{
			{"watch", "Watch is off for Fixture."},
			{"watch on", "Watch is on for Fixture: unit tests re-run 2 s after files stop changing."},
			{"watch status", "Watch is on for Fixture: unit"},
			{"watch off", "Watch is off for Fixture."},
		} {
			if out, err := run(strings.Fields(step.args)...); err != nil || !strings.Contains(out, step.want) {
				t.Errorf("%s: %q %v", step.args, out, err)
			}
		}
		if out, err := run("projects"); err != nil || strings.Contains(out, " on ") {
			t.Errorf("projects after watch off: %q %v", out, err)
		}
		if _, err := run("watch", "maybe"); err == nil || !strings.Contains(err.Error(), "watch on|off|status") {
			t.Errorf("watch maybe: %v", err)
		}
		if _, err := run("remove", dir); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("SA-017 run --local needs no server and stores nothing", func(t *testing.T) {
		// run --local needs no server and stores nothing.
		var ec exitCode
		out, err := runCLI(t, "--server", "http://127.0.0.1:1", "--project", dir, "run", "--local", "--type", "unit")
		if !errors.As(err, &ec) || !strings.Contains(out, "Local run failed") || !strings.Contains(out, "--- fail unit TestX/SA-002_fails (SA-002)") {
			t.Errorf("run --local: %q %v", out, err)
		}
		if out, err := runCLI(t, "--server", "http://127.0.0.1:1", "--project", dir, "run", "--local", "--type", "unit", "--tag", "smoke", "--scenario", "SA-001"); err != nil || !strings.Contains(out, "passed 1 · failed 0") {
			t.Errorf("run --local narrowed: %q %v", out, err)
		}
		if _, err := runCLI(t, "--server", "http://127.0.0.1:1", "--project", dir, "projects"); err == nil || !strings.Contains(err.Error(), "not running") {
			t.Errorf("no server: %v", err)
		}
	})
}

func TestMCPCommand(t *testing.T) {
	t.Run("SA-020 san_acceptance mcp answers on stdout with JSON-RPC only", func(t *testing.T) {
		srv, err := server.New(server.Config{DataDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		hs := httptest.NewServer(srv.Handler()) // 127.0.0.1 only
		t.Cleanup(func() {
			srv.Close()
			hs.Close()
		})
		var out, errOut bytes.Buffer
		cmd := root(&out, &errOut)
		cmd.Reader = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}
`)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := cmd.Run(ctx, []string{"san_acceptance", "--server", hs.URL, "mcp"}); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 3 {
			t.Fatalf("%d lines on stdout, want 3 replies:\n%s", len(lines), out.String())
		}
		for _, l := range lines {
			if !strings.HasPrefix(l, `{"id":`) && !strings.HasPrefix(l, `{"jsonrpc":`) {
				t.Errorf("not JSON-RPC: %q", l)
			}
		}
		if !strings.Contains(lines[1], `"run_tests"`) || !strings.Contains(lines[2], "No project is added yet") {
			t.Errorf("replies:\n%s", out.String())
		}
	})
}
