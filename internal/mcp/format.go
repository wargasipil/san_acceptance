package mcp

import (
	"fmt"
	"strings"
	"time"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
)

// formatRun writes a run: its header and counts, its failures with their
// output (at most maxFailures in full, the text at most maxChars), and
// with all every result. While it runs: the tests running and pending and
// the latest output.
func formatRun(res *v1.GetRunResponse, all bool, maxFailures, maxChars int) string {
	r := res.GetRun()
	var b strings.Builder
	took := ""
	if r.GetFinishedAt() != nil && r.GetStartedAt() != nil {
		took = " · " + r.GetFinishedAt().AsTime().Sub(r.GetStartedAt().AsTime()).Round(100*time.Millisecond).String()
	}
	fmt.Fprintf(&b, "Run %d %s · %s %s · commit %s · started %s by %s%s\n", r.GetId(), stateWord(r.GetState()), kindWord(r.GetKind()),
		typesText(r.GetTypes()), commitText(r.GetCommit(), r.GetDirty()), ago(r.GetStartedAt().AsTime()), triggerWord(r.GetTrigger()), took)
	if sel := r.GetSelection(); sel != nil && (sel.GetTag() != "" || len(sel.GetScenarioIds()) > 0 || sel.GetOnlyFailing()) {
		var parts []string
		if sel.GetTag() != "" {
			parts = append(parts, "tag "+sel.GetTag())
		}
		if len(sel.GetScenarioIds()) > 0 {
			parts = append(parts, "scenarios "+strings.Join(sel.GetScenarioIds(), ", "))
		}
		if sel.GetOnlyFailing() {
			parts = append(parts, "only failing")
		}
		fmt.Fprintf(&b, "Selection: %s\n", strings.Join(parts, " · "))
	}
	c := r.GetCounters()
	fmt.Fprintf(&b, "passed %d · failed %d · skipped %d", c.GetPassed(), c.GetFailed(), c.GetSkipped())
	if r.GetState() == v1.RunState_RUN_STATE_RUNNING {
		fmt.Fprintf(&b, " · running %d · pending %d · done %d/%d", c.GetRunning(), c.GetPending(), c.GetDone(), c.GetTotal())
	}
	b.WriteString("\n")
	if r.GetMessage() != "" {
		fmt.Fprintf(&b, "%s\n", r.GetMessage())
	}
	titles := map[string]string{}
	for _, s := range res.GetScenarios() {
		titles[s.GetId()] = s.GetTitle()
	}
	scen := func(x *v1.Result) string {
		id := x.GetScenarioId()
		if id == "" {
			return ""
		}
		if t := titles[id]; t != "" {
			return " (" + id + " " + t + ")"
		}
		return " (" + id + ")"
	}
	var failures []*v1.Result
	for _, x := range res.GetResults() {
		if x.GetOutcome() == v1.Outcome_OUTCOME_FAIL || x.GetOutcome() == v1.Outcome_OUTCOME_ERROR {
			failures = append(failures, x)
		}
	}
	if len(failures) > 0 {
		fmt.Fprintf(&b, "\nFailures (%d)\n", len(failures))
		for i, x := range failures {
			head := fmt.Sprintf("--- %s %s %s%s", outcomeWord(x.GetOutcome()), typeWord(x.GetType()), x.GetTestName(), scen(x))
			if x.GetPackageName() != "" {
				head += " [" + x.GetPackageName() + "]"
			}
			if i >= maxFailures || b.Len() > maxChars {
				fmt.Fprintf(&b, "%s (output left out; get_run with run_id %d)\n", head, r.GetId())
				continue
			}
			fmt.Fprintf(&b, "%s\n", head)
			if o := trimOutput(x.GetOutput(), 60, 4000); o != "" {
				fmt.Fprintf(&b, "%s\n", o)
			}
			if x.GetNote() != "" {
				fmt.Fprintf(&b, "note: %s\n", x.GetNote())
			}
		}
	}
	if all && len(res.GetResults()) > 0 {
		fmt.Fprintf(&b, "\nResults (%d)\n", len(res.GetResults()))
		for i, x := range res.GetResults() {
			if i == 500 {
				fmt.Fprintf(&b, "... %d more\n", len(res.GetResults())-500)
				break
			}
			fmt.Fprintf(&b, "%-5s %-11s %s%s %s\n", outcomeWord(x.GetOutcome()), typeWord(x.GetType()), x.GetTestName(), scen(x),
				(time.Duration(x.GetDurationMs()) * time.Millisecond).String())
		}
	}
	if len(res.GetLive()) > 0 {
		var running, pending []string
		for _, x := range res.GetLive() {
			if x.GetOutcome() == v1.Outcome_OUTCOME_RUNNING {
				running = append(running, x.GetTestName())
			} else {
				pending = append(pending, x.GetTestName())
			}
		}
		if len(running) > 0 {
			fmt.Fprintf(&b, "\nRunning now: %s\n", strings.Join(capList(running, 30), ", "))
		}
		if len(pending) > 0 {
			fmt.Fprintf(&b, "Pending: %s\n", strings.Join(capList(pending, 30), ", "))
		}
	}
	// The latest lines while it runs; a finished run's whole log is left
	// out (its failures above carry their own output).
	if out := res.GetOutput(); len(out) > 0 && res.GetRun().GetState() == v1.RunState_RUN_STATE_RUNNING {
		if len(out) > 40 {
			out = out[len(out)-40:]
		}
		fmt.Fprintf(&b, "\nLatest output\n%s\n", strings.Join(out, "\n"))
	}
	return b.String()
}

func capList(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(list[:n:n], fmt.Sprintf("and %d more", len(list)-n))
}

// trimOutput keeps the end of a test's output: at most maxLines lines and
// maxChars characters (go test prints the failure last).
func trimOutput(s string, maxLines, maxChars int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	cut := 0
	if len(lines) > maxLines {
		cut = len(lines) - maxLines
		lines = lines[cut:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxChars {
		out = out[len(out)-maxChars:]
		if i := strings.IndexByte(out, '\n'); i >= 0 && i < len(out)-1 {
			out = out[i+1:]
		}
		cut = -1
	}
	switch {
	case cut > 0:
		return fmt.Sprintf("…(%d earlier lines cut)\n%s", cut, out)
	case cut < 0:
		return "…(earlier output cut)\n" + out
	}
	return out
}

// ---- words ---------------------------------------------------------------------------

func typeWord(t v1.TestType) string {
	return strings.ToLower(strings.TrimPrefix(t.String(), "TEST_TYPE_"))
}

func typesText(types []v1.TestType) string {
	var w []string
	for _, t := range types {
		w = append(w, typeWord(t))
	}
	return strings.Join(w, " + ")
}

func statusWord(s v1.ScenarioStatus) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "SCENARIO_STATUS_"))
}

func stateWord(s v1.RunState) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "RUN_STATE_"))
}

func outcomeWord(o v1.Outcome) string {
	return strings.ToLower(strings.TrimPrefix(o.String(), "OUTCOME_"))
}

func kindWord(k v1.RunKind) string {
	return strings.ToLower(strings.TrimPrefix(k.String(), "RUN_KIND_"))
}

func triggerWord(t v1.Trigger) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(t.String(), "TRIGGER_")), "_", " ")
}

func warningWord(w v1.Warning) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(w.String(), "WARNING_")), "_", " ")
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func statusEnum(s string) (v1.ScenarioStatus, error) {
	v, ok := v1.ScenarioStatus_value["SCENARIO_STATUS_"+strings.ToUpper(strings.TrimSpace(s))]
	if !ok || v == 0 {
		return 0, userErr("status %q: use proposed, agreed, built, approved or rejected", s)
	}
	return v1.ScenarioStatus(v), nil
}

func typeEnum(name string, manual bool) (v1.TestType, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "unit":
		return v1.TestType_TEST_TYPE_UNIT, nil
	case "integration":
		return v1.TestType_TEST_TYPE_INTEGRATION, nil
	case "e2e":
		return v1.TestType_TEST_TYPE_E2E, nil
	case "manual":
		if manual {
			return v1.TestType_TEST_TYPE_MANUAL, nil
		}
	}
	if manual {
		return 0, userErr("type %q: use unit, integration, e2e or manual", name)
	}
	return 0, userErr("type %q: use unit, integration or e2e", name)
}

// pills renders coverage as U+ I- E- M- (+ passed, x failed, s skipped).
func pills(cov []*v1.TypeResult) string {
	got := map[v1.TestType]v1.Outcome{}
	for _, c := range cov {
		got[c.GetType()] = c.GetOutcome()
	}
	var parts []string
	for _, t := range []v1.TestType{v1.TestType_TEST_TYPE_UNIT, v1.TestType_TEST_TYPE_INTEGRATION, v1.TestType_TEST_TYPE_E2E, v1.TestType_TEST_TYPE_MANUAL} {
		mark := "-"
		switch got[t] {
		case v1.Outcome_OUTCOME_PASS:
			mark = "+"
		case v1.Outcome_OUTCOME_FAIL, v1.Outcome_OUTCOME_ERROR:
			mark = "x"
		case v1.Outcome_OUTCOME_SKIP:
			mark = "s"
		}
		parts = append(parts, strings.ToUpper(typeWord(t)[:1])+mark)
	}
	return strings.Join(parts, " ")
}

func counts(c *v1.Counters) string {
	return fmt.Sprintf("running %d · passed %d · failed %d · skipped %d · pending %d · done %d/%d",
		c.GetRunning(), c.GetPassed(), c.GetFailed(), c.GetSkipped(), c.GetPending(), c.GetDone(), c.GetTotal())
}

func ago(t time.Time) string {
	if t.IsZero() || t.Unix() <= 0 {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return t.Local().Format("2006-01-02 15:04")
}

func commitShort(commit string, dirty bool) string {
	if commit == "" {
		return "none"
	}
	if dirty {
		return commit + "+"
	}
	return commit
}

func commitText(commit string, dirty bool) string {
	if commit == "" {
		return "none (not git)"
	}
	if dirty {
		return commit + " + uncommitted changes"
	}
	return commit
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func orEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(empty)"
	}
	return s
}

// firstWords returns the first n words of s.
func firstWords(s string, n int) string {
	w := strings.Fields(s)
	if len(w) > n {
		w = w[:n]
	}
	return strings.Join(w, " ")
}
