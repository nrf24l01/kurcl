package fixtures

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

func fixedClock() FixedClock {
	return FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func TestF10PhaseLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewClient(MustLookup(F10), fixedClock())
	if got := c.Phase(); got != PhaseOnline {
		t.Fatalf("initial phase = %q, want online", got)
	}
	resp, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("online snapshot: %v", err)
	}
	if len(resp.GetNodes()) != 18 {
		t.Fatalf("online nodes = %d, want 18", len(resp.GetNodes()))
	}
	stream, err := c.WatchEvents(ctx, &kurclv1.WatchEventsRequest{After: &kurclv1.EventCursor{Sequence: 42}})
	if err != nil {
		t.Fatalf("online WatchEvents: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := stream.Recv(); err != nil {
			t.Fatalf("initial event %d: %v", i, err)
		}
	}

	if !c.AdvanceScenario() {
		t.Fatal("first advance was a no-op")
	}
	if got := c.Phase(); got != PhaseOffline {
		t.Fatalf("phase after signal 1 = %q, want offline", got)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("offline event stream = %v, want EOF", err)
	}
	if _, err := c.Snapshot(ctx); !errors.Is(err, ErrDaemonUnreachable) {
		t.Fatalf("offline snapshot = %v, want ErrDaemonUnreachable", err)
	}
	if _, err := c.WatchEvents(ctx, &kurclv1.WatchEventsRequest{}); !errors.Is(err, ErrDaemonUnreachable) {
		t.Fatalf("offline WatchEvents = %v, want ErrDaemonUnreachable", err)
	}

	if !c.AdvanceScenario() {
		t.Fatal("second advance was a no-op")
	}
	if got := c.Phase(); got != PhaseRecovered {
		t.Fatalf("phase after signal 2 = %q, want recovered", got)
	}
	resp, err = c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("recovered snapshot: %v", err)
	}
	if got := resp.GetCursor().GetSequence(); got != 45 {
		t.Fatalf("recovered cursor = %d, want 45 (no replay of consumed events)", got)
	}
	if c.AdvanceScenario() {
		t.Fatal("third signal changed a final phase")
	}
}

func TestF14RemovalIsEventDrivenAndIdempotent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewClient(MustLookup(F14), fixedClock())
	resp, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}
	if len(resp.GetNodes()) != 18 {
		t.Fatalf("initial nodes = %d, want 18", len(resp.GetNodes()))
	}
	if got := resp.GetStatus().GetSelection().GetNodeId(); got != "n-fi-3-main" {
		t.Fatalf("initial active = %q", got)
	}
	stream, err := c.WatchEvents(ctx, &kurclv1.WatchEventsRequest{After: &kurclv1.EventCursor{Sequence: 42}})
	if err != nil {
		t.Fatalf("WatchEvents: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := stream.Recv(); err != nil {
			t.Fatalf("initial event %d: %v", i, err)
		}
	}

	if !c.AdvanceScenario() {
		t.Fatal("first F14 signal was a no-op")
	}
	if got := c.Phase(); got != PhaseNodeRemoved {
		t.Fatalf("phase = %q, want node-removed", got)
	}
	ev, err := stream.Recv()
	if err != nil {
		t.Fatalf("removal event: %v", err)
	}
	nc := ev.GetNodesChanged()
	if nc == nil {
		t.Fatalf("removal event payload = %T, want NodesChanged", ev.GetPayload())
	}
	if got := nc.GetChangedNodeIds(); len(got) != 1 || got[0] != "n-fi-3-main" {
		t.Fatalf("changed node ids = %v", got)
	}
	resp, err = c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("post-removal snapshot: %v", err)
	}
	if len(resp.GetNodes()) != 17 {
		t.Fatalf("post-removal nodes = %d, want 17", len(resp.GetNodes()))
	}
	if got := resp.GetStatus().GetSelection().GetNodeId(); got != "n-fi-3-alt" {
		t.Fatalf("post-removal active = %q, want n-fi-3-alt", got)
	}
	for _, n := range resp.GetNodes() {
		if n.GetId() == "n-fi-3-main" {
			t.Fatal("removed node is still in the snapshot")
		}
	}

	// Repeating the signal must not remove another node or emit another event.
	if c.AdvanceScenario() {
		t.Fatal("second F14 signal changed a final phase")
	}
	resp, err = c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("idempotent snapshot: %v", err)
	}
	if len(resp.GetNodes()) != 17 {
		t.Fatalf("idempotent nodes = %d, want 17", len(resp.GetNodes()))
	}
	for _, call := range c.Calls() {
		if strings.HasPrefix(call, "SelectNode") {
			t.Fatalf("fixture transition selected a node: %s", call)
		}
	}
}

func TestAdvanceScenarioConcurrent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewClient(MustLookup(F14), fixedClock())
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.Snapshot(ctx)
			_ = c.Phase()
			stream, err := c.WatchEvents(ctx, &kurclv1.WatchEventsRequest{After: &kurclv1.EventCursor{Sequence: 42}})
			if err == nil {
				_ = stream.Close()
			}
			c.AdvanceScenario()
		}()
	}
	wg.Wait()
	if got := c.Phase(); got != PhaseNodeRemoved {
		t.Fatalf("final phase = %q, want node-removed", got)
	}
	resp, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(resp.GetNodes()) != 17 {
		t.Fatalf("nodes = %d, want 17", len(resp.GetNodes()))
	}
}

func TestEventStreamBoundedAndContextCancellable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := newEventStream(ctx)
	for i := 0; i < eventStreamBuffer+10; i++ {
		s.push(&kurclv1.Event{Sequence: uint64(i + 1)})
	}
	s.mu.Lock()
	queued := len(s.queue)
	s.mu.Unlock()
	if queued > eventStreamBuffer {
		t.Fatalf("event queue grew to %d, want <= %d", queued, eventStreamBuffer)
	}
	first, err := s.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if got := first.GetSequence(); got != 11 {
		t.Fatalf("first retained event = %d, want 11 (oldest dropped)", got)
	}
	for {
		s.mu.Lock()
		empty := len(s.queue) == 0
		s.mu.Unlock()
		if empty {
			break
		}
		if _, err := s.Recv(); err != nil {
			t.Fatalf("drain: %v", err)
		}
	}

	done := make(chan error, 1)
	go func() {
		_, err := s.Recv()
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("Recv after cancellation = %v, want EOF", err)
		}
	case <-time.After(time.Second):
		t.Fatal("context cancellation did not unblock Recv")
	}
}
