package daemon

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// TestRealClockRunStopsPromptly guards against a busy-spin loop and verifies that
// context cancellation shuts the service (and its core) down within a bounded
// time on the real clock. A fake-clock test would not catch a spin.
func TestRealClockRunStopsPromptly(t *testing.T) {
	a := testNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 2*time.Millisecond)
	})
	coreImpl := newFakeCore(t, script, []node.Node{a})
	store := newFakeStore()
	store.addNode(a)
	subs := &fakeSubs{store: store}

	cfg := DefaultConfig()
	cfg.SubscriptionTick = 50 * time.Millisecond
	cfg.RetryInitial = 20 * time.Millisecond
	cfg.RetryMax = 100 * time.Millisecond
	svc, err := New(cfg, Deps{Core: coreImpl, Store: store, Subscriptions: subs, AutoConnect: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- svc.Run(runCtx) }()

	waitForState(t, svc, StateConnected, 2*time.Second)

	// Let the loop idle for a few subscription ticks; a busy-spin would still
	// pass here, but the bounded stop below would fail.
	time.Sleep(120 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() returned error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run() did not return promptly after context cancellation")
	}
	if _, err := coreImpl.Selected(context.Background()); err == nil {
		t.Fatal("core still selected after shutdown")
	}
}

// TestCoreCrashRecoveryRestoresDesiredState simulates an unexpected core exit
// followed by a supervised restart event and verifies the daemon reselects.
func TestCoreCrashRecoveryRestoresDesiredState(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	// Simulate crash: the fake core drops its selection and emits exited.
	h.core.EmitLifecycle(core.LifecycleEvent{At: h.clock.Now(), Type: core.LifecycleExited, Message: "crash"})
	deadline := time.Now().Add(2 * time.Second)
	for {
		status, _ := h.svc.Status(context.Background())
		if status.State == StateCoreError {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state did not become CORE_ERROR after crash: %s", status.State)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Supervised restart: the core emits degraded (production fail-closed). The
	// daemon must fail closed and recover via the bounded retry timer, not an
	// immediate reselect (which would storm on reload rollbacks).
	h.core.EmitLifecycle(core.LifecycleEvent{At: h.clock.Now(), Type: core.LifecycleDegraded, Message: "core restarted; production fail-closed"})
	waitUntil(t, 2*time.Second, func() bool {
		status, _ := h.svc.Status(context.Background())
		return status.State == StateFailover
	})
	// Advance the fake clock past the retry backoff to trigger recovery.
	for i := 0; i < 12; i++ {
		h.clock.Advance(2 * time.Second)
		status, _ := h.svc.Status(context.Background())
		if status.State == StateConnected {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	status := h.waitState(t, StateConnected)
	if status.Selection == nil || status.Selection.NodeID != a.ID {
		t.Fatalf("selection after recovery = %+v, want A", status.Selection)
	}
}

// TestObsoleteRoundIsCanceledByDisconnect starts a slow selection round and then
// disconnects; the obsolete round must not publish a selection and the daemon
// must end IDLE.
func TestObsoleteRoundIsCanceledByDisconnect(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	var block atomic.Bool
	block.Store(true)
	started := make(chan struct{}, 1)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if block.Load() {
			select {
			case started <- struct{}{}:
			default:
			}
			// Simulate a slow probe. The probe honors ctx cancellation via the
			// fake core, so a canceled round aborts here.
			time.Sleep(300 * time.Millisecond)
		}
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	// Wait for the first probe to start.
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("selection round did not start")
	}
	block.Store(false)

	status, err := h.svc.Disconnect(context.Background())
	if err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}
	if status.State != StateIdle {
		t.Fatalf("state = %s, want IDLE", status.State)
	}
	// Give any stale round time to (incorrectly) publish.
	time.Sleep(400 * time.Millisecond)
	status, _ = h.svc.Status(context.Background())
	if status.State != StateIdle || status.Selection != nil {
		t.Fatalf("obsolete round published state: %+v", status)
	}
}

// TestAllNodesDownThenRecovery verifies fail-closed NO_AVAILABLE_NODES and a
// later recovery when a node becomes healthy again.
func TestAllNodesDownThenRecovery(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	var healthy atomic.Bool
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		if healthy.Load() {
			return probeSuccess(req, 10*time.Millisecond)
		}
		return probeFailure(req, core.ProbeFailureTimeout)
	})
	h.start(t)
	h.waitState(t, StateNoAvailableNodes)

	// Make the node healthy and advance the fake clock past the cooldown so the
	// bounded retry round can recover.
	healthy.Store(true)
	for i := 0; i < 40; i++ {
		h.clock.Advance(2 * time.Second)
		time.Sleep(5 * time.Millisecond)
		status, _ := h.svc.Status(context.Background())
		if status.State == StateConnected {
			if status.Selection == nil || status.Selection.NodeID != a.ID {
				t.Fatalf("recovery selection = %+v, want A", status.Selection)
			}
			return
		}
	}
	status, _ := h.svc.Status(context.Background())
	t.Fatalf("did not recover after cooldown; state=%s err=%s", status.State, status.LastError)
}
