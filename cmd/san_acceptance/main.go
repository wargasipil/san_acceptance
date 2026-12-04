// Command san_acceptance tracks the acceptance scenarios of software
// projects and every automated and manual test result against them.
//
// BETA: not for use outside its own development until its README says it
// is stable.
//
//	san_acceptance serve [--listen 127.0.0.1:7485] [--data DIR]
//	san_acceptance init [--name N --prefix P]
//	san_acceptance add [PATH] | projects | remove PATH
//	san_acceptance status
//	san_acceptance scenarios [--status S] [--tag T] [--failing]
//	san_acceptance scenario show ID | new --title T [--tag T ...]
//	san_acceptance scenario status ID STATUS [--note N] | decide ID NOTE
//	san_acceptance run [--type T ...] [--tag T] [--scenario ID ...] [--failing] [--local]
//	san_acceptance runs | run-show ID [--output]
//	san_acceptance watch on|off|status
//	san_acceptance mcp
//
// The current project is found from san_acceptance.yaml in the working
// folder or a parent (--project PATH overrides). The CLI talks to the
// server (--server, env SAN_ACCEPTANCE_SERVER); `run --local` needs none.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"connectrpc.com/connect"
	"github.com/urfave/cli/v3"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
)

// version is stamped at build time.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := root(os.Stdout, os.Stderr).Run(ctx, os.Args)
	var ec exitCode
	switch {
	case errors.As(err, &ec):
		os.Exit(int(ec))
	case err != nil:
		fmt.Fprintf(os.Stderr, "san_acceptance: %v\n", err)
		os.Exit(1)
	}
}

// exitCode ends the program with a code and no message (the command printed
// what happened already).
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

func root(out, errOut io.Writer) *cli.Command {
	return &cli.Command{
		Name:           "san_acceptance",
		Usage:          "track acceptance scenarios and their test results (beta)",
		Version:        version,
		Writer:         out,
		ErrWriter:      errOut,
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "server", Value: client.DefaultServer, Usage: "URL of the running `san_acceptance serve`", Sources: cli.EnvVars("SAN_ACCEPTANCE_SERVER")},
			&cli.StringFlag{Name: "project", Usage: "the project folder (default: the folder holding san_acceptance.yaml, here or above)"},
		},
		Commands: []*cli.Command{
			serveCommand(), initCommand(), addCommand(), projectsCommand(), removeCommand(), statusCommand(),
			scenariosCommand(), scenarioCommand(), runCommand(), runsCommand(), runShowCommand(), watchCommand(), mcpCommand(),
		},
	}
}

// ---- helpers ------------------------------------------------------------------

func newClient(cmd *cli.Command) *client.Client { return client.New(cmd.String("server")) }

// projectDir returns the current project's folder: --project, or the
// folder holding san_acceptance.yaml from the working folder up.
func projectDir(cmd *cli.Command) (string, error) {
	if p := cmd.String("project"); p != "" {
		return filepath.Abs(p)
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return config.Find(wd)
}

// currentProject finds the current project on the server.
func currentProject(ctx context.Context, cmd *cli.Command) (*client.Client, *v1.GetProjectResponse, error) {
	c := newClient(cmd)
	dir, err := projectDir(cmd)
	if err != nil {
		return nil, nil, err
	}
	p, err := c.FindProject(ctx, dir)
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return nil, nil, fmt.Errorf("%s is not added to the server yet: run san_acceptance add", filepath.ToSlash(dir))
		}
		return nil, nil, c.Explain(err)
	}
	return c, p, nil
}

func out(cmd *cli.Command) io.Writer { return cmd.Root().Writer }

func printf(cmd *cli.Command, format string, args ...any) { fmt.Fprintf(out(cmd), format, args...) }

// typeEnum parses a type name for a request.
func typeEnum(name string) (v1.TestType, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case config.Unit, "u":
		return v1.TestType_TEST_TYPE_UNIT, nil
	case config.Integration, "i", "int":
		return v1.TestType_TEST_TYPE_INTEGRATION, nil
	case config.E2E, "e":
		return v1.TestType_TEST_TYPE_E2E, nil
	case config.Manual, "m":
		return v1.TestType_TEST_TYPE_MANUAL, nil
	}
	return 0, fmt.Errorf("type %q: use unit, integration, e2e or manual", name)
}

var typeLetters = map[v1.TestType]string{
	v1.TestType_TEST_TYPE_UNIT: "U", v1.TestType_TEST_TYPE_INTEGRATION: "I", v1.TestType_TEST_TYPE_E2E: "E", v1.TestType_TEST_TYPE_MANUAL: "M",
}

func typeWord(t v1.TestType) string {
	return strings.ToLower(strings.TrimPrefix(t.String(), "TEST_TYPE_"))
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

func warningWord(w v1.Warning) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(w.String(), "WARNING_")), "_", " ")
}

func statusEnum(s string) (v1.ScenarioStatus, error) {
	v, ok := v1.ScenarioStatus_value["SCENARIO_STATUS_"+strings.ToUpper(strings.TrimSpace(s))]
	if !ok || v == 0 {
		return 0, fmt.Errorf("status %q: use proposed, agreed, built, approved or rejected", s)
	}
	return v1.ScenarioStatus(v), nil
}

// pills renders coverage as U✓ I✗ E- M-.
func pills(cov []*v1.TypeResult) string {
	got := map[v1.TestType]v1.Outcome{}
	for _, c := range cov {
		got[c.GetType()] = c.GetOutcome()
	}
	var b strings.Builder
	for _, t := range []v1.TestType{v1.TestType_TEST_TYPE_UNIT, v1.TestType_TEST_TYPE_INTEGRATION, v1.TestType_TEST_TYPE_E2E, v1.TestType_TEST_TYPE_MANUAL} {
		b.WriteString(typeLetters[t])
		switch got[t] {
		case v1.Outcome_OUTCOME_PASS:
			b.WriteString("+ ")
		case v1.Outcome_OUTCOME_FAIL:
			b.WriteString("x ")
		case v1.Outcome_OUTCOME_SKIP:
			b.WriteString("s ")
		default:
			b.WriteString("- ")
		}
	}
	return strings.TrimSpace(b.String())
}
