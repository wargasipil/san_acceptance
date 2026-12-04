package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/fixture"
	"github.com/wargasipil/san_acceptance/internal/scenario"
	"github.com/wargasipil/san_acceptance/internal/store"
)

// start runs a server on a loopback port (httptest listens on 127.0.0.1
// only, so no firewall prompt).
func start(t *testing.T, cfg Config) (*Server, *httptest.Server, *client.Client) {
	t.Helper()
	if cfg.DataDir == "" {
		cfg.DataDir = t.TempDir()
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler())
	if !strings.HasPrefix(hs.URL, "http://127.0.0.1:") {
		t.Fatalf("test server not on loopback: %s", hs.URL)
	}
	t.Cleanup(func() {
		srv.Close()
		hs.Close()
	})
	return srv, hs, client.New(hs.URL)
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	return c
}

func TestGuard(t *testing.T) {
	t.Run("SA-015 web pages and other hosts are refused", testGuard)
}

func testGuard(t *testing.T) {
	_, hs, _ := start(t, Config{})
	body := `{}`
	call := func(host, origin, method string) (*http.Response, string) {
		req, _ := http.NewRequest(method, hs.URL+"/san.acceptance.v1.ProjectService/ListProjects", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if host != "" {
			req.Host = host
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if method == http.MethodOptions {
			req.Header.Set("Access-Control-Request-Method", "POST")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	tests := []struct {
		name, host, origin, method string
		status                     int
		cors                       bool
	}{
		{"cli", "", "", "POST", 200, false},
		{"localhost", "localhost:7485", "", "POST", 200, false},
		{"ipv6 loopback", "[::1]:7485", "", "POST", 200, false},
		{"rebinding host", "evil.example.com", "", "POST", 403, false},
		{"lan address", "192.168.1.5:7485", "", "POST", 403, false},
		{"web page", "", "https://evil.example.com", "POST", 403, false},
		{"localhost page", "", "http://127.0.0.1:5173", "POST", 403, false},
		{"null origin", "", "null", "POST", 403, false},
		{"extension", "", "chrome-extension://abcdefghijklmnop", "POST", 200, true},
		{"extension preflight", "", "chrome-extension://abcdefghijklmnop", "OPTIONS", 204, true},
		{"web preflight", "", "https://evil.example.com", "OPTIONS", 403, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, text := call(tt.host, tt.origin, tt.method)
			if res.StatusCode != tt.status {
				t.Fatalf("status %d (%s), want %d", res.StatusCode, text, tt.status)
			}
			acao := res.Header.Get("Access-Control-Allow-Origin")
			if tt.cors != (acao == tt.origin && acao != "") {
				t.Errorf("Access-Control-Allow-Origin = %q", acao)
			}
			if !tt.cors && acao != "" {
				t.Errorf("CORS header sent to %q", tt.origin)
			}
		})
	}
	// Screenshots go through the same guard.
	req, _ := http.NewRequest("GET", hs.URL+"/shots/1.png", nil)
	req.Host = "evil.example.com"
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("shot with a foreign host: %d", res.StatusCode)
	}
}

func TestIsLoopback(t *testing.T) {
	t.Run("SA-015 loopback names", testIsLoopback)
}

func testIsLoopback(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1:7485": true, "localhost": true, "LOCALHOST:1": true, "[::1]:80": true, "127.1.2.3": true,
		"0.0.0.0:7485": false, ":7485": false, "example.com": false, "10.0.0.1:80": false,
	} {
		if IsLoopback(host) != want {
			t.Errorf("IsLoopback(%q) = %v", host, !want)
		}
	}
}

func TestAnalyze(t *testing.T) {
	t.Run("SA-013 warnings per scenario", testAnalyze)
}

func testAnalyze(t *testing.T) {
	sc := func(id, status string, tags ...string) *scenario.Scenario {
		return &scenario.Scenario{ID: id, Title: id, Status: status, Tags: tags}
	}
	scens := []*scenario.Scenario{
		sc("SA-001", scenario.Approved, "smoke"),
		sc("SA-002", scenario.Built, "smoke", "runs"),
		sc("SA-003", scenario.Built),
		sc("SA-004", scenario.Approved, "runs"),
		sc("SA-005", scenario.Proposed),
	}
	row := func(run int64, typ, id, outcome string) store.ResultRow {
		return store.ResultRow{Result: store.Result{RunID: run, Type: typ, ScenarioID: &id, Outcome: outcome, TestName: "T/" + id}}
	}
	latest := []store.ResultRow{
		row(5, "unit", "SA-001", store.Pass), row(5, "unit", "SA-001", store.Fail), // one of two failed
		row(6, "integration", "SA-001", store.Pass),
		row(5, "unit", "SA-002", store.Pass), row(5, "unit", "SA-002", store.Skip),
		row(7, "manual", "SA-003", store.Pass), // manual only: no automated test
		row(5, "unit", "SA-009", store.Pass),   // no such scenario
	}
	a := analyze(scens, latest)
	check := func(id string, failing bool, warns ...v1.Warning) {
		t.Helper()
		f := a.facts[id]
		if f.failing != failing || len(f.warnings) != len(warns) {
			t.Errorf("%s: failing %v warnings %v", id, f.failing, f.warnings)
			return
		}
		for i := range warns {
			if f.warnings[i] != warns[i] {
				t.Errorf("%s: warnings %v, want %v", id, f.warnings, warns)
			}
		}
	}
	check("SA-001", true, v1.Warning_WARNING_APPROVED_BUT_FAILING)
	check("SA-002", false)
	check("SA-003", false, v1.Warning_WARNING_NO_TEST)
	check("SA-004", false, v1.Warning_WARNING_NO_TEST)
	check("SA-005", false)
	if c := a.facts["SA-001"].coverage["unit"]; c.Outcome != v1.Outcome_OUTCOME_FAIL || c.Passed != 1 || c.Failed != 1 || c.RunId != 5 {
		t.Errorf("SA-001 unit = %+v", c)
	}
	if c := a.facts["SA-002"].coverage["unit"]; c.Outcome != v1.Outcome_OUTCOME_PASS {
		t.Errorf("SA-002 unit (pass + skip) = %v", c.Outcome)
	}
	if len(a.unknown) != 1 || a.unknown[0].Scenario() != "SA-009" {
		t.Errorf("unknown = %+v", a.unknown)
	}
	counts := a.counts(map[string]string{"smoke": "amber"})
	if counts.Total != 5 || counts.Failing != 1 || counts.ApprovedFailing != 1 || counts.NoTest != 2 {
		t.Errorf("counts = %+v", counts)
	}
	if counts.Tags[0].Tag != "runs" && counts.Tags[0].Tag != "smoke" || len(counts.Tags) != 2 {
		t.Errorf("tags = %+v", counts.Tags)
	}
	for _, tg := range counts.Tags {
		if tg.Tag == "smoke" && (tg.Count != 2 || tg.Failing != 1 || tg.Color != "amber") {
			t.Errorf("smoke = %+v", tg)
		}
	}
	if ids := a.failingIDs([]string{"unit"}); len(ids) != 1 || ids[0] != "SA-001" {
		t.Errorf("failing unit = %v", ids)
	}
	if ids := a.failingIDs([]string{"integration"}); len(ids) != 0 {
		t.Errorf("failing integration = %v", ids)
	}
	cov := a.coverageList("SA-001", true)
	if len(cov) != 4 || cov[2].Outcome != v1.Outcome_OUTCOME_UNSPECIFIED || cov[1].Outcome != v1.Outcome_OUTCOME_PASS {
		t.Errorf("coverage list = %v", cov)
	}
}

func TestFailingSince(t *testing.T) {
	t.Run("SA-013 failing since which run", testFailingSince)
}

func testFailingSince(t *testing.T) {
	h := func(run int64, typ v1.TestType, o v1.Outcome) *v1.HistoryEntry {
		return &v1.HistoryEntry{RunId: run, Type: typ, Outcome: o}
	}
	u, i := v1.TestType_TEST_TYPE_UNIT, v1.TestType_TEST_TYPE_INTEGRATION
	pass, fail := v1.Outcome_OUTCOME_PASS, v1.Outcome_OUTCOME_FAIL
	got := failingSince([]*v1.HistoryEntry{h(9, u, fail), h(9, i, pass), h(8, u, fail), h(7, i, fail), h(6, u, pass), h(5, u, fail)})
	if got != 8 {
		t.Errorf("failingSince = %d, want 8", got)
	}
	if got := failingSince([]*v1.HistoryEntry{h(9, u, pass), h(8, u, fail)}); got != 0 {
		t.Errorf("passing now: %d", got)
	}
}

func TestProjectsAndScenarios(t *testing.T) {
	t.Run("SA-001 add, find and remove a project", testProjectsAndScenarios)
}

func testProjectsAndScenarios(t *testing.T) {
	c := ctx(t)
	_, _, cl := start(t, Config{})
	dir := t.TempDir()
	fixture.Project(t, dir)
	os.WriteFile(filepath.Join(dir, "san_acceptance.yaml"), []byte(`name: Fixture
prefix: SA
urls:
  - http://127.0.0.1:5173/*
tests:
  unit:
    command: go test -json -count=1 ./a/
tags:
  smoke: amber
`), 0o644)

	// Add, twice, and a folder without the file.
	added, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: dir}))
	if err != nil {
		t.Fatal(err)
	}
	p := added.Msg.GetProject()
	pid := p.GetProject().GetId()
	if p.GetScenarios() != 3 || p.GetProject().GetPrefix() != "SA" || p.GetNoTest() != 2 {
		t.Errorf("added = %v", p)
	}
	if _, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: dir})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("second add: %v", err)
	}
	if _, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: t.TempDir()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("add without the file: %v", err)
	}

	// Found by a path inside it; its config view.
	got, err := cl.FindProject(c, filepath.Join(dir, "a"))
	if err != nil || got.GetProject().GetProject().GetId() != pid {
		t.Fatalf("FindProject: %v %v", got, err)
	}
	if cfg := got.GetConfig(); len(cfg.GetTests()) != 1 || cfg.GetTests()[0].GetCommand() != "go test -json -count=1 ./a/" || cfg.GetTagColors()["smoke"] != "amber" || !strings.Contains(cfg.GetText(), "prefix: SA") {
		t.Errorf("config = %v", cfg)
	}
	if _, err := cl.FindProject(c, t.TempDir()); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("FindProject elsewhere: %v", err)
	}

	// URL match and AddUrl.
	m, err := cl.Projects.MatchUrl(c, connect.NewRequest(&v1.MatchUrlRequest{Url: "http://127.0.0.1:5173/workflows"}))
	if err != nil || m.Msg.GetProject().GetProject().GetId() != pid || m.Msg.GetPattern() != "http://127.0.0.1:5173/*" {
		t.Errorf("MatchUrl = %v %v", m, err)
	}
	m, _ = cl.Projects.MatchUrl(c, connect.NewRequest(&v1.MatchUrlRequest{Url: "http://localhost:3000/x"}))
	if m.Msg.GetProject() != nil {
		t.Errorf("matched an unknown URL: %v", m.Msg)
	}
	if _, err := cl.Projects.AddUrl(c, connect.NewRequest(&v1.AddUrlRequest{ProjectId: pid, Pattern: "http://localhost:3000/*"})); err != nil {
		t.Fatal(err)
	}
	m, _ = cl.Projects.MatchUrl(c, connect.NewRequest(&v1.MatchUrlRequest{Url: "http://localhost:3000/x"}))
	if m.Msg.GetProject().GetProject().GetId() != pid {
		t.Errorf("AddUrl did not take: %v", m.Msg)
	}

	// Watch switch.
	w, err := cl.Projects.SetWatch(c, connect.NewRequest(&v1.SetWatchRequest{ProjectId: pid, On: true}))
	if err != nil || !w.Msg.GetProject().GetWatch() {
		t.Errorf("SetWatch = %v %v", w, err)
	}

	// Scenarios: create, update, status, decision.
	cr, err := cl.Scenarios.CreateScenario(c, connect.NewRequest(&v1.CreateScenarioRequest{ProjectId: pid, Title: "Add a project",
		Tags: []string{"projects", "smoke"}, Situation: "A folder", Action: "Press Add", Expected: "It is listed"}))
	if err != nil {
		t.Fatal(err)
	}
	s := cr.Msg.GetScenario()
	if s.GetId() != "SA-004" || s.GetStatus() != v1.ScenarioStatus_SCENARIO_STATUS_PROPOSED || s.GetFile() != "acceptance/SA-004.md" || !strings.HasSuffix(s.GetFilePath(), "/acceptance/SA-004.md") {
		t.Errorf("created = %v", s)
	}
	newTitle := "Add a project by path"
	up, err := cl.Scenarios.UpdateScenario(c, connect.NewRequest(&v1.UpdateScenarioRequest{ProjectId: pid, ScenarioId: "SA-004", Title: &newTitle,
		Tags: &v1.TagList{Tags: []string{"projects"}}, Status: v1.ScenarioStatus_SCENARIO_STATUS_AGREED.Enum(), Note: "Agreed in chat."}))
	if err != nil {
		t.Fatal(err)
	}
	s = up.Msg.GetScenario()
	if s.GetTitle() != newTitle || len(s.GetTags()) != 1 || s.GetStatus() != v1.ScenarioStatus_SCENARIO_STATUS_AGREED || s.GetDecisions()[0].GetNote() != "Agreed in chat." || s.GetSituation() != "A folder" {
		t.Errorf("updated = %v", s)
	}
	if _, err := cl.Scenarios.SetStatus(c, connect.NewRequest(&v1.SetStatusRequest{ProjectId: pid, ScenarioId: "SA-004", Status: v1.ScenarioStatus_SCENARIO_STATUS_AGREED})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("same status: %v", err)
	}
	st, err := cl.Scenarios.SetStatus(c, connect.NewRequest(&v1.SetStatusRequest{ProjectId: pid, ScenarioId: "SA-004", Status: v1.ScenarioStatus_SCENARIO_STATUS_BUILT, Note: "Done."}))
	if err != nil || st.Msg.GetScenario().GetDecisions()[0].GetFrom() != v1.ScenarioStatus_SCENARIO_STATUS_AGREED {
		t.Errorf("SetStatus = %v %v", st, err)
	}
	dec, err := cl.Scenarios.AddDecision(c, connect.NewRequest(&v1.AddDecisionRequest{ProjectId: pid, ScenarioId: "SA-004", Note: "Path is absolute."}))
	if err != nil || len(dec.Msg.GetScenario().GetDecisions()) != 4 {
		t.Errorf("AddDecision = %v %v", dec, err)
	}
	if _, err := cl.Scenarios.GetScenario(c, connect.NewRequest(&v1.GetScenarioRequest{ProjectId: pid, ScenarioId: "SA-404"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("missing scenario: %v", err)
	}
	text, _ := os.ReadFile(filepath.Join(dir, "acceptance", "SA-004.md"))
	for _, want := range []string{"title: Add a project by path", "status: built", "tags: [projects]", "- " + today() + " Path is absolute.\n- " + today() + " agreed → built: Done.\n- " + today() + " proposed → agreed: Agreed in chat.\n- " + today() + " created"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("file lacks %q:\n%s", want, text)
		}
	}

	// Filters.
	list := func(req *v1.ListScenariosRequest) []string {
		t.Helper()
		req.ProjectId = pid
		res, err := cl.Scenarios.ListScenarios(c, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range res.Msg.GetScenarios() {
			ids = append(ids, r.GetId())
		}
		return ids
	}
	for name, tt := range map[string]struct {
		req  *v1.ListScenariosRequest
		want string
	}{
		"all":       {&v1.ListScenariosRequest{}, "SA-001 SA-002 SA-003 SA-004"},
		"status":    {&v1.ListScenariosRequest{Statuses: []v1.ScenarioStatus{v1.ScenarioStatus_SCENARIO_STATUS_BUILT}}, "SA-001 SA-004"},
		"tag":       {&v1.ListScenariosRequest{Tag: "smoke"}, "SA-001 SA-002"},
		"search":    {&v1.ListScenariosRequest{Search: "SLEEPS"}, "SA-003"},
		"warnings":  {&v1.ListScenariosRequest{WarningsOnly: true}, "SA-001 SA-002 SA-004"},
		"untested":  {&v1.ListScenariosRequest{Result: v1.ResultFilter_RESULT_FILTER_NOT_TESTED}, "SA-001 SA-002 SA-003 SA-004"},
		"failing":   {&v1.ListScenariosRequest{Result: v1.ResultFilter_RESULT_FILTER_FAILING}, ""},
		"with unit": {&v1.ListScenariosRequest{Type: v1.TestType_TEST_TYPE_UNIT}, ""},
	} {
		if got := strings.Join(list(tt.req), " "); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}

	// Remove.
	if _, err := cl.Projects.RemoveProject(c, connect.NewRequest(&v1.RemoveProjectRequest{ProjectId: pid})); err != nil {
		t.Fatal(err)
	}
	all, _ := cl.Projects.ListProjects(c, connect.NewRequest(&v1.ListProjectsRequest{}))
	if len(all.Msg.GetProjects()) != 0 {
		t.Errorf("projects after remove = %d", len(all.Msg.GetProjects()))
	}
	if _, err := os.Stat(filepath.Join(dir, "acceptance", "SA-004.md")); err != nil {
		t.Error("remove touched the project's files")
	}
}

func TestSessionsAndScreenshots(t *testing.T) {
	t.Run("SA-014 a test session with marks and screenshots", testSessionsAndScreenshots)
}

func testSessionsAndScreenshots(t *testing.T) {
	c := ctx(t)
	_, hs, cl := start(t, Config{})
	dir := t.TempDir()
	fixture.Project(t, dir)
	added, err := cl.Projects.AddProject(c, connect.NewRequest(&v1.AddProjectRequest{Path: dir}))
	if err != nil {
		t.Fatal(err)
	}
	pid := added.Msg.GetProject().GetProject().GetId()

	// The first mark opens a session.
	rec, err := cl.Sessions.RecordResult(c, connect.NewRequest(&v1.RecordResultRequest{ProjectId: pid, ScenarioId: "SA-001", Outcome: v1.Outcome_OUTCOME_PASS, Note: "looks right"}))
	if err != nil {
		t.Fatal(err)
	}
	sess := rec.Msg.GetSession()
	if sess.GetKind() != v1.RunKind_RUN_KIND_MANUAL || sess.GetState() != v1.RunState_RUN_STATE_RUNNING || sess.GetCounters().GetPassed() != 1 {
		t.Errorf("session = %v", sess)
	}
	// Marking again replaces the mark; another scenario adds one.
	cl.Sessions.RecordResult(c, connect.NewRequest(&v1.RecordResultRequest{ProjectId: pid, ScenarioId: "SA-001", Outcome: v1.Outcome_OUTCOME_FAIL, Note: "button missing"}))
	rec2, err := cl.Sessions.RecordResult(c, connect.NewRequest(&v1.RecordResultRequest{ProjectId: pid, SessionId: sess.GetId(), ScenarioId: "SA-002", Outcome: v1.Outcome_OUTCOME_SKIP}))
	if err != nil {
		t.Fatal(err)
	}
	if c := rec2.Msg.GetSession().GetCounters(); c.GetFailed() != 1 || c.GetSkipped() != 1 || c.GetPassed() != 0 || c.GetDone() != 2 {
		t.Errorf("counters = %v", c)
	}
	if _, err := cl.Sessions.RecordResult(c, connect.NewRequest(&v1.RecordResultRequest{ProjectId: pid, ScenarioId: "SA-001", Outcome: v1.Outcome_OUTCOME_ERROR})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("ERROR mark: %v", err)
	}
	if _, err := cl.Sessions.RecordResult(c, connect.NewRequest(&v1.RecordResultRequest{ProjectId: pid, ScenarioId: "SA-404", Outcome: v1.Outcome_OUTCOME_PASS})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unknown scenario: %v", err)
	}

	// A screenshot on the mark, served read-only.
	png := append([]byte("\x89PNG\r\n\x1a\n"), []byte("not really an image")...)
	if _, err := cl.Sessions.AddScreenshot(c, connect.NewRequest(&v1.AddScreenshotRequest{ResultId: rec.Msg.GetResult().GetId(), Png: []byte("GIF89a")})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("not a PNG: %v", err)
	}
	shot, err := cl.Sessions.AddScreenshot(c, connect.NewRequest(&v1.AddScreenshotRequest{ResultId: rec.Msg.GetResult().GetId(), Png: png}))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(hs.URL + shot.Msg.GetScreenshot().GetUrl())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(data) != string(png) || res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("GET shot: %d %q %q", res.StatusCode, res.Header.Get("Content-Type"), data)
	}
	for _, bad := range []string{"/shots/999.png", "/shots/x.png", "/shots/1.txt"} {
		res, _ := http.Get(hs.URL + bad)
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Errorf("GET %s: %d", bad, res.StatusCode)
		}
	}
	if r, _ := http.Post(hs.URL+shot.Msg.GetScreenshot().GetUrl(), "image/png", strings.NewReader("x")); r.StatusCode == 200 {
		t.Error("POST to a shot succeeded")
	}

	// The scenario shows the manual coverage, the note and the screenshot.
	gs, err := cl.Scenarios.GetScenario(c, connect.NewRequest(&v1.GetScenarioRequest{ProjectId: pid, ScenarioId: "SA-001"}))
	if err != nil {
		t.Fatal(err)
	}
	if m := gs.Msg.GetCoverage()[3]; m.GetType() != v1.TestType_TEST_TYPE_MANUAL || m.GetOutcome() != v1.Outcome_OUTCOME_FAIL {
		t.Errorf("manual coverage = %v", m)
	}
	if len(gs.Msg.GetScreenshots()) != 1 || gs.Msg.GetHistory()[0].GetNote() != "button missing" || gs.Msg.GetLatestFailure().GetNote() != "button missing" {
		t.Errorf("scenario = %v", gs.Msg)
	}
	// The side panel's list with the session's marks.
	ls, err := cl.Scenarios.ListScenarios(c, connect.NewRequest(&v1.ListScenariosRequest{ProjectId: pid, SessionId: sess.GetId(), Result: v1.ResultFilter_RESULT_FILTER_NOT_TESTED}))
	if err != nil {
		t.Fatal(err)
	}
	if len(ls.Msg.GetScenarios()) != 1 || ls.Msg.GetScenarios()[0].GetId() != "SA-003" || ls.Msg.GetCounts().GetMarked() != 2 {
		t.Errorf("not marked = %v", ls.Msg)
	}

	// End: failed (one mark failed); marks after the end are refused.
	end, err := cl.Sessions.EndSession(c, connect.NewRequest(&v1.EndSessionRequest{SessionId: sess.GetId()}))
	if err != nil || end.Msg.GetSession().GetState() != v1.RunState_RUN_STATE_FAILED || end.Msg.GetSession().GetFinishedAt() == nil {
		t.Errorf("end = %v %v", end, err)
	}
	if _, err := cl.Sessions.RecordResult(c, connect.NewRequest(&v1.RecordResultRequest{ProjectId: pid, SessionId: sess.GetId(), ScenarioId: "SA-003", Outcome: v1.Outcome_OUTCOME_PASS})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("mark after end: %v", err)
	}
	// The next mark opens a new session.
	rec3, _ := cl.Sessions.RecordResult(c, connect.NewRequest(&v1.RecordResultRequest{ProjectId: pid, ScenarioId: "SA-003", Outcome: v1.Outcome_OUTCOME_PASS}))
	if rec3.Msg.GetSession().GetId() == sess.GetId() {
		t.Error("a mark after the end reused the ended session")
	}
	sum, _ := cl.FindProject(c, dir)
	if sum.GetProject().GetActiveSession().GetId() != rec3.Msg.GetSession().GetId() {
		t.Errorf("active session = %v", sum.GetProject().GetActiveSession())
	}
	if m := sum.GetProject().GetTypes()[3]; m.GetLastRunId() != rec3.Msg.GetSession().GetId() || m.GetPassed() != 1 {
		t.Errorf("manual summary = %v", m)
	}
}

func TestWatchReadyAndHeartbeat(t *testing.T) {
	t.Run("SA-010 the change feed starts with Ready and keeps a heartbeat", testWatchReadyAndHeartbeat)
}

func testWatchReadyAndHeartbeat(t *testing.T) {
	c := ctx(t)
	srv, _, cl := start(t, Config{Heartbeat: 50 * time.Millisecond, Version: "test-1"})
	stream, err := cl.Events.Watch(c, connect.NewRequest(&v1.WatchRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() || stream.Msg().GetReady().GetServerVersion() != "test-1" {
		t.Fatalf("first message = %v %v", stream.Msg(), stream.Err())
	}
	if !stream.Receive() || stream.Msg().GetHeartbeat() == nil {
		t.Fatalf("second message = %v %v", stream.Msg(), stream.Err())
	}
	srv.ScenariosChanged(42, []string{"SA-001"})
	for stream.Receive() {
		if e := stream.Msg().GetScenarioChanged(); e != nil {
			if e.GetProjectId() != 42 || e.GetScenarioIds()[0] != "SA-001" {
				t.Errorf("event = %v", e)
			}
			break
		}
	}
	// Closing the server ends the stream.
	done := make(chan struct{})
	go func() {
		for stream.Receive() {
		}
		close(done)
	}()
	srv.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("the stream did not end when the server closed")
	}
}
