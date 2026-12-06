package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// Invariant: once a membership reconcile completes, a CONNECTED projection must
// name a confirmed selection. Status is read under one lock, so this is a
// product-state invariant, not a multi-read/snapshot artefact.
//
// Reachable violation before the fix: a selection round clears the in-memory
// selection in `startRound`; if that round is cancelled by a membership change,
// `handleMembershipChanged`'s sticky branch (selector still has an active node)
// set StateConnected without restoring s.selection. The daemon then reported
// CONNECTED + no active node permanently, and `shouldRetry` excludes CONNECTED
// so nothing repaired it.
//
// This test is event-gated (no polling/sleep): it waits for the repair event a
// healthy handler emits. On the old code no repair ever arrives, so it fails.
func TestConnectedStatusAlwaysNamesSelectionAfterMembershipChange(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 5*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	// Simulate the reachable precondition: an in-flight round has cleared the
	// daemon selection while the selector still confirms the same active node.
	h.svc.mu.Lock()
	previous := h.svc.selection
	h.svc.selection = nil
	h.svc.mu.Unlock()
	if previous == nil {
		t.Fatal("precondition: no confirmed selection to work from")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Subscribe from the current cursor so only events produced after the trigger
	// are observed (no replay of the initial connect).
	sequence, snapshotID := h.svc.hub.Latest()
	events, err := h.svc.WatchEvents(ctx, EventCursor{Sequence: sequence, SnapshotID: snapshotID}, 0)
	if err != nil {
		t.Fatalf("WatchEvents() error = %v", err)
	}

	h.svc.NotifyPoolChanged()

	for {
		select {
		case <-ctx.Done():
			status, _ := h.svc.Status(context.Background())
			t.Fatalf("no selection repair event arrived (state=%s selection=%v)", status.State, status.Selection)
		case event, ok := <-events:
			if !ok {
				t.Fatal("event stream closed without a repair event")
			}
			if event.Kind == EventSelectionChanged && event.Selection != nil {
				if event.Selection.NodeID != previous.NodeID {
					t.Fatalf("restored selection = %q, want %q", event.Selection.NodeID, previous.NodeID)
				}
				status, err := h.svc.Status(context.Background())
				if err != nil {
					t.Fatalf("Status() error = %v", err)
				}
				if status.State == StateConnected && status.Selection == nil {
					t.Fatal("CONNECTED projection still has no selection after repair")
				}
				return
			}
		}
	}
}

// A coherent snapshot must also agree: state CONNECTED, selection present, and
// exactly one node marked active with that same ID.
func TestSnapshotConnectedProjectionIsCoherent(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 5*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	snapshot, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if snapshot.Status.State != StateConnected {
		t.Fatalf("state = %s, want CONNECTED", snapshot.Status.State)
	}
	if snapshot.Status.Selection == nil {
		t.Fatal("snapshot CONNECTED status has no selection")
	}
	active := make([]string, 0, 1)
	for _, view := range snapshot.Nodes {
		if view.Active {
			active = append(active, string(view.Node.ID))
		}
	}
	if len(active) != 1 {
		t.Fatalf("active nodes = %v, want exactly one", active)
	}
	if active[0] != string(snapshot.Status.Selection.NodeID) {
		t.Fatalf("active node %q != selection %q", active[0], snapshot.Status.Selection.NodeID)
	}
}
