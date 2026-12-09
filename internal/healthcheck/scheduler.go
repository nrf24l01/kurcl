package healthcheck

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
)

// Runner performs one connectivity cycle and one ping measurement for a node.
// *Checker implements Runner.
type Runner interface {
	CheckConnectivity(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error)
	CheckPing(ctx context.Context, n node.Node, generation uint64) (PingOutcome, error)
}

// ProductionRunner is an optional Runner capability used for the active node.
// *Checker implements it by probing through the confirmed production path.
type ProductionRunner interface {
	CheckConnectivityProduction(ctx context.Context, n node.Node, generation uint64) (ConnectivityOutcome, error)
}

// Observer receives completed connectivity cycles and typed local/core faults.
// It must not block; slow observers delay scheduler workers but never overlap
// checks for one node. A fault result has Completed=false and Fault non-nil; the
// daemon must not feed it to selector.ObserveConnectivity as node health.
type Observer interface {
	ObserveCycle(ctx context.Context, result CycleResult)
}

// ObserverFunc adapts a function to Observer.
type ObserverFunc func(context.Context, CycleResult)

// ObserveCycle implements Observer.
func (f ObserverFunc) ObserveCycle(ctx context.Context, result CycleResult) { f(ctx, result) }

// CycleResult is one completed connectivity cycle plus its optional ping, or a
// typed local/core fault when the cycle could not prove remote health.
//
// Observer contract: when Fault is non-nil, Completed is false. Do not call
// selector.ObserveConnectivity or start node cooldown; fail closed and reconcile
// the production route/core instead. Faults are still delivered so they are not
// silently dropped forever.
type CycleResult struct {
	NodeID     node.ID
	Generation uint64
	Status     selector.HealthStatus
	PrimaryOK  bool
	FallbackOK bool
	// Primary and Fallback are the adapter probe results for this cycle. They
	// carry actual status codes, sample counts, target and timings. FallbackRan
	// is false when the fallback was not needed; that is not a failure.
	Primary             core.ProbeResult
	Fallback            core.ProbeResult
	FallbackRan         bool
	At                  time.Time
	Completed           bool
	Fault               *Fault
	Ping                PingOutcome
	ConsecutiveFailures int
	ThresholdReached    bool
	Failure             string
}

// Update replaces the node set and active node. Priority may list failover
// candidates that must be checked before ordinary standby nodes. Every update
// advances the scheduler generation and cancels obsolete in-flight work.
type Update struct {
	Nodes    []node.Node
	Active   node.ID
	Priority []node.ID
}

type generationSetter interface{ SetGeneration(uint64) }
type staleMarker interface{ MarkStale() }

type schedNode struct {
	node    node.Node
	nextDue time.Time
	queued  bool
}

type schedJob struct {
	id         node.ID
	node       node.Node
	generation uint64
	priority   bool
	production bool
}

type runningCheck struct {
	cancel     context.CancelFunc
	generation uint64
}

// Scheduler runs bounded, priority-aware per-node health checks. The active
// node is checked first; standby nodes are bounded by a small queue and a
// global concurrency limit. A node never has more than one check in flight.
type Scheduler struct {
	cfg      Config
	runner   Runner
	observer Observer
	clock    Clock

	generationAware generationSetter
	staleAware      staleMarker

	mu           sync.Mutex
	generation   uint64
	nodes        map[node.ID]*schedNode
	active       node.ID
	priority     map[node.ID]struct{}
	queue        []schedJob
	queueCap     int
	running      map[node.ID]*runningCheck
	runningCount int
	// expectedWake is the wall-clock instant Run expects its next timer to fire.
	// Suspend/resume is detected by overshoot past this instant, never by an
	// absolute inter-dispatch gap (which can equal a normal standby interval).
	expectedWake time.Time
	wakeCh       chan struct{}
	// idle is broadcast whenever a running check finishes. Tests wait on it for
	// deterministic quiescence; see waitIdle in scheduler_testhelper_test.go.
	idle *sync.Cond

	ctx     context.Context
	cancel  context.CancelFunc
	started bool
}

// NewScheduler constructs a scheduler. A nil observer discards results.
func NewScheduler(cfg Config, runner Runner, observer Observer, clock Clock) (*Scheduler, error) {
	if runner == nil {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "healthcheck.NewScheduler", nil, "runner is required")
	}
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if clock == nil {
		clock = RealClock{}
	}
	if observer == nil {
		observer = ObserverFunc(func(context.Context, CycleResult) {})
	}
	queueCap := cfg.Concurrency * 2
	if queueCap < 1 {
		queueCap = 1
	}
	s := &Scheduler{
		cfg:      cfg,
		runner:   runner,
		observer: observer,
		clock:    clock,
		nodes:    make(map[node.ID]*schedNode),
		priority: make(map[node.ID]struct{}),
		queueCap: queueCap,
		running:  make(map[node.ID]*runningCheck),
		wakeCh:   make(chan struct{}, 1),
	}
	s.idle = sync.NewCond(&s.mu)
	if setter, ok := runner.(generationSetter); ok {
		s.generationAware = setter
	}
	if marker, ok := runner.(staleMarker); ok {
		s.staleAware = marker
	}
	return s, nil
}

// Generation returns the current scheduler revision.
func (s *Scheduler) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Update replaces the scheduled node set, advances the generation and cancels
// in-flight work. Active, failover-priority and newly added nodes are scheduled
// immediately; existing standby nodes keep their next due time. The bounded
// queue and priority prevent an unbounded probe burst.
func (s *Scheduler) Update(update Update) uint64 {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	s.detectSuspendLocked(now)
	s.generation++
	if s.generationAware != nil {
		s.generationAware.SetGeneration(s.generation)
	}
	s.active = update.Active
	priority := make(map[node.ID]struct{}, len(update.Priority)+1)
	if update.Active != "" {
		priority[update.Active] = struct{}{}
	}
	for _, id := range update.Priority {
		priority[id] = struct{}{}
	}
	s.priority = priority
	for _, running := range s.running {
		running.cancel()
	}
	s.queue = nil

	nodes := make(map[node.ID]*schedNode, len(update.Nodes))
	for _, n := range update.Nodes {
		nextDue := now
		if previous, ok := s.nodes[n.ID]; ok {
			nextDue = previous.nextDue
			if nextDue.Before(now) {
				nextDue = now
			}
		}
		if s.priorityLocked(n.ID) {
			nextDue = now
		}
		nodes[n.ID] = &schedNode{node: n, nextDue: nextDue}
	}
	s.nodes = nodes
	s.wakeLocked()
	return s.generation
}

// Run executes the scheduler until ctx is canceled or Stop is called.
func (s *Scheduler) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return core.NewError(core.ErrorKindUnavailable, "healthcheck.Scheduler.Run", nil, "scheduler is already running")
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.ctx = runCtx
	s.cancel = cancel
	s.started = true
	s.expectedWake = time.Time{}
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		s.started = false
		s.ctx = nil
		s.cancel = nil
		s.mu.Unlock()
	}()

	for {
		now := s.clock.Now()
		s.dispatch(now)

		s.mu.Lock()
		wait, blocked := s.nextWaitLocked(now)
		if blocked && wait > s.cfg.ActiveInterval {
			// Capacity-blocked work is normally released by a finish wake; cap
			// the sleep so a missed wake can never stall the loop for a standby
			// interval.
			wait = s.cfg.ActiveInterval
		}
		deadline := now.Add(wait)
		s.expectedWake = deadline
		s.mu.Unlock()

		timer := s.clock.NewTimer(wait)
		// A clock may jump past the deadline while the timer is being created
		// (fake clocks jump instantly; real suspend/resume also jumps). Handle
		// that once per iteration by dispatching again. This cannot busy-spin:
		// nextWaitLocked returns a positive wait for blocked work, and dispatch
		// advances started work so the following deadline is in the future.
		if !s.clock.Now().Before(deadline) {
			timer.Stop()
			select {
			case <-runCtx.Done():
				return nil
			default:
			}
			continue
		}

		select {
		case <-runCtx.Done():
			timer.Stop()
			return nil
		case <-s.wakeCh:
			timer.Stop()
			// Early wake (a check finished or Update arrived): this is normal,
			// never suspend. Rebase the expected wake so the next dispatch does
			// not compare against the abandoned timer deadline.
			s.mu.Lock()
			s.expectedWake = s.clock.Now()
			s.mu.Unlock()
		case <-timer.C():
			// Timer fired at ~deadline. If the wall clock jumped far past it
			// (suspend/resume), the next dispatch detects the overshoot.
		}
	}
}

// Stop cancels a running scheduler. It is safe to call more than once.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Scheduler) dispatch(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.detectSuspendLocked(now)
	if len(s.nodes) == 0 {
		return
	}

	var due []*schedNode
	for _, state := range s.nodes {
		if state.queued {
			continue
		}
		if _, running := s.running[state.node.ID]; running {
			continue
		}
		if state.nextDue.After(now) {
			continue
		}
		due = append(due, state)
	}
	sort.Slice(due, func(i, j int) bool {
		leftActive := s.priorityLocked(due[i].node.ID)
		rightActive := s.priorityLocked(due[j].node.ID)
		if leftActive != rightActive {
			return leftActive
		}
		if !due[i].nextDue.Equal(due[j].nextDue) {
			return due[i].nextDue.Before(due[j].nextDue)
		}
		return due[i].node.ID < due[j].node.ID
	})

	for _, state := range due {
		if len(s.queue) >= s.queueCap {
			if !s.priorityLocked(state.node.ID) || !s.evictStandbyLocked() {
				continue
			}
		}
		s.queue = append(s.queue, schedJob{
			id:         state.node.ID,
			node:       state.node,
			generation: s.generation,
			priority:   s.priorityLocked(state.node.ID),
			production: state.node.ID == s.active,
		})
		state.queued = true
	}

	for s.runningCount < s.cfg.Concurrency && len(s.queue) > 0 {
		sort.SliceStable(s.queue, func(i, j int) bool {
			if s.queue[i].priority != s.queue[j].priority {
				return s.queue[i].priority
			}
			return s.queue[i].id < s.queue[j].id
		})
		job := s.queue[0]
		s.queue = s.queue[1:]

		state, ok := s.nodes[job.id]
		if !ok {
			continue
		}
		state.queued = false
		if _, running := s.running[job.id]; running {
			continue
		}
		base := s.ctx
		if base == nil {
			base = context.Background()
		}
		runCtx, cancel := context.WithCancel(base)
		running := &runningCheck{cancel: cancel, generation: job.generation}
		s.running[job.id] = running
		s.runningCount++
		go s.runJob(runCtx, job, running)
	}
}

func (s *Scheduler) runJob(ctx context.Context, job schedJob, running *runningCheck) {
	defer s.finishJob(job, running)

	var outcome ConnectivityOutcome
	var err error
	if job.production {
		if production, ok := s.runner.(ProductionRunner); ok {
			outcome, err = production.CheckConnectivityProduction(ctx, job.node, job.generation)
		} else {
			outcome, err = s.runner.CheckConnectivity(ctx, job.node, job.generation)
		}
	} else {
		outcome, err = s.runner.CheckConnectivity(ctx, job.node, job.generation)
	}
	if outcome.Stale || ctx.Err() != nil {
		return
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		fault := classifyProbeError("healthcheck.scheduler", err)
		if fault == nil {
			// Cancellation/deadline: not a node failure and not a fault to
			// reconcile. Drop the cycle without observing it.
			return
		}
		s.observeFault(ctx, job, outcome, fault)
		return
	}
	if outcome.Fault != nil {
		s.observeFault(ctx, job, outcome, outcome.Fault)
		return
	}
	if !outcome.Completed {
		return
	}
	ping := PingOutcome{NodeID: job.id, Generation: job.generation}
	// Connectivity failures must reach the observer promptly. Ping is
	// background/display data and must not delay failover; ProbeCandidate also
	// skips ping for an unhealthy candidate.
	if outcome.Status != selector.HealthUnhealthy {
		ping, _ = s.runner.CheckPing(ctx, job.node, job.generation)
		if ctx.Err() != nil {
			return
		}
	}

	s.mu.Lock()
	current := s.generation == job.generation && s.nodes[job.id] != nil
	s.mu.Unlock()
	if !current {
		return
	}

	result := CycleResult{
		NodeID:              outcome.NodeID,
		Generation:          job.generation,
		Status:              outcome.Status,
		PrimaryOK:           outcome.PrimaryOK,
		FallbackOK:          outcome.FallbackOK,
		Primary:             outcome.Primary,
		Fallback:            outcome.Fallback,
		FallbackRan:         outcome.FallbackRan,
		At:                  outcome.At,
		Completed:           true,
		Ping:                ping,
		ConsecutiveFailures: outcome.ConsecutiveFailures,
		ThresholdReached:    outcome.ThresholdReached,
		Failure:             outcome.Failure,
	}
	if result.At.IsZero() {
		result.At = s.clock.Now()
	}
	s.observer.ObserveCycle(ctx, result)
}

// observeFault delivers a local/control-plane fault without recording node
// health. It re-checks generation so obsolete faults are dropped with the same
// rules as completed cycles.
func (s *Scheduler) observeFault(ctx context.Context, job schedJob, outcome ConnectivityOutcome, fault *Fault) {
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	current := s.generation == job.generation && s.nodes[job.id] != nil
	s.mu.Unlock()
	if !current {
		return
	}
	at := outcome.At
	if at.IsZero() {
		at = s.clock.Now()
	}
	s.observer.ObserveCycle(ctx, CycleResult{
		NodeID:     job.id,
		Generation: job.generation,
		Status:     selector.HealthUnknown,
		At:         at,
		Completed:  false,
		Fault:      fault,
	})
}

func (s *Scheduler) finishJob(job schedJob, running *runningCheck) {
	s.mu.Lock()
	if current, ok := s.running[job.id]; ok && current == running {
		delete(s.running, job.id)
		s.runningCount--
	}
	if s.generation == job.generation {
		if state, ok := s.nodes[job.id]; ok {
			state.nextDue = s.clock.Now().Add(s.intervalLocked(job.id))
		}
	}
	s.wakeLocked()
	s.idle.Broadcast()
	s.mu.Unlock()
}

// detectSuspendLocked treats a large deviation from the instant Run expected its
// timer to fire as suspend/resume. It compares against the expected wake, not an
// absolute inter-dispatch gap, so a normal standby wake (which occurs at the
// expected instant) is never misclassified.
//
// Waking early is normal (finishJob signals wakeCh before the deadline); only a
// deviation beyond the tolerance in either direction is suspend-like. The
// tolerance is the active interval (floor 1s): normal scheduling overhead and
// early wakeups are far smaller, while a real suspend leaves the process
// unscheduled for longer or jumps the wall clock.
func (s *Scheduler) detectSuspendLocked(now time.Time) {
	if s.expectedWake.IsZero() {
		return
	}
	tolerance := s.cfg.ActiveInterval
	if tolerance < time.Second {
		tolerance = time.Second
	}
	extra := now.Sub(s.expectedWake)
	if extra > tolerance || extra < -tolerance {
		s.invalidateLocked(now)
	}
}

func (s *Scheduler) invalidateLocked(now time.Time) {
	s.generation++
	if s.generationAware != nil {
		s.generationAware.SetGeneration(s.generation)
	}
	if s.staleAware != nil {
		s.staleAware.MarkStale()
	}
	for _, running := range s.running {
		running.cancel()
	}
	s.queue = nil
	for _, state := range s.nodes {
		state.queued = false
		state.nextDue = now
	}
	// Reset the suspend baseline so a burst of Update/dispatch calls does not
	// re-invalidate the same gap.
	s.expectedWake = now
}

func (s *Scheduler) evictStandbyLocked() bool {
	for i := len(s.queue) - 1; i >= 0; i-- {
		if s.queue[i].priority {
			continue
		}
		job := s.queue[i]
		s.queue = append(s.queue[:i], s.queue[i+1:]...)
		if state, ok := s.nodes[job.id]; ok {
			state.queued = false
		}
		return true
	}
	return false
}

func (s *Scheduler) intervalLocked(id node.ID) time.Duration {
	if s.priorityLocked(id) {
		return s.cfg.ActiveInterval
	}
	return s.cfg.StandbyInterval
}

func (s *Scheduler) priorityLocked(id node.ID) bool {
	_, ok := s.priority[id]
	return ok
}

// nextWaitLocked returns the duration until the next timer wake and whether
// work is blocked on capacity (so the caller waits for a finish/wake rather than
// spinning). It always returns a positive duration when nodes exist, which keeps
// the Run loop from busy-spinning.
func (s *Scheduler) nextWaitLocked(now time.Time) (time.Duration, bool) {
	if len(s.queue) >= s.queueCap {
		return s.cfg.ActiveInterval, true
	}
	next := time.Duration(-1)
	// Queued work is blocked on a running check finishing; a finish wakes the
	// loop, so a short fallback wait is safe and prevents a long sleep if a wake
	// were ever missed.
	blocked := len(s.queue) > 0
	for _, state := range s.nodes {
		if state.queued {
			continue
		}
		if _, running := s.running[state.node.ID]; running {
			continue
		}
		wait := state.nextDue.Sub(now)
		if wait <= 0 {
			// Due but not started: blocked by concurrency or queue capacity.
			// A finishing check wakes the loop.
			blocked = true
			continue
		}
		if next < 0 || wait < next {
			next = wait
		}
	}
	if next < 0 {
		if blocked {
			return s.cfg.ActiveInterval, true
		}
		return s.cfg.StandbyInterval, false
	}
	return next, blocked
}

func (s *Scheduler) wakeLocked() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// Config returns the scheduler's active configuration.
func (s *Scheduler) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}
