// Package client is the Go client of a running san_acceptance server, used
// by the CLI and the MCP server: one Connect client per service, plus
// helpers for what several callers do (find the project of a folder, run
// tests and wait for the end while following the live events).
package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/gen/san/acceptance/v1/acceptancev1connect"
)

// DefaultServer is where the CLI looks for the server.
const DefaultServer = "http://127.0.0.1:7485"

// Client calls one server.
type Client struct {
	// URL is the server's base URL.
	URL       string
	Projects  acceptancev1connect.ProjectServiceClient
	Scenarios acceptancev1connect.ScenarioServiceClient
	Runs      acceptancev1connect.RunServiceClient
	Sessions  acceptancev1connect.SessionServiceClient
	Events    acceptancev1connect.EventServiceClient
}

// New makes a client of the server at baseURL ("" for DefaultServer).
func New(baseURL string, opts ...connect.ClientOption) *Client {
	if baseURL == "" {
		baseURL = DefaultServer
	}
	baseURL = strings.TrimRight(baseURL, "/")
	hc := &http.Client{Transport: http.DefaultTransport}
	return &Client{
		URL:       baseURL,
		Projects:  acceptancev1connect.NewProjectServiceClient(hc, baseURL, opts...),
		Scenarios: acceptancev1connect.NewScenarioServiceClient(hc, baseURL, opts...),
		Runs:      acceptancev1connect.NewRunServiceClient(hc, baseURL, opts...),
		Sessions:  acceptancev1connect.NewSessionServiceClient(hc, baseURL, opts...),
		Events:    acceptancev1connect.NewEventServiceClient(hc, baseURL, opts...),
	}
}

// ErrNotRunning wraps a call that could not reach the server.
var ErrNotRunning = errors.New("the san_acceptance server is not running")

// Explain makes a call's error readable: the server not running becomes
// ErrNotRunning with the address and how to start it; a Connect error
// becomes its message.
func (c *Client) Explain(err error) error {
	if err == nil {
		return nil
	}
	var ne *net.OpError
	if errors.As(err, &ne) || connect.CodeOf(err) == connect.CodeUnavailable && strings.Contains(err.Error(), "connect") {
		return fmt.Errorf("%w at %s (start it with: san_acceptance serve)", ErrNotRunning, c.URL)
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return errors.New(ce.Message())
	}
	return err
}

// Busy returns the run going when err is a refused StartRun, else 0.
func Busy(err error) int64 {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return 0
	}
	for _, d := range ce.Details() {
		if m, e := d.Value(); e == nil {
			if b, ok := m.(*v1.RunBusy); ok {
				return b.GetRunId()
			}
		}
	}
	return 0
}

// FindProject returns the project registered at dir or a folder holding it.
func (c *Client) FindProject(ctx context.Context, dir string) (*v1.GetProjectResponse, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	res, err := c.Projects.GetProject(ctx, connect.NewRequest(&v1.GetProjectRequest{Path: filepath.ToSlash(abs)}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// RunID returns the run an event is about (0 for none).
func RunID(e *v1.WatchResponse) int64 {
	switch {
	case e.GetRunStarted() != nil:
		return e.GetRunStarted().GetRun().GetId()
	case e.GetTestStarted() != nil:
		return e.GetTestStarted().GetRunId()
	case e.GetTestFinished() != nil:
		return e.GetTestFinished().GetResult().GetRunId()
	case e.GetTestEnded() != nil:
		return e.GetTestEnded().GetRunId()
	case e.GetRunUpdated() != nil:
		return e.GetRunUpdated().GetRun().GetId()
	case e.GetRunFinished() != nil:
		return e.GetRunFinished().GetRun().GetId()
	case e.GetOutput() != nil:
		return e.GetOutput().GetRunId()
	case e.GetManualResult() != nil:
		return e.GetManualResult().GetResult().GetRunId()
	}
	return 0
}

// RunAndWait starts a run, passes each of its events to onEvent (nil: none)
// as they come, and returns the finished run with its results. With
// output, the events include the run's output lines. When the event
// stream breaks it polls the run instead. Cancelling ctx stops waiting,
// not the run: call StopRun for that.
func (c *Client) RunAndWait(ctx context.Context, req *v1.StartRunRequest, output bool, onEvent func(*v1.WatchResponse)) (*v1.GetRunResponse, error) {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan *v1.WatchResponse, 1024)
	ready := make(chan error, 1)
	// The output filter needs the run ID, which StartRun gives: without
	// output, watch first so no event is missed.
	if !output {
		go c.follow(wctx, 0, events, ready)
		if err := <-ready; err != nil {
			return nil, err
		}
	}
	started, err := c.Runs.StartRun(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	runID := started.Msg.GetRun().GetId()
	if onEvent != nil {
		onEvent(&v1.WatchResponse{Event: &v1.WatchResponse_RunStarted{RunStarted: &v1.RunStarted{Run: started.Msg.GetRun()}}})
	}
	if output {
		go c.follow(wctx, runID, events, ready)
		if err := <-ready; err != nil {
			events = nil
		}
	}
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case e, ok := <-events:
			if !ok {
				events = nil // the stream broke: polling only
				continue
			}
			if RunID(e) != runID {
				continue
			}
			if e.GetRunStarted() != nil {
				continue // already passed on from StartRun's answer
			}
			if onEvent != nil {
				onEvent(e)
			}
			if e.GetRunFinished() != nil {
				return c.getRun(ctx, runID)
			}
		case <-poll.C:
			res, err := c.getRun(ctx, runID)
			if err != nil {
				return nil, err
			}
			if res.GetRun().GetState() != v1.RunState_RUN_STATE_RUNNING {
				if onEvent != nil {
					onEvent(&v1.WatchResponse{Event: &v1.WatchResponse_RunFinished{RunFinished: &v1.RunFinished{Run: res.GetRun()}}})
				}
				return res, nil
			}
		}
	}
}

func (c *Client) getRun(ctx context.Context, id int64) (*v1.GetRunResponse, error) {
	res, err := c.Runs.GetRun(ctx, connect.NewRequest(&v1.GetRunRequest{RunId: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// follow forwards the Watch stream's events until ctx ends or it breaks,
// then closes events. ready gets nil once the stream is open.
func (c *Client) follow(ctx context.Context, outputRun int64, events chan<- *v1.WatchResponse, ready chan<- error) {
	defer close(events)
	stream, err := c.Events.Watch(ctx, connect.NewRequest(&v1.WatchRequest{OutputRunId: outputRun}))
	if err != nil {
		ready <- err
		return
	}
	defer stream.Close()
	first := true
	for stream.Receive() {
		if first {
			first = false
			ready <- nil
			if stream.Msg().GetReady() != nil {
				continue
			}
		}
		select {
		case events <- stream.Msg():
		case <-ctx.Done():
			return
		}
	}
	if first {
		err := stream.Err()
		if err == nil {
			err = errors.New("the event stream closed")
		}
		ready <- err
	}
}
