package tui

import (
	"context"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/charmbracelet/x/ansi"
)

// TestF10RootObservesClientDisconnectAndRecovery proves F10's offline/recovered
// states come from real client errors and the root's normal reconnect/resnapshot
// path: no rendered field is mutated by the fixture.
func TestF10RootObservesClientDisconnectAndRecovery(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F10, 120, 40)
	if m.snap.RPCOffline {
		t.Fatal("F10 started offline; it must start online")
	}
	m.opts.DisableLiveTicks = false // exercise the root reconnect scheduler

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := fake.WatchEvents(ctx, &kurclv1.WatchEventsRequest{After: &kurclv1.EventCursor{Sequence: m.lastEventSeq}})
	if err != nil {
		t.Fatalf("WatchEvents: %v", err)
	}
	m.eventGen++
	m.eventStream = stream
	for i := 0; i < 3; i++ {
		if _, err := stream.Recv(); err != nil {
			t.Fatalf("initial event %d: %v", i, err)
		}
	}

	if !fake.AdvanceScenario() {
		t.Fatal("first F10 signal was a no-op")
	}
	if _, err := stream.Recv(); err != io.EOF {
		t.Fatalf("offline event stream = %v, want EOF", err)
	}
	_, reconnect := m.Update(eventMsg{gen: m.eventGen, stream: stream, err: io.EOF})
	if reconnect == nil {
		t.Fatal("event-stream EOF did not schedule the root reconnect")
	}

	// Simulate the reconnect tick's snapshot request against the real client.
	snap := loadSnapshotCmd(m.ctx, fake, m.snapshotPending, m.snapshotEpoch)()
	if _, ok := snap.(snapshotMsg); !ok {
		t.Fatalf("snapshot command returned %T", snap)
	}
	m.Update(snap)
	if !m.snap.RPCOffline || !m.snap.Stale {
		t.Fatalf("offline state not marked stale/offline: offline=%v stale=%v", m.snap.RPCOffline, m.snap.Stale)
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "DAEMON UNREACHABLE") {
		t.Fatalf("offline frame missing daemon-unreachable state:\n%s", plain)
	}
	if !strings.Contains(plain, "Daemon unreachable — live actions disabled") {
		t.Fatalf("offline frame missing disabled-live-actions notice:\n%s", plain)
	}

	before := len(fake.Calls())
	if _, cmd := m.Update(pages.Reconnect{}); cmd == nil {
		t.Fatal("offline reconnect action produced no user-visible response")
	}
	for _, call := range fake.Calls()[before:] {
		if call == "Reconnect" {
			t.Fatal("offline live action reached the RPC client")
		}
	}

	if !fake.AdvanceScenario() {
		t.Fatal("second F10 signal was a no-op")
	}
	snap = loadSnapshotCmd(m.ctx, fake, m.snapshotPending, m.snapshotEpoch)()
	m.Update(snap)
	if m.snap.RPCOffline || m.snap.Stale {
		t.Fatalf("recovered state stayed stale/offline: offline=%v stale=%v", m.snap.RPCOffline, m.snap.Stale)
	}
	plain = ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "CONNECTED") {
		t.Fatalf("recovered frame is not connected:\n%s", plain)
	}
}

// TestF14RootReloadsOnNodesChangedWithStableCursor proves the removal reaches
// the root as a typed event, the resnapshot has 17 nodes, and the cursor moves
// without any SelectNode RPC or production-selection change.
func TestF14RootReloadsOnNodesChangedWithStableCursor(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F14, 120, 40)
	if got := len(m.snap.Nodes); got != 18 {
		t.Fatalf("initial nodes = %d, want 18", got)
	}
	if got := m.snap.ActiveNodeID(); got != "n-fi-3-main" {
		t.Fatalf("initial active = %q", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := fake.WatchEvents(ctx, &kurclv1.WatchEventsRequest{After: &kurclv1.EventCursor{Sequence: m.lastEventSeq}})
	if err != nil {
		t.Fatalf("WatchEvents: %v", err)
	}
	m.eventGen++
	m.eventStream = stream
	for i := 0; i < 3; i++ {
		if _, err := stream.Recv(); err != nil {
			t.Fatalf("initial event %d: %v", i, err)
		}
	}

	if !fake.AdvanceScenario() {
		t.Fatal("first F14 signal was a no-op")
	}
	ev, err := stream.Recv()
	if err != nil {
		t.Fatalf("removal event: %v", err)
	}
	if ev.GetNodesChanged() == nil {
		t.Fatalf("removal payload = %T, want NodesChanged", ev.GetPayload())
	}
	_, cmd := m.Update(eventMsg{gen: m.eventGen, stream: stream, event: ev})
	if cmd == nil {
		t.Fatal("NodesChanged event did not request a resnapshot")
	}
	// Execute the real snapshot request handleEvent queued and deliver it.
	snap := loadSnapshotCmd(m.ctx, fake, m.snapshotPending, m.snapshotEpoch)()
	m.Update(snap)

	if got := len(m.snap.Nodes); got != 17 {
		t.Fatalf("post-removal nodes = %d, want 17", got)
	}
	if got := m.snap.ActiveNodeID(); got != "n-fi-3-alt" {
		t.Fatalf("post-removal active = %q, want n-fi-3-alt", got)
	}
	for _, call := range fake.Calls() {
		if strings.HasPrefix(call, "SelectNode") {
			t.Fatalf("fixture removal selected a node: %s", call)
		}
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Nodes (17)") {
		t.Fatalf("post-removal frame does not show 17 nodes:\n%s", plain)
	}
	if strings.Contains(plain, "Finland 3 · main") {
		t.Fatalf("removed node is still rendered:\n%s", plain)
	}
	var found bool
	for _, line := range strings.Split(plain, "\n") {
		if strings.Contains(line, "Finland 3 · alt") && strings.Contains(line, "›") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("cursor did not move to the nearest surviving row:\n%s", plain)
	}

	// A repeated fixture signal is idempotent: same 17-node snapshot, no
	// additional event or production selection.
	if fake.AdvanceScenario() {
		t.Fatal("second F14 signal changed a final phase")
	}
	resp, err := fake.Snapshot(ctx)
	if err != nil {
		t.Fatalf("idempotent snapshot: %v", err)
	}
	if len(resp.GetNodes()) != 17 {
		t.Fatalf("idempotent snapshot nodes = %d, want 17", len(resp.GetNodes()))
	}
}

// Ensure the test above uses the same tea message type the root emits.
var _ tea.Msg = snapshotMsg{}
