package daemon

import (
	"context"
	"fmt"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
)

// SetRoutingPolicy applies a typed routing mode on the serialized control loop.
// It never reloads or restarts the core: unsupported live machinery is reported
// as a typed refusal. Balanced members are derived from fresh isolated health
// probes, never supplied by the caller.
func (s *Service) SetRoutingPolicy(ctx context.Context, req RoutingPolicyRequest) (Status, error) {
	var opErr error
	err := s.submit(ctx, func(opCtx context.Context) {
		if s.isClosing() {
			return
		}
		opErr = s.setRoutingPolicy(opCtx, req)
	})
	if err == nil && opErr != nil {
		err = opErr
	}
	status, _ := s.Status(ctx)
	return status, err
}

func (s *Service) setRoutingPolicy(ctx context.Context, req RoutingPolicyRequest) error {
	requested, pinRecord, err := s.normalizeRoutingRequest(ctx, req)
	if err != nil {
		return err
	}
	s.mu.Lock()
	configuredGeneration := s.routeConfigured.Generation
	s.mu.Unlock()
	if req.ExpectedGeneration != nil && *req.ExpectedGeneration != 0 && *req.ExpectedGeneration != configuredGeneration {
		return fmt.Errorf("%w: expected routing generation %d does not match current generation %d",
			storage.ErrRevisionConflict, *req.ExpectedGeneration, configuredGeneration)
	}
	if !s.routingStoreSupported() {
		return fmt.Errorf("%w: routing persistence is not supported by the configured store", core.ErrUnsupported)
	}
	capability, err := s.routeCapability(ctx)
	if err != nil {
		return err
	}
	if !capability.Supported || !capability.ModeSupported(requested.Mode) {
		reason := capability.Reason
		if reason == "" {
			reason = "routing mode " + string(requested.Mode) + " is not supported by the configured core"
		}
		return core.NewError(core.ErrorKindUnsupported, "daemon.SetRoutingPolicy", nil, reason)
	}

	s.mu.Lock()
	previousEffective := s.routeEffective.Clone()
	s.mu.Unlock()

	coreReady := false
	if s.desiredConnected() && !s.isRestartSuppressed() {
		status, statusErr := s.core.Status(ctx)
		coreReady = statusErr == nil && status.State.Ready()
	}

	// Disconnected, restart-suppressed or not-yet-ready: persist logical intent
	// only. This never starts a core or sends routing traffic.
	if !s.desiredConnected() || s.isRestartSuppressed() || !coreReady {
		requested.Generation = s.nextRouteGeneration()
		if err := s.persistConfiguredRouting(ctx, requested); err != nil {
			return err
		}
		state := RouteApplyInactive
		reason := core.Reason{Code: core.ReasonNone}
		if requested.Mode == core.RouteModeSingle && pinRecord != nil && !pinRecord.Node.Enabled {
			state = RouteApplyRejected
			reason = core.Reason{Code: core.ReasonNodeDisabled, Message: "pinned node is disabled; single mode will reject until it is enabled"}
		}
		s.mu.Lock()
		s.routeConfigured = requested.Clone()
		s.routeMembers = nil
		s.routeState = state
		s.routeReason = reason
		s.mu.Unlock()
		s.publishNodesChanged(nil, true)
		s.publishStatus()
		if s.desiredConnected() && !s.isRestartSuppressed() {
			s.setState(StateConnecting, "")
			s.startRoundOrigin("", originLoadedOnly)
		}
		return nil
	}

	s.cancelRound()

	switch requested.Mode {
	case core.RouteModeSticky:
		return s.applyStickyMode(ctx, requested, previousEffective)
	case core.RouteModeSingle:
		return s.applySingleMode(ctx, requested, pinRecord, previousEffective)
	case core.RouteModeRoundRobin:
		return s.applyBalancedMode(ctx, previousEffective)
	default:
		return fmt.Errorf("%w: unknown routing mode %q", core.ErrInvalidConfig, requested.Mode)
	}
}

func (s *Service) normalizeRoutingRequest(ctx context.Context, req RoutingPolicyRequest) (core.RoutePolicy, *storage.NodeRecord, error) {
	mode := req.Mode
	if mode == "" {
		return core.RoutePolicy{}, nil, fmt.Errorf("%w: routing mode is required", core.ErrInvalidConfig)
	}
	var pin node.ID
	switch mode {
	case core.RouteModeSticky, core.RouteModeRoundRobin:
		if req.PinnedID != nil && *req.PinnedID != "" {
			return core.RoutePolicy{}, nil, fmt.Errorf("%w: routing mode %q does not accept a pinned node", core.ErrInvalidConfig, mode)
		}
	case core.RouteModeSingle:
		if req.PinnedID != nil {
			pin = *req.PinnedID
		}
		if pin == "" {
			if selection := s.currentSelection(); selection != nil {
				pin = selection.NodeID
			}
		}
		if pin == "" {
			return core.RoutePolicy{}, nil, fmt.Errorf("%w: single mode requires a pinned node id", core.ErrInvalidConfig)
		}
	default:
		return core.RoutePolicy{}, nil, fmt.Errorf("%w: unknown routing mode %q", core.ErrInvalidConfig, mode)
	}
	policy := core.RoutePolicy{Mode: mode, PinnedID: pin}
	if err := policy.Validate(); err != nil {
		return core.RoutePolicy{}, nil, err
	}
	if mode != core.RouteModeSingle {
		return policy, nil, nil
	}
	record, err := s.store.GetNode(ctx, pin)
	if err != nil {
		return core.RoutePolicy{}, nil, err
	}
	return policy, &record, nil
}

func (s *Service) applyStickyMode(ctx context.Context, requested core.RoutePolicy, previous core.RoutePolicy) error {
	requested.Generation = s.nextRouteGeneration()
	if err := s.applyLiveRoutePolicy(ctx, requested); err != nil {
		s.failRouteChange(ctx, previous, err)
		return err
	}
	if err := s.persistConfiguredRouting(ctx, requested); err != nil {
		s.failRouteChange(ctx, previous, err)
		return err
	}
	s.mu.Lock()
	s.routeConfigured = requested.Clone()
	s.routeMembers = nil
	s.mu.Unlock()
	s.commitEffectiveRoute(requested)
	s.setRouteState(RouteApplyPending, core.Reason{Code: core.ReasonNone})
	s.setState(StateConnecting, "")
	s.publishNodesChanged(nil, true)
	s.publishStatus()
	s.startRoundOrigin("", originLoadedOnly)
	return nil
}

func (s *Service) applySingleMode(ctx context.Context, requested core.RoutePolicy, pinRecord *storage.NodeRecord, previous core.RoutePolicy) error {
	if pinRecord == nil || !pinRecord.Node.Enabled {
		requested.Generation = s.nextRouteGeneration()
		if err := s.persistConfiguredRouting(ctx, requested); err != nil {
			return err
		}
		s.mu.Lock()
		s.routeConfigured = requested.Clone()
		s.routeMembers = nil
		s.mu.Unlock()
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNodeDisabled, Message: "pinned node is disabled"})
		if err := s.closeProduction(ctx, nil); err != nil {
			return err
		}
		s.updateSchedulerActive("")
		s.setError(StateNoAvailableNodes, "pinned node is disabled")
		s.bumpRetry()
		s.publishNodesChanged(nil, true)
		s.publishStatus()
		return nil
	}

	pool, err := s.store.Pool(ctx)
	if err != nil {
		return err
	}
	result, err := s.resolveCorePool(ctx, pool, originLoadedOnly)
	if err != nil {
		return err
	}
	eligible := result.eligible
	if !containsNodeID(eligible, requested.PinnedID) {
		requested.Generation = s.nextRouteGeneration()
		if err := s.persistConfiguredRouting(ctx, requested); err != nil {
			return err
		}
		s.mu.Lock()
		s.routeConfigured = requested.Clone()
		s.routeMembers = nil
		s.mu.Unlock()
		reason := "pinned node is unavailable, disabled or incompatible"
		if containsNodeID(result.unloaded, requested.PinnedID) {
			reason = unloadedNodesReason(result.unloaded)
		}
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: reason})
		if err := s.closeProduction(ctx, nil); err != nil {
			return err
		}
		s.updateSchedulerActive("")
		s.setError(StateNoAvailableNodes, reason)
		s.bumpRetry()
		s.publishNodesChanged(nil, true)
		s.publishStatus()
		return nil
	}

	outcome, policy, err := s.connectSingle(ctx, requested.PinnedID, eligible, nil)
	if err != nil {
		s.failRouteChange(ctx, previous, err)
		return err
	}
	if outcome.State != selector.OutcomeConnected {
		requested.Generation = s.nextRouteGeneration()
		if persistErr := s.persistConfiguredRouting(ctx, requested); persistErr != nil {
			s.failRouteChange(ctx, previous, persistErr)
			return persistErr
		}
		s.mu.Lock()
		s.routeConfigured = requested.Clone()
		s.routeMembers = nil
		s.mu.Unlock()
		reason := "pinned node is not usable"
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: reason})
		if closeErr := s.closeProduction(ctx, nil); closeErr != nil {
			return closeErr
		}
		s.updateSchedulerActive("")
		s.setError(StateNoAvailableNodes, reason)
		s.bumpRetry()
		s.publishNodesChanged(nil, true)
		s.publishStatus()
		return nil
	}

	if err := s.persistConfiguredRouting(ctx, policy); err != nil {
		s.failRouteChange(ctx, previous, err)
		return err
	}
	s.mu.Lock()
	s.routeConfigured = core.RoutePolicy{Mode: core.RouteModeSingle, PinnedID: policy.PinnedID, Generation: policy.Generation}
	s.routeMembers = nil
	s.mu.Unlock()
	s.commitEffectiveRoute(policy)
	s.setRouteState(RouteApplyApplied, s.appliedReason(nodeIDs(result.unloaded)))
	s.setSelection(ctx, outcome.NodeID, outcome.Generation)
	s.registerNodeLoaded(outcome.NodeID)
	s.markSocksVerified()
	s.setState(StateConnected, "")
	s.resetRetry()
	s.updateSchedulerActive(outcome.NodeID)
	s.publishNodesChanged(nil, true)
	s.publishStatus()
	return nil
}

func (s *Service) applyBalancedMode(ctx context.Context, previous core.RoutePolicy) error {
	pool, err := s.store.Pool(ctx)
	if err != nil {
		return err
	}
	result, err := s.resolveCorePool(ctx, pool, originLoadedOnly)
	if err != nil {
		return err
	}
	members, err := s.probeBalancedMembers(ctx, result.eligible)
	if err != nil {
		return err
	}
	policy := core.RoutePolicy{
		Mode:       core.RouteModeRoundRobin,
		Members:    members,
		Generation: s.nextRouteGeneration(),
	}
	if err := s.applyLiveRoutePolicy(ctx, policy); err != nil {
		s.failRouteChange(ctx, previous, err)
		return err
	}
	if len(members) > 0 {
		if err := s.verifyProductionListener(ctx); err != nil {
			s.failRouteChange(ctx, previous, err)
			return err
		}
	}
	if err := s.persistConfiguredRouting(ctx, core.RoutePolicy{
		Mode:       core.RouteModeRoundRobin,
		Generation: policy.Generation,
	}); err != nil {
		s.failRouteChange(ctx, previous, err)
		return err
	}
	s.mu.Lock()
	s.routeConfigured = core.RoutePolicy{Mode: core.RouteModeRoundRobin, Generation: policy.Generation}
	s.mu.Unlock()
	s.commitEffectiveRoute(policy)
	s.updateSchedulerBalanced(members)
	s.clearSelectionInMemory()
	s.publishNodesChanged(nil, true)
	if len(members) == 0 {
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: "no verified balanced members"})
		s.markSocksFailure(core.ReasonNoAvailableNodes, "no verified balanced members")
		s.setError(StateNoAvailableNodes, "no verified balanced members")
		s.bumpRetry()
		s.publishStatus()
		return nil
	}
	s.markSocksVerified()
	s.setRouteState(RouteApplyApplied, s.appliedReason(nodeIDs(result.unloaded)))
	s.setState(StateConnected, "")
	s.resetRetry()
	s.publishStatus()
	return nil
}
