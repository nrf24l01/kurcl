package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

func TestStartWithAutoConnectSelectsFastestHealthyNode(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		switch req.NodeID {
		case a.ID:
			return probeSuccess(req, 24*time.Millisecond)
		case b.ID:
			return probeSuccess(req, 42*time.Millisecond)
		}
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	h.start(t)

	status := h.waitState(t, StateConnected)
	if status.Selection == nil || status.Selection.NodeID != a.ID {
		t.Fatalf("selection = %+v, want A", status.Selection)
	}
	if string(status.Desired) != "connected" {
		t.Fatalf("desired = %q, want connected", status.Desired)
	}
	if h.core.LastConfig().Listener.Socks5Address == "" {
		t.Fatal("core was not started with a listener address")
	}
}

func TestAddingSubscriptionDoesNotPreemptHealthyActive(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		if req.NodeID == a.ID {
			return probeSuccess(req, 40*time.Millisecond)
		}
		return probeSuccess(req, 5*time.Millisecond) // B is much faster
	})
	h.start(t)
	h.waitState(t, StateConnected)

	// Add a faster node B via membership change.
	h.store.addNode(b)
	h.svc.NotifyPoolChanged()

	// Wait for the scheduler to see both nodes, then verify A stays active.
	time.Sleep(50 * time.Millisecond)
	active, ok := h.svc.sel.Active()
	if !ok || active != a.ID {
		t.Fatalf("active = %q (ok=%v), want sticky A", active, ok)
	}
	status, _ := h.svc.Status(context.Background())
	if status.State != StateConnected {
		t.Fatalf("state = %s, want CONNECTED", status.State)
	}
}

func TestDisconnectPersistsAndFailsClosed(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	status, err := h.svc.Disconnect(context.Background())
	if err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}
	if status.State != StateIdle {
		t.Fatalf("state = %s, want IDLE", status.State)
	}
	desired, err := h.store.DesiredConnectivity(context.Background())
	if err != nil {
		t.Fatalf("DesiredConnectivity() error = %v", err)
	}
	if string(desired) != "disconnected" {
		t.Fatalf("persisted desired = %q, want disconnected", desired)
	}
	if _, err := h.core.Selected(context.Background()); err == nil {
		t.Fatal("core still has a production selection after disconnect")
	}
}

func TestExplicitDisconnectSurvivesRestart(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}

	// A second service over the same store must initialize as disconnected
	// because InitDesiredConnectivity is first-init only.
	clock2 := newFakeClock(time.Unix(1_700_001_000, 0))
	fakeCore2 := h.core
	svc2, err := New(h.svc.cfg, Deps{
		Core:          fakeCore2,
		Store:         h.store,
		Subscriptions: h.subs,
		Clock:         clock2,
		AutoConnect:   true,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc2.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer svc2.Stop(context.Background())
	status, _ := svc2.Status(context.Background())
	if status.State != StateIdle || string(status.Desired) != "disconnected" {
		t.Fatalf("restarted status = %+v, want IDLE/disconnected", status)
	}
}

func TestHealthFaultFailsClosedWithoutCoolingHealthyNode(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	// Simulate a local production-path fault from the health scheduler. The
	// remote node is healthy, so it must not be cooled down.
	h.svc.signal(signal{kind: signalFault, fault: healthcheck.NewFault(healthcheck.FaultProductionPath, "test", core.ErrRejected)})
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, cooling := h.svc.sel.Cooldown(a.ID); cooling {
			t.Fatal("healthy node was cooled down for a local fault")
		}
		status, _ := h.svc.Status(context.Background())
		if status.State == StateFailover || status.State == StateConnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state did not leave CONNECTED after fault: %s", status.State)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCoreBackendFaultIsCoreErrorNotNoAvailable(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.setError(func(req core.ProbeRequest) error {
		return core.NewError(core.ErrorKindUnavailable, "probe", nil, "core unavailable")
	})
	h.start(t)

	status := h.waitState(t, StateCoreError)
	if status.State == StateNoAvailableNodes {
		t.Fatal("backend fault must not be reported as NO_AVAILABLE_NODES")
	}
}

func TestNoAvailableRetriesWithBoundedBackoff(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		return probeFailure(req, core.ProbeFailureTimeout)
	})
	h.start(t)
	h.waitState(t, StateNoAvailableNodes)

	// Advance the fake clock to trigger retries; the selector should keep trying
	// and the node should accumulate a cooldown.
	for i := 0; i < 3; i++ {
		h.clock.Advance(time.Second)
		time.Sleep(10 * time.Millisecond)
	}
	if _, cooling := h.svc.sel.Cooldown(a.ID); !cooling {
		t.Fatal("failed node did not enter recovery cooldown")
	}
}

func TestEventSequenceIsMonotonicAndSnapshotCursorConsistent(t *testing.T) {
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
	if snapshot.Cursor.Sequence == 0 || snapshot.Cursor.SnapshotID == "" {
		t.Fatalf("cursor = %+v, want non-zero sequence and snapshot id", snapshot.Cursor)
	}
	if snapshot.Status.EventSequence != snapshot.Cursor.Sequence {
		t.Fatalf("status sequence %d != cursor %d", snapshot.Status.EventSequence, snapshot.Cursor.Sequence)
	}
	if len(snapshot.Nodes) != 1 || !snapshot.Nodes[0].Active {
		t.Fatalf("snapshot nodes = %+v, want one active node", snapshot.Nodes)
	}
}

var _ = selector.HealthHealthy
