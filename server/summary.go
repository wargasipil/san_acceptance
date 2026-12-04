package server

import (
	"slices"
	"sort"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/scenario"
	"github.com/wargasipil/san_acceptance/internal/store"
)

// facts are a scenario's results and warnings, joined from its file and
// the latest results.
type facts struct {
	// coverage by type name: the latest result of that type.
	coverage map[string]*v1.TypeResult
	failing  bool
	warnings []v1.Warning
}

// analysis joins a project's scenarios with its latest results.
type analysis struct {
	scenarios []*scenario.Scenario
	byID      map[string]*scenario.Scenario
	facts     map[string]*facts
	// unknown are latest results whose ID has no scenario file.
	unknown []store.ResultRow
}

// aggregate folds results of one type in one run into a TypeResult: failed
// if any failed (or errored), passed if any passed, else skipped.
func aggregate(typ string, rows []store.ResultRow) *v1.TypeResult {
	tr := &v1.TypeResult{Type: TypeOf(typ)}
	for _, r := range rows {
		switch r.Outcome {
		case store.Pass:
			tr.Passed++
		case store.Skip:
			tr.Skipped++
		default:
			tr.Failed++
		}
		if r.RunID >= tr.RunId {
			tr.RunId = r.RunID
			tr.At = ts(r.CreatedAt)
			tr.Commit = r.RunCommit
		}
	}
	switch {
	case tr.Failed > 0:
		tr.Outcome = v1.Outcome_OUTCOME_FAIL
	case tr.Passed > 0:
		tr.Outcome = v1.Outcome_OUTCOME_PASS
	case tr.Skipped > 0:
		tr.Outcome = v1.Outcome_OUTCOME_SKIP
	}
	return tr
}

func analyze(scens []*scenario.Scenario, latest []store.ResultRow) *analysis {
	a := &analysis{scenarios: scens, byID: map[string]*scenario.Scenario{}, facts: map[string]*facts{}}
	for _, s := range scens {
		a.byID[s.ID] = s
		a.facts[s.ID] = &facts{coverage: map[string]*v1.TypeResult{}}
	}
	groups := map[[2]string][]store.ResultRow{}
	for _, r := range latest {
		id := r.Scenario()
		if a.byID[id] == nil {
			a.unknown = append(a.unknown, r)
			continue
		}
		k := [2]string{id, r.Type}
		groups[k] = append(groups[k], r)
	}
	for k, rows := range groups {
		a.facts[k[0]].coverage[k[1]] = aggregate(k[1], rows)
	}
	for _, s := range scens {
		f := a.facts[s.ID]
		automated := false
		for typ, c := range f.coverage {
			if c.Outcome == v1.Outcome_OUTCOME_FAIL {
				f.failing = true
			}
			if typ != config.Manual {
				automated = true
			}
		}
		switch {
		case f.failing && s.Status == scenario.Approved:
			f.warnings = append(f.warnings, v1.Warning_WARNING_APPROVED_BUT_FAILING)
		case f.failing:
			f.warnings = append(f.warnings, v1.Warning_WARNING_FAILING)
		}
		if !automated && (s.Status == scenario.Built || s.Status == scenario.Approved) {
			f.warnings = append(f.warnings, v1.Warning_WARNING_NO_TEST)
		}
	}
	return a
}

// coverageList returns a scenario's coverage in type order; with all, one
// entry per type even without a result.
func (a *analysis) coverageList(id string, all bool) []*v1.TypeResult {
	f := a.facts[id]
	var out []*v1.TypeResult
	for _, t := range allTypes {
		if c := f.coverage[t]; c != nil {
			out = append(out, c)
		} else if all {
			out = append(out, &v1.TypeResult{Type: TypeOf(t)})
		}
	}
	return out
}

// counts are the project's scenario counts.
func (a *analysis) counts(tagColors map[string]string) *v1.ScenarioCounts {
	c := &v1.ScenarioCounts{Total: int32(len(a.scenarios))}
	statuses := map[string]int32{}
	type tagN struct{ n, failing int32 }
	tags := map[string]*tagN{}
	for _, s := range a.scenarios {
		statuses[s.Status]++
		f := a.facts[s.ID]
		if f.failing {
			c.Failing++
			if s.Status == scenario.Approved {
				c.ApprovedFailing++
			}
		}
		if slices.Contains(f.warnings, v1.Warning_WARNING_NO_TEST) {
			c.NoTest++
		}
		for _, t := range s.Tags {
			if tags[t] == nil {
				tags[t] = &tagN{}
			}
			tags[t].n++
			if f.failing {
				tags[t].failing++
			}
		}
	}
	for _, st := range scenario.Statuses {
		if n := statuses[st]; n > 0 {
			c.Statuses = append(c.Statuses, &v1.StatusCount{Status: StatusOf(st), Count: n})
		}
	}
	names := make([]string, 0, len(tags))
	for t := range tags {
		names = append(names, t)
	}
	// Most used first, then by name.
	sort.Slice(names, func(i, j int) bool {
		if tags[names[i]].n != tags[names[j]].n {
			return tags[names[i]].n > tags[names[j]].n
		}
		return names[i] < names[j]
	})
	for _, t := range names {
		c.Tags = append(c.Tags, &v1.TagCount{Tag: t, Count: tags[t].n, Failing: tags[t].failing, Color: tagColors[t]})
	}
	return c
}

// unknownTests lists the tests named with an ID that has no scenario.
func (a *analysis) unknownTests() []*v1.UnknownTest {
	var out []*v1.UnknownTest
	for _, r := range a.unknown {
		out = append(out, &v1.UnknownTest{ScenarioId: r.Scenario(), Type: TypeOf(r.Type), TestName: r.TestName, PackageName: r.Package, RunId: r.RunID})
	}
	return out
}

// failingIDs lists the scenarios whose latest result of one of these types
// failed.
func (a *analysis) failingIDs(types []string) []string {
	var out []string
	for _, s := range a.scenarios {
		for _, t := range types {
			if c := a.facts[s.ID].coverage[t]; c != nil && c.Outcome == v1.Outcome_OUTCOME_FAIL {
				out = append(out, s.ID)
				break
			}
		}
	}
	return out
}

// analyzeProject reads a project's scenarios and latest results.
func (s *Server) analyzeProject(pr *project) (*analysis, []scenario.Problem, error) {
	scens, problems, err := scenario.List(pr.scenarioDir())
	if err != nil {
		return nil, nil, err
	}
	latest, err := s.store.LatestScenarioResults(pr.p.ID)
	if err != nil {
		return nil, nil, err
	}
	return analyze(scens, latest), problems, nil
}

// summary builds a project's card: counts, last run per type, tags, the
// run and session going.
func (s *Server) summary(pr *project) (*v1.ProjectSummary, error) {
	sum := &v1.ProjectSummary{Project: projectMsg(pr.p, pr.cfgErr)}
	watchTypes := []string{config.Unit}
	if pr.cfg != nil && len(pr.cfg.Watch.Types) > 0 {
		watchTypes = pr.cfg.Watch.Types
	}
	for _, t := range watchTypes {
		sum.WatchTypes = append(sum.WatchTypes, TypeOf(t))
	}
	if active := s.runs.activeRun(pr.p.ID); active != nil {
		sum.ActiveRun = active
	}
	if sess, err := s.store.OpenSession(pr.p.ID); err == nil && sess != nil {
		sum.ActiveSession = runMsg(sess)
	}
	var a *analysis
	if pr.cfg != nil {
		var err error
		a, _, err = s.analyzeProject(pr)
		if err != nil {
			return nil, err
		}
		c := a.counts(pr.cfg.Tags)
		sum.Scenarios, sum.Statuses, sum.Failing, sum.ApprovedFailing, sum.NoTest, sum.Tags = c.Total, c.Statuses, c.Failing, c.ApprovedFailing, c.NoTest, c.Tags
		seen := map[string]bool{}
		for _, r := range a.unknown {
			seen[r.Type+"\x00"+r.Package+"\x00"+r.TestName] = true
		}
		sum.UnknownTests = int32(len(seen))
	}
	for _, t := range allTypes {
		ts, err := s.typeSummary(pr, a, t)
		if err != nil {
			return nil, err
		}
		sum.Types = append(sum.Types, ts)
	}
	return sum, nil
}

func (s *Server) typeSummary(pr *project, a *analysis, typ string) (*v1.TypeSummary, error) {
	out := &v1.TypeSummary{Type: TypeOf(typ), Configured: typ == config.Manual}
	if pr.cfg != nil {
		if _, ok := pr.cfg.Tests[typ]; ok {
			out.Configured = true
		}
	}
	var run *store.Run
	var err error
	if typ == config.Manual {
		run, err = s.store.LastSession(pr.p.ID)
	} else {
		run, err = s.store.LastRunWithType(pr.p.ID, typ, false)
	}
	if err != nil {
		return nil, err
	}
	if run != nil {
		out.LastRunId, out.LastRunAt, out.Commit, out.Dirty, out.LastRunState = run.ID, ts(run.StartedAt), run.Commit, run.Dirty, stateNames[run.State]
		if run.FinishedAt != nil {
			out.LastRunAt = ts(*run.FinishedAt)
		}
		counts, err := s.store.TypeCounts(run.ID, typ)
		if err != nil {
			return nil, err
		}
		out.Passed = int32(counts[store.Pass])
		out.Failed = int32(counts[store.Fail] + counts[store.Error])
		out.Skipped = int32(counts[store.Skip])
		out.Tests = out.Passed + out.Failed + out.Skipped
	}
	if a != nil {
		for _, f := range a.facts {
			if f.coverage[typ] != nil {
				out.Scenarios++
			}
		}
	}
	return out, nil
}
