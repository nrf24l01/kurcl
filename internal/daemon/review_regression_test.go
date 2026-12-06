package daemon

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/events"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
)

// P0-1: the retry timer must never cancel the selection round it is retrying.
// With the bug, advancing the retry clock while a slow round is in flight
// repeatedly cancels and restarts it (livelock) so a healthy node never
// connects.
func TestRetryDoesNotCancelActiveSlowRound(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, func(c *Config) {
		c.RetryInitial = 20 * time.Millisecond
		c.RetryMax = 100 * time.Millisecond
		c.Selector.CooldownInitial = 10 * time.Millisecond
		c.Selector.CooldownMaximum = 50 * time.Millisecond
	})
	var phase atomic.Int32 // 0: fast failure, 1: slow success
	var starts atomic.Int32
	release := make(chan struct{})
	h.script.setCtx(func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond), nil
		}
		if phase.Load() == 0 {
			return probeFailure(req, core.ProbeFailureTimeout), nil
		}
		starts.Add(1)
		select {
		case <-release:
			return probeSuccess(req, 10*time.Millisecond), nil
		case <-ctx.Done():
			return core.ProbeResult{}, ctx.Err()
		}
	})
	h.start(t)
	h.waitState(t, StateNoAvailableNodes)

	phase.Store(1)
	// Fire the retry timer; the round starts and blocks on release. The delay is
	// RetryInitial*2 after the first failure (40ms); advance past it.
	h.clock.Advance(60 * time.Millisecond)
	waitUntil(t, 2*time.Second, func() bool { return starts.Load() >= 1 })

	// Advance the retry clock many times while the round is active. A retry must
	// not cancel it: the probe start count must not multiply.
	for i := 0; i < 6; i++ {
		h.clock.Advance(50 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if got := starts.Load(); got > 1 {
		t.Fatalf("active round was restarted %d times by the retry timer (livelock)", got)
	}

	close(release)
	h.waitState(t, StateConnected)
}

// P0-2: a selection-round deadline is an ordinary NO_AVAILABLE_NODES/FAILOVER
// outcome, not a backend fault. It must never stop/restart the core.
func TestSelectionDeadlineIsNotCoreFault(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, func(c *Config) {
		c.Selector.SelectionTimeout = 40 * time.Millisecond
	})
	h.script.setCtx(func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond), nil
		}
		<-ctx.Done()
		return core.ProbeResult{}, ctx.Err()
	})
	h.start(t)

	status := h.waitState(t, StateNoAvailableNodes)
	if status.State == StateCoreError {
		t.Fatalf("deadline was reported as CORE_ERROR")
	}
	// Give the daemon time to (incorrectly) stop the core; it must stay ready.
	time.Sleep(100 * time.Millisecond)
	if st, err := h.core.Status(context.Background()); err != nil || !st.State.Ready() {
		t.Fatalf("core was stopped/restarted on a selection deadline: state=%v err=%v", st.State, err)
	}
	status, _ = h.svc.Status(context.Background())
	if status.State == StateCoreError {
		t.Fatalf("deadline escalated to CORE_ERROR after settling")
	}
}

// P0-3: Connect/Disconnect persist and mutate desired state on the serialized
// control loop. Ordered requests must linearize and stay consistent.
func TestConnectThenDisconnectLinearizes(t *testing.T) {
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
	if status.State != StateIdle || string(status.Desired) != "disconnected" {
		t.Fatalf("status after disconnect = %+v", status)
	}
	persisted, _ := h.store.DesiredConnectivity(context.Background())
	if string(persisted) != "disconnected" {
		t.Fatalf("persisted = %q, want disconnected", persisted)
	}
	if _, err := h.core.Selected(context.Background()); err == nil {
		t.Fatal("core still has a production selection after disconnect")
	}

	status, err = h.svc.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if string(status.Desired) != "connected" {
		t.Fatalf("status after connect = %+v", status)
	}
	persisted, _ = h.store.DesiredConnectivity(context.Background())
	if string(persisted) != "connected" {
		t.Fatalf("persisted = %q, want connected", persisted)
	}
}

func TestConcurrentConnectDisconnectStayConsistent(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if i%2 == 0 {
				_, _ = h.svc.Connect(ctx)
			} else {
				_, _ = h.svc.Disconnect(ctx)
			}
		}(i)
	}
	wg.Wait()

	status, err := h.svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	persisted, err := h.store.DesiredConnectivity(context.Background())
	if err != nil {
		t.Fatalf("DesiredConnectivity() error = %v", err)
	}
	if status.Desired != persisted {
		t.Fatalf("in-memory desired %q diverged from persisted %q", status.Desired, persisted)
	}
}

// P1-1: an invalid manual reconnect must not wedge the daemon in CONNECTING.
func TestInvalidManualReconnectKeepsCoherentState(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	if _, err := h.svc.Reconnect(context.Background(), "does-not-exist"); err == nil {
		t.Fatal("Reconnect(unknown) returned nil error")
	}
	status, _ := h.svc.Status(context.Background())
	if status.State == StateConnecting {
		t.Fatalf("daemon wedged in CONNECTING after invalid reconnect")
	}
	if status.Selection == nil || status.Selection.NodeID != a.ID {
		t.Fatalf("previous selection lost after invalid reconnect: %+v", status.Selection)
	}
}

// P1-2: Snapshot captures its cursor before reading data, so a concurrent
// membership change is always replayed to a resuming client.
func TestSnapshotCursorDoesNotSkipConcurrentChange(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	h.store.mu.Lock()
	h.store.beforeListNodes = func() {
		once.Do(func() {
			entered <- struct{}{}
			<-release
		})
	}
	h.store.mu.Unlock()

	type result struct {
		snap Snapshot
		err  error
	}
	done := make(chan result, 1)
	go func() {
		snap, err := h.svc.Snapshot(context.Background())
		done <- result{snap, err}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Snapshot did not reach ListNodes")
	}
	// Publish a membership event while the snapshot is blocked mid-read.
	h.svc.publishNodesChanged(nil, true)
	eventSeq, _ := h.svc.hub.Latest()
	close(release)

	res := <-done
	if res.err != nil {
		t.Fatalf("Snapshot() error = %v", res.err)
	}
	if res.snap.Cursor.Sequence >= eventSeq {
		t.Fatalf("cursor %d skips concurrent change at sequence %d", res.snap.Cursor.Sequence, eventSeq)
	}
}

func TestSnapshotSelectionAndActiveMarkerAgree(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	assertSelectionMatchesActive(t, snap)
}

// A snapshot taken during a slow reconnect must still have a coherent selection
// and active marker, and must never report CONNECTED with no selection.
func TestSnapshotDuringSlowReconnectIsCoherent(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, func(c *Config) {
		c.Selector.SelectionTimeout = 2 * time.Second
	})
	var block atomic.Bool
	release := make(chan struct{})
	h.script.setCtx(func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond), nil
		}
		if block.Load() {
			select {
			case <-release:
			case <-ctx.Done():
				return core.ProbeResult{}, ctx.Err()
			}
		}
		return probeSuccess(req, 10*time.Millisecond), nil
	})
	h.start(t)
	h.waitState(t, StateConnected)

	block.Store(true)
	if _, err := h.svc.Reconnect(context.Background(), ""); err != nil {
		t.Fatalf("Reconnect() error = %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		active, ok := h.svc.sel.Active()
		return !ok || active != a.ID
	})

	snap, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	assertSelectionMatchesActive(t, snap)
	if snap.Status.State == StateConnected && snap.Status.Selection == nil {
		t.Fatalf("reported CONNECTED with no selection during reconnect")
	}
	close(release)
}

// P2-11: entry points are safe before Start and after Stop.
func TestOperationsBeforeStartAndAfterStopAreSafe(t *testing.T) {
	a := testNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	coreImpl := newFakeCore(t, script, []node.Node{a})
	store := newFakeStore()
	store.addNode(a)
	subs := &fakeSubs{store: store}
	svc, err := New(DefaultConfig(), Deps{Core: coreImpl, Store: store, Subscriptions: subs})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	// Before Start: no panic, returns an error.
	if _, err := svc.Connect(context.Background()); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Connect before Start error = %v, want ErrNotRunning", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := svc.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if _, err := svc.Connect(context.Background()); !errors.Is(err, ErrStopped) {
		t.Fatalf("Connect after Stop error = %v, want ErrStopped", err)
	}
}

func assertSelectionMatchesActive(t *testing.T, snap Snapshot) {
	t.Helper()
	selected := ""
	if snap.Status.Selection != nil {
		selected = string(snap.Status.Selection.NodeID)
	}
	for _, n := range snap.Nodes {
		want := string(n.Node.ID) == selected && selected != ""
		if n.Active != want {
			t.Fatalf("node %s Active=%v but selection=%q", n.Node.ID, n.Active, selected)
		}
	}
}

// P1-4: a reload failure must fail production closed rather than leave traffic
// routed to a removed/disabled active node.
func TestReloadFailureFailsClosed(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, func(c *Config) {
		c.Selector.SelectionTimeout = 200 * time.Millisecond
	})
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	// Disable the active node so membership changes and a reload is attempted.
	active, _ := h.svc.sel.Active()
	if err := h.store.SetNodeEnabled(context.Background(), active, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	h.core.SetReloadError(core.NewError(core.ErrorKindUnavailable, "reload", nil, "boom"))
	h.svc.NotifyPoolChanged()

	waitUntil(t, 2*time.Second, func() bool {
		status, _ := h.svc.Status(context.Background())
		return status.State == StateCoreError
	})
	// The core must not still route to the removed node.
	if sel, err := h.core.Selected(context.Background()); err == nil {
		t.Fatalf("core still selected %q after reload failure", sel.NodeID)
	}

	// A failed reload must be retried, not skipped as "already applied".
	h.core.SetReloadError(nil)
	h.svc.NotifyPoolChanged()
	h.waitState(t, StateConnected)
}

// P1-5: Disconnect fail-closed cleanup must not depend on caller cancellation,
// and a failure must not be masked as IDLE.
func TestDisconnectCleanupSurvivesCallerCancellation(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	ctx, cancel := context.WithCancel(context.Background())
	h.store.mu.Lock()
	h.store.beforeSetDesired = func(storage.DesiredConnectivity) { cancel() }
	h.store.mu.Unlock()

	status, err := h.svc.Disconnect(ctx)
	if err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}
	if status.State != StateIdle {
		t.Fatalf("state = %s, want IDLE", status.State)
	}
	if _, selErr := h.core.Selected(context.Background()); selErr == nil {
		t.Fatal("core still selected after canceled disconnect")
	}
	persisted, _ := h.store.DesiredConnectivity(context.Background())
	if string(persisted) != "disconnected" {
		t.Fatalf("persisted = %q, want disconnected", persisted)
	}
}

// P1-6: core logs are pumped and finite (follow=false) reads honor buffer.
func TestCoreLogsArePumpedAndFiniteReplayHonorsBuffer(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	for i := 0; i < 5; i++ {
		h.core.EmitLog(core.LogEntry{At: h.clock.Now(), Level: core.LogInfo, Source: "core", Message: "hello"})
	}
	waitUntil(t, 2*time.Second, func() bool {
		records, err := h.svc.logHub.RecordsAfter(0, 0)
		return err == nil && len(records) >= 5
	})

	// follow=false with buffer=2 returns at most two records and closes.
	ch, err := h.svc.WatchLogs(context.Background(), EventCursor{}, core.LogDebug, "", false, 2)
	if err != nil {
		t.Fatalf("WatchLogs(follow=false) error = %v", err)
	}
	count := 0
	for range ch {
		count++
	}
	if count == 0 || count > 2 {
		t.Fatalf("finite replay returned %d records, want 1..2", count)
	}

	// follow=true streams a live record. Subscribe after the current log tail so
	// the replayed backlog does not mask the live record; the stream may still
	// replay a few daemon records emitted after the tail, so scan until "live".
	tail, _ := h.svc.logHub.Latest()
	followCh, err := h.svc.WatchLogs(context.Background(), EventCursor{Sequence: tail}, core.LogDebug, "", true, 8)
	if err != nil {
		t.Fatalf("WatchLogs(follow=true) error = %v", err)
	}
	h.core.EmitLog(core.LogEntry{At: h.clock.Now(), Level: core.LogInfo, Source: "core", Message: "live"})
	deadline := time.After(2 * time.Second)
	for {
		select {
		case record, ok := <-followCh:
			if !ok {
				t.Fatal("follow log channel closed before live record")
			}
			if record.Message == "live" {
				return
			}
		case <-deadline:
			t.Fatal("did not receive live log record")
		}
	}
}

// P2-3: persisted DEGRADED health must be reconstructed deterministically.
func TestPersistedDegradedHealthIsDeterministic(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	ctx := context.Background()
	now := h.clock.Now()
	_ = h.store.RecordHealth(ctx, storage.HealthRecord{NodeID: a.ID, CheckType: string(core.ProbeVPNConnect), State: string(selector.HealthUnhealthy), At: now})
	_ = h.store.RecordHealth(ctx, storage.HealthRecord{NodeID: a.ID, CheckType: string(core.ProbeFallbackConnect), State: string(selector.HealthHealthy), At: now})

	for i := 0; i < 100; i++ {
		health := h.svc.healthFor(ctx, a)
		if health.State != selector.HealthDegraded {
			t.Fatalf("read %d: state = %s, want DEGRADED", i, health.State)
		}
	}
}

// P2-2: a cursor from a different snapshot must require resync.
func TestWatchEventsEnforcesSnapshotID(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	if _, err := h.svc.WatchEvents(context.Background(), EventCursor{Sequence: 0, SnapshotID: "other"}, 0); !errors.Is(err, events.ErrResyncRequired) {
		t.Fatalf("WatchEvents(stale snapshot) error = %v, want ErrResyncRequired", err)
	}
}

// P2-6: a scheduled refresh must not block the control loop.
func TestScheduledRefreshDoesNotBlockControlLoop(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	block := make(chan struct{})
	started := make(chan struct{}, 1)
	h.subs.mu.Lock()
	h.subs.views = []subscription.SubscriptionView{{ID: "s1", Enabled: true}}
	h.subs.refreshFn = func(ctx context.Context, id string) (subscription.RefreshResult, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-block:
		case <-ctx.Done():
		}
		return subscription.RefreshResult{}, nil
	}
	h.subs.mu.Unlock()

	start := time.Now()
	h.svc.handleSubscriptionTick(context.Background())
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("handleSubscriptionTick blocked for %s", elapsed)
	}
	// Wait until the refresh is actually running off-loop, then prove the control
	// loop still answers a status query promptly.
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled refresh did not start")
	}
	statusStart := time.Now()
	if _, err := h.svc.Status(context.Background()); err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if elapsed := time.Since(statusStart); elapsed > 200*time.Millisecond {
		t.Fatalf("Status blocked for %s while refresh ran", elapsed)
	}
	close(block)
}

// P2-12: partial policy overrides must be preserved.
func TestConfigPreservesPartialOverrides(t *testing.T) {
	health := healthcheck.DefaultConfig()
	health.VPNConnect.URL = "https://custom.example/204"
	cfg := Config{
		Health: health,
		Selector: selector.Config{
			SelectionTimeout: 5 * time.Second,
		},
	}
	got := cfg.withDefaults()
	if got.Health.VPNConnect.URL != "https://custom.example/204" {
		t.Fatalf("custom target lost: %q", got.Health.VPNConnect.URL)
	}
	if got.Health.ActiveInterval <= 0 {
		t.Fatalf("health defaults not filled: %+v", got.Health)
	}
	if got.Selector.SelectionTimeout != 5*time.Second {
		t.Fatalf("custom selector timeout lost: %s", got.Selector.SelectionTimeout)
	}
	if got.Selector.Strategy != selector.StickyLowestLatency {
		t.Fatalf("selector strategy not defaulted: %q", got.Selector.Strategy)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition not met before timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestTestNodesFallbackOnlyIsNotSuccessMock verifies the documented TestNodes
// wire convention: TestResult.Status is the aggregate connectivity outcome for
// the cycle, while Target/StatusCode/Samples carry the actual per-check probe.
// A fallback-only success must not be reported as HEALTHY (a mock success); the
// per-check distinction is carried by Target and StatusCode.
func TestTestNodesFallbackOnlyIsNotSuccessMock(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		switch req.Kind {
		case core.ProbeVPNConnect:
			return probeFailure(req, core.ProbeFailureTimeout)
		case core.ProbeFallbackConnect:
			return probeSuccess(req, 20*time.Millisecond)
		case core.ProbePing:
			return probeSuccess(req, 25*time.Millisecond)
		}
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	var vpn, fallback *TestResult
	err := h.svc.TestNodes(context.Background(), TestRequest{
		NodeIDs: []node.ID{a.ID},
		Checks:  []core.ProbeKind{core.ProbeVPNConnect, core.ProbeFallbackConnect},
	}, func(event TestEvent) error {
		if event.Result == nil {
			return nil
		}
		switch event.Check {
		case core.ProbeVPNConnect:
			vpn = event.Result
		case core.ProbeFallbackConnect:
			fallback = event.Result
		}
		return nil
	})
	if err != nil {
		t.Fatalf("TestNodes() error = %v", err)
	}
	if vpn == nil || fallback == nil {
		t.Fatalf("missing per-check results: vpn=%v fallback=%v", vpn, fallback)
	}

	// Both events carry the aggregate cycle status (DEGRADED). This is the
	// documented current convention: Status is the aggregate, not per-check.
	if vpn.Status != selector.HealthDegraded || fallback.Status != selector.HealthDegraded {
		t.Fatalf("aggregate status = %s/%s, want DEGRADED/DEGRADED", vpn.Status, fallback.Status)
	}
	// The stream must not claim HEALTHY (a success mock).
	if vpn.Status == selector.HealthHealthy || fallback.Status == selector.HealthHealthy {
		t.Fatal("fallback-only test stream reported HEALTHY (mock success)")
	}
	// Per-check signal is carried by Target and StatusCode: the primary check
	// targets the vpn URL and did not return the expected status; the fallback
	// check targets the fallback URL and returned it.
	if vpn.Target != h.svc.cfg.Health.VPNConnect.URL {
		t.Fatalf("vpn target = %q", vpn.Target)
	}
	if vpn.StatusCode == h.svc.cfg.Health.VPNConnect.ExpectedStatus {
		t.Fatalf("vpn check reported expected status %d despite failing", vpn.StatusCode)
	}
	if fallback.Target != h.svc.cfg.Health.FallbackConnect.URL {
		t.Fatalf("fallback target = %q", fallback.Target)
	}
	if fallback.StatusCode != h.svc.cfg.Health.FallbackConnect.ExpectedStatus {
		t.Fatalf("fallback status = %d, want %d", fallback.StatusCode, h.svc.cfg.Health.FallbackConnect.ExpectedStatus)
	}
}

// reloadRollbackCore simulates an adapter whose Reload fails and rolls back,
// emitting a degraded lifecycle event. Adapted from the independent Stage 4
// re-review fixture (internal/daemon/zz_rereview_test.go) with attribution; the
// regression guards against a reload storm that bypasses retry backoff.
type reloadRollbackCore struct {
	*fake.Core
	reloads atomic.Int32
}

func (c *reloadRollbackCore) Reload(ctx context.Context, cfg core.RuntimeConfig) error {
	c.reloads.Add(1)
	c.EmitLifecycle(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleDegraded, Message: "reload rolled back"})
	return core.NewError(core.ErrorKindUnavailable, "reload", nil, "reload failed; previous config restored")
}

// TestReloadRollbackDoesNotStorm guards against a reload storm: a failed reload
// that emits a degraded lifecycle event must be retried with bounded backoff,
// not re-triggered synchronously by the degraded handler.
func TestReloadRollbackDoesNotStorm(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	base := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
	coreImpl := &reloadRollbackCore{Core: base}
	store := newFakeStore()
	store.addNode(a)
	store.addNode(b)
	subs := &fakeSubs{store: store}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	cfg := DefaultConfig()
	cfg.SubscriptionTick = time.Hour
	cfg.RetryInitial = time.Second
	cfg.RetryMax = 4 * time.Second
	svc, err := New(cfg, Deps{Core: coreImpl, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer svc.Stop(context.Background())
	waitForState(t, svc, StateConnected, 3*time.Second)

	if err := store.SetNodeEnabled(context.Background(), a.ID, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	svc.NotifyPoolChanged()

	time.Sleep(300 * time.Millisecond)
	if got := coreImpl.reloads.Load(); got > 4 {
		t.Fatalf("reload attempted %d times; degraded handler bypasses retry backoff", got)
	}
}
