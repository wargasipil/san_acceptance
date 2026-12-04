package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ---- tool definitions -------------------------------------------------------------

func schema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func intg(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
func flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
func strs(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}
func enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "enum": vals, "description": desc}
}
func enums(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": vals}, "description": desc}
}

var (
	statuses    = []string{"proposed", "agreed", "built", "approved", "rejected"}
	runTypes    = []string{"unit", "integration", "e2e"}
	projectProp = map[string]any{"type": []string{"string", "integer"},
		"description": "The project: its ID, prefix (SA), name or folder. Left out: the project holding the folder the agent works in, or the only project"}
	idProp = str("The scenario's ID, e.g. SA-004")
)

// toolDef is a tool with its input schema; Call checks arguments against
// the schema's property names.
type toolDef struct {
	name, title, desc string
	props             map[string]any
	required          []string
	readOnly          bool
}

var tools = []toolDef{
	{name: "list_projects", title: "List projects", readOnly: true,
		desc:  "The projects added to the san_acceptance server, with their scenario counts, failing count, Watch switch and last run per test type.",
		props: map[string]any{}},
	{name: "project_status", title: "Project status", readOnly: true,
		desc:  "One project's summary: scenarios per status, warnings (failing, approved but failing, no test, tests without a scenario), the last run of each test type, tags, the run going, and its san_acceptance.yaml settings (test commands, Watch).",
		props: map[string]any{"project": projectProp}},
	{name: "list_scenarios", title: "List scenarios", readOnly: true,
		desc: "A project's scenarios: ID, status, coverage per test type (U I E M: + passed, x failed, s skipped, - none), title, tags and warnings, with counts. Filters narrow the list together.",
		props: map[string]any{
			"project":       projectProp,
			"statuses":      enums("Only these statuses", statuses...),
			"tag":           str("Only scenarios with this tag"),
			"failing":       flag("Only scenarios whose latest result of some type failed"),
			"type":          enum("Only scenarios with a result of this type", "unit", "integration", "e2e", "manual"),
			"warnings_only": flag("Only scenarios with a warning"),
			"search":        str("Words to find in the ID, title, tags or text"),
		}},
	{name: "get_scenario", title: "Read a scenario", readOnly: true,
		desc:     "One scenario in full: situation, action, expected result, status, tags, coverage per type, its tests with their latest results, the latest failure's output, recent history and the decision log.",
		props:    map[string]any{"project": projectProp, "id": idProp},
		required: []string{"id"}},
	{name: "create_scenario", title: "Create a scenario",
		desc: "Write a new scenario file with the next free ID (status proposed unless given). Returns its ID and file.",
		props: map[string]any{
			"project":   projectProp,
			"title":     str("What the scenario is, in a few words"),
			"tags":      strs("Tags"),
			"situation": str("The situation before the action"),
			"action":    str("What the user does"),
			"expected":  str("The expected result"),
			"status":    enum("Default proposed", statuses...),
		},
		required: []string{"title"}},
	{name: "update_scenario", title: "Edit a scenario",
		desc: "Change the fields that are given (the others stay). tags replaces every tag ([] removes them). A status change goes into the decision log with the note.",
		props: map[string]any{
			"project":   projectProp,
			"id":        idProp,
			"title":     str("New title"),
			"tags":      strs("The new tags (replace the old ones)"),
			"situation": str("New situation"),
			"action":    str("New action"),
			"expected":  str("New expected result"),
			"status":    enum("New status", statuses...),
			"note":      str("Why, for the decision log (with a status change)"),
		},
		required: []string{"id"}},
	{name: "set_status", title: "Set a scenario's status",
		desc: "Change a scenario's status; the change and the note go into its decision log (\"2026-12-04 agreed → built: <note>\"). Set built once the scenario's tests pass.",
		props: map[string]any{
			"project": projectProp,
			"id":      idProp,
			"status":  enum("The new status", statuses...),
			"note":    str("Why (a short sentence)"),
		},
		required: []string{"id", "status"}},
	{name: "add_decision", title: "Add a decision",
		desc:     "Add a dated note to the top of a scenario's decision log, e.g. a choice made while building it.",
		props:    map[string]any{"project": projectProp, "id": idProp, "note": str("The decision, in a sentence")},
		required: []string{"id", "note"}},
	{name: "run_tests", title: "Run the tests",
		desc: "Run the project's test commands on the server and wait for the end: counts, and each failure with its scenario and output (trimmed; get_run has more). Narrow with types, tag, scenario_ids or only_failing (they narrow together). Refused while another automated run of the project goes, naming it. After wait_seconds the run goes on and get_run reads it later.",
		props: map[string]any{
			"project":      projectProp,
			"types":        enums("Test types to run (default: every type with a command)", runTypes...),
			"tag":          str("Only the tests of scenarios with this tag"),
			"scenario_ids": strs("Only the tests of these scenarios"),
			"only_failing": flag("Only the scenarios failing now"),
			"wait_seconds": intg("How long to wait for the end (default 900, at most 3600)"),
		}},
	{name: "set_watch", title: "Switch Watch on or off",
		desc: "Switch a project's Watch on or off. With Watch on, the server re-runs the project's watch types (watch.types in san_acceptance.yaml, unit by default) 2 s after files stop changing, cancelling a Watch run still going; read the results with list_runs and get_run. The switch is kept by the server, not in the file.",
		props: map[string]any{
			"project": projectProp,
			"on":      flag("true: on, false: off"),
		},
		required: []string{"on"}},
	{name: "list_runs", title: "List runs", readOnly: true,
		desc: "A project's runs, newest first: automated runs and manual test sessions, with state, types, counts, commit and what started them.",
		props: map[string]any{
			"project": projectProp,
			"limit":   intg("How many (default 20)"),
			"kind":    enum("Only this kind", "automated", "manual"),
		}},
	{name: "get_run", title: "Read a run", readOnly: true,
		desc: "One run: state, counts, selection, failures with their output; with all_results every result. While it runs, also the tests running and pending and the latest output lines.",
		props: map[string]any{
			"run_id":      intg("The run's ID"),
			"all_results": flag("List every result, not only failures"),
		},
		required: []string{"run_id"}},
}

func toolList() []any {
	var out []any
	for _, t := range tools {
		out = append(out, map[string]any{
			"name": t.name, "title": t.title, "description": t.desc, "inputSchema": schema(t.props, t.required...),
			"annotations": map[string]any{"title": t.title, "readOnlyHint": t.readOnly, "destructiveHint": false, "openWorldHint": false},
		})
	}
	return out
}

func findTool(name string) *toolDef {
	for i := range tools {
		if tools[i].name == name {
			return &tools[i]
		}
	}
	return nil
}

// ---- arguments --------------------------------------------------------------------

// args are the arguments of every tool; pointers tell "not given" apart.
type args struct {
	Project      flexString `json:"project"`
	ID           string     `json:"id"`
	Title        *string    `json:"title"`
	Tags         *[]string  `json:"tags"`
	Situation    *string    `json:"situation"`
	Action       *string    `json:"action"`
	Expected     *string    `json:"expected"`
	Status       *string    `json:"status"`
	Note         string     `json:"note"`
	Statuses     []string   `json:"statuses"`
	Tag          string     `json:"tag"`
	Failing      bool       `json:"failing"`
	Type         string     `json:"type"`
	WarningsOnly bool       `json:"warnings_only"`
	Search       string     `json:"search"`
	Types        []string   `json:"types"`
	ScenarioIDs  []string   `json:"scenario_ids"`
	OnlyFailing  bool       `json:"only_failing"`
	WaitSeconds  flexInt    `json:"wait_seconds"`
	Limit        flexInt    `json:"limit"`
	Kind         string     `json:"kind"`
	RunID        flexInt    `json:"run_id"`
	AllResults   bool       `json:"all_results"`
	On           bool       `json:"on"`
}

// flexString takes a string or a number (a project's ID).
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*f = flexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return errors.New("want a string or a number")
	}
	*f = flexString(n.String())
	return nil
}

// flexInt takes a number or a string holding one.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexInt(n)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			*f = flexInt(n)
			return nil
		}
	}
	return errors.New("want a whole number")
}

// parseArgs checks a call's arguments against the tool's schema: unknown
// names and missing required ones are refused with the names it takes.
func parseArgs(t *toolDef, raw json.RawMessage) (args, error) {
	var a args
	var m map[string]json.RawMessage
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &m); err != nil {
			return a, errors.New("arguments must be a JSON object")
		}
	}
	var names []string
	for k := range t.props {
		names = append(names, k)
	}
	slices.Sort(names)
	takes := "no arguments"
	if len(names) > 0 {
		takes = strings.Join(names, ", ")
	}
	for k := range m {
		if _, ok := t.props[k]; !ok {
			return a, fmt.Errorf("unknown argument %q (%s takes %s)", k, t.name, takes)
		}
	}
	for _, k := range t.required {
		if v, ok := m[k]; !ok || string(v) == "null" || string(v) == `""` {
			return a, fmt.Errorf("%s is required (%s takes %s)", k, t.name, takes)
		}
	}
	for k, v := range m {
		if err := json.Unmarshal(v, fieldOf(&a, k)); err != nil {
			return a, fmt.Errorf("argument %s: %v", k, cleanJSONErr(err))
		}
	}
	return a, nil
}

// fieldOf returns the args field a JSON name decodes into.
func fieldOf(a *args, name string) any {
	switch name {
	case "project":
		return &a.Project
	case "id":
		return &a.ID
	case "title":
		return &a.Title
	case "tags":
		return &a.Tags
	case "situation":
		return &a.Situation
	case "action":
		return &a.Action
	case "expected":
		return &a.Expected
	case "status":
		return &a.Status
	case "note":
		return &a.Note
	case "statuses":
		return &a.Statuses
	case "tag":
		return &a.Tag
	case "failing":
		return &a.Failing
	case "type":
		return &a.Type
	case "warnings_only":
		return &a.WarningsOnly
	case "search":
		return &a.Search
	case "types":
		return &a.Types
	case "scenario_ids":
		return &a.ScenarioIDs
	case "only_failing":
		return &a.OnlyFailing
	case "wait_seconds":
		return &a.WaitSeconds
	case "limit":
		return &a.Limit
	case "kind":
		return &a.Kind
	case "run_id":
		return &a.RunID
	case "all_results":
		return &a.AllResults
	case "on":
		return &a.On
	}
	panic("mcp: no field for argument " + name)
}

func cleanJSONErr(err error) string {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return "want " + te.Type.String() + ", got " + te.Value
	}
	return err.Error()
}
