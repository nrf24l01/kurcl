package fixtures

import (
	"context"
	"io"
	"sync"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
)

// eventStreamBuffer bounds a fixture event subscriber. A real daemon disconnects
// or asks a slow client to resync rather than growing without bound; the fixture
// preserves that invariant by dropping the oldest queued event.
const eventStreamBuffer = 64

// eventStream is a bounded, context-cancellable fixture event stream. Unlike the
// static stream used for logs/traffic, it can receive typed events after the
// initial replay so F14's node removal is genuinely event-driven.
type eventStream struct {
	ctx    context.Context
	mu     sync.Mutex
	queue  []*kurclv1.Event
	notify chan struct{}
	closed chan struct{}
	once   sync.Once
}

var _ client.Stream[*kurclv1.Event] = (*eventStream)(nil)

func newEventStream(ctx context.Context) *eventStream {
	if ctx == nil {
		ctx = context.Background()
	}
	return &eventStream{
		ctx:    ctx,
		notify: make(chan struct{}, 1),
		closed: make(chan struct{}),
	}
}

// push appends one event without blocking. It returns false when the stream is
// already closed, so the client can prune it.
func (s *eventStream) push(ev *kurclv1.Event) bool {
	s.mu.Lock()
	select {
	case <-s.closed:
		s.mu.Unlock()
		return false
	default:
	}
	if len(s.queue) >= eventStreamBuffer {
		copy(s.queue, s.queue[1:])
		s.queue = s.queue[:len(s.queue)-1]
	}
	s.queue = append(s.queue, ev)
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
	return true
}

// Recv returns queued events, then waits for a live event, stream close or
// context cancellation. It never blocks the fixture signal handler.
func (s *eventStream) Recv() (*kurclv1.Event, error) {
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			ev := s.queue[0]
			s.queue = s.queue[1:]
			s.mu.Unlock()
			return ev, nil
		}
		s.mu.Unlock()
		select {
		case <-s.ctx.Done():
			return nil, io.EOF
		case <-s.closed:
			return nil, io.EOF
		case <-s.notify:
		}
	}
}

// Close unblocks Recv with io.EOF. It is safe to call more than once.
func (s *eventStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}
