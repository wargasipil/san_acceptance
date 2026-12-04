package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/scenario"
	"github.com/wargasipil/san_acceptance/internal/store"
)

// ---- enums ------------------------------------------------------------------

var typeNames = map[string]v1.TestType{
	config.Unit:        v1.TestType_TEST_TYPE_UNIT,
	config.Integration: v1.TestType_TEST_TYPE_INTEGRATION,
	config.E2E:         v1.TestType_TEST_TYPE_E2E,
	config.Manual:      v1.TestType_TEST_TYPE_MANUAL,
}

// allTypes are the four types in display order.
var allTypes = []string{config.Unit, config.Integration, config.E2E, config.Manual}

// TypeOf converts a type name to its enum.
func TypeOf(name string) v1.TestType { return typeNames[name] }

// TypeName converts a type enum to its name ("" for UNSPECIFIED).
func TypeName(t v1.TestType) string {
	for k, v := range typeNames {
		if v == t {
			return k
		}
	}
	return ""
}

var statusNames = map[string]v1.ScenarioStatus{
	scenario.Proposed: v1.ScenarioStatus_SCENARIO_STATUS_PROPOSED,
	scenario.Agreed:   v1.ScenarioStatus_SCENARIO_STATUS_AGREED,
	scenario.Built:    v1.ScenarioStatus_SCENARIO_STATUS_BUILT,
	scenario.Approved: v1.ScenarioStatus_SCENARIO_STATUS_APPROVED,
	scenario.Rejected: v1.ScenarioStatus_SCENARIO_STATUS_REJECTED,
}

// StatusOf converts a status name to its enum.
func StatusOf(name string) v1.ScenarioStatus { return statusNames[name] }

// StatusName converts a status enum to its name.
func StatusName(s v1.ScenarioStatus) string {
	for k, v := range statusNames {
		if v == s {
			return k
		}
	}
	return ""
}

var outcomeNames = map[string]v1.Outcome{
	store.Pass:  v1.Outcome_OUTCOME_PASS,
	store.Fail:  v1.Outcome_OUTCOME_FAIL,
	store.Skip:  v1.Outcome_OUTCOME_SKIP,
	store.Error: v1.Outcome_OUTCOME_ERROR,
}

// OutcomeOf converts an outcome name to its enum.
func OutcomeOf(name string) v1.Outcome { return outcomeNames[name] }

func outcomeName(o v1.Outcome) string {
	for k, v := range outcomeNames {
		if v == o {
			return k
		}
	}
	return ""
}

var stateNames = map[string]v1.RunState{
	store.StateRunning: v1.RunState_RUN_STATE_RUNNING,
	store.StatePassed:  v1.RunState_RUN_STATE_PASSED,
	store.StateFailed:  v1.RunState_RUN_STATE_FAILED,
	store.StateStopped: v1.RunState_RUN_STATE_STOPPED,
	store.StateError:   v1.RunState_RUN_STATE_ERROR,
}

var triggerNames = map[string]v1.Trigger{
	"page":       v1.Trigger_TRIGGER_PAGE,
	"cli":        v1.Trigger_TRIGGER_CLI,
	"mcp":        v1.Trigger_TRIGGER_MCP,
	"watch":      v1.Trigger_TRIGGER_WATCH,
	"side panel": v1.Trigger_TRIGGER_SIDE_PANEL,
}

func triggerName(t v1.Trigger) string {
	for k, v := range triggerNames {
		if v == t {
			return k
		}
	}
	return ""
}

func kindOf(kind string) v1.RunKind {
	switch kind {
	case store.KindAutomated:
		return v1.RunKind_RUN_KIND_AUTOMATED
	case store.KindManual:
		return v1.RunKind_RUN_KIND_MANUAL
	}
	return v1.RunKind_RUN_KIND_UNSPECIFIED
}

func ts(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func tsp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// ---- messages ---------------------------------------------------------------

// selection is a run's Selection as stored (JSON in runs.selection).
type selection struct {
	Tag         string   `json:"tag,omitempty"`
	ScenarioIDs []string `json:"ids,omitempty"`
	OnlyFailing bool     `json:"failing,omitempty"`
}

func (s selection) empty() bool { return s.Tag == "" && len(s.ScenarioIDs) == 0 && !s.OnlyFailing }

func (s selection) encode() string {
	if s.empty() {
		return ""
	}
	b, _ := json.Marshal(s)
	return string(b)
}

func decodeSelection(text string) selection {
	var s selection
	if text != "" {
		json.Unmarshal([]byte(text), &s)
	}
	return s
}

func projectMsg(p *store.Project, cfgErr error) *v1.Project {
	m := &v1.Project{Id: p.ID, Path: p.Path, Name: p.Name, Prefix: p.Prefix, Watch: p.Watch, AddedAt: ts(p.AddedAt)}
	if cfgErr != nil {
		m.ConfigError = cfgErr.Error()
	}
	return m
}

func runMsg(r *store.Run) *v1.Run {
	m := &v1.Run{
		Id: r.ID, ProjectId: r.ProjectID, Kind: kindOf(r.Kind), Trigger: triggerNames[r.Trigger],
		Commit: r.Commit, Dirty: r.Dirty, StartedAt: ts(r.StartedAt), FinishedAt: tsp(r.FinishedAt),
		State: stateNames[r.State], Message: r.Message,
		Counters: &v1.Counters{Running: int32(r.Running), Passed: int32(r.Passed), Failed: int32(r.Failed), Skipped: int32(r.Skipped),
			Pending: int32(r.Pending), Done: int32(r.Done), Total: int32(r.Done + r.Running + r.Pending)},
	}
	for _, t := range r.TypeList() {
		m.Types = append(m.Types, TypeOf(t))
	}
	if sel := decodeSelection(r.Selection); !sel.empty() {
		m.Selection = &v1.Selection{Tag: sel.Tag, ScenarioIds: sel.ScenarioIDs, OnlyFailing: sel.OnlyFailing}
	}
	return m
}

func shotURL(id int64) string { return fmt.Sprintf("/shots/%d.png", id) }

func shotMsg(sh store.Shot) *v1.Screenshot {
	return &v1.Screenshot{Id: sh.ID, ResultId: sh.ResultID, Url: shotURL(sh.ID), CreatedAt: ts(sh.CreatedAt)}
}

func resultMsg(r *store.Result, shots []store.Shot) *v1.Result {
	m := &v1.Result{
		Id: r.ID, RunId: r.RunID, Type: TypeOf(r.Type), PackageName: r.Package, TestName: r.TestName,
		ScenarioId: r.Scenario(), Outcome: OutcomeOf(r.Outcome), DurationMs: r.DurationMS, Output: r.Output,
		Note: r.Note, CreatedAt: ts(r.CreatedAt),
	}
	for _, sh := range shots {
		m.Screenshots = append(m.Screenshots, shotMsg(sh))
	}
	return m
}

func decisionMsg(d scenario.Decision) *v1.Decision {
	return &v1.Decision{Date: d.Date, From: StatusOf(d.From), To: StatusOf(d.To), Note: d.Note, Text: d.Text}
}

func configMsg(dir string, c *config.Config, text string) *v1.ProjectConfig {
	m := &v1.ProjectConfig{
		File: slash(dir) + "/" + config.FileName, Name: c.Name, Prefix: c.Prefix, Scenarios: c.Scenarios,
		ScenariosPath: slash(c.ScenarioDir(dir)), Urls: c.URLs, WatchIgnore: c.Watch.Ignore, TagColors: c.Tags, Text: text,
	}
	for _, t := range c.Configured() {
		tc := c.Tests[t]
		m.Tests = append(m.Tests, &v1.TestCommand{Type: TypeOf(t), Command: tc.Command})
	}
	for _, t := range c.Watch.Types {
		m.WatchTypes = append(m.WatchTypes, TypeOf(t))
	}
	return m
}

func slash(p string) string { return strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/") }
