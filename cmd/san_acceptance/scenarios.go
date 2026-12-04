package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/urfave/cli/v3"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
)

func scenariosCommand() *cli.Command {
	return &cli.Command{
		Name:  "scenarios",
		Usage: "list the current project's scenarios",
		Flags: []cli.Flag{
			&cli.StringSliceFlag{Name: "status", Usage: "only these statuses (repeat the flag)"},
			&cli.StringFlag{Name: "tag", Usage: "only scenarios with this tag"},
			&cli.BoolFlag{Name: "failing", Usage: "only failing scenarios"},
			&cli.StringFlag{Name: "type", Usage: "only scenarios with a result of this type"},
			&cli.BoolFlag{Name: "warnings", Usage: "only scenarios with a warning"},
			&cli.StringFlag{Name: "search", Usage: "words to find in the ID, title, tags or text"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			c, p, err := currentProject(ctx, cmd)
			if err != nil {
				return err
			}
			req := &v1.ListScenariosRequest{ProjectId: p.GetProject().GetProject().GetId(), Tag: cmd.String("tag"),
				WarningsOnly: cmd.Bool("warnings"), Search: cmd.String("search")}
			for _, s := range cmd.StringSlice("status") {
				st, err := statusEnum(s)
				if err != nil {
					return err
				}
				req.Statuses = append(req.Statuses, st)
			}
			if cmd.Bool("failing") {
				req.Result = v1.ResultFilter_RESULT_FILTER_FAILING
			}
			if t := cmd.String("type"); t != "" {
				if req.Type, err = typeEnum(t); err != nil {
					return err
				}
			}
			res, err := c.Scenarios.ListScenarios(ctx, connect.NewRequest(req))
			if err != nil {
				return c.Explain(err)
			}
			tw := tabwriter.NewWriter(out(cmd), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSTATUS\tU I E M\tTITLE\tTAGS\tWARNINGS")
			for _, s := range res.Msg.GetScenarios() {
				var warns []string
				for _, w := range s.GetWarnings() {
					warns = append(warns, warningWord(w))
				}
				title := s.GetTitle()
				if s.GetUncommitted() {
					title += " *"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", s.GetId(), statusWord(s.GetStatus()), pills(s.GetCoverage()), title,
					strings.Join(s.GetTags(), ","), strings.Join(warns, ", "))
			}
			tw.Flush()
			cn := res.Msg.GetCounts()
			printf(cmd, "%d of %d shown · failing %d · no test %d   (U I E M: + passed, x failed, s skipped, - none; * uncommitted)\n",
				len(res.Msg.GetScenarios()), cn.GetTotal(), cn.GetFailing(), cn.GetNoTest())
			for _, u := range res.Msg.GetUnknownTests() {
				printf(cmd, "warning: %s test %s names %s, which has no scenario file\n", typeWord(u.GetType()), u.GetTestName(), u.GetScenarioId())
			}
			for _, p := range res.Msg.GetProblems() {
				printf(cmd, "warning: %s\n", p)
			}
			return nil
		},
	}
}

func scenarioCommand() *cli.Command {
	return &cli.Command{
		Name:  "scenario",
		Usage: "show, create or change one scenario",
		Commands: []*cli.Command{
			{
				Name: "show", Usage: "a scenario with its coverage, tests, history and decisions", ArgsUsage: "ID",
				Action: scenarioShow,
			},
			{
				Name: "new", Usage: "write a new scenario file with the next free ID",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "title", Required: true, Usage: "what the scenario is"},
					&cli.StringSliceFlag{Name: "tag", Usage: "a tag (repeat the flag)"},
					&cli.StringFlag{Name: "situation"},
					&cli.StringFlag{Name: "action"},
					&cli.StringFlag{Name: "expected", Usage: "the expected result"},
					&cli.StringFlag{Name: "status", Usage: "default proposed"},
				},
				Action: scenarioNew,
			},
			{
				Name: "status", Usage: "change a status; it goes into the decision log", ArgsUsage: "ID STATUS",
				Flags:  []cli.Flag{&cli.StringFlag{Name: "note", Usage: "why (goes into the decision log)"}},
				Action: scenarioStatus,
			},
			{
				Name: "decide", Usage: "add a note to the top of the decision log", ArgsUsage: "ID NOTE",
				Action: scenarioDecide,
			},
		},
	}
}

func scenarioShow(ctx context.Context, cmd *cli.Command) error {
	if cmd.NArg() != 1 {
		return errors.New("give one scenario ID")
	}
	c, p, err := currentProject(ctx, cmd)
	if err != nil {
		return err
	}
	res, err := c.Scenarios.GetScenario(ctx, connect.NewRequest(&v1.GetScenarioRequest{ProjectId: p.GetProject().GetProject().GetId(), ScenarioId: cmd.Args().First()}))
	if err != nil {
		return c.Explain(err)
	}
	m := res.Msg
	s := m.GetScenario()
	printf(cmd, "%s  %s  [%s]", s.GetId(), s.GetTitle(), statusWord(s.GetStatus()))
	if len(s.GetTags()) > 0 {
		printf(cmd, "  tags: %s", strings.Join(s.GetTags(), ", "))
	}
	printf(cmd, "\n")
	state := "committed"
	if s.GetUncommitted() {
		state = "uncommitted changes"
	}
	printf(cmd, "File %s · %s\n", s.GetFile(), state)
	for _, w := range m.GetWarnings() {
		printf(cmd, "warning: %s", warningWord(w))
		if m.GetFailingSinceRunId() != 0 && w != v1.Warning_WARNING_NO_TEST {
			printf(cmd, " since run %d", m.GetFailingSinceRunId())
		}
		printf(cmd, "\n")
	}
	printf(cmd, "\nSituation\n  %s\nAction\n  %s\nExpected result\n  %s\n", indent(s.GetSituation()), indent(s.GetAction()), indent(s.GetExpected()))
	printf(cmd, "\nCoverage: ")
	var cov []string
	for _, t := range m.GetCoverage() {
		x := typeWord(t.GetType()) + " "
		if t.GetOutcome() == v1.Outcome_OUTCOME_UNSPECIFIED {
			x += "none"
		} else {
			x += fmt.Sprintf("%s %d/%d", outcomeWord(t.GetOutcome()), t.GetPassed(), t.GetPassed()+t.GetFailed()+t.GetSkipped())
		}
		cov = append(cov, x)
	}
	printf(cmd, "%s\n", strings.Join(cov, " · "))
	if len(m.GetTests()) > 0 {
		printf(cmd, "\nTests\n")
		tw := tabwriter.NewWriter(out(cmd), 0, 4, 2, ' ', 0)
		for _, t := range m.GetTests() {
			fmt.Fprintf(tw, "  %s\t%s\t%s\trun %d\n", outcomeWord(t.GetOutcome()), typeWord(t.GetType()), t.GetTestName(), t.GetRunId())
		}
		tw.Flush()
	}
	if f := m.GetLatestFailure(); f != nil {
		printf(cmd, "\nFailure · %s · run %d · %s\n%s\n", typeWord(f.GetType()), f.GetRunId(), f.GetTestName(), strings.TrimRight(f.GetOutput(), "\n"))
	}
	if len(m.GetHistory()) > 0 {
		printf(cmd, "\nHistory\n")
		for i, h := range m.GetHistory() {
			if i == 10 {
				printf(cmd, "  ... %d more\n", len(m.GetHistory())-10)
				break
			}
			commit := h.GetCommit()
			if h.GetDirty() {
				commit += "+"
			}
			printf(cmd, "  %-5s %-12s run %-5d %s %s\n", outcomeWord(h.GetOutcome()), typeWord(h.GetType()), h.GetRunId(), ago(h.GetAt().AsTime()), commit)
		}
	}
	if len(m.GetScreenshots()) > 0 {
		printf(cmd, "\nScreenshots: %d (in the extension)\n", len(m.GetScreenshots()))
	}
	printf(cmd, "\nDecisions\n")
	for _, d := range s.GetDecisions() {
		printf(cmd, "  - %s\n", d.GetText())
	}
	return nil
}

func indent(s string) string {
	if s == "" {
		return "(empty)"
	}
	return strings.ReplaceAll(s, "\n", "\n  ")
}

func scenarioNew(ctx context.Context, cmd *cli.Command) error {
	c, p, err := currentProject(ctx, cmd)
	if err != nil {
		return err
	}
	req := &v1.CreateScenarioRequest{ProjectId: p.GetProject().GetProject().GetId(), Title: cmd.String("title"), Tags: cmd.StringSlice("tag"),
		Situation: cmd.String("situation"), Action: cmd.String("action"), Expected: cmd.String("expected")}
	if s := cmd.String("status"); s != "" {
		if req.Status, err = statusEnum(s); err != nil {
			return err
		}
	}
	res, err := c.Scenarios.CreateScenario(ctx, connect.NewRequest(req))
	if err != nil {
		return c.Explain(err)
	}
	s := res.Msg.GetScenario()
	printf(cmd, "Created %s in %s.\n", s.GetId(), s.GetFile())
	return nil
}

func scenarioStatus(ctx context.Context, cmd *cli.Command) error {
	if cmd.NArg() != 2 {
		return errors.New("give the scenario ID and the new status")
	}
	st, err := statusEnum(cmd.Args().Get(1))
	if err != nil {
		return err
	}
	c, p, err := currentProject(ctx, cmd)
	if err != nil {
		return err
	}
	res, err := c.Scenarios.SetStatus(ctx, connect.NewRequest(&v1.SetStatusRequest{ProjectId: p.GetProject().GetProject().GetId(),
		ScenarioId: cmd.Args().First(), Status: st, Note: cmd.String("note")}))
	if err != nil {
		return c.Explain(err)
	}
	s := res.Msg.GetScenario()
	printf(cmd, "%s is %s: %s\n", s.GetId(), statusWord(s.GetStatus()), s.GetDecisions()[0].GetText())
	return nil
}

func scenarioDecide(ctx context.Context, cmd *cli.Command) error {
	if cmd.NArg() < 2 {
		return errors.New("give the scenario ID and the note")
	}
	c, p, err := currentProject(ctx, cmd)
	if err != nil {
		return err
	}
	note := strings.Join(cmd.Args().Slice()[1:], " ")
	res, err := c.Scenarios.AddDecision(ctx, connect.NewRequest(&v1.AddDecisionRequest{ProjectId: p.GetProject().GetProject().GetId(),
		ScenarioId: cmd.Args().First(), Note: note}))
	if err != nil {
		return c.Explain(err)
	}
	printf(cmd, "%s: %s\n", res.Msg.GetScenario().GetId(), res.Msg.GetScenario().GetDecisions()[0].GetText())
	return nil
}
