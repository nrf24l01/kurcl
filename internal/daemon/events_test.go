package daemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/events"
	"github.com/Technik12345/kurcl/internal/node"
)

func TestWatchEventsReplaysAfterCursor(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	snapshot, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}

	// Publish a few more events, then subscribe from the snapshot cursor.
	h.svc.NotifyPoolChanged()
	h.svc.NotifyPoolChanged()
	time.Sleep(50 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := h.svc.WatchEvents(ctx, snapshot.Cursor, 0)
	if err != nil {
		t.Fatalf("WatchEvents() error = %v", err)
	}
	select {
	case event, ok := <-ch:
		if !ok {
			t.Fatal("event channel closed unexpectedly")
		}
		if event.Sequence <= snapshot.Cursor.Sequence {
			t.Fatalf("replayed event sequence %d <= cursor %d", event.Sequence, snapshot.Cursor.Sequence)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replayed event")
	}
}

func TestWatchEventsGapRequiresResync(t *testing.T) {
	hub := events.NewHubWithQueue[Event](2, 2)
	// Fill beyond the replay window.
	for i := 0; i < 5; i++ {
		hub.Publish(time.Now(), Event{Kind: EventStatusChanged})
	}
	if _, err := hub.SubscribeLimit(1, 0); !errors.Is(err, events.ErrResyncRequired) {
		t.Fatalf("SubscribeLimit(stale) error = %v, want ErrResyncRequired", err)
	}

	// The daemon surfaces the same error so a client resnapshots.
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.WatchEvents(context.Background(), EventCursor{Sequence: 1 << 40}, 0); !errors.Is(err, events.ErrResyncRequired) {
		t.Fatalf("WatchEvents(future cursor) error = %v, want ErrResyncRequired", err)
	}
}

func TestMultipleEventClientsAreIndependent(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	snapshot, _ := h.svc.Snapshot(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	slowCtx, slowCancel := context.WithCancel(context.Background())
	defer slowCancel()
	slow, err := h.svc.WatchEvents(slowCtx, snapshot.Cursor, 0)
	if err != nil {
		t.Fatalf("slow WatchEvents() error = %v", err)
	}
	_ = slow // never drained

	fast, err := h.svc.WatchEvents(ctx, snapshot.Cursor, 0)
	if err != nil {
		t.Fatalf("fast WatchEvents() error = %v", err)
	}
	for i := 0; i < 5; i++ {
		h.svc.NotifyPoolChanged()
	}
	select {
	case <-fast:
	case <-time.After(2 * time.Second):
		t.Fatal("fast client did not receive an event while a slow client stalled")
	}
}

func TestSelectManualNodeBecomesSticky(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		if req.NodeID == a.ID {
			return probeSuccess(req, 10*time.Millisecond)
		}
		return probeSuccess(req, 30*time.Millisecond)
	})
	h.start(t)
	// Automatic selection picks A (fastest).
	h.waitState(t, StateConnected)

	// Manual selection of B, even though A is faster.
	_, err := h.svc.SelectNode(context.Background(), string(b.ID))
	if err != nil {
		t.Fatalf("SelectNode() error = %v", err)
	}
	// Selection is asynchronous; wait until B is confirmed active.
	status := h.waitSelection(t, b.ID)
	if status.State != StateConnected {
		t.Fatalf("state = %s, want CONNECTED", status.State)
	}
	// B stays active despite A being faster.
	time.Sleep(50 * time.Millisecond)
	active, _ := h.svc.sel.Active()
	if active != b.ID {
		t.Fatalf("active = %q, want sticky manual B", active)
	}
}
