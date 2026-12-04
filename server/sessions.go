package server

import (
	"bytes"
	"context"
	"strings"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/runner"
	"github.com/wargasipil/san_acceptance/internal/store"
)

// MaxScreenshot is the largest PNG AddScreenshot takes.
const MaxScreenshot = 20 << 20

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

type sessionService struct{ s *Server }

// openSession returns the project's open session, starting one when there
// is none.
func (s *Server) openSession(ctx context.Context, pr *project, trigger string) (*store.Run, error) {
	s.fileMu.Lock() // also keeps two first marks from opening two sessions
	defer s.fileMu.Unlock()
	if sess, err := s.store.OpenSession(pr.p.ID); err != nil || sess != nil {
		return sess, err
	}
	commit, dirty := runner.Head(ctx, pr.dir)
	sess := &store.Run{ProjectID: pr.p.ID, Kind: store.KindManual, Types: config.Manual, Trigger: trigger,
		Commit: commit, Dirty: dirty, State: store.StateRunning}
	if err := s.store.CreateRun(sess); err != nil {
		return nil, err
	}
	s.log.Info("test session started", "run", sess.ID, "project", pr.p.ID)
	s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_RunStarted{RunStarted: &v1.RunStarted{Run: runMsg(sess)}}})
	return sess, nil
}

func (h *sessionService) StartSession(ctx context.Context, req *connect.Request[v1.StartSessionRequest]) (*connect.Response[v1.StartSessionResponse], error) {
	s := h.s
	pr, err := s.loadProject(req.Msg.GetProjectId())
	if err != nil {
		return nil, err
	}
	trigger := triggerName(req.Msg.GetTrigger())
	if trigger == "" {
		trigger = "side panel"
	}
	sess, err := s.openSession(ctx, pr, trigger)
	if err != nil {
		return nil, storeErr(err)
	}
	return connect.NewResponse(&v1.StartSessionResponse{Session: runMsg(sess)}), nil
}

func (h *sessionService) RecordResult(ctx context.Context, req *connect.Request[v1.RecordResultRequest]) (*connect.Response[v1.RecordResultResponse], error) {
	s := h.s
	q := req.Msg
	outcome := outcomeName(q.GetOutcome())
	if outcome != store.Pass && outcome != store.Fail && outcome != store.Skip {
		return nil, invalid("a mark is PASS, FAIL or SKIP")
	}
	pr, sc, err := s.findScenario(q.GetProjectId(), q.GetScenarioId())
	if err != nil {
		return nil, err
	}
	var sess *store.Run
	if q.GetSessionId() != 0 {
		sess, err = s.store.Run(q.GetSessionId())
		if err != nil {
			return nil, storeErr(err)
		}
		if sess.ProjectID != pr.p.ID || sess.Kind != store.KindManual {
			return nil, invalid("run %d is not a test session of this project", sess.ID)
		}
		if sess.State != store.StateRunning {
			return nil, precondition("test session %d has ended", sess.ID)
		}
	} else if sess, err = s.openSession(ctx, pr, "side panel"); err != nil {
		return nil, storeErr(err)
	}
	note := strings.TrimSpace(q.GetNote())
	res, err := s.store.ResultIn(sess.ID, config.Manual, sc.ID)
	if err != nil {
		return nil, storeErr(err)
	}
	if res != nil {
		res.Outcome, res.Note, res.CreatedAt = outcome, note, time.Now().UTC()
		err = s.store.SaveResult(res)
	} else {
		id := sc.ID
		res = &store.Result{RunID: sess.ID, Type: config.Manual, TestName: sc.ID, ScenarioID: &id, Outcome: outcome, Note: note}
		err = s.store.AddResult(res)
	}
	if err != nil {
		return nil, storeErr(err)
	}
	if sess, err = s.recount(sess.ID); err != nil {
		return nil, storeErr(err)
	}
	m, err := s.manualResult(pr.p.ID, res, sess)
	if err != nil {
		return nil, storeErr(err)
	}
	return connect.NewResponse(&v1.RecordResultResponse{Result: m, Session: runMsg(sess)}), nil
}

// recount sets a session's counters from its marks.
func (s *Server) recount(sessionID int64) (*store.Run, error) {
	sess, err := s.store.Run(sessionID)
	if err != nil {
		return nil, err
	}
	results, err := s.store.Results(sessionID)
	if err != nil {
		return nil, err
	}
	sess.Passed, sess.Failed, sess.Skipped = 0, 0, 0
	for _, r := range results {
		switch r.Outcome {
		case store.Pass:
			sess.Passed++
		case store.Skip:
			sess.Skipped++
		default:
			sess.Failed++
		}
	}
	sess.Done = sess.Passed + sess.Failed + sess.Skipped
	return sess, s.store.SaveRun(sess)
}

// manualResult publishes a mark (with its screenshots) and returns it.
func (s *Server) manualResult(projectID int64, res *store.Result, sess *store.Run) (*v1.Result, error) {
	shots, err := s.store.ShotsOf([]int64{res.ID})
	if err != nil {
		return nil, err
	}
	m := resultMsg(res, shots[res.ID])
	s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_ManualResult{ManualResult: &v1.ManualResult{ProjectId: projectID, Result: m, Session: runMsg(sess)}}})
	return m, nil
}

func (h *sessionService) AddScreenshot(ctx context.Context, req *connect.Request[v1.AddScreenshotRequest]) (*connect.Response[v1.AddScreenshotResponse], error) {
	s := h.s
	png := req.Msg.GetPng()
	if len(png) > MaxScreenshot {
		return nil, invalid("the screenshot is %d bytes; at most %d", len(png), MaxScreenshot)
	}
	if !bytes.HasPrefix(png, pngMagic) {
		return nil, invalid("the screenshot is not a PNG")
	}
	res, err := s.store.Result(req.Msg.GetResultId())
	if err != nil {
		return nil, storeErr(err)
	}
	if res.Type != config.Manual {
		return nil, invalid("screenshots go on manual marks; result %d is a %s test", res.ID, res.Type)
	}
	sh, err := s.store.AddShot(res.ID, png)
	if err != nil {
		return nil, storeErr(err)
	}
	if sess, err := s.store.Run(res.RunID); err == nil {
		s.manualResult(sess.ProjectID, res, sess)
	}
	return connect.NewResponse(&v1.AddScreenshotResponse{Screenshot: shotMsg(*sh)}), nil
}

func (h *sessionService) EndSession(ctx context.Context, req *connect.Request[v1.EndSessionRequest]) (*connect.Response[v1.EndSessionResponse], error) {
	sess, err := h.s.endSession(req.Msg.GetSessionId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.EndSessionResponse{Session: sess}), nil
}

// endSession closes a session: passed when no mark failed.
func (s *Server) endSession(id int64) (*v1.Run, error) {
	sess, err := s.store.Run(id)
	if err != nil {
		return nil, storeErr(err)
	}
	if sess.Kind != store.KindManual {
		return nil, invalid("run %d is not a test session", id)
	}
	if sess.State != store.StateRunning {
		return runMsg(sess), nil
	}
	if sess, err = s.recount(id); err != nil {
		return nil, storeErr(err)
	}
	now := time.Now().UTC()
	sess.FinishedAt = &now
	sess.State = store.StatePassed
	if sess.Failed > 0 {
		sess.State = store.StateFailed
	}
	if err := s.store.SaveRun(sess); err != nil {
		return nil, storeErr(err)
	}
	m := runMsg(sess)
	s.log.Info("test session ended", "run", sess.ID, "state", sess.State)
	s.hub.Publish(&v1.WatchResponse{Event: &v1.WatchResponse_RunFinished{RunFinished: &v1.RunFinished{Run: m}}})
	return m, nil
}
