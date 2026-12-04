package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/fixture"
	"github.com/wargasipil/san_acceptance/server"
)

// pipe drives an MCP server over pipes, as an agent does over stdio.
type pipe struct {
	t    *testing.T
	in   *io.PipeWriter
	mu   sync.Mutex
	msgs []map[string]any
	done chan error
	next int
}

func startPipe(t *testing.T, s *Server) *pipe {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	p := &pipe{t: t, in: inW, done: make(chan error, 1), next: 1}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		p.done <- s.Serve(ctx, inR, outW)
		outW.Close()
	}()
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 0, 1<<20), 32<<20)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Errorf("stdout is not JSON-RPC: %q", sc.Text())
				continue
			}
			p.mu.Lock()
			p.msgs = append(p.msgs, m)
			p.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		inW.Close()
		select {
		case <-p.done:
		case <-time.After(time.Minute):
			t.Error("Serve did not return after stdin closed")
		}
		cancel()
	})
	return p
}

// send writes one line.
func (p *pipe) send(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

// request sends a request and returns its id.
func (p *pipe) request(method string, params any) int {
	p.t.Helper()
	id := p.next
	p.next++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	p.send(string(b))
	return id
}

// reply waits for the answer to id.
func (p *pipe) reply(id int) map[string]any {
	p.t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		for _, m := range p.msgs {
			if n, ok := m["id"].(float64); ok && int(n) == id {
				p.mu.Unlock()
				return m
			}
		}
		p.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	p.t.Fatalf("no reply to request %d", id)
	return nil
}

func (p *pipe) rpc(method string, params any) map[string]any {
	p.t.Helper()
	return p.reply(p.request(method, params))
}

// tool calls a tool and returns its text and whether it is an error.
func (p *pipe) tool(name string, arguments any) (string, bool) {
	p.t.Helper()
	return toolText(p.t, p.rpc("tools/call", map[string]any{"name": name, "arguments": arguments}))
}

func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	r, ok := m["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", m)
	}
	isErr, _ := r["isError"].(bool)
	return r["content"].([]any)[0].(map[string]any)["text"].(string), isErr
}

func (p *pipe) notifications(method string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, m := range p.msgs {
		if m["method"] == method {
			n++
		}
	}
	return n
}

// startServer runs a san_acceptance server on 127.0.0.1 with the fixture
// project added.
func startServer(t *testing.T) (*client.Client, string) {
	t.Helper()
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
	cl := client.New(hs.URL)
	if _, err := cl.Projects.AddProject(context.Background(), connect.NewRequest(&v1.AddProjectRequest{Path: dir})); err != nil {
		t.Fatal(err)
	}
	return cl, dir
}

func must(t *testing.T, what, text string, isErr bool, wants ...string) {
	t.Helper()
	if isErr {
		t.Errorf("%s: error %s", what, text)
		return
	}
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, text)
		}
	}
}

func mustErr(t *testing.T, what, text string, isErr bool, want string) {
	t.Helper()
	if !isErr || !strings.Contains(text, want) {
		t.Errorf("%s: want an error with %q, got %v %s", what, want, isErr, text)
	}
}

func TestMCP(t *testing.T) {
	cl, dir := startServer(t)
	p := startPipe(t, &Server{Client: cl, Version: "test"})

	t.Run("SA-020 agents read and edit scenarios over MCP", func(t *testing.T) {
		p.t = t
		init := p.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18"})["result"].(map[string]any)
		if init["protocolVersion"] != "2025-06-18" || !strings.Contains(init["instructions"].(string), "run_tests") {
			t.Errorf("initialize = %v", init)
		}
		p.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		var names []string
		for _, tl := range p.rpc("tools/list", nil)["result"].(map[string]any)["tools"].([]any) {
			m := tl.(map[string]any)
			names = append(names, m["name"].(string))
			if m["inputSchema"].(map[string]any)["type"] != "object" {
				t.Errorf("%s: schema %v", m["name"], m["inputSchema"])
			}
		}
		want := []string{"list_projects", "project_status", "list_scenarios", "get_scenario", "create_scenario", "update_scenario",
			"set_status", "add_decision", "run_tests", "set_watch", "list_runs", "get_run"}
		if !slices.Equal(names, want) {
			t.Errorf("tools = %v", names)
		}

		text, isErr := p.tool("list_projects", nil)
		must(t, "list_projects", text, isErr, "1 project(s)", "1 SA Fixture", "3 scenarios", "Watch off", "unit: no run yet")
		text, isErr = p.tool("project_status", map[string]any{"project": "sa"})
		must(t, "project_status", text, isErr, "1 built", "unit: go test -json -count=1 ./a/", "Watch runs: unit")
		// The only project is the default.
		text, isErr = p.tool("list_scenarios", map[string]any{})
		must(t, "list_scenarios", text, isErr, "3 of 3 scenarios", "SA-002  approved  U- I- E- M-  It fails  [smoke, runs]")
		text, isErr = p.tool("list_scenarios", map[string]any{"statuses": []string{"agreed"}, "project": "Fixture"})
		must(t, "list_scenarios agreed", text, isErr, "1 of 3 scenarios", "SA-003")
		text, isErr = p.tool("get_scenario", map[string]any{"project": 1, "id": "SA-002"})
		must(t, "get_scenario", text, isErr, "SA-002  It fails", "status approved", "Situation\nA fixture.", "No test yet", "- 2026-12-03 created")
		text, isErr = p.tool("get_scenario", map[string]any{"project": filepath.Join(dir, "a"), "id": "SA-001"})
		must(t, "get_scenario by a folder inside", text, isErr, "SA-001  It passes")

		text, isErr = p.tool("create_scenario", map[string]any{"title": "Show the status", "tags": []string{"mcp"}, "expected": "The counts show."})
		must(t, "create_scenario", text, isErr, "Created SA-004 in acceptance/SA-004.md", `t.Run("SA-004 show the status", ...)`, "status proposed")
		text, isErr = p.tool("update_scenario", map[string]any{"id": "SA-004", "tags": []string{}, "situation": "A project.", "status": "agreed", "note": "Fine."})
		must(t, "update_scenario", text, isErr, "Saved SA-004", "status agreed", "Situation\nA project.", "proposed → agreed: Fine.")
		if strings.Contains(text, "tags") {
			t.Errorf("tags [] kept tags:\n%s", text)
		}
		text, isErr = p.tool("set_status", map[string]any{"id": "SA-004", "status": "built", "note": "Done."})
		must(t, "set_status", text, isErr, "SA-004 is built", "agreed → built: Done.")
		text, isErr = p.tool("add_decision", map[string]any{"id": "SA-004", "note": "Keep it short."})
		must(t, "add_decision", text, isErr, "Keep it short.")

		// Mistakes come back as tool errors the agent can read.
		text, isErr = p.tool("update_scenario", map[string]any{"id": "SA-004"})
		mustErr(t, "update nothing", text, isErr, "nothing to change")
		text, isErr = p.tool("set_status", map[string]any{"id": "SA-004", "status": "done"})
		mustErr(t, "bad status", text, isErr, `status "done"`)
		text, isErr = p.tool("set_status", map[string]any{"id": "SA-004", "status": "built"})
		mustErr(t, "same status", text, isErr, "already")
		text, isErr = p.tool("get_scenario", map[string]any{"scenario": "SA-001"})
		mustErr(t, "unknown argument", text, isErr, `unknown argument "scenario" (get_scenario takes id, project)`)
		text, isErr = p.tool("get_scenario", map[string]any{})
		mustErr(t, "missing id", text, isErr, "id is required")
		text, isErr = p.tool("get_scenario", map[string]any{"id": "SA-404"})
		mustErr(t, "no such scenario", text, isErr, "SA-404")
		text, isErr = p.tool("list_scenarios", map[string]any{"project": "ZZ"})
		mustErr(t, "no such project", text, isErr, `no project "ZZ": 1 SA "Fixture"`)
		text, isErr = p.tool("list_scenarios", map[string]any{"failing": "yes"})
		mustErr(t, "bad type", text, isErr, "argument failing")
		text, isErr = p.tool("nope", nil)
		mustErr(t, "unknown tool", text, isErr, `no tool "nope"`)
		if e := p.rpc("nope/method", nil)["error"].(map[string]any); e["code"].(float64) != -32601 {
			t.Errorf("unknown method: %v", e)
		}
		p.send(`{not json`)
		if p.rpc("ping", nil)["result"] == nil {
			t.Error("ping after a parse error")
		}
	})

	t.Run("SA-033 agents switch Watch over MCP", func(t *testing.T) {
		p.t = t
		text, isErr := p.tool("set_watch", map[string]any{"on": true})
		must(t, "set_watch on", text, isErr, "Watch is on for Fixture: its unit tests re-run 2 s after files stop changing")
		text, isErr = p.tool("list_projects", nil)
		must(t, "list_projects with Watch on", text, isErr, "Watch on")
		text, isErr = p.tool("set_watch", map[string]any{"project": "SA", "on": false})
		must(t, "set_watch off", text, isErr, "Watch is off for Fixture.")
		text, isErr = p.tool("set_watch", map[string]any{})
		mustErr(t, "set_watch without on", text, isErr, "on is required")
	})

	t.Run("SA-021 run_tests returns the counts and each failure with its output", func(t *testing.T) {
		p.t = t
		id := p.request("tools/call", map[string]any{"name": "run_tests", "arguments": map[string]any{"types": []string{"unit"}},
			"_meta": map[string]any{"progressToken": "tok"}})
		text, isErr := toolText(t, p.reply(id))
		must(t, "run_tests", text, isErr, "Run 1 failed · automated unit", "by mcp", "passed 2 · failed 1 · skipped 0", "Failures (1)",
			"--- fail unit TestX/SA-002_fails (SA-002 It fails) [fixture/a]", "want 1, got 2")
		if p.notifications("notifications/progress") == 0 {
			t.Error("no progress notification for a progress token")
		}
		text, isErr = p.tool("run_tests", map[string]any{"types": []string{"unit"}, "scenario_ids": []string{"SA-001"}})
		must(t, "run_tests narrowed", text, isErr, "Run 2 passed", "Selection: scenarios SA-001", "passed 1 · failed 0")
		text, isErr = p.tool("list_runs", nil)
		must(t, "list_runs", text, isErr, "run 2 · automated passed · unit", "run 1 · automated failed", "by mcp")
		text, isErr = p.tool("get_run", map[string]any{"run_id": "1", "all_results": true})
		must(t, "get_run", text, isErr, "Run 1 failed", "Failures (1)", "Results (3)", "pass  unit        TestX/SA-001_passes (SA-001 It passes)")
		text, isErr = p.tool("get_scenario", map[string]any{"id": "SA-002"})
		must(t, "get_scenario after a run", text, isErr, "warning: approved but failing since run 1", "Latest failure · unit · run 1", "want 1, got 2")

		// A run going refuses another, naming it.
		c := context.Background()
		long, err := cl.Runs.StartRun(c, connect.NewRequest(&v1.StartRunRequest{ProjectId: 1, Types: []v1.TestType{v1.TestType_TEST_TYPE_INTEGRATION}}))
		if err != nil {
			t.Fatal(err)
		}
		longID := long.Msg.GetRun().GetId()
		text, isErr = p.tool("run_tests", nil)
		mustErr(t, "busy", text, isErr, fmt.Sprintf("run %d is still running for this project", longID))
		text, isErr = p.tool("get_run", map[string]any{"run_id": longID})
		must(t, "get_run running", text, isErr, "running", "· running ")
		if _, err := cl.Runs.StopRun(c, connect.NewRequest(&v1.StopRunRequest{RunId: longID})); err != nil {
			t.Fatal(err)
		}

		// Waiting has a limit; the run goes on.
		text, isErr = p.tool("run_tests", map[string]any{"types": []string{"integration"}, "wait_seconds": 2})
		must(t, "run_tests wait_seconds", text, isErr, "is still running after 2s", "get_run")
		var waited int64
		fmt.Sscanf(text, "Run %d", &waited)
		if _, err := cl.Runs.StopRun(c, connect.NewRequest(&v1.StopRunRequest{RunId: waited})); err != nil {
			t.Fatal(err)
		}

		// The agent cancels a run_tests: the run stops too.
		id = p.request("tools/call", map[string]any{"name": "run_tests", "arguments": map[string]any{"types": []string{"integration"}}})
		time.Sleep(time.Second)
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%d}}`, id))
		text, isErr = toolText(t, p.reply(id))
		mustErr(t, "cancelled", text, isErr, "was stopped")
		runs, err := cl.Runs.ListRuns(c, connect.NewRequest(&v1.ListRunsRequest{ProjectId: 1, Limit: 1}))
		if err != nil || runs.Msg.GetRuns()[0].GetState() != v1.RunState_RUN_STATE_STOPPED {
			t.Errorf("the cancelled call's run = %v %v", runs, err)
		}
	})
}

// TestProjectArgument: several projects need the argument, unless the
// agent works inside one.
func TestProjectArgument(t *testing.T) {
	t.Run("SA-020 the project argument is forgiving", testProjectArgument)
}

func testProjectArgument(t *testing.T) {
	cl, dir := startServer(t)
	other := t.TempDir()
	fixture.Project(t, other)
	if _, err := cl.Projects.AddProject(context.Background(), connect.NewRequest(&v1.AddProjectRequest{Path: other})); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := &Server{Client: cl}
	if _, err := s.Call(ctx, "project_status", nil); err == nil || !strings.Contains(err.Error(), "say which project") {
		t.Errorf("no project argument with two projects: %v", err)
	}
	if _, err := s.Call(ctx, "project_status", json.RawMessage(`{"project":"SA"}`)); err == nil || !strings.Contains(err.Error(), "names several projects") {
		t.Errorf("a prefix two projects share: %v", err)
	}
	text, err := s.Call(ctx, "project_status", json.RawMessage(`{"project":2}`))
	if err != nil || !strings.Contains(text, filepath.ToSlash(other)) {
		t.Errorf("by ID: %v %s", err, text)
	}
	s.Dir = filepath.Join(dir, "a")
	text, err = s.Call(ctx, "project_status", nil)
	if err != nil || !strings.Contains(text, filepath.ToSlash(dir)) {
		t.Errorf("from the working folder: %v %s", err, text)
	}
	rel, _ := filepath.Rel(s.Dir, other)
	arg, _ := json.Marshal(map[string]string{"project": filepath.ToSlash(rel)})
	text, err = s.Call(ctx, "project_status", arg)
	if err != nil || !strings.Contains(text, filepath.ToSlash(other)) {
		t.Errorf("by a relative folder: %v %s", err, text)
	}
}

func TestNotRunning(t *testing.T) {
	t.Run("SA-020 a clear error when the server is not running", testNotRunning)
}

func testNotRunning(t *testing.T) {
	s := &Server{Client: client.New("http://127.0.0.1:1")}
	_, err := s.Call(context.Background(), "list_projects", nil)
	if err == nil || !strings.Contains(err.Error(), "san_acceptance serve") {
		t.Errorf("err = %v", err)
	}
}

func TestTrimOutput(t *testing.T) {
	var lines []string
	for i := range 100 {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	got := trimOutput(strings.Join(lines, "\n")+"\n", 10, 4000)
	if !strings.HasPrefix(got, "…(90 earlier lines cut)\nline 90") || !strings.HasSuffix(got, "line 99") {
		t.Errorf("by lines: %q", got)
	}
	got = trimOutput(strings.Repeat("x", 50)+"\n"+strings.Repeat("y", 50), 10, 60)
	if got != "…(earlier output cut)\n"+strings.Repeat("y", 50) {
		t.Errorf("by size: %q", got)
	}
	if trimOutput("\n", 10, 10) != "" {
		t.Error("empty output")
	}
}
