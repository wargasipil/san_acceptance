package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/wargasipil/san_acceptance/internal/mcp"
)

// mcpCommand serves the MCP tools on stdin/stdout. BETA: do not register
// it with any agent until the README says the module is stable.
func mcpCommand() *cli.Command {
	return &cli.Command{
		Name:  "mcp",
		Usage: "serve the MCP tools for AI agents on stdin/stdout; needs a running serve (beta: do not register it with agents yet)",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			dir := cmd.String("project")
			if dir == "" {
				dir, _ = os.Getwd()
			}
			// Stdout carries only JSON-RPC; logs go to stderr, which agents
			// keep in their MCP log.
			s := &mcp.Server{
				Client:  newClient(cmd),
				Dir:     dir,
				Version: version,
				Log:     slog.New(slog.NewTextHandler(cmd.Root().ErrWriter, nil)),
			}
			return s.Serve(ctx, cmd.Root().Reader, cmd.Root().Writer)
		},
	}
}
