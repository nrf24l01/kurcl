// Package events provides Kurcl's bounded, sequenced event hub.
//
// The hub assigns strictly monotonic per-daemon sequence numbers to typed
// events, retains a bounded replay window and fans out to independent
// subscribers. Slow subscribers are disconnected rather than blocking the
// daemon; a cursor that has fallen outside the replay window (or is ahead of the
// producer) receives ErrResyncRequired so the client can fetch a new snapshot.
//
// The hub is generic over the payload type so the daemon can publish its own
// neutral domain events without exposing them to transport-specific code.
package events

import (
	"errors"
	"sync"
	"time"
)

// ErrResyncRequired is returned when a cursor cannot be satisfied from the
// bounded replay window. Callers must fetch a fresh snapshot and restart their
// subscription from the snapshot's cursor.
var ErrResyncRequired = errors.New("events: resync required")

// ErrClosed is returned once the hub has been closed.
var ErrClosed = errors.New("events: hub closed")

// DefaultQueueSize bounds each subscriber's delivery queue. When a subscriber
// falls this far behind it is disconnected (its channel is closed) rather than
// allowing unbounded memory growth or blocking the publisher.
const DefaultQueueSize = 128

// Record is one sequenced event with its payload.
type Record[T any] struct {
	Sequence uint64
	At       time.Time
	Snapshot string
	Value    T
}

// Subscription is an independent, bounded consumer of the hub.
type Subscription[T any] struct {
	C <-chan Record[T]

	hub  *Hub[T]
	id   uint64
	once sync.Once
}

// Close ends the subscription and releases its resources. It is idempotent.
func (s *Subscription[T]) Close() {
	if s == nil || s.hub == nil {
		return
	}
	s.once.Do(func() { s.hub.unsubscribe(s.id) })
}

type subscriber[T any] struct {
	C         chan Record[T]
	dropped   bool
	remaining int
}

// Hub is a bounded, sequenced fan-out event log.
type Hub[T any] struct {
	mu         sync.Mutex
	capacity   int
	queueSize  int
	window     []Record[T]
	firstSeq   uint64
	nextSeq    uint64
	published  uint64
	snapshotID string
	subs       map[uint64]*subscriber[T]
	nextSub    uint64
	closed     bool
}

// Stats is a bounded-history retention projection.
type Stats struct {
	Capacity      int
	Retained      int
	FirstSequence uint64
	LastSequence  uint64
	Published     uint64
	Dropped       uint64
}

// NewHub creates a hub retaining at most capacity events for replay. A capacity
// below 1 is raised to 1. Each subscriber queue is bounded by DefaultQueueSize.
func NewHub[T any](capacity int) *Hub[T] {
	return NewHubWithQueue[T](capacity, DefaultQueueSize)
}

// NewHubWithQueue is NewHub with an explicit per-subscriber queue bound. It is
// primarily for deterministic overflow tests.
func NewHubWithQueue[T any](capacity, queueSize int) *Hub[T] {
	if capacity < 1 {
		capacity = 1
	}
	if queueSize < 1 {
		queueSize = 1
	}
	return &Hub[T]{
		capacity:  capacity,
		queueSize: queueSize,
		nextSeq:   1,
		subs:      make(map[uint64]*subscriber[T]),
	}
}

// SetSnapshotID records the identifier of the snapshot that the next published
// event belongs to. Clients compare it to detect a daemon restart/revision
// change that requires a resnapshot even when sequence numbers happen to match.
func (h *Hub[T]) SetSnapshotID(id string) {
	h.mu.Lock()
	h.snapshotID = id
	h.mu.Unlock()
}

// SnapshotID returns the current snapshot identifier.
func (h *Hub[T]) SnapshotID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshotID
}

// Publish appends a value and returns its assigned sequence. Publishing after
// Close is a no-op that returns the last assigned sequence.
func (h *Hub[T]) Publish(at time.Time, value T) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		if h.nextSeq == 0 {
			return 0
		}
		return h.nextSeq - 1
	}
	seq := h.nextSeq
	h.nextSeq++
	h.published++
	rec := Record[T]{Sequence: seq, At: at, Snapshot: h.snapshotID, Value: value}
	h.window = append(h.window, rec)
	if len(h.window) > h.capacity {
		overflow := len(h.window) - h.capacity
		h.window = append([]Record[T](nil), h.window[overflow:]...)
	}
	h.firstSeq = h.window[0].Sequence
	for id, sub := range h.subs {
		h.deliverLocked(id, sub, rec)
	}
	return seq
}

// Latest reports the most recently assigned sequence and the snapshot ID.
func (h *Hub[T]) Latest() (uint64, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.nextSeq == 0 {
		return 0, h.snapshotID
	}
	return h.nextSeq - 1, h.snapshotID
}

// Stats reports the bounded retention window. Dropped counts events that have
// fallen out of the window (published minus retained).
func (h *Hub[T]) Stats() Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	stats := Stats{
		Capacity:  h.capacity,
		Retained:  len(h.window),
		Published: h.published,
	}
	if len(h.window) > 0 {
		stats.FirstSequence = h.window[0].Sequence
		stats.LastSequence = h.window[len(h.window)-1].Sequence
	}
	if stats.Published > uint64(stats.Retained) {
		stats.Dropped = stats.Published - uint64(stats.Retained)
	}
	return stats
}

// RecordsAfter returns retained records with a sequence strictly greater than
// after, bounded to the most recent max records when max > 0. It is used for
// finite replay (for example non-following log reads). A cursor outside the
// window returns ErrResyncRequired.
func (h *Hub[T]) RecordsAfter(after uint64, max int) ([]Record[T], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	latest := uint64(0)
	if h.nextSeq > 0 {
		latest = h.nextSeq - 1
	}
	if after > latest {
		return nil, ErrResyncRequired
	}
	if after != 0 && (len(h.window) == 0 || after+1 < h.firstSeq) {
		return nil, ErrResyncRequired
	}
	out := make([]Record[T], 0, len(h.window))
	for _, rec := range h.window {
		if rec.Sequence > after {
			out = append(out, rec)
		}
	}
	if max > 0 && len(out) > max {
		out = out[len(out)-max:]
	}
	return out, nil
}

// Subscribe returns a subscription that first replays retained events with a
// sequence strictly greater than after, then continues with live events. A
// cursor of 0 subscribes from the oldest retained event. If the cursor is
// outside the replay window, ErrResyncRequired is returned.
//
// The caller owns the subscription and must Close it.
func (h *Hub[T]) Subscribe(after uint64) (*Subscription[T], error) {
	return h.SubscribeLimit(after, 0)
}

// SubscribeLimit is Subscribe with a maximum replay count. maxReplay=0 means
// the whole bounded window. When the gap exceeds maxReplay, ErrResyncRequired is
// returned instead of replaying an unbounded history.
func (h *Hub[T]) SubscribeLimit(after uint64, maxReplay uint32) (*Subscription[T], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errors.Join(ErrResyncRequired, ErrClosed)
	}
	latest := uint64(0)
	if h.nextSeq > 0 {
		latest = h.nextSeq - 1
	}
	// A zero cursor means "everything currently retained" only when the window
	// has not discarded older events; otherwise the client must resnapshot.
	if after > latest {
		return nil, ErrResyncRequired
	}
	if after != 0 {
		if len(h.window) == 0 || after+1 < h.firstSeq {
			return nil, ErrResyncRequired
		}
	}
	pending := make([]Record[T], 0, len(h.window))
	for _, rec := range h.window {
		if rec.Sequence > after {
			pending = append(pending, rec)
		}
	}
	if maxReplay > 0 && len(pending) > int(maxReplay) {
		return nil, ErrResyncRequired
	}

	id := h.nextSub
	h.nextSub++
	// The queue must hold every replayed event plus a live burst so replay never
	// immediately overflows the subscriber. Sizing it as len(pending)+queueSize
	// guarantees a replaying client keeps at least queueSize live slots after the
	// backlog drains.
	queueCap := len(pending) + h.queueSize
	sub := &subscriber[T]{C: make(chan Record[T], queueCap)}
	for _, rec := range pending {
		sub.C <- rec
	}
	h.subs[id] = sub
	return &Subscription[T]{C: sub.C, hub: h, id: id}, nil
}

func (h *Hub[T]) deliverLocked(id uint64, sub *subscriber[T], rec Record[T]) {
	if sub.dropped {
		return
	}
	select {
	case sub.C <- rec:
	default:
		// Bounded backpressure: disconnect rather than block or grow.
		sub.dropped = true
		close(sub.C)
		delete(h.subs, id)
	}
}

func (h *Hub[T]) unsubscribe(id uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if sub, ok := h.subs[id]; ok {
		delete(h.subs, id)
		close(sub.C)
	}
}

// Close disconnects every subscriber and prevents further publishing. It is
// idempotent.
func (h *Hub[T]) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for id, sub := range h.subs {
		delete(h.subs, id)
		close(sub.C)
	}
}

// SubscriberCount reports the number of live subscriptions. It is intended for
// tests and diagnostics.
func (h *Hub[T]) SubscriberCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}
