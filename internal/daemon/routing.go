package daemon

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
)

// RoutingPolicyRequest is the daemon-side typed routing request. The daemon
// owns generation allocation and balanced membership; callers can only choose
// the mode and, for single mode, a stable pin.
type RoutingPolicyRequest struct {
	Mode               core.RouteMode
	PinnedID           *node.ID
	ExpectedGeneration *uint64
}

func (s *Service) loadRoutingState(ctx context.Context) error {
	store, ok := s.store.(storage.RoutingStateStore)
	if !ok {
		s.mu.Lock()
		s.routeConfigured = core.RoutePolicy{Mode: core.RouteModeSticky}
		s.mu.Unlock()
		return nil
	}
	state, found, err := store.RoutingState(ctx)
	if err != nil {
		return err
	}
	if !found {
		s.mu.Lock()
		s.routeConfigured = core.RoutePolicy{Mode: core.RouteModeSticky}
		s.mu.Unlock()
		return nil
	}
	policy := core.RoutePolicy{
		Mode:       core.RouteMode(state.Mode),
		PinnedID:   state.PinnedID,
		Generation: state.Generation,
	}
	if err := policy.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	s.routeConfigured = policy
	s.routeGen = state.Generation
	s.mu.Unlock()
	return nil
}

func (s *Service) nextRouteGeneration() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextRouteGenerationLocked()
}

func (s *Service) nextRouteGenerationLocked() uint64 {
	s.routeGen++
	if s.routeGen == 0 {
		s.routeGen = 1
	}
	return s.routeGen
}

func (s *Service) predeclaredRoutePolicy() core.RoutePolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return core.RoutePolicy{Mode: core.RouteModeSticky, Generation: s.nextRouteGenerationLocked()}
}

// commitPredeclaredRoute records the neutral sticky policy used to prepare a new
// core process. It never overwrites a newer effective policy.
func (s *Service) commitPredeclaredRoute(policy core.RoutePolicy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if policy.Generation != 0 && s.routeEffective.Generation != 0 && policy.Generation < s.routeEffective.Generation {
		return
	}
	s.routeEffective = policy.Clone()
	if s.routeConfigured.Mode == "" {
		s.routeConfigured = core.RoutePolicy{Mode: core.RouteModeSticky, Generation: policy.Generation}
	} else if s.routeConfigured.Mode == core.RouteModeSticky && s.routeConfigured.Generation == 0 {
		s.routeConfigured.Generation = policy.Generation
	}
	if s.routeState == "" || s.routeState == RouteApplyApplied {
		s.routeState = RouteApplyPending
	}
}

func (s *Service) commitEffectiveRoute(policy core.RoutePolicy) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if policy.Generation != 0 && s.routeEffective.Generation != 0 && policy.Generation < s.routeEffective.Generation {
		return false
	}
	s.routeEffective = policy.Clone()
	s.routeMembers = nil
	if policy.Mode == core.RouteModeRoundRobin {
		s.routeMembers = append([]node.ID(nil), policy.Members...)
	}
	return true
}

func (s *Service) configuredRouteMode() core.RouteMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.routeConfigured.Mode == "" {
		return core.RouteModeSticky
	}
	return s.routeConfigured.Mode
}

func (s *Service) configuredPin() node.ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.routeConfigured.PinnedID
}

func (s *Service) effectiveRouteMode() core.RouteMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.routeEffective.Mode == "" {
		return core.RouteModeSticky
	}
	return s.routeEffective.Mode
}

func (s *Service) routeProjection() (core.RouteMode, node.ID, []node.ID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mode := s.routeConfigured.Mode
	if mode == "" {
		mode = core.RouteModeSticky
	}
	return mode, s.routeConfigured.PinnedID, append([]node.ID(nil), s.routeMembers...)
}

func (s *Service) setRouteState(state RouteApplyState, reason core.Reason) {
	s.mu.Lock()
	s.routeState = state
	s.routeReason = reason
	s.mu.Unlock()
}

func (s *Service) routeCapability(ctx context.Context) (core.RoutingCapability, error) {
	capCtx, cancel := context.WithTimeout(ctx, s.cfg.CoreOpTimeout)
	defer cancel()
	caps, err := s.core.Capabilities(capCtx)
	if err != nil {
		return core.RoutingCapability{}, err
	}
	return caps.Routing, nil
}

var errStaleRoutePolicy = errors.New("daemon: stale routing policy generation")

func (s *Service) applyLiveRoutePolicy(ctx context.Context, policy core.RoutePolicy) error {
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	return s.applyLiveRoutePolicyLocked(ctx, policy)
}

// applyLiveRoutePolicyLocked performs the live apply+readback+commit with
// routeMu already held. Callers that must keep a stale-snapshot guard atomic
// with generation allocation use this variant.
func (s *Service) applyLiveRoutePolicyLocked(ctx context.Context, policy core.RoutePolicy) error {
	policy = policy.Normalized()
	if err := policy.Validate(); err != nil {
		return err
	}
	controller, ok := s.core.(core.RoutingController)
	if !ok {
		return core.NewError(core.ErrorKindUnsupported, "daemon.SetRoutingPolicy", nil,
			"the configured core does not expose live routing control")
	}
	capability, err := s.routeCapability(ctx)
	if err != nil {
		return err
	}
	if !capability.Supported || !capability.ModeSupported(policy.Mode) {
		reason := capability.Reason
		if reason == "" {
			reason = "routing mode " + string(policy.Mode) + " is not supported by the configured core"
		}
		return core.NewError(core.ErrorKindUnsupported, "daemon.SetRoutingPolicy", nil, reason)
	}
	if !capability.LiveMembership {
		reason := capability.Reason
		if reason == "" {
			reason = "the current core process was not started with live routing machinery; no automatic reload was performed"
		}
		return core.NewError(core.ErrorKindUnsupported, "daemon.SetRoutingPolicy", nil, reason)
	}

	s.mu.Lock()
	current := s.routeEffective.Clone()
	s.mu.Unlock()
	if policy.Generation != 0 && current.Generation != 0 && policy.Generation <= current.Generation {
		if policy.Generation == current.Generation && sameRoutePolicy(policy, current) {
			return nil
		}
		return errStaleRoutePolicy
	}
	if err := controller.SetRoutePolicy(ctx, policy); err != nil {
		return err
	}
	got, err := controller.RoutePolicy(ctx)
	if err != nil {
		return err
	}
	if !sameRoutePolicy(got, policy) || (got.Generation != 0 && policy.Generation != 0 && got.Generation != policy.Generation) {
		return core.NewError(core.ErrorKindUnavailable, "daemon.SetRoutingPolicy", nil,
			"routing policy readback did not match the requested policy")
	}
	s.commitEffectiveRoute(policy)
	return nil
}

func (s *Service) balancedEpochSnapshot() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.balancedEpoch
}

// invalidateBalancedRounds marks any in-flight or queued balanced round stale
// and cancels its probe work before a health-driven membership reconcile. It
// preserves a pending round so the newest request still runs once the stale
// result is discarded.
func (s *Service) invalidateBalancedRounds() {
	s.mu.Lock()
	s.balancedEpoch++
	s.roundRevision++
	cancel := s.roundCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Service) verifyProductionListener(ctx context.Context) error {
	status, err := s.core.Status(ctx)
	if err != nil {
		return err
	}
	if !status.State.Ready() {
		return core.NewError(core.ErrorKindNotReady, "daemon.verifyProductionListener", nil, "core is not ready")
	}
	for _, listener := range status.Listeners {
		if listener.Name == "socks5" && listener.Listening {
			return nil
		}
	}
	return core.NewError(core.ErrorKindUnavailable, "daemon.verifyProductionListener", nil,
		"the production listener is not confirmed listening")
}

// probeBalancedMembers verifies eligible nodes through existing isolated
// node-bound health probes. It never uses production traffic as per-node health.
func (s *Service) probeBalancedMembers(ctx context.Context, eligible []node.Node) ([]node.ID, error) {
	if len(eligible) == 0 {
		return nil, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, s.cfg.Selector.SelectionTimeout)
	defer cancel()

	workers := s.cfg.Selector.ProbeConcurrency
	if workers < 1 {
		workers = 1
	}
	if workers > len(eligible) {
		workers = len(eligible)
	}
	type probeResult struct {
		id      node.ID
		outcome healthcheck.ConnectivityOutcome
		err     error
	}
	jobs := make(chan node.Node)
	results := make(chan probeResult, len(eligible))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range jobs {
				outcome, err := s.checker.CheckConnectivity(probeCtx, n, 0)
				results <- probeResult{id: n.ID, outcome: outcome, err: err}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, n := range eligible {
			select {
			case jobs <- n:
			case <-probeCtx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	members := make([]node.ID, 0, len(eligible))
	for result := range results {
		if result.err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if probeCtx.Err() != nil {
				continue
			}
			if selector.ClassifyProbeError(result.err) == selector.ProbeFailureBackend {
				return nil, result.err
			}
			continue
		}
		if result.outcome.Fault != nil {
			return nil, result.outcome.Fault
		}
		if !result.outcome.Completed {
			continue
		}
		if _, cooling := s.sel.Cooldown(result.id); cooling {
			continue
		}
		switch result.outcome.Status {
		case selector.HealthHealthy, selector.HealthDegraded:
			members = append(members, result.id)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(members, func(i, j int) bool { return members[i] < members[j] })
	return members, nil
}

// deriveBalancedMembers derives live membership from fresh health snapshots.
// A node that is already a member keeps its place until the existing failure
// threshold is reached; new/recovered members must be fresh HEALTHY/DEGRADED.
func (s *Service) deriveBalancedMembers(eligible []node.Node) []node.ID {
	s.mu.Lock()
	current := make(map[node.ID]struct{}, len(s.routeMembers))
	for _, id := range s.routeMembers {
		current[id] = struct{}{}
	}
	s.mu.Unlock()

	members := make([]node.ID, 0, len(eligible))
	for _, n := range eligible {
		if _, cooling := s.sel.Cooldown(n.ID); cooling {
			continue
		}
		_, existing := current[n.ID]
		health, ok := s.checker.Snapshot(n.ID)
		if !ok {
			if existing {
				members = append(members, n.ID)
			}
			continue
		}
		// A completed UNHEALTHY result past the existing failure threshold always
		// removes the member, even while another probe for it is in progress: a
		// concurrent balanced round must not keep routing through a failed node.
		if health.Status == selector.HealthUnhealthy && health.ThresholdReached {
			continue
		}
		if !health.Fresh || health.InProgress {
			// Stale/missing/in-progress data must not remove a previously
			// verified member; it also cannot add a new one.
			if existing {
				members = append(members, n.ID)
			}
			continue
		}
		switch health.Status {
		case selector.HealthHealthy, selector.HealthDegraded:
			members = append(members, n.ID)
		case selector.HealthUnhealthy:
			if existing {
				members = append(members, n.ID)
			}
		}
	}
	sort.Slice(members, func(i, j int) bool { return members[i] < members[j] })
	return members
}

// connectSingle verifies only the configured pin through the existing selector
// and then applies single mode live. It never falls back to another node.
func (s *Service) connectSingle(ctx context.Context, pin node.ID, eligible []node.Node, guard func() bool) (selector.Outcome, core.RoutePolicy, error) {
	n, ok := findNode(eligible, pin)
	if !ok {
		return selector.Outcome{State: selector.OutcomeNoAvailableNodes}, core.RoutePolicy{}, nil
	}
	if guard != nil && !guard() {
		return selector.Outcome{State: selector.OutcomeNoAvailableNodes}, core.RoutePolicy{}, errStaleRoutePolicy
	}
	// Balanced mode does not permit Select for an arbitrary node. A neutral
	// sticky policy rejects production and lets the pin-only round proceed.
	if s.effectiveRouteMode() == core.RouteModeRoundRobin {
		sticky := core.RoutePolicy{Mode: core.RouteModeSticky, Generation: s.nextRouteGeneration()}
		if err := s.applyLiveRoutePolicy(ctx, sticky); err != nil {
			return selector.Outcome{State: selector.OutcomeNoAvailableNodes}, core.RoutePolicy{}, err
		}
		s.commitEffectiveRoute(sticky)
	}
	outcome, err := s.sel.Connect(ctx, []node.Node{n})
	if err != nil || outcome.State != selector.OutcomeConnected {
		return outcome, core.RoutePolicy{}, err
	}
	if guard != nil && !guard() {
		return outcome, core.RoutePolicy{}, errStaleRoutePolicy
	}
	policy := core.RoutePolicy{
		Mode:       core.RouteModeSingle,
		PinnedID:   pin,
		Generation: s.nextRouteGeneration(),
	}
	if err := s.applyLiveRoutePolicy(ctx, policy); err != nil {
		return outcome, core.RoutePolicy{}, err
	}
	return outcome, policy, nil
}

func (s *Service) restoreEffectiveRoute(ctx context.Context, previous core.RoutePolicy, cause error) error {
	policy := previous.Normalized()
	if policy.IsZero() {
		policy = core.RoutePolicy{Mode: core.RouteModeSticky}
	}
	policy.Generation = s.nextRouteGeneration()
	if err := s.applyLiveRoutePolicy(ctx, policy); err != nil {
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonValidationFailed, Message: cause.Error()})
		_ = s.closeProduction(ctx, errors.Join(cause, err))
		return err
	}
	s.commitEffectiveRoute(policy)
	s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonValidationFailed, Message: cause.Error()})
	return nil
}

func (s *Service) failRouteChange(ctx context.Context, previous core.RoutePolicy, cause error) {
	_ = s.restoreEffectiveRoute(ctx, previous, cause)
	_ = s.closeProduction(ctx, nil)
	s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonValidationFailed, Message: cause.Error()})
	s.updateSchedulerActive("")
	s.setError(StateFailover, "routing policy change failed; production is rejected")
	s.bumpRetry()
	s.publishNodesChanged(nil, true)
	s.publishStatus()
}

func (s *Service) persistConfiguredRouting(ctx context.Context, policy core.RoutePolicy) error {
	store, ok := s.store.(storage.RoutingStateStore)
	if !ok {
		return fmt.Errorf("%w: routing persistence is not supported by the configured store", core.ErrUnsupported)
	}
	policy = policy.Normalized()
	return store.SetRoutingState(ctx, storage.RoutingState{
		Mode:       string(policy.Mode),
		PinnedID:   policy.PinnedID,
		Generation: policy.Generation,
	})
}

func (s *Service) updateSchedulerBalanced(members []node.ID) {
	s.mu.Lock()
	eligible := cloneNodes(s.eligible)
	s.mu.Unlock()
	s.sched.Update(healthcheck.Update{
		Nodes:    eligible,
		Active:   "",
		Priority: append([]node.ID(nil), members...),
	})
}

func (s *Service) reconcileBalancedHealth(ctx context.Context, changed node.ID) {
	if s.isClosing() || !s.desiredConnected() || s.configuredRouteMode() != core.RouteModeRoundRobin {
		return
	}
	s.mu.Lock()
	eligible := cloneNodes(s.eligible)
	current := append([]node.ID(nil), s.routeMembers...)
	effective := s.routeEffective.Clone()
	roundInFlight := s.roundActive || s.pendingRound
	s.mu.Unlock()
	if len(eligible) == 0 {
		return
	}
	if !containsNodeID(eligible, changed) && !containsID(current, changed) {
		return
	}
	members := s.deriveBalancedMembers(eligible)
	if sameIDs(members, current) {
		return
	}
	// A balanced round already establishes fresh membership from its own probes.
	// Only a health-driven removal of a current member must preempt it; a pure
	// addition (for example the initial empty -> member transition) is left to
	// the in-flight round so the two cannot cancel each other.
	if roundInFlight && !removesAnyMember(current, members) {
		return
	}
	if roundInFlight {
		// Invalidate any in-flight or already-queued balanced round before
		// applying the new membership so an outdated result cannot re-add a
		// removed member or publish stale CONNECTED state.
		s.invalidateBalancedRounds()
	}
	s.applyBalancedLive(ctx, members, current, effective)
}

// reconcileBalancedPool applies a balanced membership change caused by the
// desired pool changing (disable/remove/subscription refresh) using only nodes
// already prepared in the running core. It never reloads, starts or stops the
// core and preserves surviving members and established streams.
func (s *Service) reconcileBalancedPool(ctx context.Context, unloaded []node.Node) {
	if s.isClosing() || !s.desiredConnected() || s.configuredRouteMode() != core.RouteModeRoundRobin {
		return
	}
	s.mu.Lock()
	eligible := cloneNodes(s.eligible)
	current := append([]node.ID(nil), s.routeMembers...)
	effective := s.routeEffective.Clone()
	s.mu.Unlock()
	members := s.deriveBalancedMembers(eligible)
	if sameIDs(members, current) && len(members) > 0 {
		s.updateSchedulerBalanced(current)
		s.setRouteState(RouteApplyApplied, s.appliedReason(nodeIDs(unloaded)))
		s.publishStatus()
		return
	}
	s.applyBalancedLiveWithUnloaded(ctx, members, current, effective, unloaded)
}

func (s *Service) applyBalancedLive(ctx context.Context, members, current []node.ID, effective core.RoutePolicy) {
	s.applyBalancedLiveWithUnloaded(ctx, members, current, effective, nil)
}

func (s *Service) applyBalancedLiveWithUnloaded(ctx context.Context, members, current []node.ID, effective core.RoutePolicy, unloaded []node.Node) {
	if removesAnyMember(current, members) {
		// Once a member is no longer usable, even adapter rollback must not
		// resume new connections through the previous member set.
		if err := s.closeProduction(ctx, nil); err != nil {
			s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonValidationFailed, Message: err.Error()})
			s.publishStatus()
			return
		}
	}
	policy := core.RoutePolicy{
		Mode:       core.RouteModeRoundRobin,
		Members:    members,
		Generation: s.nextRouteGeneration(),
	}
	if err := s.applyLiveRoutePolicy(ctx, policy); err != nil {
		s.appendLog(core.LogWarn, "daemon", "balanced membership update failed", map[string]string{"error": err.Error()})
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonValidationFailed, Message: err.Error()})
		s.failClosedReconcile(ctx, err)
		s.publishStatus()
		return
	}
	s.commitEffectiveRoute(policy)
	s.updateSchedulerBalanced(members)
	s.publishNodesChanged(nil, true)
	if len(members) == 0 {
		s.setRouteState(RouteApplyRejected, core.Reason{
			Code: core.ReasonNoAvailableNodes, Message: "no verified balanced members remain",
		})
		s.markSocksFailure(core.ReasonNoAvailableNodes, "no verified balanced members remain")
		s.clearSelectionInMemory()
		s.setError(StateNoAvailableNodes, "no verified balanced members remain")
		s.bumpRetry()
		s.publishStatus()
		return
	}
	if err := s.verifyProductionListener(ctx); err != nil {
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonProbeUnavailable, Message: err.Error()})
		s.failClosedReconcile(ctx, err)
		s.publishStatus()
		return
	}
	s.markSocksVerified()
	s.setRouteState(RouteApplyApplied, s.appliedReason(nodeIDs(unloaded)))
	s.clearSelectionInMemory()
	s.setState(StateConnected, "")
	s.resetRetry()
	s.publishStatus()
}

func (s *Service) routingStoreSupported() bool {
	_, ok := s.store.(storage.RoutingStateStore)
	return ok
}

func (s *Service) reconnectRouteGuard(nodeID string) error {
	mode := s.configuredRouteMode()
	switch mode {
	case core.RouteModeSingle:
		pin := s.configuredPin()
		if nodeID != "" && node.ID(nodeID) != pin {
			return fmt.Errorf("%w: routing is pinned to %s; use routing set single --node to change the pin",
				core.ErrInvalidConfig, pin)
		}
	case core.RouteModeRoundRobin:
		if nodeID != "" {
			return fmt.Errorf("%w: routing is balanced; use routing set to change the mode", core.ErrInvalidConfig)
		}
	}
	return nil
}

func sameRoutePolicy(a, b core.RoutePolicy) bool {
	a = a.Normalized()
	b = b.Normalized()
	if a.Mode != b.Mode || a.PinnedID != b.PinnedID || len(a.Members) != len(b.Members) {
		return false
	}
	for i := range a.Members {
		if a.Members[i] != b.Members[i] {
			return false
		}
	}
	return true
}

func sameIDs(a, b []node.ID) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func containsID(ids []node.ID, id node.ID) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

// removesAnyMember reports whether any currently applied member is absent from
// next. A health-driven removal must preempt an in-flight balanced round; a pure
// addition must not.
func removesAnyMember(current, next []node.ID) bool {
	for _, id := range current {
		if !containsID(next, id) {
			return true
		}
	}
	return false
}
