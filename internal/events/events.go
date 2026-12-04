// Package events is the server's change feed: a publish/subscribe hub with
// a buffered channel per subscriber. Publishing never blocks: a subscriber
// whose buffer is full misses the event and is told to resync instead.
package events

import (
	"sync"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
)

// Hub fans events out to its subscribers.
type Hub struct {
	mu     sync.Mutex
	subs   map[*Sub]struct{}
	closed bool
}

// New makes an empty hub.
func New() *Hub { return &Hub{subs: map[*Sub]struct{}{}} }

// Sub is one subscriber (one open Watch stream).
type Sub struct {
	ch        chan *v1.WatchResponse
	resync    chan struct{}
	done      chan struct{}
	once      sync.Once
	outputRun int64
}

// Subscribe adds a subscriber with a buffer of n events. It gets the
// output lines of run outputRun (0: none) besides every other event.
func (h *Hub) Subscribe(n int, outputRun int64) *Sub {
	s := &Sub{ch: make(chan *v1.WatchResponse, n), resync: make(chan struct{}, 1), done: make(chan struct{}), outputRun: outputRun}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		s.close()
		return s
	}
	h.subs[s] = struct{}{}
	return s
}

// Unsubscribe removes a subscriber.
func (h *Hub) Unsubscribe(s *Sub) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
	s.close()
}

// Publish sends an event to every subscriber without waiting. A subscriber
// whose buffer is full is marked to resync.
func (h *Hub) Publish(e *v1.WatchResponse) {
	out := e.GetOutput()
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if out != nil && s.outputRun != out.GetRunId() {
			continue
		}
		select {
		case s.ch <- e:
		default:
			select {
			case s.resync <- struct{}{}:
			default:
			}
		}
	}
}

// Subscribers counts the subscribers.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Close ends every subscriber (Done closes) and refuses new ones.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		s.close()
		delete(h.subs, s)
	}
}

func (s *Sub) close() { s.once.Do(func() { close(s.done) }) }

// Events delivers the events.
func (s *Sub) Events() <-chan *v1.WatchResponse { return s.ch }

// Resync fires when events were dropped for this subscriber.
func (s *Sub) Resync() <-chan struct{} { return s.resync }

// Done closes when the subscriber is removed or the hub closes.
func (s *Sub) Done() <-chan struct{} { return s.done }

// Drain throws away the events waiting (they are stale after a resync).
func (s *Sub) Drain() {
	for {
		select {
		case <-s.ch:
		default:
			return
		}
	}
}
