package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// TestFirstUsableSubscriptionTriggersAutoConnect verifies that with auto-connect
// enabled and an initially empty pool, adding the first usable node starts a
// connection without an explicit Connect command.
func TestFirstUsableSubscriptionTriggersAutoConnect(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)

	// With an empty pool the daemon must fail closed and report no available
	// nodes, not crash.
	h.waitState(t, StateNoAvailableNodes)

	a := testNode(t, "A")
	h.store.addNode(a)
	h.svc.NotifyPoolChanged()

	status := h.waitState(t, StateConnected)
	if status.Selection == nil || status.Selection.NodeID != a.ID {
		t.Fatalf("selection = %+v, want A after first subscription", status.Selection)
	}
}

// TestAutoConnectDisabledStaysIdle verifies auto_connect=false keeps the daemon
// idle until an explicit Connect.
func TestAutoConnectDisabledStaysIdle(t *testing.T) {
	a := testNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	coreImpl := newFakeCore(t, script, []node.Node{a})
	store := newFakeStore()
	store.addNode(a)
	subs := &fakeSubs{store: store}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	svc, err := New(DefaultConfig(), Deps{
		Core: coreImpl, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: false,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer svc.Stop(context.Background())

	status, _ := svc.Status(context.Background())
	if status.State != StateIdle || string(status.Desired) != "disconnected" {
		t.Fatalf("status = %+v, want IDLE/disconnected", status)
	}
}
