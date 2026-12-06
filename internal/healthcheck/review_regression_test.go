package healthcheck

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

// countingClock wraps a real clock and counts timer creation/reset. It is used
// to prove Run does not busy-spin on the production (real) clock.
type countingClock struct {
	inner Clock

	mu      sync.Mutex
	creates int
}

func (c *countingClock) Now() time.Time { return c.inner.Now() }

func (c *countingClock) NewTimer(d time.Duration) Timer {
	c.mu.Lock()
	c.creates++
	c.mu.Unlock()
	return c.inner.NewTimer(d)
}

func (c *countingClock) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.creates
}

// P1-1: Run must not busy-spin on the real clock and must observe cancellation.
func TestSchedulerRealClockRunDoesNotBusySpinAndCancels(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ActiveInterval = 20 * time.Millisecond
	cfg.StandbyInterval = 20 * time.Millisecond
	cfg.Concurrency = 1

	clock := &countingClock{inner: RealClock{}}
	runner := &immediateRunner{clock: clock}
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	n := newTestNode(t, "A")
	s.Update(Update{Nodes: []node.Node{n}, Active: n.ID})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	// Let the real loop run across several intervals.
	time.Sleep(150 * time.Millisecond)
	if creates := clock.count(); creates > 100 {
		t.Fatalf("timers created in 150ms = %d, want bounded (no busy-spin)", creates)
	}

	canceledAt := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not observe context cancellation")
	}
	if elapsed := time.Since(canceledAt); elapsed > time.Second {
		t.Fatalf("Run cancellation took %v, want prompt", elapsed)
	}
}

// immediateRunner returns completed healthy outcomes without blocking.
type immediateRunner struct {
	clock Clock
	mu    sync.Mutex
	pings int
	stale int
}

func (r *immediateRunner) MarkStale() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stale++
}

func (r *immediateRunner) staleCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stale
}

func (r *immediateRunner) CheckConnectivity(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error) {
	return r.outcome(n, generation), nil
}

func (r *immediateRunner) CheckConnectivityProduction(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error) {
	return r.outcome(n, generation), nil
}

func (r *immediateRunner) outcome(n node.Node, generation uint64) ConnectivityOutcome {
	return ConnectivityOutcome{
		NodeID: n.ID, Generation: generation, Status: selector.HealthHealthy,
		PrimaryOK: true, At: r.clock.Now(), Completed: true,
	}
}

func (r *immediateRunner) CheckPing(ctx context.Context, n node.Node, generation uint64) (PingOutcome, error) {
	r.mu.Lock()
	r.pings++
	r.mu.Unlock()
	return PingOutcome{NodeID: n.ID, Generation: generation, At: r.clock.Now()}, nil
}

// P1-2: Verify must apply primary-then-same-node-fallback on the production path.
func TestCheckerVerifyAcceptsFallbackSuccessOnProductionPath(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		if !req.VerifyProductionPath {
			return probeFailure(req, core.ProbeFailureRejected)
		}
		if req.Kind == core.ProbeVPNConnect {
			return probeFailure(req, core.ProbeFailureTimeout)
		}
		return probeSuccess(req, 10*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	if err := checker.Verify(context.Background(), core.Selection{NodeID: n.ID}); err != nil {
		t.Fatalf("Verify() error = %v, want success via fallback target", err)
	}
	calls := script.callsCopy()
	if len(calls) != 2 {
		t.Fatalf("verify probes = %d, want primary then fallback", len(calls))
	}
	if calls[0].Kind != core.ProbeVPNConnect || calls[1].Kind != core.ProbeFallbackConnect {
		t.Fatalf("verify order = %q, %q", calls[0].Kind, calls[1].Kind)
	}
	for _, call := range calls {
		if !call.VerifyProductionPath {
			t.Fatalf("verify probe did not use production path: %+v", call)
		}
		if call.NodeID != n.ID {
			t.Fatalf("verify probe node = %q, want %q", call.NodeID, n.ID)
		}
	}
}

func TestSelectorConnectsDegradedNodeWhenPrimaryTargetDown(t *testing.T) {
	cfg := DefaultConfig()
	a := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			if req.Kind == core.ProbeVPNConnect {
				return probeFailure(req, core.ProbeFailureTimeout)
			}
			return probeSuccess(req, 8*time.Millisecond)
		}
		switch req.Kind {
		case core.ProbeVPNConnect:
			return probeFailure(req, core.ProbeFailureTimeout)
		case core.ProbeFallbackConnect:
			return probeSuccess(req, 12*time.Millisecond)
		case core.ProbePing:
			if req.URL == cfg.Ping.URL {
				return probeFailure(req, core.ProbeFailureTimeout)
			}
			return probeSuccess(req, 9*time.Millisecond)
		}
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	fakeCore := newFakeCore(t, []node.Node{a}, script)
	clock := newFakeClock()
	checker, err := NewChecker(fakeCore, cfg, clock)
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	s, err := selector.New(selector.DefaultConfig(), selector.Deps{
		Core: fakeCore, Prober: checker, Verifier: checker, Clock: clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	outcome, err := s.Connect(context.Background(), []node.Node{a})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != a.ID {
		t.Fatalf("outcome = %+v, want degraded node connected", outcome)
	}
	if _, cooling := s.Cooldown(a.ID); cooling {
		t.Fatalf("degraded node was cooled down")
	}
}

// P1-3: a normal standby wake must not look like suspend/resume.
func TestSchedulerStandbyIntervalIsNotSuspend(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	gen := s.Update(Update{Nodes: []node.Node{a}}) // no active node: standby only

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	waitFor(t, observer.ch)
	waitSchedulerIdle(t, s)

	// Advance only once Run has re-armed its standby timer for the full
	// interval. The fake clock jumps instantly; if it jumped while Run was
	// between rebasing expectedWake on the finish wake and arming the next
	// timer, the jump would look like a >tolerance suspend overshoot. A real
	// clock never jumps like that, so this is a test synchronization barrier,
	// not a production change.
	clock.advanceWhenTimerArmed(t, clock.Now().Add(cfg.StandbyInterval), cfg.StandbyInterval)
	waitFor(t, observer.ch)
	waitSchedulerIdle(t, s)

	if got := s.Generation(); got != gen {
		t.Fatalf("generation changed on a normal standby interval: %d -> %d", gen, got)
	}
	if runner.staleCount() != 0 {
		t.Fatalf("normal standby interval marked health stale: %d", runner.staleCount())
	}

	cancel()
	if err := waitFor(t, done); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestSchedulerSuspendDetectionUsesExpectedWakeNotAbsoluteGap(t *testing.T) {
	cfg := DefaultConfig()
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	s := newTestScheduler(t, cfg, runner, newFakeObserver(), clock)
	s.Update(Update{Nodes: []node.Node{newTestNode(t, "A")}})
	now := clock.Now()

	s.mu.Lock()
	s.expectedWake = now.Add(-5 * time.Minute)
	before := s.generation
	s.detectSuspendLocked(now)
	s.mu.Unlock()
	if s.Generation() <= before {
		t.Fatal("overdue expected wake did not invalidate stale work")
	}
	if runner.staleCount() == 0 {
		t.Fatal("suspend did not mark health stale")
	}

	// A normal standby wake has expectedWake == now and must not invalidate.
	s.mu.Lock()
	s.expectedWake = now
	before = s.generation
	s.detectSuspendLocked(now)
	s.mu.Unlock()
	if s.Generation() != before {
		t.Fatal("normal standby wake was treated as suspend")
	}
}

// P1-3: real-clock suspend detection uses overdue expected wake.
func TestSchedulerRealClockOverdueExpectedWakeInvalidates(t *testing.T) {
	cfg := DefaultConfig()
	clock := RealClock{}
	runner := &immediateRunner{clock: clock}
	s := newTestScheduler(t, cfg, runner, newFakeObserver(), clock)
	s.Update(Update{Nodes: []node.Node{newTestNode(t, "A")}})

	s.mu.Lock()
	s.expectedWake = time.Now().Add(-30 * time.Second)
	before := s.generation
	s.detectSuspendLocked(time.Now())
	s.mu.Unlock()
	if s.Generation() <= before {
		t.Fatal("real-clock overdue expected wake did not invalidate")
	}
	if runner.staleCount() == 0 {
		t.Fatal("real-clock suspend did not mark health stale")
	}
}

// P2-4: cancellation is not a core fault.
func TestCheckerCancellationIsNotCoreFault(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.setError(func(core.ProbeRequest) error {
		return core.NewError(core.ErrorKindCanceled, "probe", context.Canceled, "sample canceled")
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	outcome, err := checker.CheckConnectivity(context.Background(), n, 0)
	if err == nil {
		t.Fatalf("CheckConnectivity() = %+v, nil; want canceled error", outcome)
	}
	if !errors.Is(err, core.ErrCanceled) {
		t.Fatalf("error = %v, want core.ErrCanceled", err)
	}
	if outcome.Fault != nil {
		t.Fatalf("cancellation classified as fault: %+v", outcome.Fault)
	}
}

func TestCheckerCanceledProbeResultIsNotCoreFault(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeFailure(req, core.ProbeFailureCanceled)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	outcome, err := checker.CheckConnectivity(context.Background(), n, 0)
	if err == nil {
		t.Fatalf("CheckConnectivity() = %+v, nil; want canceled error", outcome)
	}
	if !errors.Is(err, core.ErrCanceled) {
		t.Fatalf("error = %v, want core.ErrCanceled", err)
	}
	if outcome.Fault != nil {
		t.Fatalf("canceled result classified as fault: %+v", outcome.Fault)
	}
}
