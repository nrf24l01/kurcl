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
// Connect and Invalidate are serialized. ObserveConnectivity may run concurrently
// but uses the active generation and freshness metadata to discard obsolete or
// in-progress results.
type Selector struct {
	cfg      Config
	core     core.Core
	prober   Prober
	verifier PathVerifier
	clock    Clock

	// roundLock is a context-aware single-flight gate for Connect. It is a
	// buffered channel so waiting callers can honor cancellation.
	roundLock chan struct{}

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
func (s *Selector) Invalidate(ctx context.Context) error {
	s.mu.Lock()
	s.roundGen++
	cancel := s.roundCancel
	s.clearActiveLocked()
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	// Wait briefly for an in-flight Connect to observe cancellation and exit.
	waitCtx, cancelWait := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.RejectTimeout)
	defer cancelWait()
	if err := s.acquireRound(waitCtx); err == nil {
		defer s.releaseRound()
		s.mu.Lock()
		s.roundCancel = nil
		s.mu.Unlock()
	}
	// Even if the round did not exit in time, Connect re-checks its generation
	// before publishing and rejects fail-closed on the way out.
	return s.rejectBounded(ctx)
}

// ObserveConnectivity updates active-node failure accounting. Status is
// authoritative; stale, in-progress and obsolete-generation results are ignored.
// Standby results never preempt the active node. Reaching the threshold rejects
// traffic and clears confirmation; the caller must run a new Connect round.
func (s *Selector) ObserveConnectivity(ctx context.Context, id node.ID, result ConnectivityResult) (FailureDecision, error) {
	now := s.clock.Now()
	s.mu.Lock()
	decision := FailureDecision{NodeID: id}
	if s.active == "" || id != s.active {
		decision.Ignored = true
		decision.IgnoreReason = "node is not active"
		s.mu.Unlock()
		return decision, nil
	}
	decision.ConsecutiveFailures = s.consecutiveFailures[id]
	if result.Generation != 0 && result.Generation != s.activeGen {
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
	if !result.At.IsZero() {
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
	s.clearActiveLocked()
	s.consecutiveFailures[id] = 0
	s.cooldownLocked(id, now)
	s.mu.Unlock()

	decision.Failover = true
	if err := s.rejectBounded(ctx); err != nil {
		return decision, err
	}
	decision.FailClosed = true
	return decision, nil
}

// Connect runs a bounded fresh selection round, confirms the winner through the
// core and verifies the production path. Production is rejected before probing.
// Concurrent calls are serialized; a newer Invalidate cancels the round and
// prevents an obsolete result from being published.
func (s *Selector) Connect(ctx context.Context, candidates []node.Node) (Outcome, error) {
	if err := ctx.Err(); err != nil {
		return Outcome{FailClosed: false}, contextError("selector.Connect", err)
	}
	if err := s.acquireRound(ctx); err != nil {
		return Outcome{FailClosed: false}, err
	}
	defer s.releaseRound()

	s.mu.Lock()
	s.roundGen++
	gen := s.roundGen
	roundCtx, cancelRound := context.WithCancel(ctx)
	s.roundCancel = cancelRound
	s.clearActiveLocked()
	s.mu.Unlock()

	outcome := Outcome{State: OutcomeNoAvailableNodes, FailClosed: true, Generation: gen}
	defer func() {
		cancelRound()
		s.mu.Lock()
		if s.roundGen == gen {
			s.roundCancel = nil
		}
		s.mu.Unlock()
	}()

	if err := s.rejectBounded(ctx); err != nil {
		outcome.FailClosed = false
		return outcome, err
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
	outcome.DeadlineExceeded = incomplete
	if err != nil {
		outcome.Attempts = attempts
		if ctx.Err() != nil {
			return outcome, contextError("selector.Connect", ctx.Err())
		}
		if !s.roundCurrent(gen) {
			return outcome, contextError("selector.Connect", context.Canceled)
		}
		return outcome, err
	}
	if err := ctx.Err(); err != nil {
		outcome.Attempts = attempts
		return outcome, contextError("selector.Connect", err)
	}
	if !s.roundCurrent(gen) {
		outcome.Attempts = attempts
		return outcome, contextError("selector.Connect", context.Canceled)
	}

	candidatesWithFreshProbes := make([]probeOutcome, 0, len(probes))
	for _, outcome := range probes {
		if outcome.incomplete {
			reason := "selection round deadline reached before probe completed"
			if outcome.notStarted {
				reason = "not probed before selection round deadline"
			}
			attempts = append(attempts, Attempt{
				NodeID: outcome.node.ID, Stage: AttemptSkipped, Reason: reason, Incomplete: true,
			})
			continue
		}
		if outcome.err != nil {
			attempts = append(attempts, Attempt{NodeID: outcome.node.ID, Stage: AttemptProbe, Reason: outcome.err.Error()})
			s.cooldown(outcome.node.ID)
			continue
		}
		switch outcome.probe.Connectivity {
		case HealthHealthy, HealthDegraded:
			candidatesWithFreshProbes = append(candidatesWithFreshProbes, outcome)
		default:
			reason := outcome.probe.Failure
			if reason == "" {
				reason = "probe unhealthy"
			}
			attempts = append(attempts, Attempt{NodeID: outcome.node.ID, Stage: AttemptProbe, Reason: reason})
			s.cooldown(outcome.node.ID)
		}
	}
	if len(candidatesWithFreshProbes) == 0 {
		outcome.Attempts = attempts
		return outcome, nil
	}

	ranked := s.rank(candidatesWithFreshProbes, s.clock.Now())
	outcome.Attempts = attempts
	for _, candidate := range ranked {
		if err := ctx.Err(); err != nil {
			return outcome, contextError("selector.Connect", err)
		}
		if !s.roundCurrent(gen) {
			_ = s.rejectBounded(ctx)
			return outcome, contextError("selector.Connect", context.Canceled)
		}
		if err := s.core.Select(ctx, candidate.node.ID); err != nil {
			if rejectErr := s.failAttempt(ctx, &outcome, candidate.node.ID, AttemptSelect, err.Error()); rejectErr != nil {
				return outcome, rejectErr
			}
			if err := ctx.Err(); err != nil {
				return outcome, contextError("selector.Connect", err)
			}
			continue
		}
		if !s.roundCurrent(gen) {
			_ = s.rejectBounded(ctx)
			return outcome, contextError("selector.Connect", context.Canceled)
		}
		selection, err := s.core.Selected(ctx)
		if err == nil && selection.NodeID != candidate.node.ID {
			err = core.NewError(core.ErrorKindUnavailable, "selector.Connect", nil,
				fmt.Sprintf("confirmation mismatch: selected %q, requested %q", selection.NodeID, candidate.node.ID))
		}
		if err != nil {
			if rejectErr := s.failAttempt(ctx, &outcome, candidate.node.ID, AttemptConfirm, err.Error()); rejectErr != nil {
				return outcome, rejectErr
			}
			if err := ctx.Err(); err != nil {
				return outcome, contextError("selector.Connect", err)
			}
			continue
		}
		if err := s.verifier.Verify(ctx, selection); err != nil {
			if rejectErr := s.failAttempt(ctx, &outcome, candidate.node.ID, AttemptVerify, err.Error()); rejectErr != nil {
				return outcome, rejectErr
			}
			if err := ctx.Err(); err != nil {
				return outcome, contextError("selector.Connect", err)
			}
			continue
		}
		if !s.roundCurrent(gen) {
			_ = s.rejectBounded(ctx)
			return outcome, contextError("selector.Connect", context.Canceled)
		}

		s.mu.Lock()
		s.active = candidate.node.ID
		s.activeGen = gen
		s.activeSince = s.clock.Now()
		s.consecutiveFailures[candidate.node.ID] = 0
		delete(s.cooldowns, candidate.node.ID)
		s.mu.Unlock()
		outcome.State = OutcomeConnected
		outcome.NodeID = candidate.node.ID
		outcome.FailClosed = false
		outcome.Attempts = append(outcome.Attempts, Attempt{
			NodeID: candidate.node.ID, Stage: AttemptSuccess, FailClosed: false,
		})
		return outcome, nil
	}
	return outcome, nil
}

func (s *Selector) failAttempt(ctx context.Context, outcome *Outcome, id node.ID, stage AttemptStage, reason string) error {
	attempt := Attempt{NodeID: id, Stage: stage, Reason: reason}
	s.mu.Lock()
	s.clearActiveLocked()
	s.mu.Unlock()
	if err := s.rejectBounded(ctx); err != nil {
		attempt.FailClosed = false
		outcome.Attempts = append(outcome.Attempts, attempt)
		outcome.FailClosed = false
		return err
	}
	attempt.FailClosed = true
	outcome.Attempts = append(outcome.Attempts, attempt)
	outcome.FailClosed = true
	s.cooldown(id)
	return nil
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
	base := context.WithoutCancel(ctx)
	cleanupCtx, cancel := context.WithTimeout(base, s.cfg.RejectTimeout)
	defer cancel()
	return s.core.Reject(cleanupCtx)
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

// probeRound runs a bounded worker pool. Candidates that never start, or whose
// probe does not finish before the round deadline, are marked incomplete and are
// never cooled down. A parent cancellation returns an error so the caller can
// distinguish an aborted round from a real probe failure.
func (s *Selector) probeRound(ctx context.Context, candidates []node.Node) ([]probeOutcome, bool, error) {
	roundCtx, cancel := context.WithTimeout(ctx, s.cfg.SelectionTimeout)
	defer cancel()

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
					if outcome.err != nil && errors.Is(outcome.err, context.DeadlineExceeded) {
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
	if ctx.Err() != nil {
		return nil, incomplete, contextError("selector.probeRound", ctx.Err())
	}
	if incomplete {
		for i := range outcomes {
			if !got[i] {
				outcomes[i].incomplete = true
				outcomes[i].notStarted = !started[i].Load()
				outcomes[i].err = roundCtx.Err()
			}
		}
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
