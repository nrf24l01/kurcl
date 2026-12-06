package daemon

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/events"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// faultCore wraps the fake core with injectable Status/Reject/Reload failures so
// the daemon's fail-closed and bounded-operation paths can be exercised. It
// embeds *fake.Core for every other method.
type faultCore struct {
	*fake.Core
	statusErr   error
	rejectErr   error
	reloadBlock bool
	reloads     atomic.Int32
}

func (c *faultCore) Status(ctx context.Context) (core.Status, error) {
	if c.statusErr != nil {
		return core.Status{}, c.statusErr
	}
	return c.Core.Status(ctx)
}

func (c *faultCore) Reject(ctx context.Context) error {
	if c.rejectErr != nil {
		return c.rejectErr
	}
	return c.Core.Reject(ctx)
}

func (c *faultCore) Reload(ctx context.Context, cfg core.RuntimeConfig) error {
	c.reloads.Add(1)
	if c.reloadBlock {
		<-ctx.Done()
		return ctx.Err()
	}
	return c.Core.Reload(ctx, cfg)
}

// newFaultHarness builds a service around a faultCore. probeScript drives probes.
func newFaultHarness(t *testing.T, nodes []node.Node, cfg func(*Config)) (*harness, *faultCore) {
	t.Helper()
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	base := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
	fc := &faultCore{Core: base}
	store := newFakeStore()
	for _, n := range nodes {
		store.addNode(n)
	}
	subs := &fakeSubs{store: store}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	dcfg := DefaultConfig()
	dcfg.SubscriptionTick = time.Hour
	if cfg != nil {
		cfg(&dcfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	svc, err := New(dcfg, Deps{Core: fc, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: true})
	if err != nil {
		cancel()
		t.Fatalf("New() error = %v", err)
	}
	return &harness{svc: svc, core: base, store: store, subs: subs, script: script, clock: clock, ctx: ctx, cancel: cancel}, fc
}

// R-3: a core.Status error must not skip fail-closed cleanup. When Reject still
// works, the daemon must reject production and end IDLE; when Reject fails, it
// must stop the core and keep CORE_ERROR, never IDLE.
func TestDisconnectStatusErrorStillFailsClosed(t *testing.T) {
	a := testNode(t, "A")
	h, fc := newFaultHarness(t, []node.Node{a}, nil)
	h.start(t)
	h.waitState(t, StateConnected)

	// Status now fails, but the core still has a live production selection and
	// Reject still works.
	fc.statusErr = core.NewError(core.ErrorKindUnavailable, "Status", nil, "controller hiccup")

	status, err := h.svc.Disconnect(context.Background())
	if err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}
	if status.State != StateIdle {
		t.Fatalf("state = %s, want IDLE (reject succeeded)", status.State)
	}
	if _, selErr := h.core.Selected(context.Background()); selErr == nil {
		t.Fatal("core still has a production selection after disconnect")
	}
	persisted, _ := h.store.DesiredConnectivity(context.Background())
	if string(persisted) != "disconnected" {
		t.Fatalf("persisted = %q, want disconnected", persisted)
	}
}

func TestDisconnectRejectFailureStopsCoreAndKeepsCoreError(t *testing.T) {
	a := testNode(t, "A")
	h, fc := newFaultHarness(t, []node.Node{a}, nil)
	h.start(t)
	h.waitState(t, StateConnected)

	// Status fails AND reject fails: fail-closed cannot be verified.
	fc.statusErr = core.NewError(core.ErrorKindUnavailable, "Status", nil, "controller hiccup")
	fc.rejectErr = core.NewError(core.ErrorKindUnavailable, "Reject", nil, "reject unavailable")

	status, err := h.svc.Disconnect(context.Background())
	if err == nil {
		t.Fatal("Disconnect() returned nil error despite unverifiable fail-closed state")
	}
	if status.State != StateCoreError {
		t.Fatalf("state = %s, want CORE_ERROR (never IDLE)", status.State)
	}
	// The core must be stopped so it cannot route traffic.
	if st, statErr := h.core.Status(context.Background()); statErr == nil && st.State.Ready() {
		t.Fatalf("core still ready after unverifiable fail-closed: %v", st.State)
	}
	if _, selErr := h.core.Selected(context.Background()); selErr == nil {
		t.Fatal("core still has a production selection after fail-closed stop")
	}
	// Desired disconnect is still honored.
	persisted, _ := h.store.DesiredConnectivity(context.Background())
	if string(persisted) != "disconnected" {
		t.Fatalf("persisted = %q, want disconnected", persisted)
	}
}

// R-1: a reload failure must clear the daemon's reported selection.
func TestReloadFailureClearsStatusSelection(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, func(c *Config) {
		c.Selector.SelectionTimeout = 200 * time.Millisecond
	})
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	active, _ := h.svc.sel.Active()
	if err := h.store.SetNodeEnabled(context.Background(), active, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	h.core.SetReloadError(core.NewError(core.ErrorKindUnavailable, "reload", nil, "boom"))
	h.svc.NotifyPoolChanged()

	waitUntil(t, 2*time.Second, func() bool {
		status, _ := h.svc.Status(context.Background())
		return status.State == StateCoreError && status.Selection == nil
	})
	status, _ := h.svc.Status(context.Background())
	if status.Selection != nil {
		t.Fatalf("Status.Selection still names %q after reload failure", status.Selection.NodeID)
	}
	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	for _, n := range snap.Nodes {
		if n.Active {
			t.Fatalf("node %s still reported active after reload failure", n.Node.ID)
		}
	}
}

// R-2: when a round starts, the daemon must clear its reported selection so
// Status.Selection never disagrees with the selector/core.
func TestReconnectStartClearsStatusSelection(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, func(c *Config) {
		c.Selector.SelectionTimeout = 2 * time.Second
	})
	block := make(chan struct{})
	var blocking atomic.Bool
	h.script.setCtx(func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond), nil
		}
		if blocking.Load() {
			select {
			case <-block:
			case <-ctx.Done():
				return core.ProbeResult{}, ctx.Err()
			}
		}
		return probeSuccess(req, 10*time.Millisecond), nil
	})
	h.start(t)
	h.waitState(t, StateConnected)

	blocking.Store(true)
	if _, err := h.svc.Reconnect(context.Background(), ""); err != nil {
		t.Fatalf("Reconnect() error = %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_, ok := h.svc.sel.Active()
		return !ok
	})

	status, _ := h.svc.Status(context.Background())
	if status.Selection != nil {
		t.Fatalf("Status.Selection = %q while selector has no active node", status.Selection.NodeID)
	}
	active, ok := h.svc.sel.Active()
	if ok {
		t.Fatalf("selector active = %q, expected cleared", active)
	}
	if sel, err := h.core.Selected(context.Background()); err == nil {
		t.Fatalf("core still selected %q during reconnect", sel.NodeID)
	}
	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	for _, n := range snap.Nodes {
		if n.Active {
			t.Fatalf("node %s reported active during reconnect", n.Node.ID)
		}
	}
	close(block)
}

// R-4: finite log replay must preserve the monotonic per-log sequence.
func TestFiniteLogReplayPreservesSequence(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	for i := 0; i < 3; i++ {
		h.core.EmitLog(core.LogEntry{At: h.clock.Now(), Level: core.LogInfo, Source: "core", Message: "x"})
	}
	waitUntil(t, 2*time.Second, func() bool {
		records, err := h.svc.logHub.RecordsAfter(0, 0)
		return err == nil && len(records) >= 3
	})

	ch, err := h.svc.WatchLogs(context.Background(), EventCursor{}, core.LogDebug, "", false, 0)
	if err != nil {
		t.Fatalf("WatchLogs(follow=false) error = %v", err)
	}
	var seqs []uint64
	for record := range ch {
		seqs = append(seqs, record.Sequence)
	}
	if len(seqs) < 3 {
		t.Fatalf("finite replay returned %d records, want >=3", len(seqs))
	}
	for i, seq := range seqs {
		if seq == 0 {
			t.Fatalf("finite log record %d has Sequence 0", i)
		}
		if i > 0 && seq <= seqs[i-1] {
			t.Fatalf("finite log sequences not monotonic: %v", seqs)
		}
	}
}

// R-5: an unresponsive core Reload must not freeze the control loop forever.
func TestUnresponsiveReloadIsBounded(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h, fc := newFaultHarness(t, []node.Node{a, b}, func(c *Config) {
		c.CoreReloadTimeout = 100 * time.Millisecond
		c.CoreStopTimeout = 100 * time.Millisecond
	})
	h.start(t)
	h.waitState(t, StateConnected)

	// Reload blocks until its (bounded) context expires.
	fc.reloadBlock = true
	// Force a membership change that triggers a reload on the control loop.
	if err := h.store.SetNodeEnabled(context.Background(), a.ID, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	h.svc.NotifyPoolChanged()

	// A queued command must still complete successfully well within a bounded
	// budget; an unbounded Reload would block the loop and the command would only
	// return a caller-ctx timeout error.
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := h.svc.Connect(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("queued command failed on an unresponsive Reload: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("queued command took %s; reload was not bounded", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("control loop froze on an unresponsive core Reload")
	}
	_ = events.ErrResyncRequired
	_ = storage.DesiredConnected
}
