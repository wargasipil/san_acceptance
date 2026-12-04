package server

import (
	"context"
	"time"

	"github.com/wargasipil/san_acceptance/internal/store"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
)

// watchBuffer is how many events a Watch stream may fall behind before it
// is told to resync.
const watchBuffer = 512

type eventService struct{ s *Server }

// Watch streams the change feed: Ready first, then every event, a
// heartbeat every Config.Heartbeat, and Resync when this client fell
// behind. It ends when the client goes or the server closes. With
// output_run_id of a run that already finished, the run's kept log follows
// Ready as OutputLines.
func (h *eventService) Watch(ctx context.Context, req *connect.Request[v1.WatchRequest], stream *connect.ServerStream[v1.WatchResponse]) error {
	s := h.s
	sub := s.hub.Subscribe(watchBuffer, req.Msg.GetOutputRunId())
	defer s.hub.Unsubscribe(sub)
	if err := stream.Send(&v1.WatchResponse{Event: &v1.WatchResponse_Ready{Ready: &v1.Ready{
		ServerVersion: s.cfg.Version, ServerStartedAt: timestamppb.New(s.started),
	}}}); err != nil {
		return err
	}
	sentLog, err := s.sendRunLog(stream, req.Msg.GetOutputRunId())
	if err != nil {
		return err
	}
	beat := time.NewTicker(s.cfg.Heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-sub.Done():
			return nil
		case <-sub.Resync():
			sub.Drain()
			if err := stream.Send(&v1.WatchResponse{Event: &v1.WatchResponse_Resync{Resync: &v1.Resync{}}}); err != nil {
				return err
			}
		case e := <-sub.Events():
			if sentLog && e.GetOutput() != nil {
				continue // the log held them already (the run ended as the stream opened)
			}
			if err := stream.Send(e); err != nil {
				return err
			}
		case t := <-beat.C:
			if err := stream.Send(&v1.WatchResponse{Event: &v1.WatchResponse_Heartbeat{Heartbeat: &v1.Heartbeat{Time: timestamppb.New(t)}}}); err != nil {
				return err
			}
		}
	}
}

// logBatch is how many log lines go in one OutputLines message.
const logBatch = 1000

// sendRunLog sends a finished automated run's log as OutputLines; it says
// whether it did (false for a run going, a manual session or no log).
func (s *Server) sendRunLog(stream *connect.ServerStream[v1.WatchResponse], runID int64) (bool, error) {
	if runID == 0 {
		return false, nil
	}
	if a := s.runs.byID(runID); a != nil {
		// Still held: only once it has ended (its log is closed by then).
		if m := a.snapshot(); m == nil || m.GetState() == v1.RunState_RUN_STATE_RUNNING {
			return false, nil
		}
	} else if row, err := s.store.Run(runID); err != nil || row.Kind != store.KindAutomated || row.State == store.StateRunning {
		return false, nil
	}
	lines, err := readRunLog(s.store.LogPath(runID))
	if err != nil {
		return false, nil
	}
	for len(lines) > 0 {
		n := min(len(lines), logBatch)
		if err := stream.Send(&v1.WatchResponse{Event: &v1.WatchResponse_Output{Output: &v1.OutputLines{RunId: runID, Lines: lines[:n]}}}); err != nil {
			return true, err
		}
		lines = lines[n:]
	}
	return true, nil
}
