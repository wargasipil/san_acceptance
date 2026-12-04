// Package mcp serves san_acceptance to AI agents over the Model Context
// Protocol: JSON-RPC 2.0, one message per line on stdin and stdout. It is
// a client of the running `san_acceptance serve`, like the CLI, so what an
// agent does shows on every open page at once.
//
// BETA: not to be registered with any agent until the README says the
// module is stable.
//
// Stdout carries only JSON-RPC; logs go to the Log (stderr in the CLI).
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"

	"github.com/wargasipil/san_acceptance/client"
)

// Server answers MCP requests with the tools of a san_acceptance server.
type Server struct {
	// Client is the running server's client.
	Client *client.Client
	// Dir is the folder the agent works in: when a tool's project
	// argument is left out, the project holding Dir is meant.
	Dir string
	// Version is reported to the agent.
	Version string
	// Log gets diagnostics (default: discarded). Never stdout.
	Log *slog.Logger
}

// protocolVersions are the MCP versions this server speaks, newest first.
var protocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const instructions = `san_acceptance (BETA) tracks a project's acceptance scenarios and every test result against them. A scenario is a markdown file in the project (acceptance/SA-004.md): an ID, a title, a status (proposed, agreed, built, approved, rejected), tags, the situation, the action, the expected result and a decision log, newest first.
A test belongs to a scenario when its name, at any level, starts with the scenario's ID: t.Run("SA-004 run the tests", ...) in Go. Every test command prints go test -json.
Typical work: list_scenarios (with failing or warnings_only to see what needs care), get_scenario for what to build and its latest failure, write the code and a test named with the ID, run_tests (narrow it with scenario_ids or tag) until it passes, then set_status built with a short note. Statuses and decisions are written into the scenario file, which the user commits with the code.
The project argument takes the project's ID, prefix (SA), name or folder; it may be left out when the agent works inside a project folder or only one project is added.`

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// session is one Serve: the writer and the calls going.
type session struct {
	s     *Server
	outMu sync.Mutex
	enc   *json.Encoder
	err   error

	mu    sync.Mutex
	calls map[string]context.CancelFunc
	wg    sync.WaitGroup
}

func (ss *session) send(msg any) {
	ss.outMu.Lock()
	defer ss.outMu.Unlock()
	if ss.err == nil {
		ss.err = ss.enc.Encode(msg)
	}
}

func (ss *session) reply(id json.RawMessage, result any, rerr *rpcError) {
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if rerr != nil {
		msg["error"] = rerr
	} else {
		msg["result"] = result
	}
	ss.send(msg)
}

// Serve answers requests from in until it closes or ctx ends. Tool calls
// run side by side, so a long run_tests does not hold up the others; when
// in closes, Serve waits for the calls going to answer.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	if s.Log == nil {
		s.Log = slog.New(slog.DiscardHandler)
	}
	ss := &session{s: s, enc: json.NewEncoder(out), calls: map[string]context.CancelFunc{}}
	lines := make(chan string)
	readErr := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 0, 1<<20), 32<<20)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
		readErr <- sc.Err()
		close(lines)
	}()
	for {
		select {
		case <-ctx.Done():
			ss.cancelAll()
			ss.wg.Wait()
			return nil
		case line, ok := <-lines:
			if !ok {
				ss.wg.Wait()
				if ss.err != nil {
					return ss.err
				}
				return <-readErr
			}
			ss.handle(ctx, line)
		}
	}
}

func (ss *session) cancelAll() {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for _, c := range ss.calls {
		c()
	}
}

func (ss *session) handle(ctx context.Context, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	var req request
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		ss.send(map[string]any{"jsonrpc": "2.0", "id": nil, "error": rpcError{-32700, "parse error"}})
		return
	}
	notification := len(req.ID) == 0 || string(req.ID) == "null"
	switch {
	case req.Method == "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		json.Unmarshal(req.Params, &p)
		ss.mu.Lock()
		if c := ss.calls[string(p.RequestID)]; c != nil {
			c()
		}
		ss.mu.Unlock()
		return
	case strings.HasPrefix(req.Method, "notifications/"):
		return
	case notification:
		return // a notification we do not know
	case req.Method == "tools/call":
		cctx, cancel := context.WithCancel(ctx)
		key := string(req.ID)
		ss.mu.Lock()
		ss.calls[key] = cancel
		ss.mu.Unlock()
		ss.wg.Add(1)
		go func() {
			defer ss.wg.Done()
			defer func() {
				ss.mu.Lock()
				delete(ss.calls, key)
				ss.mu.Unlock()
				cancel()
			}()
			result, rerr := ss.toolsCall(cctx, req)
			ss.reply(req.ID, result, rerr)
		}()
		return
	}
	result, rerr := ss.dispatch(req)
	ss.reply(req.ID, result, rerr)
}

func (ss *session) dispatch(req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		version := protocolVersions[0]
		for _, v := range protocolVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "san_acceptance", "title": "San Acceptance (beta)", "version": ss.s.Version},
			"instructions":    instructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": toolList()}, nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

// toolsCall runs a tools/call. A tool's failure is a result with isError,
// so the agent sees the message; a malformed call is a JSON-RPC error.
func (ss *session) toolsCall(ctx context.Context, req request) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			ProgressToken json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
		return nil, &rpcError{-32602, "invalid params: give name and arguments"}
	}
	if len(p.Meta.ProgressToken) > 0 && string(p.Meta.ProgressToken) != "null" {
		token := p.Meta.ProgressToken
		ctx = withProgress(ctx, func(done, total int, message string) {
			params := map[string]any{"progressToken": token, "progress": done, "message": message}
			if total > 0 {
				params["total"] = total
			}
			ss.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": params})
		})
	}
	text, err := ss.s.Call(ctx, p.Name, p.Arguments)
	if err != nil {
		return map[string]any{"content": []any{textContent("Error: " + err.Error())}, "isError": true}, nil
	}
	return map[string]any{"content": []any{textContent(text)}}, nil
}

func textContent(t string) map[string]any { return map[string]any{"type": "text", "text": t} }

// ---- progress -----------------------------------------------------------------------

type progressKey struct{}

type progressFunc func(done, total int, message string)

func withProgress(ctx context.Context, f progressFunc) context.Context {
	return context.WithValue(ctx, progressKey{}, f)
}

// progress reports a long call's progress when the agent asked for it.
func progress(ctx context.Context, done, total int, message string) {
	if f, ok := ctx.Value(progressKey{}).(progressFunc); ok {
		f(done, total, message)
	}
}
