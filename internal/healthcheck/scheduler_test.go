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

type runnerCall struct {
	NodeID     node.ID
	Generation uint64
	Production bool
}

type fakeRunner struct {
	mu         sync.Mutex
	calls      []runnerCall
	started    chan runnerCall
	block      bool
	release    chan struct{}
	outcomes   map[node.ID]ConnectivityOutcome
	pings      map[node.ID]PingOutcome
	errs       map[node.ID]error
	active     int
	maxActive  int
	perNode    map[node.ID]int
	pingCalls  int
	stale      int
	generation uint64
	clock      *fakeClock
}

func newFakeRunner(clock *fakeClock) *fakeRunner {
	return &fakeRunner{
		started:  make(chan runnerCall, 128),
		outcomes: make(map[node.ID]ConnectivityOutcome),
		pings:    make(map[node.ID]PingOutcome),
		errs:     make(map[node.ID]error),
		perNode:  make(map[node.ID]int),
		clock:    clock,
	}
}

func (r *fakeRunner) CheckConnectivity(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error) {
	return r.check(ctx, n, generation, false)
}

func (r *fakeRunner) CheckConnectivityProduction(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error) {
	return r.check(ctx, n, generation, true)
}

func (r *fakeRunner) check(ctx context.Context, n node.Node, generation uint64, production bool) (ConnectivityOutcome, error) {
	r.mu.Lock()
	r.calls = append(r.calls, runnerCall{NodeID: n.ID, Generation: generation, Production: production})
	r.active++
	if r.active > r.maxActive {
		r.maxActive = r.active
	}
	r.perNode[n.ID]++
	block := r.block
	release := r.release
	started := r.started
	err := r.errs[n.ID]
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		r.active--
		r.mu.Unlock()
	}()

	if started != nil {
		select {
		case started <- runnerCall{NodeID: n.ID, Generation: generation, Production: production}:
		case <-ctx.Done():
			return ConnectivityOutcome{NodeID: n.ID, Generation: generation}, ctx.Err()
		}
	}
	if block {
		select {
		case <-ctx.Done():
			return ConnectivityOutcome{NodeID: n.ID, Generation: generation}, ctx.Err()
		case <-release:
		}
	}
	if err != nil {
		return ConnectivityOutcome{NodeID: n.ID, Generation: generation}, err
	}

	r.mu.Lock()
	outcome := r.outcomes[n.ID]
	r.mu.Unlock()
	outcome.NodeID = n.ID
	outcome.Generation = generation
	if outcome.At.IsZero() {
		outcome.At = r.clock.Now()
	}
	if outcome.Fault != nil {
		return outcome, nil
	}
	outcome.Completed = true
	if outcome.Status == "" {
		outcome.Status = selector.HealthHealthy
	}
	return outcome, nil
}

func (r *fakeRunner) CheckPing(ctx context.Context, n node.Node, generation uint64) (PingOutcome, error) {
	r.mu.Lock()
	r.pingCalls++
	ping := r.pings[n.ID]
	r.mu.Unlock()
	ping.NodeID = n.ID
	ping.Generation = generation
	if ping.At.IsZero() {
		ping.At = r.clock.Now()
	}
	return ping, nil
}

func (r *fakeRunner) SetGeneration(generation uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation = generation
}

func (r *fakeRunner) MarkStale() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stale++
}

func (r *fakeRunner) setBlock(block bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.block = block
}

func (r *fakeRunner) maxConcurrent() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.maxActive
}

func (r *fakeRunner) startsFor(id node.ID) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.perNode[id]
}

func (r *fakeRunner) staleCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stale
}

func (r *fakeRunner) pingCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pingCalls
}

func (r *fakeRunner) currentGeneration() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

type fakeObserver struct {
	mu      sync.Mutex
	results []CycleResult
	ch      chan CycleResult
}

func newFakeObserver() *fakeObserver {
	return &fakeObserver{ch: make(chan CycleResult, 128)}
}

func (o *fakeObserver) ObserveCycle(ctx context.Context, result CycleResult) {
	o.mu.Lock()
	o.results = append(o.results, result)
	o.mu.Unlock()
	select {
	case o.ch <- result:
	default:
	}
}

func (o *fakeObserver) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.results)
}

func newTestScheduler(t *testing.T, cfg Config, runner Runner, observer Observer, clock Clock) *Scheduler {
	t.Helper()
	s, err := NewScheduler(cfg, runner, observer, clock)
	if err != nil {
		t.Fatalf("NewScheduler() error = %v", err)
	}
	return s
}

func TestSchedulerPrioritizesActiveNode(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	runner.block = true
	runner.release = make(chan struct{}, 8)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	s.Update(Update{Nodes: []node.Node{a, b}, Active: a.ID})
	s.dispatch(clock.Now())

	first := waitFor(t, runner.started)
	if first.NodeID != a.ID {
		t.Fatalf("first check node = %q, want active node %q", first.NodeID, a.ID)
	}
	assertNoSignal(t, runner.started)

	runner.release <- struct{}{}
	waitFor(t, observer.ch)
	// The observer fires before finishJob frees the concurrency slot. Wait for
	// quiescence deterministically instead of assuming the slot is already free.
	s.waitIdle()
	s.dispatch(clock.Now())
	second := waitFor(t, runner.started)
	if second.NodeID != b.ID {
		t.Fatalf("second check node = %q, want standby node %q", second.NodeID, b.ID)
	}
	runner.release <- struct{}{}
	waitFor(t, observer.ch)
	s.waitIdle()
}

func TestSchedulerPrioritizesFailoverCandidatesOverStandby(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	runner.block = true
	runner.release = make(chan struct{}, 8)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	c := newTestNode(t, "C")
	s.Update(Update{
		Nodes:    []node.Node{a, b, c},
		Active:   a.ID,
		Priority: []node.ID{b.ID},
	})
	s.dispatch(clock.Now())
	if first := waitFor(t, runner.started); first.NodeID != a.ID {
		t.Fatalf("first check = %q, want active %q", first.NodeID, a.ID)
	}
	runner.release <- struct{}{}
	waitFor(t, observer.ch)
	s.waitIdle()

	s.dispatch(clock.Now())
	if second := waitFor(t, runner.started); second.NodeID != b.ID {
		t.Fatalf("second check = %q, want failover candidate %q", second.NodeID, b.ID)
	}
	runner.release <- struct{}{}
	waitFor(t, observer.ch)
	s.waitIdle()

	s.dispatch(clock.Now())
	if third := waitFor(t, runner.started); third.NodeID != c.ID {
		t.Fatalf("third check = %q, want standby %q", third.NodeID, c.ID)
	}
	runner.release <- struct{}{}
	waitFor(t, observer.ch)
	s.waitIdle()
}

func TestSchedulerVerifiesActiveProductionPathOnly(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 2
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	runner.block = true
	runner.release = make(chan struct{}, 8)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	s.Update(Update{Nodes: []node.Node{a, b}, Active: a.ID, Priority: []node.ID{b.ID}})
	s.dispatch(clock.Now())

	first := waitFor(t, runner.started)
	second := waitFor(t, runner.started)
	calls := map[node.ID]runnerCall{first.NodeID: first, second.NodeID: second}
	if !calls[a.ID].Production {
		t.Fatalf("active node check = %+v, want production path", calls[a.ID])
	}
	if calls[b.ID].Production {
		t.Fatalf("failover candidate check = %+v, want node-bound probe", calls[b.ID])
	}

	runner.release <- struct{}{}
	runner.release <- struct{}{}
	waitFor(t, observer.ch)
	waitFor(t, observer.ch)
	s.waitIdle()
}

func TestSchedulerBoundsConcurrencyQueueAndPerNodeOverlap(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 2
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	runner.block = true
	runner.release = make(chan struct{}, 16)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	var nodes []node.Node
	for _, name := range []string{"A", "B", "C", "D", "E", "F"} {
		nodes = append(nodes, newTestNode(t, name))
	}
	s.Update(Update{Nodes: nodes, Active: nodes[0].ID})
	s.dispatch(clock.Now())

	waitFor(t, runner.started)
	waitFor(t, runner.started)
	if got := runner.maxConcurrent(); got > cfg.Concurrency {
		t.Fatalf("max concurrent checks = %d, want <= %d", got, cfg.Concurrency)
	}

	s.mu.Lock()
	queueLen := len(s.queue)
	queueCap := s.queueCap
	s.mu.Unlock()
	if queueLen > queueCap {
		t.Fatalf("queue length = %d, want <= %d", queueLen, queueCap)
	}

	s.dispatch(clock.Now())
	if got := runner.startsFor(nodes[0].ID); got != 1 {
		t.Fatalf("active node started %d times while running, want 1", got)
	}
	assertNoSignal(t, runner.started)

	runner.release <- struct{}{}
	runner.release <- struct{}{}
	waitFor(t, observer.ch)
	waitFor(t, observer.ch)
	// Observer delivery happens before finishJob releases the slot. Without this
	// deterministic wait the refill dispatch can race a still-running slot and
	// start nothing, which is the historical flake.
	s.waitIdle()
	s.dispatch(clock.Now())
	waitFor(t, runner.started)
	waitFor(t, runner.started)
	if got := runner.maxConcurrent(); got > cfg.Concurrency {
		t.Fatalf("max concurrent after refill = %d, want <= %d", got, cfg.Concurrency)
	}
	runner.release <- struct{}{}
	runner.release <- struct{}{}
	s.waitIdle()
}

func TestSchedulerCancelsObsoleteGeneration(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	runner.block = true
	runner.release = make(chan struct{}, 8)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	gen1 := s.Update(Update{Nodes: []node.Node{a}, Active: a.ID})
	s.dispatch(clock.Now())
	first := waitFor(t, runner.started)
	if first.Generation != gen1 {
		t.Fatalf("first generation = %d, want %d", first.Generation, gen1)
	}

	gen2 := s.Update(Update{Nodes: []node.Node{a}, Active: a.ID})
	if gen2 <= gen1 {
		t.Fatalf("generation did not advance: %d -> %d", gen1, gen2)
	}
	// The canceled worker must reach finishJob (not merely return from the
	// runner) before a refill can use the concurrency slot.
	s.waitIdle()
	if got := runner.currentGeneration(); got != gen2 {
		t.Fatalf("runner generation = %d, want %d", got, gen2)
	}
	if got := observer.count(); got != 0 {
		t.Fatalf("observer received %d obsolete results", got)
	}

	runner.setBlock(false)
	s.dispatch(clock.Now())
	second := waitFor(t, runner.started)
	if second.Generation != gen2 {
		t.Fatalf("second generation = %d, want %d", second.Generation, gen2)
	}
	result := waitFor(t, observer.ch)
	if result.Generation != gen2 {
		t.Fatalf("observed generation = %d, want %d", result.Generation, gen2)
	}
}

func TestSchedulerSuspendGapInvalidatesStaleWork(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	runner.block = true
	runner.release = make(chan struct{}, 8)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	gen1 := s.Update(Update{Nodes: []node.Node{a}, Active: a.ID})
	s.dispatch(clock.Now())
	first := waitFor(t, runner.started)
	if first.Generation != gen1 {
		t.Fatalf("first generation = %d, want %d", first.Generation, gen1)
	}

	// Simulate Run having scheduled a wake that the wall clock overshot.
	s.mu.Lock()
	s.expectedWake = clock.Now()
	s.mu.Unlock()
	clock.Advance(cfg.MaxResultAge + time.Second)
	s.dispatch(clock.Now())
	s.waitIdle()
	if got := s.Generation(); got <= gen1 {
		t.Fatalf("generation after suspend = %d, want > %d", got, gen1)
	}
	if runner.staleCount() == 0 {
		t.Fatal("suspend did not mark stale health data")
	}
	if got := observer.count(); got != 0 {
		t.Fatalf("observer received %d results from before suspend", got)
	}

	runner.setBlock(false)
	s.dispatch(clock.Now())
	second := waitFor(t, runner.started)
	if second.Generation != s.Generation() {
		t.Fatalf("post-suspend generation = %d, want %d", second.Generation, s.Generation())
	}
	result := waitFor(t, observer.ch)
	if result.Generation != second.Generation {
		t.Fatalf("observed generation = %d, want %d", result.Generation, second.Generation)
	}
}

func TestSchedulerObservesProductionPathFaultWithoutNodeFailure(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	runner.outcomes[a.ID] = ConnectivityOutcome{
		Fault: NewFault(FaultProductionPath, "test", core.ErrRejected),
	}
	s.Update(Update{Nodes: []node.Node{a}, Active: a.ID})
	s.dispatch(clock.Now())

	result := waitFor(t, observer.ch)
	if result.Completed {
		t.Fatalf("local fault observed as completed node cycle: %+v", result)
	}
	if result.Fault == nil || result.Fault.Kind != FaultProductionPath {
		t.Fatalf("observed fault = %+v, want %q", result.Fault, FaultProductionPath)
	}
	if !errors.Is(result.Fault, core.ErrRejected) {
		t.Fatalf("observed fault does not wrap core.ErrRejected: %v", result.Fault)
	}
	if result.Status == selector.HealthUnhealthy {
		t.Fatalf("local fault blamed remote node: %+v", result)
	}
	if got := runner.pingCount(); got != 0 {
		t.Fatalf("ping calls for local fault = %d, want 0", got)
	}
	s.waitIdle()
}

func TestSchedulerObservesCoreFaultInsteadOfDropping(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	runner.errs[a.ID] = core.NewError(core.ErrorKindUnavailable, "probe", nil, "controller down")
	s.Update(Update{Nodes: []node.Node{a}, Active: a.ID})
	s.dispatch(clock.Now())

	result := waitFor(t, observer.ch)
	if result.Completed {
		t.Fatalf("core fault observed as completed cycle: %+v", result)
	}
	if result.Fault == nil || result.Fault.Kind != FaultCore {
		t.Fatalf("observed fault = %+v, want %q", result.Fault, FaultCore)
	}
	if !errors.Is(result.Fault, core.ErrUnavailable) {
		t.Fatalf("observed fault does not wrap core.ErrUnavailable: %v", result.Fault)
	}
	s.waitIdle()
	s.mu.Lock()
	queueLen := len(s.queue)
	s.mu.Unlock()
	if queueLen != 0 {
		t.Fatalf("queue length = %d, want 0", queueLen)
	}
}

func TestSchedulerSkipsPingForUnhealthyCycle(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	runner.outcomes[a.ID] = ConnectivityOutcome{Status: selector.HealthUnhealthy}
	s.Update(Update{Nodes: []node.Node{a}, Active: a.ID})
	s.dispatch(clock.Now())

	result := waitFor(t, observer.ch)
	if result.Status != selector.HealthUnhealthy {
		t.Fatalf("result status = %q, want UNHEALTHY", result.Status)
	}
	if got := runner.pingCount(); got != 0 {
		t.Fatalf("ping calls for unhealthy cycle = %d, want 0", got)
	}
}

func TestSchedulerRunUsesInjectedClock(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	clock := newFakeClock()
	runner := newFakeRunner(clock)
	observer := newFakeObserver()
	s := newTestScheduler(t, cfg, runner, observer, clock)

	a := newTestNode(t, "A")
	s.Update(Update{Nodes: []node.Node{a}, Active: a.ID})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	first := waitFor(t, observer.ch)
	if first.NodeID != a.ID {
		t.Fatalf("first observed node = %q, want %q", first.NodeID, a.ID)
	}
	// Ensure the first job's finishJob has set nextDue before advancing the
	// clock, so the timer computed by Run is based on a settled schedule.
	s.waitIdle()
	clock.Advance(cfg.ActiveInterval)
	second := waitFor(t, observer.ch)
	if second.NodeID != a.ID {
		t.Fatalf("second observed node = %q, want %q", second.NodeID, a.ID)
	}
	cancel()
	if err := waitFor(t, done); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}
