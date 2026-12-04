package server

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/runner"
	"github.com/wargasipil/san_acceptance/internal/scenario"
	"github.com/wargasipil/san_acceptance/internal/store"
)

type scenarioService struct{ s *Server }

// relFile is a scenario file's path relative to the project folder.
func relFile(pr *project, file string) string {
	if rel, err := filepath.Rel(pr.dir, file); err == nil {
		return filepath.ToSlash(rel)
	}
	return slash(file)
}

func (s *Server) scenarioMsg(ctx context.Context, pr *project, sc *scenario.Scenario, changed map[string]bool) *v1.Scenario {
	if changed == nil {
		changed = runner.Changed(ctx, pr.dir, pr.cfg.Scenarios)
	}
	m := &v1.Scenario{
		Id: sc.ID, Title: sc.Title, Status: StatusOf(sc.Status), Tags: sc.Tags, Situation: sc.Situation, Action: sc.Action,
		Expected: sc.Expected, File: relFile(pr, sc.File), FilePath: slash(sc.File), Uncommitted: changed[pathKey(sc.File)],
	}
	for _, d := range sc.Decisions {
		m.Decisions = append(m.Decisions, decisionMsg(d))
	}
	return m
}

func (h *scenarioService) ListScenarios(ctx context.Context, req *connect.Request[v1.ListScenariosRequest]) (*connect.Response[v1.ListScenariosResponse], error) {
	s := h.s
	q := req.Msg
	pr, err := s.loadProject(q.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := pr.needConfig(); err != nil {
		return nil, err
	}
	a, problems, err := s.analyzeProject(pr)
	if err != nil {
		return nil, storeErr(err)
	}
	marks := map[string]v1.Outcome{}
	if q.GetSessionId() != 0 {
		results, err := s.store.Results(q.GetSessionId())
		if err != nil {
			return nil, storeErr(err)
		}
		for _, r := range results {
			if r.Type == config.Manual {
				marks[r.Scenario()] = OutcomeOf(r.Outcome)
			}
		}
	}
	changed := runner.Changed(ctx, pr.dir, pr.cfg.Scenarios)
	typ := TypeName(q.GetType())
	search := strings.Fields(strings.ToLower(q.GetSearch()))
	out := &v1.ListScenariosResponse{Counts: a.counts(pr.cfg.Tags), UnknownTests: a.unknownTests()}
	out.Counts.Marked = int32(len(marks))
	for _, p := range problems {
		out.Problems = append(out.Problems, p.Error())
	}
	for _, sc := range a.scenarios {
		f := a.facts[sc.ID]
		if len(q.GetStatuses()) > 0 && !slices.Contains(q.GetStatuses(), StatusOf(sc.Status)) {
			continue
		}
		if q.GetTag() != "" && !slices.Contains(sc.Tags, q.GetTag()) {
			continue
		}
		if typ != "" && f.coverage[typ] == nil {
			continue
		}
		if q.GetWarningsOnly() && len(f.warnings) == 0 {
			continue
		}
		if !matchResult(q.GetResult(), f, typ, q.GetSessionId() != 0, marks[sc.ID]) {
			continue
		}
		if len(search) > 0 && !matchSearch(sc, search) {
			continue
		}
		out.Scenarios = append(out.Scenarios, &v1.ScenarioRow{
			Id: sc.ID, Title: sc.Title, Status: StatusOf(sc.Status), Tags: sc.Tags, Coverage: a.coverageList(sc.ID, false),
			Warnings: f.warnings, File: relFile(pr, sc.File), Uncommitted: changed[pathKey(sc.File)], SessionOutcome: marks[sc.ID],
			Situation: sc.Situation, Action: sc.Action, Expected: sc.Expected,
		})
	}
	return connect.NewResponse(out), nil
}

// matchResult applies the Result filter, over one type when typ is set.
func matchResult(filter v1.ResultFilter, f *facts, typ string, session bool, mark v1.Outcome) bool {
	if filter == v1.ResultFilter_RESULT_FILTER_UNSPECIFIED {
		return true
	}
	if session && filter == v1.ResultFilter_RESULT_FILTER_NOT_TESTED {
		return mark == v1.Outcome_OUTCOME_UNSPECIFIED
	}
	var failing, any bool
	for t, c := range f.coverage {
		if typ != "" && t != typ {
			continue
		}
		any = true
		if c.Outcome == v1.Outcome_OUTCOME_FAIL {
			failing = true
		}
	}
	switch filter {
	case v1.ResultFilter_RESULT_FILTER_PASSING:
		return any && !failing
	case v1.ResultFilter_RESULT_FILTER_FAILING:
		return failing
	case v1.ResultFilter_RESULT_FILTER_NOT_TESTED:
		return !any
	}
	return true
}

func matchSearch(sc *scenario.Scenario, words []string) bool {
	text := strings.ToLower(strings.Join([]string{sc.ID, sc.Title, strings.Join(sc.Tags, " "), sc.Situation, sc.Action, sc.Expected}, "\n"))
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

func (h *scenarioService) GetScenario(ctx context.Context, req *connect.Request[v1.GetScenarioRequest]) (*connect.Response[v1.GetScenarioResponse], error) {
	s := h.s
	pr, sc, err := s.findScenario(req.Msg.GetProjectId(), req.Msg.GetScenarioId())
	if err != nil {
		return nil, err
	}
	a, _, err := s.analyzeProject(pr)
	if err != nil {
		return nil, storeErr(err)
	}
	out := &v1.GetScenarioResponse{Scenario: s.scenarioMsg(ctx, pr, sc, nil)}
	if f := a.facts[sc.ID]; f != nil {
		out.Coverage = a.coverageList(sc.ID, true)
		out.Warnings = f.warnings
	}
	rows, err := s.store.ScenarioResults(pr.p.ID, sc.ID, 1000)
	if err != nil {
		return nil, storeErr(err)
	}
	// Tests: the newest result of each test.
	seen := map[string]bool{}
	for _, r := range rows {
		k := r.Type + "\x00" + r.Package + "\x00" + r.TestName
		if seen[k] {
			continue
		}
		seen[k] = true
		out.Tests = append(out.Tests, &v1.TestInfo{Type: TypeOf(r.Type), PackageName: r.Package, TestName: r.TestName,
			Outcome: OutcomeOf(r.Outcome), RunId: r.RunID, At: ts(r.CreatedAt), DurationMs: r.DurationMS, Note: r.Note})
	}
	slices.SortStableFunc(out.Tests, func(x, y *v1.TestInfo) int { return int(x.Type) - int(y.Type) })
	// History: one entry per run and type, newest first.
	type hk struct {
		run int64
		typ string
	}
	groups := map[hk][]store.ResultRow{}
	var order []hk
	for _, r := range rows {
		k := hk{r.RunID, r.Type}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
	}
	for _, k := range order {
		if len(out.History) == 50 {
			break
		}
		g := groups[k]
		agg := aggregate(k.typ, g)
		var notes []string
		for _, r := range g {
			if r.Note != "" {
				notes = append(notes, r.Note)
			}
		}
		out.History = append(out.History, &v1.HistoryEntry{RunId: k.run, Kind: kindOf(g[0].RunKind), Type: TypeOf(k.typ), Outcome: agg.Outcome,
			At: ts(g[0].CreatedAt), Commit: g[0].RunCommit, Dirty: g[0].RunDirty, Note: strings.Join(notes, "; ")})
	}
	// The newest failure among its latest results, and since when it fails.
	if f := a.facts[sc.ID]; f != nil && f.failing {
		for _, r := range rows {
			c := f.coverage[r.Type]
			if c != nil && c.Outcome == v1.Outcome_OUTCOME_FAIL && r.RunID == c.RunId && (r.Outcome == store.Fail || r.Outcome == store.Error) {
				res := r.Result
				out.LatestFailure = resultMsg(&res, nil)
				break
			}
		}
		out.FailingSinceRunId = failingSince(out.History)
	}
	shots, err := s.store.ScenarioShots(pr.p.ID, sc.ID)
	if err != nil {
		return nil, storeErr(err)
	}
	for _, sh := range shots {
		out.Screenshots = append(out.Screenshots, shotMsg(sh))
	}
	return connect.NewResponse(out), nil
}

// failingSince finds the oldest run of the current failing streak of each
// failing type (history is newest first) and returns the earliest.
func failingSince(history []*v1.HistoryEntry) int64 {
	var since int64
	open := map[v1.TestType]bool{} // the type is still in its newest failing streak
	seen := map[v1.TestType]bool{}
	for _, h := range history {
		fail := h.Outcome == v1.Outcome_OUTCOME_FAIL
		if !seen[h.Type] {
			seen[h.Type] = true
			open[h.Type] = fail
		} else if !fail {
			open[h.Type] = false
		}
		if open[h.Type] && (since == 0 || h.RunId < since) {
			since = h.RunId
		}
	}
	return since
}

// findScenario loads a project and one of its scenarios.
func (s *Server) findScenario(projectID int64, id string) (*project, *scenario.Scenario, error) {
	pr, err := s.loadProject(projectID)
	if err != nil {
		return nil, nil, err
	}
	if err := pr.needConfig(); err != nil {
		return nil, nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, nil, invalid("the scenario id is empty")
	}
	sc, err := scenario.Find(pr.scenarioDir(), id)
	if errors.Is(err, scenario.ErrNotFound) {
		return nil, nil, connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeInternal, err)
	}
	return pr, sc, nil
}

func (s *Server) scenarioSaved(ctx context.Context, pr *project, sc *scenario.Scenario) *v1.Scenario {
	s.ScenariosChanged(pr.p.ID, []string{sc.ID})
	return s.scenarioMsg(ctx, pr, sc, nil)
}

func (h *scenarioService) CreateScenario(ctx context.Context, req *connect.Request[v1.CreateScenarioRequest]) (*connect.Response[v1.CreateScenarioResponse], error) {
	s := h.s
	q := req.Msg
	pr, err := s.loadProject(q.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := pr.needConfig(); err != nil {
		return nil, err
	}
	status := StatusName(q.GetStatus())
	s.fileMu.Lock()
	sc, err := scenario.Create(pr.scenarioDir(), pr.cfg.Prefix, scenario.New{
		Title: q.GetTitle(), Tags: q.GetTags(), Situation: q.GetSituation(), Action: q.GetAction(), Expected: q.GetExpected(), Status: status,
	}, today())
	s.fileMu.Unlock()
	if err != nil {
		return nil, invalid("%v", err)
	}
	s.log.Info("scenario created", "project", pr.p.ID, "id", sc.ID)
	return connect.NewResponse(&v1.CreateScenarioResponse{Scenario: s.scenarioSaved(ctx, pr, sc)}), nil
}

// editScenario reads a scenario, lets edit change it, and saves it, all
// under the file lock.
func (s *Server) editScenario(ctx context.Context, projectID int64, id string, edit func(sc *scenario.Scenario) error) (*v1.Scenario, error) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	pr, sc, err := s.findScenario(projectID, id)
	if err != nil {
		return nil, err
	}
	if err := edit(sc); err != nil {
		return nil, err
	}
	if err := sc.Save(); err != nil {
		return nil, invalid("%v", err)
	}
	return s.scenarioSaved(ctx, pr, sc), nil
}

func (h *scenarioService) UpdateScenario(ctx context.Context, req *connect.Request[v1.UpdateScenarioRequest]) (*connect.Response[v1.UpdateScenarioResponse], error) {
	q := req.Msg
	m, err := h.s.editScenario(ctx, q.GetProjectId(), q.GetScenarioId(), func(sc *scenario.Scenario) error {
		if q.Title != nil {
			if strings.TrimSpace(q.GetTitle()) == "" {
				return invalid("the title is empty")
			}
			sc.Title = strings.TrimSpace(q.GetTitle())
		}
		if q.GetTags() != nil {
			sc.Tags = scenario.CleanTags(q.GetTags().GetTags())
		}
		if q.Situation != nil {
			sc.Situation = strings.TrimSpace(q.GetSituation())
		}
		if q.Action != nil {
			sc.Action = strings.TrimSpace(q.GetAction())
		}
		if q.Expected != nil {
			sc.Expected = strings.TrimSpace(q.GetExpected())
		}
		if q.Status != nil {
			if _, err := sc.SetStatus(StatusName(q.GetStatus()), q.GetNote(), today()); err != nil {
				return invalid("%v", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.UpdateScenarioResponse{Scenario: m}), nil
}

func (h *scenarioService) SetStatus(ctx context.Context, req *connect.Request[v1.SetStatusRequest]) (*connect.Response[v1.SetStatusResponse], error) {
	q := req.Msg
	m, err := h.s.editScenario(ctx, q.GetProjectId(), q.GetScenarioId(), func(sc *scenario.Scenario) error {
		changed, err := sc.SetStatus(StatusName(q.GetStatus()), q.GetNote(), today())
		if err != nil {
			return invalid("%v", err)
		}
		if !changed {
			return invalid("%s is already %s", sc.ID, sc.Status)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.SetStatusResponse{Scenario: m}), nil
}

func (h *scenarioService) AddDecision(ctx context.Context, req *connect.Request[v1.AddDecisionRequest]) (*connect.Response[v1.AddDecisionResponse], error) {
	q := req.Msg
	m, err := h.s.editScenario(ctx, q.GetProjectId(), q.GetScenarioId(), func(sc *scenario.Scenario) error {
		if err := sc.AddDecision(q.GetNote(), today()); err != nil {
			return invalid("%v", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.AddDecisionResponse{Scenario: m}), nil
}
