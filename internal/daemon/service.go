package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/endpointdiag"
	"github.com/nrf24l01/kurcl/internal/events"
	"github.com/nrf24l01/kurcl/internal/healthcheck"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
)

// ErrStopped is returned when an operation is submitted after Stop.
var ErrStopped = errors.New("daemon: service is stopped")

// ErrNotRunning is returned when Start has not been called.
var ErrNotRunning = errors.New("daemon: service is not running")

// Deps are the neutral collaborators required by the daemon. Every field is a
// neutral contract; the composition root supplies concrete adapters.
type Deps struct {
	// Core is the single backend-neutral core instance.
	Core core.Core
	// Store persists desired connectivity, selection, health and nodes.
	Store storage.Store
	// Subscriptions is the neutral subscription manager.
	Subscriptions SubscriptionManager
	// Clock drives selection timing, health scheduling and retry backoff.
	Clock Clock
	// Logger receives structured daemon logs. Optional.
	Logger *slog.Logger
	// AutoConnect initializes desired connectivity on first run only.
	AutoConnect bool
	// EndpointDiagnostics is an optional trusted runner injection for local
	// tests. Production leaves it nil so New uses endpointdiag.New().
	EndpointDiagnostics EndpointDiagnosticRunner
}

// Service is the serialized daemon reconciliation service. All core and
// selector mutations and all subscription I/O happen on a single control-loop
// goroutine, so reconciliation is strictly ordered. The global state lock (mu)
// is only ever held for short in-memory reads/writes and never during I/O.
type Service struct {
	// cfg holds the active configuration. Reconfigure replaces it atomically so
	// readers never observe a torn config and never need to hold a lock.
	cfg  atomic.Pointer[Config]
	deps Deps
	log  *slog.Logger

	core  core.Core
	store storage.Store
	subs  SubscriptionManager
	clock Clock

	checker   *healthcheck.Checker
	sched     *healthcheck.Scheduler
	sel       *selector.Selector
	configCtl ConfigController

	endpointDiag  EndpointDiagnosticRunner
	endpointSlots chan struct{}
	diagMu        sync.Mutex
	diagWG        sync.WaitGroup
	diagClosed    bool
	diagNext      uint64
	diagCancels   map[uint64]context.CancelFunc

	hub      *events.Hub[Event]
	logHub   *events.Hub[LogRecord]
	snapshot string

	// mu guards all fields below. It is never held during I/O.
	mu              sync.Mutex
	state           State
	desired         storage.DesiredConnectivity
	selection       *Selection
	routeConfigured core.RoutePolicy
	routeEffective  core.RoutePolicy
	routeMembers    []node.ID
	routeState      RouteApplyState
	routeReason     core.Reason
	routeGen        uint64
	// balancedEpoch marks membership reconciliations. A balanced round captures
	// it before probing and refuses to apply its (now outdated) health snapshot
	// if a reconcile occurred, even when it could allocate a newer generation.
	balancedEpoch uint64
	// runtimeLoadedNodes is the actual node set prepared in the running core. It
	// is preserved across desired-pool pruning so a loaded-only policy reconcile
	// knows which desired nodes can be used live without a reload.
	runtimeLoadedNodes []node.Node
	// roundOrigin is the lifecycle budget of the most recently started round. It
	// is carried through pending-round handoff and retries so a mode-driven
	// request never becomes an ordinary reload-enabled round.
	roundOrigin roundOrigin
	// deferredReconfig is set when a policy-driven reconcile found desired nodes
	// that are not loaded in the running core. Health failovers and retries then
	// stay loaded-only instead of silently reloading to apply that deferred
	// manual reconfiguration.
	deferredReconfig bool
	// routeMu serializes live policy apply+commit across the control loop and
	// cancellation-racing selection rounds. It is never held during persistence.
	routeMu   sync.Mutex
	lastError string
	eligible  []node.Node
	// poolResolved is set once a reconcile has resolved the eligible pool, so
	// late health observations for removed nodes can be discarded. It stays
	// false for services that never reconcile (unit tests of helpers).
	poolResolved      bool
	loaded            map[node.ID]bool
	excluded          map[node.ID]string
	excludedState     map[node.ID]core.SupportState
	warnings          map[node.ID][]string
	membershipSig     string
	coreGen           uint64
	revision          uint64
	nodeRevision      uint64
	subRevision       uint64
	startedAt         time.Time
	lastHealth        map[node.ID]healthcheck.NodeHealth
	lastChecks        map[node.ID][]HealthResult
	socksVerifiedAt   time.Time
	socksLastResult   core.CheckOutcome
	socksLastReason   core.Reason
	retryAt           time.Time
	operations        map[string]Operation
	operationOrder    []string
	closing           bool
	retryAttempt      int
	pendingFault      *healthcheck.Fault
	pendingMembership bool

	// trafficMu guards the single daemon-owned traffic pump and its session
	// counters. Session counters persist across subscriber churn and reset only
	// when the daemon process restarts.
	trafficMu            sync.Mutex
	trafficSubs          map[uint64]chan core.TrafficSample
	trafficNext          uint64
	trafficRunning       bool
	trafficCancel        context.CancelFunc
	trafficPrev          time.Time
	trafficHasPrev       bool
	trafficSessionUp     uint64
	trafficSessionDown   uint64
	trafficHaveTotals    bool
	trafficLastUpTotal   uint64
	trafficLastDownTotal uint64

	// managedStops is replaced by a generation-tagged expected-stop credit.
	expectedStopGen uint64
	expectedStopSet bool
	appliedGen      uint64
	// restartSuppressed holds implicit reselection while the core is stopped by
	// an explicit RestartCore(restore=false). Only an explicit Connect/Reconnect
	// clears it. A daemon process restart does not inherit it.
	restartSuppressed bool

	// roundCancel cancels the currently running selection round. It is set and
	// cleared by the control loop while mu is held, and invoked from any
	// goroutine to discard obsolete work.
	roundCancel      context.CancelFunc
	roundRevision    uint64
	roundActive      bool
	pendingRound     bool
	pendingPreferred node.ID
	pendingOrigin    roundOrigin
	roundResults     chan roundResult

	// Lifecycle.
	runCtx       context.Context
	runCancel    context.CancelFunc
	commands     chan *request
	signals      chan signal
	observations chan healthcheck.CycleResult
	wakeCh       chan struct{}
	refreshCh    chan struct{}
	started      bool
	stopped      bool
	wg           sync.WaitGroup
	roundWG      sync.WaitGroup
	stopOnce     sync.Once
}

type signalKind int

const (
	signalReconnect signalKind = iota
	signalMembershipChanged
	signalCoreLifecycle
	signalFault
	signalTick
)

type signal struct {
	kind  signalKind
	event core.LifecycleEvent
	fault *healthcheck.Fault
}

type request struct {
	run  func(context.Context)
	done chan struct{}
}

// New constructs the daemon service. It does not start background work.
func New(cfg Config, deps Deps) (*Service, error) {
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if deps.Core == nil {
		return nil, errors.New("daemon: core is required")
	}
	if deps.Store == nil {
		return nil, errors.New("daemon: store is required")
	}
	if deps.Subscriptions == nil {
		return nil, errors.New("daemon: subscription manager is required")
	}
	clock := deps.Clock
	if clock == nil {
		clock = RealClock{}
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	checker, err := healthcheck.NewChecker(deps.Core, cfg.Health, clock)
	if err != nil {
		return nil, fmt.Errorf("daemon: configure health checker: %w", err)
	}
	sel, err := selector.New(cfg.Selector, selector.Deps{
		Core:     deps.Core,
		Prober:   checker,
		Verifier: checker,
		Clock:    clock,
	})
	if err != nil {
		return nil, fmt.Errorf("daemon: configure selector: %w", err)
	}

	s := &Service{
		deps:          deps,
		log:           logger,
		core:          deps.Core,
		store:         deps.Store,
		subs:          deps.Subscriptions,
		clock:         clock,
		checker:       checker,
		sel:           sel,
		endpointDiag:  deps.EndpointDiagnostics,
		endpointSlots: make(chan struct{}, maxConcurrentEndpointDiagnostics),
		diagCancels:   make(map[uint64]context.CancelFunc),
		hub:           events.NewHubWithQueue[Event](cfg.EventCapacity, cfg.EventQueue),
		logHub:        events.NewHubWithQueue[LogRecord](cfg.EventCapacity, cfg.EventQueue),
		snapshot:      randomSnapshotID(),
		state:         StateStarting,
		desired:       storage.DesiredDisconnected,
		excluded:      make(map[node.ID]string),
		excludedState: make(map[node.ID]core.SupportState),
		warnings:      make(map[node.ID][]string),
		lastHealth:    make(map[node.ID]healthcheck.NodeHealth),
		lastChecks:    make(map[node.ID][]HealthResult),
		loaded:        make(map[node.ID]bool),
		operations:    make(map[string]Operation),
		trafficSubs:   make(map[uint64]chan core.TrafficSample),
		commands:      make(chan *request),
		signals:       make(chan signal, 64),
		observations:  make(chan healthcheck.CycleResult, 64),
		wakeCh:        make(chan struct{}, 1),
		refreshCh:     make(chan struct{}, 1),
		roundResults:  make(chan roundResult, 4),
	}
	s.cfg.Store(&cfg)
	s.hub.SetSnapshotID(s.snapshot)
	s.logHub.SetSnapshotID(s.snapshot)
	if s.endpointDiag == nil {
		s.endpointDiag = endpointdiag.New()
	}

	s.sched, err = healthcheck.NewScheduler(cfg.Health, checker, healthcheck.ObserverFunc(s.observeCycle), clock)
	if err != nil {
		return nil, fmt.Errorf("daemon: configure health scheduler: %w", err)
	}
	return s, nil
}

// config returns the active configuration by value.
func (s *Service) config() Config { return *s.cfg.Load() }

// setConfig atomically replaces the active configuration.
func (s *Service) setConfig(next Config) { s.cfg.Store(&next) }

// Start initializes desired connectivity once, starts the control loop, the
// health scheduler and the periodic subscription ticker, and kicks off automatic
// connectivity if desired. It returns after background goroutines are running;
// it does not wait for a core or a selected node.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("daemon: service already started")
	}
	if s.stopped {
		s.mu.Unlock()
		return ErrStopped
	}
	s.mu.Unlock()

	desired, _, err := s.store.InitDesiredConnectivity(ctx, s.deps.AutoConnect)
	if err != nil {
		return fmt.Errorf("daemon: initialize desired connectivity: %w", err)
	}
	if err := s.loadRoutingState(ctx); err != nil {
		return fmt.Errorf("daemon: load routing state: %w", err)
	}

	s.mu.Lock()
	s.desired = desired
	if desired == storage.DesiredConnected {
		s.routeState = RouteApplyPending
	} else {
		s.routeState = RouteApplyInactive
	}
	s.startedAt = s.clock.Now()
	s.runCtx, s.runCancel = context.WithCancel(context.Background())
	s.started = true
	if desired == storage.DesiredConnected {
		s.state = StateConnecting
	} else {
		s.state = StateIdle
	}
	runCtx := s.runCtx
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.sched.Run(runCtx); err != nil && runCtx.Err() == nil {
			s.log.Error("health scheduler stopped", "error", err)
		}
	}()
	s.wg.Add(1)
	go s.loop()
	s.wg.Add(1)
	go s.coreLifecycleLoop()
	s.wg.Add(1)
	go s.coreLogLoop()
	s.wg.Add(1)
	go s.refreshLoop()

	s.publishStatus()
	s.appendLog(core.LogInfo, "daemon", "daemon control plane started", map[string]string{
		"app_version": s.config().AppVersion,
		"config":      s.config().ConfigPath,
	})
	if desired == storage.DesiredConnected {
		s.signal(signal{kind: signalReconnect})
	}
	return nil
}

// Run starts the service and blocks until ctx is canceled, then shuts down.
func (s *Service) Run(ctx context.Context) error {
	if err := s.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return s.Stop(context.Background())
}

// Stop performs an orderly shutdown: background work stops, production traffic
// is rejected and the core child is terminated and reaped. It is idempotent.
func (s *Service) Stop(ctx context.Context) error {
	var stopErr error
	s.stopOnce.Do(func() {
		stopErr = s.stop(ctx)
	})
	return stopErr
}

func (s *Service) stop(ctx context.Context) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	s.closing = true
	s.state = StateStopping
	cancel := s.runCancel
	s.mu.Unlock()

	s.invalidateSocks(core.ReasonCoreStopped, "daemon stopping; SOCKS path is not verified")
	s.publishStatus()
	if cancel != nil {
		cancel()
	}
	s.stopEndpointDiagnostics()
	s.sched.Stop()

	waitDone := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-ctx.Done():
	}
	// Rounds derive their context from runCtx, which is already canceled, so
	// waiting here is prompt and guarantees no round touches the core during
	// teardown.
	s.roundWG.Wait()

	// Fail closed and terminate the core with bounded detached contexts.
	cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), s.config().CoreOpTimeout)
	_ = s.sel.Invalidate(cleanupCtx)
	cancelCleanup()

	stopCtx, cancelStop := context.WithTimeout(context.Background(), s.config().CoreStopTimeout)
	coreErr := s.managedStop(stopCtx)
	cancelStop()

	s.hub.Close()
	s.logHub.Close()
	if coreErr != nil {
		return coreErr
	}
	return nil
}

// loop is the single serialized reconciliation goroutine. It processes user
// commands and background signals in arrival order. Each handler performs its
// I/O under a bounded context and never holds mu across I/O.
func (s *Service) loop() {
	defer s.wg.Done()
	runCtx := s.runCtx
	subTimer := s.clock.NewTimer(s.config().SubscriptionTick)
	defer subTimer.Stop()

	var retryC <-chan time.Time
	var retryTimer healthcheck.Timer

	for {
		select {
		case <-runCtx.Done():
			return
		case req := <-s.commands:
			// Commands are durable once accepted: the closure runs to completion
			// with its own bounded contexts even if the caller cancels. This
			// preserves desired-state linearization (explicit disconnect wins by
			// arrival order) and prevents a canceled RPC from skipping cleanup.
			req.run(runCtx)
			close(req.done)
		case sig := <-s.signals:
			s.handleSignal(runCtx, sig)
		case <-s.wakeCh:
			s.drainPending(runCtx)
		case result := <-s.observations:
			s.handleHealthObservation(runCtx, result)
		case res := <-s.roundResults:
			s.applyRound(runCtx, res)
		case <-subTimer.C():
			subTimer.Stop()
			s.handleSubscriptionTick(runCtx)
			subTimer = s.clock.NewTimer(s.config().SubscriptionTick)
		case <-retryC:
			retryC = nil
			s.setRetryAt(time.Time{})
			// Never retry while a round is active/pending: doing so would cancel
			// the very round the retry is trying to complete (livelock).
			if s.shouldRetry() {
				s.startRoundOrigin("", s.retryOrigin())
			}
		}
		// Arm a retry timer only when desired connectivity is enabled, a retry is
		// warranted, and no selection round is in flight.
		if retryC == nil && s.shouldRetry() {
			if retryTimer != nil {
				retryTimer.Stop()
			}
			delay := s.retryDelay()
			s.setRetryAt(s.clock.Now().Add(delay))
			retryTimer = s.clock.NewTimer(delay)
			retryC = retryTimer.C()
		} else if retryC == nil {
			s.setRetryAt(time.Time{})
		}
	}
}

func (s *Service) setRetryAt(at time.Time) {
	s.mu.Lock()
	s.retryAt = at
	s.mu.Unlock()
}

func (s *Service) handleSignal(ctx context.Context, sig signal) {
	switch sig.kind {
	case signalReconnect:
		s.startRound("")
	case signalMembershipChanged:
		s.handleMembershipChanged(ctx)
	case signalCoreLifecycle:
		s.handleCoreLifecycle(ctx, sig.event)
	case signalFault:
		s.handleFault(ctx, sig.fault)
	case signalTick:
		s.handleSubscriptionTick(ctx)
	}
}

// drainPending handles signals that could not be delivered on the bounded
// channel. Critical changes (faults, membership) are coalesced rather than lost.
func (s *Service) drainPending(ctx context.Context) {
	s.mu.Lock()
	fault := s.pendingFault
	membership := s.pendingMembership
	s.pendingFault = nil
	s.pendingMembership = false
	s.mu.Unlock()

	if fault != nil {
		s.handleFault(ctx, fault)
	}
	if membership {
		s.handleMembershipChanged(ctx)
	}
}

// submit enqueues a command and waits for it to complete or for shutdown. Once
// accepted, the command runs to completion even if ctx is canceled: state
// transitions must not be partially skipped by a canceled RPC.
func (s *Service) submit(ctx context.Context, run func(context.Context)) error {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return ErrNotRunning
	}
	if s.stopped {
		s.mu.Unlock()
		return ErrStopped
	}
	runCtx := s.runCtx
	s.mu.Unlock()

	req := &request{run: run, done: make(chan struct{})}
	select {
	case s.commands <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-runCtx.Done():
		return ErrStopped
	}
	select {
	case <-req.done:
		return nil
	case <-runCtx.Done():
		return ErrStopped
	}
}

// signal delivers a background trigger to the loop. The bounded channel is tried
// first; on overflow the signal is coalesced into a pending slot so a critical
// change (fault or membership) is never silently lost.
func (s *Service) signal(sig signal) {
	select {
	case s.signals <- sig:
		return
	default:
	}
	s.mu.Lock()
	switch sig.kind {
	case signalFault:
		s.pendingFault = sig.fault
	case signalMembershipChanged, signalReconnect:
		s.pendingMembership = true
	}
	s.mu.Unlock()
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// signalLifecycle delivers a lifecycle transition reliably. It is called from the
// dedicated lifecycle goroutine, so a blocking send is safe and guarantees exit/
// error events are not dropped.
func (s *Service) signalLifecycle(event core.LifecycleEvent) {
	sig := signal{kind: signalCoreLifecycle, event: event}
	select {
	case s.signals <- sig:
	case <-s.runCtx.Done():
	}
}

func (s *Service) shouldRetry() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.desired != storage.DesiredConnected || s.restartSuppressed {
		return false
	}
	// A retry must never cancel an in-flight or pending round.
	if s.roundActive || s.pendingRound {
		return false
	}
	switch s.state {
	case StateNoAvailableNodes, StateCoreError, StateFailover:
		return true
	}
	return false
}

func (s *Service) retryDelay() time.Duration {
	s.mu.Lock()
	attempt := s.retryAttempt
	s.mu.Unlock()
	delay := s.config().RetryInitial
	for i := 0; i < attempt && delay < s.config().RetryMax; i++ {
		delay *= 2
	}
	if delay > s.config().RetryMax {
		delay = s.config().RetryMax
	}
	return delay
}

func (s *Service) bumpRetry() {
	s.mu.Lock()
	s.retryAttempt++
	s.mu.Unlock()
}

func (s *Service) resetRetry() {
	s.mu.Lock()
	s.retryAttempt = 0
	s.mu.Unlock()
}

func randomSnapshotID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("snap-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
