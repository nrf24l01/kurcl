package selector_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

type serialProber struct {
	active  int32
	max     int32
	gate    chan struct{}
	started chan struct{}
	once    sync.Once
	target  string
	clock   *testClock
}

func (p *serialProber) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
	current := atomic.AddInt32(&p.active, 1)
	for {
		observed := atomic.LoadInt32(&p.max)
		if current <= observed || atomic.CompareAndSwapInt32(&p.max, observed, current) {
			break
		}
	}
	defer atomic.AddInt32(&p.active, -1)
	p.once.Do(func() { close(p.started) })
	select {
	case <-p.gate:
	case <-ctx.Done():
		return selector.CandidateProbe{}, ctx.Err()
	}
	return selector.CandidateProbe{
		Connectivity: selector.HealthHealthy,
		Ping: selector.PingSample{
			Valid: true, Latency: 10 * time.Millisecond,
			MeasuredAt: p.clock.Now(), Target: p.target,
		},
	}, nil
}

func TestConnectIsSerializedSingleFlight(t *testing.T) {
	h := newHarness(t, "A")
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = time.Second
	cfg.MaxResultAge = time.Minute
	cfg.RejectTimeout = 100 * time.Millisecond
	prober := &serialProber{
		gate: make(chan struct{}), started: make(chan struct{}),
		target: cfg.PingTargets[0], clock: h.clock,
	}
	verifier := newTestVerifier()
	s, err := selector.New(cfg, selector.Deps{Core: h.core, Prober: prober, Verifier: verifier, Clock: h.clock})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	var wg sync.WaitGroup
	outcomes := make([]selector.Outcome, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			outcomes[i], errs[i] = s.Connect(context.Background(), h.candidates("A"))
		}(i)
	}
	<-prober.started
	time.Sleep(20 * time.Millisecond)
	if got := atomic.LoadInt32(&prober.max); got > 1 {
		t.Fatalf("concurrent probe rounds observed: max=%d", got)
	}
	close(prober.gate)
	wg.Wait()

	if got := atomic.LoadInt32(&prober.max); got != 1 {
		t.Fatalf("max concurrent probe rounds = %d, want 1", got)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Connect[%d] error = %v", i, err)
		}
		if outcomes[i].State != selector.OutcomeConnected {
			t.Fatalf("Connect[%d] outcome = %+v", i, outcomes[i])
		}
	}
	active, ok := s.Active()
	if !ok {
		t.Fatalf("selector has no active node after serialized connects")
	}
	selection, err := h.core.Selected(context.Background())
	if err != nil || selection.NodeID != active {
		t.Fatalf("core selection = %+v, %v; selector active = %q", selection, err, active)
	}
}

type blockingProber struct {
	blockID node.ID
	started chan struct{}
	target  string
	clock   *testClock
	once    sync.Once
}

func (p *blockingProber) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
	if n.ID != p.blockID {
		return selector.CandidateProbe{
			Connectivity: selector.HealthHealthy,
			Ping: selector.PingSample{
				Valid: true, Latency: 50 * time.Millisecond,
				MeasuredAt: p.clock.Now(), Target: p.target,
			},
		}, nil
	}
	p.once.Do(func() { close(p.started) })
	<-ctx.Done()
	return selector.CandidateProbe{}, ctx.Err()
}

func TestInvalidateCancelsInflightRoundAndFailsClosed(t *testing.T) {
	h := newHarness(t, "A")
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = 5 * time.Second
	cfg.RejectTimeout = 200 * time.Millisecond
	prober := &blockingProber{
		blockID: h.nodes["A"].ID, started: make(chan struct{}),
		target: cfg.PingTargets[0], clock: h.clock,
	}
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: prober, Verifier: newTestVerifier(), Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	done := make(chan struct {
		outcome selector.Outcome
		err     error
	}, 1)
	go func() {
		outcome, err := s.Connect(context.Background(), h.candidates("A"))
		done <- struct {
			outcome selector.Outcome
			err     error
		}{outcome, err}
	}()
	<-prober.started

	if err := s.Invalidate(context.Background()); err != nil {
		t.Fatalf("Invalidate() error = %v", err)
	}
	select {
	case got := <-done:
		if got.err == nil {
			t.Fatalf("Connect() error = nil after invalidation; outcome = %+v", got.outcome)
		}
		if !got.outcome.FailClosed {
			t.Fatalf("Connect() outcome not fail-closed: %+v", got.outcome)
		}
	case <-time.After(time.Second):
		t.Fatalf("Connect() did not return after invalidation")
	}
	if _, ok := s.Active(); ok {
		t.Fatalf("selector still has an active node after invalidation")
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection after invalidation = %v, want no selection", err)
	}
}

func TestObserveConnectivityUsesAuthoritativeStatus(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	outcome, err := h.selector.Connect(context.Background(), h.candidates("A"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}

	decision, err := h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status: selector.HealthHealthy,
		At:     h.clock.Now(),
	})
	if err != nil {
		t.Fatalf("ObserveConnectivity(healthy) error = %v", err)
	}
	if decision.ConsecutiveFailures != 0 || decision.Failover {
		t.Fatalf("healthy status with unset booleans counted as failure: %+v", decision)
	}

	for i := 0; i < 2; i++ {
		decision, err = h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
			Status:     selector.HealthUnhealthy,
			PrimaryOK:  true,
			FallbackOK: true,
			At:         h.clock.Now(),
			Generation: outcome.Generation,
		})
		if err != nil {
			t.Fatalf("ObserveConnectivity(unhealthy) error = %v", err)
		}
	}
	if !decision.Failover || !decision.FailClosed {
		t.Fatalf("authoritative unhealthy status did not fail over: %+v", decision)
	}
	if _, ok := h.selector.Active(); ok {
		t.Fatalf("active node retained after threshold failover")
	}
}

func TestObserveConnectivityIgnoresStaleAndObsoleteResults(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*selector.ConnectivityResult)
		reason string
	}{
		{
			name: "timestamp before active selection",
			mutate: func(r *selector.ConnectivityResult) {
				r.At = time.Unix(1, 0)
			},
			reason: "result predates active selection",
		},
		{
			name: "future timestamp",
			mutate: func(r *selector.ConnectivityResult) {
				r.At = r.At.Add(time.Hour)
			},
			reason: "future timestamp",
		},
		{
			name: "in progress",
			mutate: func(r *selector.ConnectivityResult) {
				r.InProgress = true
			},
			reason: "in-progress check must not overwrite completed health",
		},
		{
			name: "obsolete generation",
			mutate: func(r *selector.ConnectivityResult) {
				r.Generation = 999
			},
			reason: "obsolete selection generation",
		},
		{
			name: "unknown status",
			mutate: func(r *selector.ConnectivityResult) {
				r.Status = selector.HealthUnknown
			},
			reason: "non-terminal health status UNKNOWN",
		},
		{
			name: "incompatible status",
			mutate: func(r *selector.ConnectivityResult) {
				r.Status = selector.HealthIncompatible
			},
			reason: "non-terminal health status INCOMPATIBLE",
		},
		{
			name: "disabled status",
			mutate: func(r *selector.ConnectivityResult) {
				r.Status = selector.HealthDisabled
			},
			reason: "non-terminal health status DISABLED",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, "A")
			h.setProbe("A", h.healthy("A", 10*time.Millisecond))
			outcome, err := h.selector.Connect(context.Background(), h.candidates("A"))
			if err != nil {
				t.Fatalf("Connect() error = %v", err)
			}
			result := selector.ConnectivityResult{
				Status:     selector.HealthUnhealthy,
				At:         h.clock.Now(),
				Generation: outcome.Generation,
			}
			tt.mutate(&result)
			decision, err := h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, result)
			if err != nil {
				t.Fatalf("ObserveConnectivity() error = %v", err)
			}
			if !decision.Ignored {
				t.Fatalf("result not ignored: %+v", decision)
			}
			if decision.IgnoreReason != tt.reason {
				t.Fatalf("IgnoreReason = %q, want %q", decision.IgnoreReason, tt.reason)
			}
			if decision.ConsecutiveFailures != 0 || decision.Failover {
				t.Fatalf("ignored result changed failure accounting: %+v", decision)
			}
		})
	}
}

func TestRoundDeadlineDoesNotCoolDownUnprobedCandidates(t *testing.T) {
	h := newHarness(t, "A", "B")
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = 30 * time.Millisecond
	cfg.ProbeConcurrency = 1
	cfg.MaxResultAge = time.Minute
	cfg.RejectTimeout = 100 * time.Millisecond
	prober := &blockingProber{
		blockID: h.nodes["A"].ID, started: make(chan struct{}),
		target: cfg.PingTargets[0], clock: h.clock,
	}
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: prober, Verifier: newTestVerifier(), Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if !core.IsTimeout(err) {
		t.Fatalf("Connect() error = %v, want timeout", err)
	}
	if !outcome.Incomplete || !outcome.DeadlineExceeded {
		t.Fatalf("outcome = %+v, want incomplete/deadline", outcome)
	}
	if outcome.State != selector.OutcomeNoAvailableNodes || !outcome.FailClosed {
		t.Fatalf("outcome = %+v, want fail-closed no available", outcome)
	}
	for _, name := range []string{"A", "B"} {
		if _, ok := s.Cooldown(h.nodes[name].ID); ok {
			t.Fatalf("%s received a cooldown for an incomplete round", name)
		}
	}
	skipped := make(map[node.ID]bool)
	for _, attempt := range outcome.Attempts {
		if attempt.Stage == selector.AttemptSkipped && attempt.Incomplete {
			skipped[attempt.NodeID] = true
		}
	}
	if !skipped[h.nodes["A"].ID] || !skipped[h.nodes["B"].ID] {
		t.Fatalf("attempts = %+v, want both candidates reported skipped/incomplete", outcome.Attempts)
	}
}

func TestFailClosedRejectSurvivesCanceledSelectionContext(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	verifier := selector.VerifyFunc(func(ctx context.Context, selection core.Selection) error {
		cancel()
		return errors.New("production path verification failed")
	})
	cfg := selector.DefaultConfig()
	cfg.RejectTimeout = 100 * time.Millisecond
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: h.prober, Verifier: verifier, Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	outcome, err := s.Connect(ctx, h.candidates("A"))
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Connect() error = %v, want context canceled after bounded cleanup", err)
	}
	if !outcome.FailClosed {
		t.Fatalf("outcome not fail-closed: %+v", outcome)
	}
	if h.core.RejectCount() < 2 {
		t.Fatalf("RejectCount = %d, want initial and cleanup rejects", h.core.RejectCount())
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection = %v, want no selection", err)
	}
}

func TestInvalidateWithCanceledContextStillRejects(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	if _, err := h.selector.Connect(context.Background(), h.candidates("A")); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := h.selector.Invalidate(ctx); err != nil {
		t.Fatalf("Invalidate(canceled) error = %v", err)
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection = %v, want no selection", err)
	}
}

type advancingProber struct {
	clock   *testClock
	target  string
	staleID node.ID
}

func (p *advancingProber) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
	measured := p.clock.Now()
	if n.ID == p.staleID {
		p.clock.Advance(3 * time.Minute)
	}
	return selector.CandidateProbe{
		Connectivity: selector.HealthHealthy,
		Ping: selector.PingSample{
			Valid: true, Latency: 5 * time.Millisecond,
			MeasuredAt: measured, Target: p.target,
		},
	}, nil
}

func TestPingFreshnessIsEvaluatedAtRankingTime(t *testing.T) {
	h := newHarness(t, "A", "B")
	cfg := selector.DefaultConfig()
	cfg.MaxResultAge = 2 * time.Minute
	cfg.ProbeConcurrency = 1
	prober := &advancingProber{clock: h.clock, target: cfg.PingTargets[0], staleID: h.nodes["A"].ID}
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: prober, Verifier: newTestVerifier(), Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}
	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != h.nodes["B"].ID {
		t.Fatalf("outcome = %+v, want fresh B after A became stale during the round", outcome)
	}
}

func TestObserveConnectivityIgnoresResultOlderThanMaxAge(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	if _, err := h.selector.Connect(context.Background(), h.candidates("A")); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	h.clock.Advance(3 * time.Minute)
	decision, err := h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status: selector.HealthUnhealthy,
		At:     h.clock.Now().Add(-3 * time.Minute),
	})
	if err != nil {
		t.Fatalf("ObserveConnectivity() error = %v", err)
	}
	if !decision.Ignored || decision.IgnoreReason != "stale result" {
		t.Fatalf("decision = %+v, want stale result ignored", decision)
	}
}

// gatedRejectCore blocks a specific Reject call so tests can interleave
// ObserveConnectivity's failover reject with a concurrent Connect.
type gatedRejectCore struct {
	*fake.Core
	gateAt  int32
	count   int32
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *gatedRejectCore) Reject(ctx context.Context) error {
	n := atomic.AddInt32(&c.count, 1)
	if n == c.gateAt {
		c.once.Do(func() { close(c.started) })
		select {
		case <-c.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c.Core.Reject(ctx)
}

func TestObserveThresholdCannotRaceConnectPublication(t *testing.T) {
	h := newHarness(t, "A", "B")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	h.setProbe("B", h.healthy("B", 5*time.Millisecond))
	gated := &gatedRejectCore{
		Core:    h.core,
		gateAt:  2, // #1 is Connect(A)'s initial reject; #2 is the Observe failover reject.
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = time.Second
	cfg.RejectTimeout = 2 * time.Second
	s, err := selector.New(cfg, selector.Deps{
		Core: gated, Prober: h.prober, Verifier: newTestVerifier(), Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}
	if _, err := s.Connect(context.Background(), h.candidates("A")); err != nil {
		t.Fatalf("initial Connect() error = %v", err)
	}

	observeDone := make(chan struct{})
	go func() {
		defer close(observeDone)
		for i := 0; i < 2; i++ {
			_, _ = s.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
				Status: selector.HealthUnhealthy,
				At:     h.clock.Now(),
			})
		}
	}()
	<-gated.started

	connectDone := make(chan struct{})
	var outcome selector.Outcome
	var connectErr error
	go func() {
		defer close(connectDone)
		outcome, connectErr = s.Connect(context.Background(), h.candidates("B"))
	}()

	// Under the old implementation Connect could publish B while the Observe
	// reject was still parked; releasing it then cleared the core selection.
	time.Sleep(50 * time.Millisecond)
	close(gated.release)
	<-observeDone
	<-connectDone

	if connectErr != nil {
		// A serialized implementation may cancel the concurrent round instead of
		// publishing it; that is acceptable as long as state stays consistent.
		if !errors.Is(connectErr, context.Canceled) {
			t.Fatalf("Connect() error = %v", connectErr)
		}
	}
	active, hasActive := s.Active()
	selection, selErr := h.core.Selected(context.Background())
	if hasActive {
		if selErr != nil || selection.NodeID != active {
			t.Fatalf("inconsistent state: Active=%q Selected=%+v err=%v (outcome=%+v)", active, selection, selErr, outcome)
		}
		if outcome.State != selector.OutcomeConnected || outcome.NodeID != active {
			t.Fatalf("Active=%q but outcome=%+v", active, outcome)
		}
		return
	}
	if selErr == nil {
		t.Fatalf("no active node but core selection = %+v", selection)
	}
	if outcome.State == selector.OutcomeConnected {
		t.Fatalf("outcome reports connected without an active node: %+v", outcome)
	}
}

func TestInvalidateDuringVerificationPreventsPublish(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	verifying := make(chan struct{})
	release := make(chan struct{})
	verifier := selector.VerifyFunc(func(ctx context.Context, selection core.Selection) error {
		close(verifying)
		<-release // deliberately ignores ctx to exercise the publish generation check.
		return nil
	})
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = 2 * time.Second
	cfg.RejectTimeout = time.Second
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: h.prober, Verifier: verifier, Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	var outcome selector.Outcome
	connectDone := make(chan error, 1)
	go func() {
		var err error
		outcome, err = s.Connect(context.Background(), h.candidates("A"))
		connectDone <- err
	}()
	<-verifying

	invalidateDone := make(chan error, 1)
	go func() { invalidateDone <- s.Invalidate(context.Background()) }()
	// Invalidate bumps the generation before it waits for the core-operation lock.
	time.Sleep(50 * time.Millisecond)
	close(release)

	if err := <-connectDone; err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Connect() error = %v, want canceled", err)
	}
	if err := <-invalidateDone; err != nil {
		t.Fatalf("Invalidate() error = %v", err)
	}
	if outcome.State == selector.OutcomeConnected {
		t.Fatalf("stale round published after invalidation: %+v", outcome)
	}
	if active, ok := s.Active(); ok {
		t.Fatalf("active node %q after invalidation", active)
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection after invalidation = %v, want no selection", err)
	}
}

func TestCancellationDuringVerifyDoesNotCooldown(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	verifying := make(chan struct{})
	verifier := selector.VerifyFunc(func(ctx context.Context, selection core.Selection) error {
		close(verifying)
		<-ctx.Done()
		return ctx.Err()
	})
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = time.Second
	cfg.RejectTimeout = time.Second
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: h.prober, Verifier: verifier, Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.Connect(ctx, h.candidates("A"))
		done <- err
	}()
	<-verifying
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Connect() error = %v, want canceled", err)
	}
	if _, ok := s.Cooldown(h.nodes["A"].ID); ok {
		t.Fatalf("cancellation cooled down a healthy candidate")
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection = %v, want fail-closed", err)
	}
}

func TestSelectionTimeoutBoundsApplyAndVerify(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	verifier := selector.VerifyFunc(func(ctx context.Context, selection core.Selection) error {
		<-ctx.Done()
		return ctx.Err()
	})
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = 60 * time.Millisecond
	cfg.RejectTimeout = time.Second
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: h.prober, Verifier: verifier, Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	started := time.Now()
	outcome, err := s.Connect(context.Background(), h.candidates("A"))
	elapsed := time.Since(started)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("round took %v; SelectionTimeout did not bound apply/verify", elapsed)
	}
	if !core.IsTimeout(err) {
		t.Fatalf("Connect() error = %v, want timeout", err)
	}
	if !outcome.Incomplete || !outcome.DeadlineExceeded {
		t.Fatalf("outcome = %+v, want incomplete and deadline exceeded", outcome)
	}
	if _, ok := s.Cooldown(h.nodes["A"].ID); ok {
		t.Fatalf("deadline cooled down a healthy candidate")
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection = %v, want fail-closed", err)
	}
}

func TestProbeConsumingSelectionBudgetFailsClosedWithoutCooldown(t *testing.T) {
	h := newHarness(t, "A", "B")
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = 60 * time.Millisecond
	cfg.ProbeConcurrency = 2
	cfg.RejectTimeout = time.Second
	prober := selector.ProbeFunc(func(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
		if n.ID == h.nodes["A"].ID {
			<-ctx.Done()
			return selector.CandidateProbe{}, ctx.Err()
		}
		return selector.CandidateProbe{
			Connectivity: selector.HealthHealthy,
			Ping: selector.PingSample{
				Valid: true, Latency: 10 * time.Millisecond,
				MeasuredAt: h.clock.Now(), Target: cfg.PingTargets[0],
			},
		}, nil
	})
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: prober, Verifier: newTestVerifier(), Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if outcome.State == selector.OutcomeConnected {
		t.Fatalf("connected after the probe phase consumed the whole budget: %+v", outcome)
	}
	if !core.IsTimeout(err) {
		t.Fatalf("Connect() error = %v, want timeout", err)
	}
	if !outcome.Incomplete || !outcome.DeadlineExceeded {
		t.Fatalf("outcome = %+v, want incomplete and deadline exceeded", outcome)
	}
	for _, name := range []string{"A", "B"} {
		if _, ok := s.Cooldown(h.nodes[name].ID); ok {
			t.Fatalf("%s cooled down by an incomplete round", name)
		}
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection = %v, want fail-closed", err)
	}
}

func TestObserveConnectivityRejectsMissingTimestamp(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	if _, err := h.selector.Connect(context.Background(), h.candidates("A")); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	decision, err := h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status: selector.HealthUnhealthy,
	})
	if err != nil {
		t.Fatalf("ObserveConnectivity() error = %v", err)
	}
	if !decision.Ignored || decision.IgnoreReason != "missing observation timestamp" {
		t.Fatalf("decision = %+v, want missing timestamp ignored", decision)
	}
	if decision.ConsecutiveFailures != 0 || decision.Failover {
		t.Fatalf("timestamp-less result changed failure accounting: %+v", decision)
	}
}
