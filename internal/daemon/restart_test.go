package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// I-1: RestartCore(restore=false) must leave the daemon IDLE with the core
// stopped and no selected route, and must suppress implicit reselection until an
// explicit Connect/Reconnect. Desired connectivity is unchanged.
func TestRestartNoRestoreLeavesIdleAndSuppressesReselection(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, func(c *Config) {
		c.RetryInitial = 20 * time.Millisecond
		c.RetryMax = 100 * time.Millisecond
	})
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	coreStatus, status, err := h.svc.RestartCore(context.Background(), false)
	if err != nil {
		t.Fatalf("RestartCore(false) error = %v", err)
	}
	if status.State != StateIdle {
		t.Fatalf("state = %s, want IDLE", status.State)
	}
	if coreStatus.State.Ready() {
		t.Fatalf("core state = %v, want not ready", coreStatus.State)
	}
	if status.Selection != nil {
		t.Fatalf("selection = %+v, want none", status.Selection)
	}
	if _, selErr := h.core.Selected(context.Background()); selErr == nil {
		t.Fatal("core still has a selected route after --no-restore")
	}
	// Desired connectivity is unchanged.
	desired, _ := h.store.DesiredConnectivity(context.Background())
	if string(desired) != "connected" {
		t.Fatalf("desired = %q, want connected (unchanged)", desired)
	}

	// Advance many retry ticks: no implicit reselection may occur.
	for i := 0; i < 10; i++ {
		h.clock.Advance(200 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	status, _ = h.svc.Status(context.Background())
	if status.State != StateIdle {
		t.Fatalf("state = %s after retry ticks, want IDLE (no implicit reselect)", status.State)
	}
	if st, _ := h.core.Status(context.Background()); st.State.Ready() {
		t.Fatalf("core restarted implicitly after --no-restore: %v", st.State)
	}

	// A membership change must not restart the core or reselect either.
	h.svc.NotifyPoolChanged()
	time.Sleep(100 * time.Millisecond)
	status, _ = h.svc.Status(context.Background())
	if status.State != StateIdle {
		t.Fatalf("state = %s after membership change, want IDLE", status.State)
	}

	// An explicit Connect clears suppression and reconnects.
	if _, err := h.svc.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	h.waitState(t, StateConnected)
}

// I-1: with persisted disconnect, RestartCore(false) reports IDLE, not CORE_ERROR.
func TestRestartNoRestoreWithDisconnectedDesiredIsIdle(t *testing.T) {
	a := testNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	coreImpl := newFakeCore(t, script, []node.Node{a})
	store := newFakeStore()
	store.addNode(a)
	subs := &fakeSubs{store: store}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	svc, err := New(DefaultConfig(), Deps{Core: coreImpl, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: false})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer svc.Stop(context.Background())

	_, status, err := svc.RestartCore(context.Background(), false)
	if err != nil {
		t.Fatalf("RestartCore(false) error = %v", err)
	}
	if status.State != StateIdle {
		t.Fatalf("state = %s, want IDLE (not CORE_ERROR)", status.State)
	}
	// Let any pending managed-stop lifecycle event be processed; the state must
	// remain IDLE, not flip to CORE_ERROR.
	clock.Advance(50 * time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	status, _ = svc.Status(context.Background())
	if status.State != StateIdle {
		t.Fatalf("state = %s after lifecycle settle, want IDLE (not CORE_ERROR)", status.State)
	}
	desired, _ := store.DesiredConnectivity(context.Background())
	if desired != storage.DesiredDisconnected {
		t.Fatalf("desired = %q, want disconnected", desired)
	}
}

// I-1: RestartCore(restore=true) reconnects without a transient CORE_ERROR from
// the deliberate stop.
func TestRestartRestoreReconnectsWithoutCoreError(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	_, status, err := h.svc.RestartCore(context.Background(), true)
	if err != nil {
		t.Fatalf("RestartCore(true) error = %v", err)
	}
	if status.State == StateCoreError {
		t.Fatalf("deliberate restart reported CORE_ERROR (managed stop not consumed)")
	}
	final := h.waitState(t, StateConnected)
	if final.Selection == nil || final.Selection.NodeID != a.ID {
		t.Fatalf("selection after restart = %+v, want A", final.Selection)
	}
	// No scheduled retry should be pending after a clean restore.
	if h.svc.shouldRetry() {
		t.Fatal("retry still pending after successful restore restart")
	}
}

// I-1: a real crash (LifecycleExited) is never filtered by the managed-stop
// credit and still recovers through the bounded retry loop.
func TestUnexpectedStopIsCoreError(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	// An unexpected LifecycleStopped with no managed-stop credit is a core error.
	h.core.EmitLifecycle(core.LifecycleEvent{At: h.clock.Now(), Type: core.LifecycleStopped, Message: "unexpected"})
	waitUntil(t, 2*time.Second, func() bool {
		status, _ := h.svc.Status(context.Background())
		return status.State == StateCoreError
	})

	// Recovery via the bounded retry loop.
	for i := 0; i < 12; i++ {
		h.clock.Advance(2 * time.Second)
		status, _ := h.svc.Status(context.Background())
		if status.State == StateConnected {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	status, _ := h.svc.Status(context.Background())
	t.Fatalf("did not recover from unexpected stop; state=%s", status.State)
}

// I-1: a real crash after an explicit restore restart (suppression cleared)
// still recovers.
func TestCrashRecoversAfterRestartRestore(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, func(c *Config) {
		c.RetryInitial = 20 * time.Millisecond
		c.RetryMax = 100 * time.Millisecond
	})
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)
	if _, _, err := h.svc.RestartCore(context.Background(), true); err != nil {
		t.Fatalf("RestartCore(true) error = %v", err)
	}
	h.waitState(t, StateConnected)

	// The lifecycle stream is re-established asynchronously after the managed
	// Stop/Start; the loop sleeps on the injected clock, so advance it until the
	// daemon has re-subscribed before emitting the crash.
	waitUntil(t, 2*time.Second, func() bool {
		h.clock.Advance(30 * time.Millisecond)
		return h.core.WatcherCount() >= 2
	})
	h.core.EmitLifecycle(core.LifecycleEvent{At: h.clock.Now(), Type: core.LifecycleExited, Message: "crash"})
	waitUntil(t, 2*time.Second, func() bool {
		status, _ := h.svc.Status(context.Background())
		return status.State == StateCoreError
	})
	for i := 0; i < 12; i++ {
		h.clock.Advance(2 * time.Second)
		status, _ := h.svc.Status(context.Background())
		if status.State == StateConnected {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	status, _ := h.svc.Status(context.Background())
	t.Fatalf("did not recover from crash after restart; state=%s", status.State)
}
