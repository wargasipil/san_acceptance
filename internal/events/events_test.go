package events

import (
	"testing"
	"time"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
)

func changed(id int64) *v1.WatchResponse {
	return &v1.WatchResponse{Event: &v1.WatchResponse_ProjectChanged{ProjectChanged: &v1.ProjectChanged{ProjectId: id}}}
}

func output(run int64) *v1.WatchResponse {
	return &v1.WatchResponse{Event: &v1.WatchResponse_Output{Output: &v1.OutputLines{RunId: run, Lines: []string{"x"}}}}
}

func TestFanOutAndOutputFilter(t *testing.T) {
	t.Run("SA-010 every page gets the events", testFanOutAndOutputFilter)
}

func testFanOutAndOutputFilter(t *testing.T) {
	h := New()
	a := h.Subscribe(8, 0)
	b := h.Subscribe(8, 7)
	h.Publish(changed(1))
	h.Publish(output(7))
	h.Publish(output(8))
	if got := len(a.Events()); got != 1 {
		t.Errorf("a got %d events, want 1 (no output lines)", got)
	}
	if got := len(b.Events()); got != 2 {
		t.Errorf("b got %d events, want 2 (run 7's lines only)", got)
	}
	h.Unsubscribe(a)
	select {
	case <-a.Done():
	default:
		t.Error("Done not closed after Unsubscribe")
	}
	if h.Subscribers() != 1 {
		t.Errorf("%d subscribers", h.Subscribers())
	}
}

func TestSlowSubscriberGetsResync(t *testing.T) {
	t.Run("SA-010 a slow page is told to reload", testSlowSubscriberGetsResync)
}

func testSlowSubscriberGetsResync(t *testing.T) {
	h := New()
	slow := h.Subscribe(2, 0)
	fast := h.Subscribe(100, 0)
	start := time.Now()
	for i := range 50 {
		h.Publish(changed(int64(i)))
	}
	if time.Since(start) > time.Second {
		t.Error("Publish blocked on the slow subscriber")
	}
	if len(fast.Events()) != 50 {
		t.Errorf("fast got %d", len(fast.Events()))
	}
	select {
	case <-slow.Resync():
	default:
		t.Fatal("the slow subscriber was not told to resync")
	}
	slow.Drain()
	if len(slow.Events()) != 0 {
		t.Error("Drain left events")
	}
	// After the resync it gets new events again.
	h.Publish(changed(99))
	if e := <-slow.Events(); e.GetProjectChanged().GetProjectId() != 99 {
		t.Errorf("after resync: %v", e)
	}
}

func TestClose(t *testing.T) {
	h := New()
	s := h.Subscribe(1, 0)
	h.Close()
	select {
	case <-s.Done():
	default:
		t.Error("Close did not end the subscriber")
	}
	late := h.Subscribe(1, 0)
	select {
	case <-late.Done():
	default:
		t.Error("a subscriber after Close is not done")
	}
	h.Publish(changed(1)) // no panic, nobody to send to
}
