package daemon

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/core/fake"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/subscription"
)

// pipelineFaultCore lets tests inject failures into the reconciliation pipeline
// (Capabilities/Reload/Stop) after a normal initial connect. Overrides are inert
// until arm() is called.
type pipelineFaultCore struct {
	*fake.Core
	// mu guards the injected errors: the daemon goroutine reads them while the
	// test goroutine may still be arming new failures.
	mu        sync.RWMutex
	capsErr   error
	reloadErr error
	stopErr   error
	rejectErr error

	armed       atomic.Bool
	stopCalls   atomic.Int32
	reloadCalls atomic.Int32
	rejectCalls atomic.Int32
}

func (c *pipelineFaultCore) setCapsErr(err error)   { c.mu.Lock(); c.capsErr = err; c.mu.Unlock() }
func (c *pipelineFaultCore) setReloadErr(err error) { c.mu.Lock(); c.reloadErr = err; c.mu.Unlock() }
func (c *pipelineFaultCore) setStopErr(err error)   { c.mu.Lock(); c.stopErr = err; c.mu.Unlock() }
func (c *pipelineFaultCore) setRejectErr(err error) { c.mu.Lock(); c.rejectErr = err; c.mu.Unlock() }

func (c *pipelineFaultCore) injected(which string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	switch which {
	case "caps":
		return c.capsErr
	case "reload":
		return c.reloadErr
	case "stop":
		return c.stopErr
	case "reject":
		return c.rejectErr
	}
	return nil
}

func (c *pipelineFaultCore) arm() { c.armed.Store(true) }

func (c *pipelineFaultCore) Capabilities(ctx context.Context) (core.Capabilities, error) {
	if c.armed.Load() {
		if err := c.injected("caps"); err != nil {
			return core.Capabilities{}, err
		}
	}
	return c.Core.Capabilities(ctx)
}

func (c *pipelineFaultCore) Reject(ctx context.Context) error {
	c.rejectCalls.Add(1)
	if c.armed.Load() {
		if err := c.injected("reject"); err != nil {
			return err
		}
	}
	return c.Core.Reject(ctx)
}

func (c *pipelineFaultCore) Reload(ctx context.Context, cfg core.RuntimeConfig) error {
	c.reloadCalls.Add(1)
	if c.armed.Load() {
		if err := c.injected("reload"); err != nil {
			return err
		}
	}
	return c.Core.Reload(ctx, cfg)
}

func (c *pipelineFaultCore) Stop(ctx context.Context) error {
	c.stopCalls.Add(1)
	if c.armed.Load() {
		if err := c.injected("stop"); err != nil {
			return err
		}
	}
	return c.Core.Stop(ctx)
}

func newPipelineHarness(t *testing.T, nodes []node.Node) (*harness, *pipelineFaultCore) {
	t.Helper()
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	base := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
	fc := &pipelineFaultCore{Core: base}
	store := newFakeStore()
	for _, n := range nodes {
		store.addNode(n)
	}
	subs := &fakeSubs{store: store}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	cfg := DefaultConfig()
	cfg.SubscriptionTick = time.Hour
	cfg.Selector.SelectionTimeout = 200 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	svc, err := New(cfg, Deps{Core: fc, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: true})
	if err != nil {
		cancel()
		t.Fatalf("New() error = %v", err)
	}
	return &harness{svc: svc, core: base, store: store, subs: subs, script: script, clock: clock, ctx: ctx, cancel: cancel}, fc
}

// assertNoRoutedRoute asserts the core no longer has a live production selection
// (the R-7 safety property: traffic must not keep using the disabled/removed node).
func assertNoRoutedRoute(t *testing.T, coreImpl *fake.Core) {
	t.Helper()
	if sel, err := coreImpl.Selected(context.Background()); err == nil {
		t.Fatalf("core still routes to %q after a failed reconcile", sel.NodeID)
	}
}

// R-7: any membership reconciliation failure after the effective pool is
// invalidated (Pool/Capabilities/Reload/validation) must fail production closed,
// never leave traffic routed to the just-disabled node while status clears.
func TestMembershipReconcileFailureFailsClosed(t *testing.T) {
	type row struct {
		name     string
		inject   func(h *harness, fc *pipelineFaultCore)
		wantStop bool // true when fail-closed cannot be verified and Stop is required
	}
	rows := []row{
		{
			name: "capabilities_error",
			inject: func(h *harness, fc *pipelineFaultCore) {
				fc.setCapsErr(core.NewError(core.ErrorKindUnavailable, "caps", nil, "caps unavailable"))
			},
		},
		{
			name: "reload_unavailable",
			inject: func(h *harness, fc *pipelineFaultCore) {
				fc.setReloadErr(core.NewError(core.ErrorKindUnavailable, "reload", nil, "reload unavailable"))
			},
		},
		{
			name: "reload_validation_error",
			inject: func(h *harness, fc *pipelineFaultCore) {
				fc.setReloadErr(core.NewError(core.ErrorKindInvalidConfig, "reload", nil, "invalid runtime"))
			},
		},
		{
			name: "store_pool_error",
			inject: func(h *harness, fc *pipelineFaultCore) {
				h.store.mu.Lock()
				h.store.poolErr = storage.ErrInvalid
				h.store.mu.Unlock()
			},
		},
	}

	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			a := testNode(t, "A")
			b := testNode(t, "B")
			h, fc := newPipelineHarness(t, []node.Node{a, b})
			h.start(t)
			h.waitState(t, StateConnected)
			active, _ := h.svc.sel.Active()
			fc.arm()
			tc.inject(h, fc)

			// Disable the active node so the effective pool no longer contains it,
			// then trigger reconciliation. The old active selection is still live in
			// the core at this point.
			if err := h.store.SetNodeEnabled(context.Background(), active, false); err != nil {
				t.Fatalf("SetNodeEnabled() error = %v", err)
			}
			h.svc.NotifyPoolChanged()

			// The core must be failed closed (no live selection) or stopped.
			waitUntil(t, 3*time.Second, func() bool {
				if _, err := h.core.Selected(context.Background()); err == nil {
					return false
				}
				return true
			})
			assertNoRoutedRoute(t, h.core)

			status, _ := h.svc.Status(context.Background())
			if status.State == StateConnected {
				t.Fatalf("state CONNECTED after failed reconcile")
			}
			if status.Selection != nil {
				t.Fatalf("status selection = %+v, want cleared", status.Selection)
			}
		})
	}
}

// R-7: if reject itself fails on a pipeline error, the core must be stopped so it
// cannot keep routing to the disabled node.
func TestMembershipReconcileFailureWithRejectFailureStopsCore(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h, fc := newPipelineHarness(t, []node.Node{a, b})
	h.start(t)
	h.waitState(t, StateConnected)
	active, _ := h.svc.sel.Active()
	fc.arm()
	fc.setCapsErr(core.NewError(core.ErrorKindUnavailable, "caps", nil, "caps unavailable"))
	// Genuinely fail Reject; Stop must still succeed and be attempted.
	fc.setRejectErr(core.NewError(core.ErrorKindUnavailable, "reject", nil, "reject unavailable"))
	if err := h.store.SetNodeEnabled(context.Background(), active, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	h.svc.NotifyPoolChanged()

	waitUntil(t, 3*time.Second, func() bool { return fc.stopCalls.Load() > 0 })
	if fc.rejectCalls.Load() == 0 {
		t.Fatal("Reject was not attempted before stopping the core")
	}
	assertNoRoutedRoute(t, h.core)
	status, _ := h.svc.Status(context.Background())
	if status.State != StateCoreError {
		t.Fatalf("state = %s, want CORE_ERROR after unverifiable fail-closed", status.State)
	}
}

// R-7 positive control: a failed scheduled subscription fetch retains the last
// good pool and does NOT fail closed (a healthy active node stays sticky).
func TestFailedSubscriptionFetchKeepsHealthyActive(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	h.subs.mu.Lock()
	h.subs.views = []subscription.SubscriptionView{{ID: "s1", Enabled: true}}
	h.subs.refreshFn = func(ctx context.Context, id string) (subscription.RefreshResult, error) {
		return subscription.RefreshResult{}, errors.New("fetch failed")
	}
	h.subs.mu.Unlock()

	h.svc.handleSubscriptionTick(context.Background())
	time.Sleep(100 * time.Millisecond)
	status, _ := h.svc.Status(context.Background())
	if status.State != StateConnected {
		t.Fatalf("state = %s after failed fetch, want CONNECTED (last good retained)", status.State)
	}
	if active, ok := h.svc.sel.Active(); !ok || active != a.ID {
		t.Fatalf("active = %q ok=%v, want sticky A", active, ok)
	}
}

// R-6: a no-op deliberate stop must not leave a managed-stop credit that masks a
// later unexpected LifecycleStopped.
func TestNoOpManagedStopDoesNotMaskUnexpectedStop(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, func(c *Config) {
		c.RetryInitial = 20 * time.Millisecond
		c.RetryMax = 100 * time.Millisecond
	})
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	// First no-restore stop transitions the core to stopped.
	if _, _, err := h.svc.RestartCore(context.Background(), false); err != nil {
		t.Fatalf("RestartCore(false) #1 error = %v", err)
	}
	h.waitState(t, StateIdle)
	// Second no-restore stop is a no-op on an already-stopped core.
	if _, _, err := h.svc.RestartCore(context.Background(), false); err != nil {
		t.Fatalf("RestartCore(false) #2 error = %v", err)
	}
	h.waitState(t, StateIdle)

	// Reconnect, then emit an unexpected stop. It must be treated as a core error,
	// not masked by a stale credit.
	if _, err := h.svc.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	h.waitState(t, StateConnected)
	// The lifecycle stream re-subscribes asynchronously after the managed
	// Stop/Start; advance the injected clock until it is live again.
	waitUntil(t, 2*time.Second, func() bool {
		h.clock.Advance(30 * time.Millisecond)
		return h.core.WatcherCount() >= 2
	})
	h.core.EmitLifecycle(core.LifecycleEvent{At: h.clock.Now(), Type: core.LifecycleStopped, Message: "unexpected"})
	waitUntil(t, 2*time.Second, func() bool {
		status, _ := h.svc.Status(context.Background())
		return status.State == StateCoreError
	})
}

// R-6: repeated no-op stops must not accumulate credits (white-box).
func TestRepeatedNoOpStopDoesNotAccumulateCredits(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	if _, _, err := h.svc.RestartCore(context.Background(), false); err != nil {
		t.Fatalf("RestartCore(false) #1 error = %v", err)
	}
	h.waitState(t, StateIdle)
	for i := 0; i < 3; i++ {
		if _, _, err := h.svc.RestartCore(context.Background(), false); err != nil {
			t.Fatalf("RestartCore(false) extra error = %v", err)
		}
	}
	// Allow any queued lifecycle events to drain, then assert no credit remains.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.svc.mu.Lock()
		set := h.svc.expectedStopSet
		h.svc.mu.Unlock()
		if !set {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("managed-stop credit remained after repeated no-op stops")
}

// R-6: a failed/canceled deliberate Stop must not mask a later unexpected stop.
func TestFailedManagedStopDoesNotMaskUnexpectedStop(t *testing.T) {
	a := testNode(t, "A")
	h, fc := newPipelineHarness(t, []node.Node{a})
	h.start(t)
	h.waitState(t, StateConnected)

	fc.arm()
	fc.setStopErr(core.NewError(core.ErrorKindUnavailable, "stop", nil, "stop failed"))
	if _, _, err := h.svc.RestartCore(context.Background(), false); err == nil {
		t.Fatal("RestartCore(false) with failing Stop returned nil error")
	}
	// A later unexpected stop must still be surfaced (not masked by a leftover
	// credit from the failed stop).
	h.core.EmitLifecycle(core.LifecycleEvent{At: h.clock.Now(), Type: core.LifecycleStopped, Message: "unexpected"})
	waitUntil(t, 2*time.Second, func() bool {
		status, _ := h.svc.Status(context.Background())
		return status.State == StateCoreError
	})
}

var _ = storage.ErrInvalid
