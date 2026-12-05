package selector

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

type cooldownState struct {
	level int
	until time.Time
}

type probeOutcome struct {
	index      int
	node       node.Node
	probe      CandidateProbe
	err        error
	notStarted bool
	incomplete bool
}

type rankedCandidate struct {
	node      node.Node
	probe     CandidateProbe
	validPing bool
}

// Selector implements sticky-lowest-latency selection. Exactly one active node
// is retained until explicit reconnect/invalidation, failure threshold or
// removal from the eligible candidate set.
//
// Consistency model:
//   - Connect rounds are single-flight via roundLock.
//   - Every operation that mutates the production core or publishes/clears the
//     active node (Connect apply/publish/reject, ObserveConnectivity failover,
//     Invalidate) holds opsSem. This serializes Select/Selected/Verify/Reject
//     with publication and fail-closed cleanup.
//   - ObserveConnectivity calls are additionally serialized by observeMu so
//     failure counters are not lost to concurrent observers.
//   - The active generation is re-checked while holding the same state lock that
//     publishes it (publish), so an invalidated round cannot become active.
type Selector struct {
	cfg      Config
	core     core.Core
	prober   Prober
	verifier PathVerifier
	clock    Clock

	// roundLock is a context-aware single-flight gate for Connect.
	roundLock chan struct{}
	// opsSem serializes production-core mutations and publish/clear state.
	opsSem chan struct{}
	// observeMu serializes health observations so failure counters are coherent.
	observeMu sync.Mutex

	mu                  sync.Mutex
	active              node.ID
	activeGen           uint64
	activeSince         time.Time
	roundGen            uint64
	roundCancel         context.CancelFunc
	consecutiveFailures map[node.ID]int
	cooldowns           map[node.ID]cooldownState
}

// New constructs a selector. Core, prober and verifier are mandatory so that
// selection can always confirm and fail closed.
func New(cfg Config, deps Deps) (*Selector, error) {
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if deps.Core == nil {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "selector.New", nil, "core is required")
	}
	if deps.Prober == nil {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "selector.New", nil, "prober is required")
	}
	if deps.Verifier == nil {
		return nil, core.NewError(core.ErrorKindInvalidConfig, "selector.New", nil, "path verifier is required for fail-closed selection")
	}
	clock := deps.Clock
	if clock == nil {
		clock = RealClock{}
	}
	return &Selector{
		cfg:                 cfg,
		core:                deps.Core,
		prober:              deps.Prober,
		verifier:            deps.Verifier,
		clock:               clock,
		roundLock:           make(chan struct{}, 1),
		opsSem:              make(chan struct{}, 1),
		consecutiveFailures: make(map[node.ID]int),
		cooldowns:           make(map[node.ID]cooldownState),
	}, nil
}

// Active returns the confirmed active node.
func (s *Selector) Active() (node.ID, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active, s.active != ""
}

// ActiveGeneration returns the generation of the confirmed active selection.
func (s *Selector) ActiveGeneration() (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeGen, s.active != ""
}

// Cooldown reports an active recovery cooldown for a node.
func (s *Selector) Cooldown(id node.ID) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.cooldowns[id]
	if !ok || !state.until.After(s.clock.Now()) {
		return time.Time{}, false
	}
	return state.until, true
}

// Invalidate cancels any in-flight selection round, clears confirmation and
// fails production traffic closed using a bounded detached cleanup context.
// It serializes with Connect and ObserveConnectivity core mutations.
func (s *Selector) Invalidate(ctx context.Context) error {
	s.mu.Lock()
	s.roundGen++
	invalidatedGen := s.roundGen
	cancel := s.roundCancel
	s.clearActiveLocked()
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.RejectTimeout)
	defer cancelCleanup()

	// Block new Connect rounds and wait for the invalidated round to stop probing.
	if err := s.acquireRound(cleanupCtx); err != nil {
		// The old round is invalidated and cannot publish. Best-effort fail-closed
		// reject, serialized with any core operation still in flight.
		return s.rejectBounded(ctx)
	}
	defer s.releaseRound()

	opCtx, cancelOp := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.RejectTimeout)
	defer cancelOp()
	if err := s.acquireOps(opCtx); err != nil {
		return err
	}
	defer s.releaseOps()

	s.mu.Lock()
	if s.roundGen == invalidatedGen {
		s.roundCancel = nil
	}
	s.mu.Unlock()
	return s.core.Reject(opCtx)
}

// ObserveConnectivity updates active-node failure accounting. Status is
// authoritative; missing-timestamp, stale, in-progress and obsolete-generation
// results are ignored. Standby results never preempt the active node. Reaching
// the threshold performs failover while holding opsSem, and invalidates any
// in-flight Connect before rejecting production traffic.
func (s *Selector) ObserveConnectivity(ctx context.Context, id node.ID, result ConnectivityResult) (FailureDecision, error) {
	s.observeMu.Lock()
	defer s.observeMu.Unlock()

	now := s.clock.Now()
	s.mu.Lock()
	decision := FailureDecision{NodeID: id}
	if s.active == "" || id != s.active {
		decision.Ignored = true
		decision.IgnoreReason = "node is not active"
		s.mu.Unlock()
		return decision, nil
	}
	genAtCheck := s.activeGen
	decision.ConsecutiveFailures = s.consecutiveFailures[id]
	if result.At.IsZero() {
		decision.Ignored = true
		decision.IgnoreReason = "missing observation timestamp"
		s.mu.Unlock()
		return decision, nil
	}
	if result.Generation != 0 && result.Generation != genAtCheck {
		decision.Ignored = true
		decision.IgnoreReason = "obsolete selection generation"
		s.mu.Unlock()
		return decision, nil
	}
	if result.InProgress {
		decision.Ignored = true
		decision.IgnoreReason = "in-progress check must not overwrite completed health"
		s.mu.Unlock()
		return decision, nil
	}
	if result.At.After(now) {
		decision.Ignored = true
		decision.IgnoreReason = "future timestamp"
		s.mu.Unlock()
		return decision, nil
	}
	if result.At.Before(s.activeSince) {
		decision.Ignored = true
		decision.IgnoreReason = "result predates active selection"
		s.mu.Unlock()
		return decision, nil
	}
	if now.Sub(result.At) > s.cfg.MaxResultAge {
		decision.Ignored = true
		decision.IgnoreReason = "stale result"
		s.mu.Unlock()
		return decision, nil
	}

	success, ignored := classifyConnectivity(result)
	if ignored {
		decision.Ignored = true
		decision.IgnoreReason = "non-terminal health status " + string(result.Status)
		s.mu.Unlock()
		return decision, nil
	}
	if success {
		s.consecutiveFailures[id] = 0
		decision.ConsecutiveFailures = 0
		s.mu.Unlock()
		return decision, nil
	}

	s.consecutiveFailures[id]++
	decision.ConsecutiveFailures = s.consecutiveFailures[id]
	if decision.ConsecutiveFailures < s.cfg.FailureThreshold {
		s.mu.Unlock()
		return decision, nil
	}
	s.mu.Unlock()

	// The threshold path mutates production routing. Serialize it with Connect
	// publication and every other core mutation. The wait is bounded so a stuck
	// core operation cannot block health observation indefinitely.
	opsCtx, cancelOps := context.WithTimeout(ctx, s.cfg.RejectTimeout)
	defer cancelOps()
	if err := s.acquireOps(opsCtx); err != nil {
		return decision, err
	}
	defer s.releaseOps()

	s.mu.Lock()
	if s.active != id || s.activeGen != genAtCheck {
		decision.Ignored = true
		decision.IgnoreReason = "selection changed before failover"
		decision.ConsecutiveFailures = s.consecutiveFailures[id]
		if s.active != id {
			s.consecutiveFailures[id] = 0
			decision.ConsecutiveFailures = 0
		}
		s.mu.Unlock()
		return decision, nil
	}
	s.roundGen++
	cancel := s.roundCancel
	s.clearActiveLocked()
	s.consecutiveFailures[id] = 0
	s.cooldownLocked(id, now)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}

	if err := s.rejectWhileHeld(ctx); err != nil {
		return decision, err
	}
	decision.Failover = true
	decision.FailClosed = true
	return decision, nil
}

// Connect runs a selection round bounded end-to-end by Config.SelectionTimeout:
// probe, select, confirmation, production-path verification and publication.
// Production is rejected before probing. Concurrent calls are serialized; a
// newer Invalidate or Observe failover invalidates the round.
func (s *Selector) Connect(ctx context.Context, candidates []node.Node) (Outcome, error) {
	if err := ctx.Err(); err != nil {
		return Outcome{FailClosed: false}, contextError("selector.Connect", err)
	}
	if err := s.acquireRound(ctx); err != nil {
		return Outcome{FailClosed: false}, err
	}
	defer s.releaseRound()

	roundCtx, cancelRound := context.WithTimeout(ctx, s.cfg.SelectionTimeout)
	defer cancelRound()

	s.mu.Lock()
	s.roundGen++
	gen := s.roundGen
	s.roundCancel = cancelRound
	s.clearActiveLocked()
	s.mu.Unlock()

	outcome := Outcome{State: OutcomeNoAvailableNodes, FailClosed: true, Generation: gen}
	defer func() {
		s.mu.Lock()
		if s.roundGen == gen {
			s.roundCancel = nil
		}
		s.mu.Unlock()
	}()

	if err := s.rejectBounded(roundCtx); err != nil {
		outcome.FailClosed = false
		outcome.Incomplete = roundCtx.Err() != nil
		outcome.DeadlineExceeded = errors.Is(roundCtx.Err(), context.DeadlineExceeded)
		return outcome, err
	}
	if err := roundCtx.Err(); err != nil {
		outcome.Incomplete = true
		outcome.DeadlineExceeded = errors.Is(err, context.DeadlineExceeded)
		return outcome, s.roundError(ctx, roundCtx, "selector.Connect")
	}

	now := s.clock.Now()
	eligible := make([]node.Node, 0, len(candidates))
	attempts := make([]Attempt, 0)
	for _, n := range candidates {
		if !n.Enabled {
			attempts = append(attempts, Attempt{NodeID: n.ID, Stage: AttemptProbe, Reason: "node disabled"})
			continue
		}
		if result := s.core.Supports(n); !result.Supported {
			reason := result.Reason
			if reason == "" {
				reason = "incompatible with core"
			}
			attempts = append(attempts, Attempt{NodeID: n.ID, Stage: AttemptProbe, Reason: reason})
			continue
		}
		if s.isCoolingDown(n.ID, now) {
			attempts = append(attempts, Attempt{NodeID: n.ID, Stage: AttemptSkipped, Reason: "recovery cooldown"})
			continue
		}
		eligible = append(eligible, n)
	}
	if len(eligible) == 0 {
		outcome.Attempts = attempts
		return outcome, nil
	}

	probes, incomplete, err := s.probeRound(roundCtx, eligible)
	outcome.Incomplete = incomplete
	if err != nil {
		outcome.Attempts = attempts
		if !s.roundCurrent(gen) {
			_ = s.rejectBounded(roundCtx)
			return outcome, contextError("selector.Connect", context.Canceled)
		}
		outcome.DeadlineExceeded = errors.Is(roundCtx.Err(), context.DeadlineExceeded)
		return outcome, s.roundError(ctx, roundCtx, "selector.Connect")
	}
	if !s.roundCurrent(gen) {
		outcome.Attempts = attempts
		_ = s.rejectBounded(roundCtx)
		return outcome, contextError("selector.Connect", context.Canceled)
	}

	candidatesWithFreshProbes := make([]probeOutcome, 0, len(probes))
	skippedReasons := make(map[node.ID]string)
	faultReasons := make(map[node.ID]string)
	nodeFailures := make([]node.ID, 0)
	var backendFault error
	var canceledFault error
	for _, probe := range probes {
		if probe.incomplete {
			reason := "selection round deadline reached before probe completed"
			if probe.notStarted {
				reason = "not probed before selection round deadline"
			}
			skippedReasons[probe.node.ID] = reason
			continue
		}
		if probe.err != nil {
			switch ClassifyProbeError(probe.err) {
			case ProbeFailureNode:
				nodeFailures = append(nodeFailures, probe.node.ID)
				faultReasons[probe.node.ID] = probe.err.Error()
			case ProbeFailureCanceled:
				if canceledFault == nil {
					canceledFault = probe.err
				}
				faultReasons[probe.node.ID] = probe.err.Error()
			default: // ProbeFailureBackend
				if backendFault == nil {
					backendFault = probe.err
				}
				faultReasons[probe.node.ID] = probe.err.Error()
			}
			continue
		}
		switch probe.probe.Connectivity {
		case HealthHealthy, HealthDegraded:
			candidatesWithFreshProbes = append(candidatesWithFreshProbes, probe)
		default:
			reason := probe.probe.Failure
			if reason == "" {
				reason = "probe unhealthy"
			}
			nodeFailures = append(nodeFailures, probe.node.ID)
			faultReasons[probe.node.ID] = reason
		}
	}

	// A backend or cancellation fault invalidates the whole round: no candidate
	// is selected and no candidate is cooled down. This prevents a control-plane
	// fault from masquerading as ordinary "all nodes down".
	if backendFault != nil || canceledFault != nil {
		abortedReason := "selection round aborted by backend fault"
		if backendFault == nil {
			abortedReason = "selection round aborted by cancellation or deadline"
		}
		for _, probe := range probes {
			if reason, ok := skippedReasons[probe.node.ID]; ok {
				// Incomplete is reserved for skipped/deadline entries.
				attempts = append(attempts, Attempt{
					NodeID: probe.node.ID, Stage: AttemptSkipped, Reason: reason, Incomplete: true,
				})
				continue
			}
			if reason, ok := faultReasons[probe.node.ID]; ok {
				// A completed probe result (for example a remote unhealthy node)
				// is not itself incomplete just because another candidate faulted.
				attempts = append(attempts, Attempt{
					NodeID: probe.node.ID, Stage: AttemptProbe, Reason: reason,
				})
				continue
			}
			attempts = append(attempts, Attempt{
				NodeID: probe.node.ID, Stage: AttemptAborted, Reason: abortedReason,
			})
		}
		outcome.Attempts = attempts
		outcome.FailClosed = true
		_ = s.rejectBounded(roundCtx)
		if backendFault != nil {
			outcome.State = OutcomeBackendFault
			return outcome, fmt.Errorf("selector.Connect: probe backend fault: %w", backendFault)
		}
		// Preserve the actual canceled/deadline cause so callers can distinguish
		// a per-probe deadline from explicit cancellation.
		cause := canceledFault
		if cause == nil {
			cause = roundCtx.Err()
		}
		outcome.Incomplete = true
		outcome.DeadlineExceeded = errors.Is(cause, context.DeadlineExceeded) ||
			errors.Is(roundCtx.Err(), context.DeadlineExceeded)
		return outcome, contextError("selector.Connect", cause)
	}

	for _, probe := range probes {
		if reason, ok := skippedReasons[probe.node.ID]; ok {
			attempts = append(attempts, Attempt{
				NodeID: probe.node.ID, Stage: AttemptSkipped, Reason: reason, Incomplete: true,
			})
			continue
		}
		if reason, ok := faultReasons[probe.node.ID]; ok {
			attempts = append(attempts, Attempt{NodeID: probe.node.ID, Stage: AttemptProbe, Reason: reason})
		}
	}
	for _, id := range nodeFailures {
		s.cooldown(id)
	}
	outcome.Attempts = attempts

	if len(candidatesWithFreshProbes) == 0 {
		if incomplete && errors.Is(roundCtx.Err(), context.DeadlineExceeded) {
			outcome.DeadlineExceeded = true
			return outcome, contextError("selector.Connect", context.DeadlineExceeded)
		}
		return outcome, nil
	}
	if incomplete && roundCtx.Err() != nil {
		// The overall budget is exhausted; applying/verifying would exceed the
		// documented round deadline.
		outcome.Incomplete = true
		outcome.DeadlineExceeded = errors.Is(roundCtx.Err(), context.DeadlineExceeded)
		return outcome, s.roundError(ctx, roundCtx, "selector.Connect")
	}

	ranked := s.rank(candidatesWithFreshProbes, s.clock.Now())
	for _, candidate := range ranked {
		if err := ctx.Err(); err != nil {
			return outcome, contextError("selector.Connect", err)
		}
		if err := s.acquireOps(roundCtx); err != nil {
			outcome.Incomplete = true
			outcome.DeadlineExceeded = errors.Is(roundCtx.Err(), context.DeadlineExceeded)
			_ = s.rejectBounded(roundCtx)
			return outcome, s.roundError(ctx, roundCtx, "selector.Connect")
		}
		stale := !s.roundCurrent(gen)
		if stale || roundCtx.Err() != nil {
			_ = s.rejectWhileHeld(roundCtx)
			s.releaseOps()
			outcome.Incomplete = true
			outcome.DeadlineExceeded = errors.Is(roundCtx.Err(), context.DeadlineExceeded)
			return outcome, s.roundError(ctx, roundCtx, "selector.Connect")
		}

		stage := AttemptSelect
		err := s.core.Select(roundCtx, candidate.node.ID)
		var selection core.Selection
		if err == nil {
			stage = AttemptConfirm
			selection, err = s.core.Selected(roundCtx)
			if err == nil && selection.NodeID != candidate.node.ID {
				err = core.NewError(core.ErrorKindUnavailable, "selector.Connect", nil,
					fmt.Sprintf("confirmation mismatch: selected %q, requested %q", selection.NodeID, candidate.node.ID))
			}
		}
		if err == nil {
			stage = AttemptVerify
			err = s.verifier.Verify(roundCtx, selection)
		}

		if err == nil {
			if !s.publish(gen, candidate.node.ID) {
				_ = s.rejectWhileHeld(roundCtx)
				s.releaseOps()
				outcome.Incomplete = true
				outcome.DeadlineExceeded = errors.Is(roundCtx.Err(), context.DeadlineExceeded)
				return outcome, s.roundError(ctx, roundCtx, "selector.Connect")
			}
			s.releaseOps()
			outcome.State = OutcomeConnected
			outcome.NodeID = candidate.node.ID
			outcome.FailClosed = false
			outcome.Incomplete = incomplete
			outcome.DeadlineExceeded = false
			outcome.Attempts = append(outcome.Attempts, Attempt{
				NodeID: candidate.node.ID, Stage: AttemptSuccess, FailClosed: false,
			})
			return outcome, nil
		}

		canceled := roundCtx.Err() != nil || core.IsCanceled(err)
		rejectErr := s.rejectWhileHeld(roundCtx)
		s.releaseOps()
		attempt := Attempt{NodeID: candidate.node.ID, Stage: stage, Reason: err.Error()}
		if rejectErr != nil {
			attempt.FailClosed = false
			outcome.Attempts = append(outcome.Attempts, attempt)
			outcome.FailClosed = false
			return outcome, rejectErr
		}
		attempt.FailClosed = true
		outcome.Attempts = append(outcome.Attempts, attempt)
		outcome.FailClosed = true
		if canceled {
			outcome.Incomplete = true
			outcome.DeadlineExceeded = errors.Is(roundCtx.Err(), context.DeadlineExceeded)
			return outcome, s.roundError(ctx, roundCtx, "selector.Connect")
		}
		s.cooldown(candidate.node.ID)
	}
	return outcome, nil
}

// publish atomically confirms the round generation and records the active node.
// It must be called while holding opsSem.
func (s *Selector) publish(gen uint64, id node.ID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.roundGen != gen {
		return false
	}
	s.active = id
	s.activeGen = gen
	s.activeSince = s.clock.Now()
	s.consecutiveFailures[id] = 0
	delete(s.cooldowns, id)
	return true
}

func (s *Selector) acquireRound(ctx context.Context) error {
	select {
	case s.roundLock <- struct{}{}:
		return nil
	case <-ctx.Done():
		return contextError("selector.Connect", ctx.Err())
	}
}

func (s *Selector) releaseRound() {
	<-s.roundLock
}

func (s *Selector) acquireOps(ctx context.Context) error {
	select {
	case s.opsSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return contextError("selector.coreOp", ctx.Err())
	}
}

func (s *Selector) releaseOps() {
	<-s.opsSem
}

func (s *Selector) roundCurrent(gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.roundGen == gen
}

func (s *Selector) clearActiveLocked() {
	s.active = ""
	s.activeGen = 0
	s.activeSince = time.Time{}
}

func (s *Selector) rejectBounded(ctx context.Context) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.RejectTimeout)
	defer cancel()
	if err := s.acquireOps(cleanupCtx); err != nil {
		return err
	}
	defer s.releaseOps()
	return s.core.Reject(cleanupCtx)
}

// rejectWhileHeld is fail-closed cleanup while the caller already holds opsSem.
func (s *Selector) rejectWhileHeld(ctx context.Context) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.RejectTimeout)
	defer cancel()
	return s.core.Reject(cleanupCtx)
}

func (s *Selector) roundError(callerCtx, roundCtx context.Context, op string) error {
	if err := callerCtx.Err(); err != nil {
		return contextError(op, err)
	}
	if err := roundCtx.Err(); err != nil {
		return contextError(op, err)
	}
	return contextError(op, context.Canceled)
}

func (s *Selector) isCoolingDown(id node.ID, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.cooldowns[id]
	return ok && state.until.After(now)
}

func (s *Selector) cooldown(id node.ID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cooldownLocked(id, s.clock.Now())
}

func (s *Selector) cooldownLocked(id node.ID, now time.Time) {
	state := s.cooldowns[id]
	state.level++
	duration := s.cfg.CooldownInitial
	for i := 1; i < state.level && duration < s.cfg.CooldownMaximum; i++ {
		if duration > s.cfg.CooldownMaximum/2 {
			duration = s.cfg.CooldownMaximum
			break
		}
		duration *= 2
	}
	if duration > s.cfg.CooldownMaximum {
		duration = s.cfg.CooldownMaximum
	}
	state.until = now.Add(duration)
	s.cooldowns[id] = state
}

// probeRound runs a bounded worker pool under the caller's overall round
// context. Candidates that never start, or whose probe does not finish before
// the round deadline, are marked incomplete and are never cooled down. Caller
// cancellation returns an error; deadline exhaustion returns incomplete=true.
func (s *Selector) probeRound(roundCtx context.Context, candidates []node.Node) ([]probeOutcome, bool, error) {
	outcomes := make([]probeOutcome, len(candidates))
	got := make([]bool, len(candidates))
	started := make([]atomic.Bool, len(candidates))
	for i, candidate := range candidates {
		outcomes[i] = probeOutcome{index: i, node: candidate}
	}

	jobs := make(chan int)
	results := make(chan probeOutcome, len(candidates))
	workers := s.cfg.ProbeConcurrency
	if workers > len(candidates) {
		workers = len(candidates)
	}
	for w := 0; w < workers; w++ {
		go func() {
			for {
				select {
				case i, ok := <-jobs:
					if !ok {
						return
					}
					started[i].Store(true)
					probe, err := s.prober.ProbeCandidate(roundCtx, candidates[i])
					results <- probeOutcome{index: i, node: candidates[i], probe: probe, err: err}
				case <-roundCtx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for i := range candidates {
			select {
			case jobs <- i:
			case <-roundCtx.Done():
				return
			}
		}
	}()

	received := 0
	incomplete := false
collect:
	for received < len(candidates) {
		select {
		case outcome := <-results:
			if !got[outcome.index] {
				if outcome.err != nil && roundCtx.Err() != nil && errors.Is(outcome.err, context.DeadlineExceeded) {
					outcome.incomplete = true
				}
				got[outcome.index] = true
				outcomes[outcome.index] = outcome
				received++
			}
		case <-roundCtx.Done():
			incomplete = true
			break collect
		}
	}

	if incomplete {
		for {
			select {
			case outcome := <-results:
				if !got[outcome.index] {
					if outcome.err != nil && roundCtx.Err() != nil && errors.Is(outcome.err, context.DeadlineExceeded) {
						outcome.incomplete = true
					}
					got[outcome.index] = true
					outcomes[outcome.index] = outcome
					received++
				}
			default:
				goto drained
			}
		}
	}

drained:
	if incomplete {
		for i := range outcomes {
			if !got[i] {
				outcomes[i].incomplete = true
				outcomes[i].notStarted = !started[i].Load()
				outcomes[i].err = roundCtx.Err()
			}
		}
	}
	if err := roundCtx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return outcomes, true, nil
		}
		return outcomes, true, contextError("selector.probeRound", err)
	}
	return outcomes, incomplete, nil
}

func (s *Selector) rank(probes []probeOutcome, now time.Time) []rankedCandidate {
	target := s.comparisonTarget(probes, now)
	ranked := make([]rankedCandidate, 0, len(probes))
	for _, outcome := range probes {
		ranked = append(ranked, rankedCandidate{
			node:      outcome.node,
			probe:     outcome.probe,
			validPing: usablePing(outcome.probe.Ping, target, now, s.cfg.MaxResultAge),
		})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		left, right := ranked[i], ranked[j]
		if left.validPing != right.validPing {
			return left.validPing
		}
		leftHealth := healthRank(left.probe.Connectivity)
		rightHealth := healthRank(right.probe.Connectivity)
		if leftHealth != rightHealth {
			return leftHealth < rightHealth
		}
		if left.validPing && left.probe.Ping.Latency != right.probe.Ping.Latency {
			return left.probe.Ping.Latency < right.probe.Ping.Latency
		}
		return left.node.ID < right.node.ID
	})
	return ranked
}

func (s *Selector) comparisonTarget(probes []probeOutcome, now time.Time) string {
	for _, target := range s.cfg.PingTargets {
		for _, outcome := range probes {
			if usablePing(outcome.probe.Ping, target, now, s.cfg.MaxResultAge) {
				return target
			}
		}
	}
	return ""
}

func usablePing(ping PingSample, target string, now time.Time, maxAge time.Duration) bool {
	if !ping.Valid || target == "" || ping.Target != target || ping.MeasuredAt.IsZero() {
		return false
	}
	if ping.Latency <= 0 {
		return false
	}
	age := now.Sub(ping.MeasuredAt)
	return age >= 0 && age <= maxAge
}

func healthRank(status HealthStatus) int {
	switch status {
	case HealthHealthy:
		return 0
	case HealthDegraded:
		return 1
	default:
		return 2
	}
}

// classifyConnectivity treats Status as authoritative. An empty status keeps
// backward compatibility with callers that only populate the success booleans.
func classifyConnectivity(result ConnectivityResult) (success bool, ignored bool) {
	switch result.Status {
	case HealthHealthy, HealthDegraded:
		return true, false
	case HealthUnhealthy:
		return false, false
	case HealthUnknown, HealthIncompatible, HealthDisabled:
		return false, true
	case "":
		return result.PrimaryOK || result.FallbackOK, false
	default:
		return false, true
	}
}

func contextError(op string, err error) error {
	kind := core.ErrorKindCanceled
	if errors.Is(err, context.DeadlineExceeded) {
		kind = core.ErrorKindTimeout
	}
	return core.NewError(kind, op, err, "")
}
