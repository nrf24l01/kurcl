package selector

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

type cooldownState struct {
	level int
	until time.Time
}

type probeOutcome struct {
	node  node.Node
	probe CandidateProbe
	err   error
}

type rankedCandidate struct {
	node      node.Node
	probe     CandidateProbe
	validPing bool
}

// Selector implements sticky-lowest-latency selection. Exactly one active node
// is retained until explicit reconnect/invalidation, failure threshold or
// removal from the eligible candidate set.
type Selector struct {
	cfg      Config
	core     core.Core
	prober   Prober
	verifier PathVerifier
	clock    Clock

	mu                  sync.Mutex
	active              node.ID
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

// Invalidate clears confirmation and fails production traffic closed.
func (s *Selector) Invalidate(ctx context.Context) error {
	s.mu.Lock()
	s.active = ""
	s.mu.Unlock()
	return s.core.Reject(ctx)
}

// ObserveConnectivity updates active-node failure accounting. Standby results
// never preempt the active node. Reaching the threshold rejects traffic and
// clears confirmation; the caller must run a new Connect round.
func (s *Selector) ObserveConnectivity(ctx context.Context, id node.ID, result ConnectivityResult) (FailureDecision, error) {
	s.mu.Lock()
	decision := FailureDecision{NodeID: id}
	if s.active == "" || id != s.active {
		s.mu.Unlock()
		return decision, nil
	}
	if result.PrimaryOK || result.FallbackOK {
		s.consecutiveFailures[id] = 0
		s.mu.Unlock()
		return decision, nil
	}
	s.consecutiveFailures[id]++
	decision.ConsecutiveFailures = s.consecutiveFailures[id]
	if decision.ConsecutiveFailures < s.cfg.FailureThreshold {
		s.mu.Unlock()
		return decision, nil
	}
	s.active = ""
	s.consecutiveFailures[id] = 0
	s.cooldownLocked(id, s.clock.Now())
	s.mu.Unlock()

	decision.Failover = true
	if err := s.core.Reject(ctx); err != nil {
		return decision, err
	}
	decision.FailClosed = true
	return decision, nil
}

// Connect runs a bounded fresh selection round, confirms the winner through the
// core and verifies the production path. Production is rejected before probing.
func (s *Selector) Connect(ctx context.Context, candidates []node.Node) (Outcome, error) {
	if err := ctx.Err(); err != nil {
		return Outcome{FailClosed: false}, contextError("selector.Connect", err)
	}
	if err := s.core.Reject(ctx); err != nil {
		return Outcome{FailClosed: false}, err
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
			continue
		}
		eligible = append(eligible, n)
	}
	if len(eligible) == 0 {
		return Outcome{State: OutcomeNoAvailableNodes, Attempts: attempts, FailClosed: true}, nil
	}

	probes, err := s.probeRound(ctx, eligible)
	if err != nil {
		return Outcome{State: OutcomeNoAvailableNodes, Attempts: attempts, FailClosed: true}, err
	}

	candidatesWithFreshProbes := make([]probeOutcome, 0, len(probes))
	for _, outcome := range probes {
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
		return Outcome{State: OutcomeNoAvailableNodes, Attempts: attempts, FailClosed: true}, nil
	}

	ranked := s.rank(candidatesWithFreshProbes, now)
	outcome := Outcome{State: OutcomeNoAvailableNodes, Attempts: attempts, FailClosed: true}
	for _, candidate := range ranked {
		if err := ctx.Err(); err != nil {
			return outcome, contextError("selector.Connect", err)
		}
		if err := s.core.Select(ctx, candidate.node.ID); err != nil {
			if rejectErr := s.failAttempt(ctx, &outcome, candidate.node.ID, AttemptSelect, err.Error()); rejectErr != nil {
				return outcome, rejectErr
			}
			continue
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
			continue
		}
		if err := s.verifier.Verify(ctx, selection); err != nil {
			if rejectErr := s.failAttempt(ctx, &outcome, candidate.node.ID, AttemptVerify, err.Error()); rejectErr != nil {
				return outcome, rejectErr
			}
			continue
		}

		s.mu.Lock()
		s.active = candidate.node.ID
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
	if err := s.core.Reject(ctx); err != nil {
		attempt.FailClosed = false
		outcome.Attempts = append(outcome.Attempts, attempt)
		outcome.FailClosed = false
		return err
	}
	attempt.FailClosed = true
	outcome.Attempts = append(outcome.Attempts, attempt)
	s.cooldown(id)
	return nil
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

func (s *Selector) probeRound(ctx context.Context, candidates []node.Node) ([]probeOutcome, error) {
	roundCtx, cancel := context.WithTimeout(ctx, s.cfg.SelectionTimeout)
	defer cancel()

	results := make(chan probeOutcome, len(candidates))
	sem := make(chan struct{}, s.cfg.ProbeConcurrency)
	for _, candidate := range candidates {
		candidate := candidate
		go func() {
			select {
			case sem <- struct{}{}:
			case <-roundCtx.Done():
				results <- probeOutcome{node: candidate, err: roundCtx.Err()}
				return
			}
			defer func() { <-sem }()
			probe, err := s.prober.ProbeCandidate(roundCtx, candidate)
			results <- probeOutcome{node: candidate, probe: probe, err: err}
		}()
	}

	completed := make([]probeOutcome, 0, len(candidates))
	for len(completed) < len(candidates) {
		select {
		case outcome := <-results:
			completed = append(completed, outcome)
		case <-roundCtx.Done():
			drainResults(results, &completed)
			if err := ctx.Err(); err != nil {
				return nil, contextError("selector.probeRound", err)
			}
			return completed, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, contextError("selector.probeRound", err)
	}
	return completed, nil
}

func drainResults(results <-chan probeOutcome, completed *[]probeOutcome) {
	for {
		select {
		case outcome := <-results:
			*completed = append(*completed, outcome)
		default:
			return
		}
	}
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
	age := now.Sub(ping.MeasuredAt)
	return age <= maxAge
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

func contextError(op string, err error) error {
	kind := core.ErrorKindCanceled
	if errors.Is(err, context.DeadlineExceeded) {
		kind = core.ErrorKindTimeout
	}
	return core.NewError(kind, op, err, "")
}
