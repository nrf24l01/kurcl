package daemon

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/healthcheck"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
)

// roundResult is produced by the cancellable selection worker and applied by the
// control loop only when its revision is still current.
type roundResult struct {
	revision     uint64
	canceled     bool
	connected    bool
	backendFault bool
	deadline     bool
	failClosed   bool
	empty        bool
	nodeID       node.ID
	generation   uint64
	state        State
	errMsg       string
	bumpRetry    bool

	routeMode    core.RouteMode
	routeApplied core.RoutePolicy
	balanced     bool
	routeReject  bool
	routeReason  string
	singlePin    node.ID
	unloaded     []node.ID
}

// roundOrigin is the lifecycle budget a selection round is allowed to spend.
// Policy-driven rounds must never reload a ready core or stop/start it as a
// substitute; explicit connect/startup may establish requested runtime.
type roundOrigin struct {
	// reloadReady permits a disruptive reload of a ready core.
	reloadReady bool
	// startStopped permits starting a definitively stopped core to establish
	// the explicitly requested runtime.
	startStopped bool
}

var (
	// originBaseline is ordinary sticky/explicit-connect behavior.
	originBaseline = roundOrigin{reloadReady: true, startStopped: true}
	// originLoadedOnly is a policy-driven round: no lifecycle calls at all.
	originLoadedOnly = roundOrigin{}
)

func (o roundOrigin) lifecycleAllowed() bool {
	return o.reloadReady || o.startStopped
}

// startRound requests an ordinary baseline selection round.
func (s *Service) startRound(preferred node.ID) {
	s.startRoundOrigin(preferred, originBaseline)
}

// startRoundOrigin requests a selection round with an explicit lifecycle budget.
// If a round is already running it is invalidated (revision bump + cancellation)
// and the newest request (including its origin) becomes pending; the new round
// starts when the obsolete goroutine exits.
func (s *Service) startRoundOrigin(preferred node.ID, origin roundOrigin) {
	s.mu.Lock()
	if s.runCtx == nil || s.closing || s.desired != storage.DesiredConnected || s.restartSuppressed {
		s.mu.Unlock()
		return
	}
	s.roundOrigin = origin
	if s.roundActive {
		s.roundRevision++
		cancel := s.roundCancel
		s.pendingRound = true
		s.pendingPreferred = preferred
		s.pendingOrigin = origin
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
	s.roundRevision++
	revision := s.roundRevision
	ctx, cancel := context.WithCancel(s.runCtx)
	s.roundActive = true
	s.roundCancel = cancel
	s.mu.Unlock()

	// A confirmed selection is only valid until a new round begins. Clear the
	// reported selection in memory so Status.Selection never names a node the
	// selector/core no longer has active. The next successful round re-publishes.
	s.clearSelectionInMemory()

	s.roundWG.Add(1)
	go s.runRound(ctx, revision, preferred, origin)
}

// retryOrigin never transfers an explicit connect's lifecycle permission to an
// automatic policy retry. Only ordinary sticky recovery without deferred manual
// reconfiguration retains its existing baseline behavior.
func (s *Service) retryOrigin() roundOrigin {
	s.mu.Lock()
	origin := s.roundOrigin
	state := s.state
	deferred := s.deferredReconfig
	s.mu.Unlock()
	if deferred || s.configuredRouteMode() != core.RouteModeSticky {
		return originLoadedOnly
	}
	if origin == originLoadedOnly && state != StateConnected {
		return originLoadedOnly
	}
	return originBaseline
}

// connectOrigin is the lifecycle budget for an explicit Connect/Reconnect. It
// may start a stopped core to establish the requested runtime, but it must not
// reload a live balancer/single route. Ordinary sticky keeps the baseline.
func (s *Service) connectOrigin() roundOrigin {
	if s.configuredRouteMode() == core.RouteModeSticky {
		return originBaseline
	}
	return roundOrigin{startStopped: true}
}

// cancelRound invalidates and cancels any in-flight or pending round. It does
// not wait for the worker to exit; stale results are discarded by revision.
func (s *Service) cancelRound() {
	s.mu.Lock()
	s.roundRevision++
	cancel := s.roundCancel
	s.pendingRound = false
	s.pendingPreferred = ""
	s.pendingOrigin = originBaseline
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// runRound performs all long-running selection I/O off the control loop.
func (s *Service) runRound(ctx context.Context, revision uint64, preferred node.ID, origin roundOrigin) {
	defer s.roundWG.Done()
	res := roundResult{revision: revision}
	defer func() { s.postRound(res) }()

	pool, err := s.store.Pool(ctx)
	if err != nil {
		if ctx.Err() != nil {
			res.canceled = true
			return
		}
		res.state = StateCoreError
		res.failClosed = true
		res.errMsg = err.Error()
		res.bumpRetry = true
		return
	}
	if len(pool) == 0 {
		res.state = StateNoAvailableNodes
		res.empty = true
		res.errMsg = "no enabled nodes"
		res.bumpRetry = true
		return
	}

	poolResult, err := s.resolveCorePool(ctx, pool, origin)
	if err != nil {
		if ctx.Err() != nil {
			res.canceled = true
			return
		}
		res.state = StateCoreError
		res.failClosed = true
		res.errMsg = err.Error()
		res.bumpRetry = true
		return
	}
	eligible := poolResult.eligible
	res.unloaded = nodeIDs(poolResult.unloaded)
	if len(eligible) == 0 {
		res.state = StateNoAvailableNodes
		res.empty = true
		res.errMsg = "no nodes are loadable by the configured core"
		if len(res.unloaded) > 0 {
			res.errMsg = unloadedNodesReason(poolResult.unloaded)
		}
		res.bumpRetry = true
		return
	}

	mode := s.configuredRouteMode()
	switch mode {
	case core.RouteModeSingle:
		pin := s.configuredPin()
		res.routeMode = core.RouteModeSingle
		res.singlePin = pin
		if _, ok := findNode(eligible, pin); !ok {
			reason := "pinned node " + string(pin) + " is unavailable, disabled or incompatible"
			res.state = StateNoAvailableNodes
			res.routeReject = true
			res.routeReason = reason
			res.errMsg = reason
			res.bumpRetry = true
			return
		}
		outcome, policy, err := s.connectSingle(ctx, pin, eligible, func() bool {
			return s.roundStillCurrent(revision) && ctx.Err() == nil
		})
		if errors.Is(err, errStaleRoutePolicy) {
			res.canceled = true
			return
		}
		if err == nil && outcome.State == selector.OutcomeConnected {
			res.routeApplied = policy
		}
		s.classifySelectionOutcome(ctx, &res, outcome, err)
		if !s.roundStillCurrent(revision) || ctx.Err() != nil {
			if policy.Generation != 0 {
				s.rejectLateRouteIfCurrent(policy)
			}
			res.canceled = true
			return
		}
		if res.connected {
			res.routeApplied = policy
		} else {
			res.routeReject = true
			res.routeReason = res.errMsg
		}
	case core.RouteModeRoundRobin:
		res.routeMode = core.RouteModeRoundRobin
		epoch := s.balancedEpochSnapshot()
		members, err := s.probeBalancedMembers(ctx, eligible)
		if err != nil {
			if ctx.Err() != nil {
				res.canceled = true
				return
			}
			res.state = StateCoreError
			res.failClosed = true
			res.routeReject = true
			res.routeReason = err.Error()
			res.errMsg = err.Error()
			res.bumpRetry = true
			return
		}
		// Serialize the stale-snapshot guard, generation allocation and live
		// apply with health-driven membership reconciles. A reconcile that
		// started while this round was probing bumps the epoch, so the round
		// aborts instead of applying outdated membership under a newer
		// generation.
		s.routeMu.Lock()
		if !s.roundStillCurrent(revision) || ctx.Err() != nil || s.balancedEpochSnapshot() != epoch {
			s.routeMu.Unlock()
			res.canceled = true
			return
		}
		policy := core.RoutePolicy{
			Mode:       core.RouteModeRoundRobin,
			Members:    members,
			Generation: s.nextRouteGeneration(),
		}
		err = s.applyLiveRoutePolicyLocked(ctx, policy)
		s.routeMu.Unlock()
		if err != nil {
			if errors.Is(err, errStaleRoutePolicy) || ctx.Err() != nil {
				res.canceled = true
				return
			}
			res.state = StateCoreError
			res.failClosed = true
			res.routeReject = true
			res.routeReason = err.Error()
			res.errMsg = err.Error()
			res.bumpRetry = true
			return
		}
		if !s.roundStillCurrent(revision) || ctx.Err() != nil || s.balancedEpochSnapshot() != epoch {
			s.rejectLateRouteIfCurrent(policy)
			res.canceled = true
			return
		}
		res.routeApplied = policy
		res.balanced = true
		res.state = StateConnected
		if len(members) == 0 {
			res.state = StateNoAvailableNodes
			res.routeReject = true
			res.routeReason = "no verified balanced members"
			res.errMsg = "no verified balanced members"
			res.bumpRetry = true
			break
		}
		if err := s.verifyProductionListener(ctx); err != nil {
			res.state = StateCoreError
			res.failClosed = true
			res.routeReject = true
			res.routeReason = err.Error()
			res.errMsg = err.Error()
			res.bumpRetry = true
		}
	default:
		res.routeMode = core.RouteModeSticky
		candidates := eligible
		if preferred != "" {
			n, ok := findNode(eligible, preferred)
			if !ok {
				res.state = StateNoAvailableNodes
				res.errMsg = "requested node is not loadable by the configured core"
				res.bumpRetry = true
				return
			}
			candidates = []node.Node{n}
		}
		outcome, err := s.sel.Connect(ctx, candidates)
		s.classifySelectionOutcome(ctx, &res, outcome, err)
		if res.connected {
			res.routeApplied = s.currentEffectiveRoute()
		}
	}
}

// classifySelectionOutcome maps a selector round to a round result. It is shared
// by sticky and single paths so cancellation/backend classification stays
// identical.
func (s *Service) classifySelectionOutcome(ctx context.Context, res *roundResult, outcome selector.Outcome, err error) {
	if err != nil {
		if ctx.Err() != nil {
			res.canceled = true
			return
		}
		// A selection-round deadline is an ordinary "no usable candidate this
		// round" outcome, never a backend fault: it must not stop or restart the
		// core. Check it before the typed-error classification, which maps a
		// timeout kind to a backend fault.
		if outcome.DeadlineExceeded {
			res.state = StateNoAvailableNodes
			res.deadline = true
			res.errMsg = "selection round deadline exceeded"
			res.bumpRetry = true
			return
		}
		if selector.ClassifyProbeError(err) == selector.ProbeFailureCanceled {
			res.canceled = true
			return
		}
		if selector.ClassifyProbeError(err) == selector.ProbeFailureBackend {
			res.state = StateCoreError
			res.backendFault = true
			res.errMsg = err.Error()
			res.bumpRetry = true
			return
		}
		switch {
		case core.IsKind(err, core.ErrorKindNotReady),
			core.IsKind(err, core.ErrorKindUnavailable),
			core.IsKind(err, core.ErrorKindTimeout):
			res.state = StateCoreError
		default:
			res.state = StateFailover
		}
		res.errMsg = err.Error()
		res.bumpRetry = true
		return
	}

	switch outcome.State {
	case selector.OutcomeConnected:
		res.connected = true
		res.nodeID = outcome.NodeID
		res.generation = outcome.Generation
		res.state = StateConnected
	case selector.OutcomeBackendFault:
		// A backend/control-plane fault is never a node failure and never
		// NO_AVAILABLE_NODES. It is fail-closed and reconciled as CORE_ERROR.
		res.state = StateCoreError
		res.backendFault = true
		res.errMsg = "core backend fault during selection"
		res.bumpRetry = true
	case selector.OutcomeNoAvailableNodes:
		res.state = StateNoAvailableNodes
		res.deadline = outcome.DeadlineExceeded
		if outcome.DeadlineExceeded {
			res.errMsg = "selection round deadline exceeded"
		} else {
			res.errMsg = "no usable nodes"
		}
		res.bumpRetry = true
	default:
		res.state = StateNoAvailableNodes
		res.errMsg = "no usable nodes"
		res.bumpRetry = true
	}
}

func (s *Service) roundStillCurrent(revision uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.roundRevision == revision && !s.closing && s.desired == storage.DesiredConnected
}

func (s *Service) rejectLateRoute() {
	ctx, cancel := context.WithTimeout(context.Background(), s.config().CoreOpTimeout)
	defer cancel()
	_ = s.core.Reject(ctx)
}

// rejectLateRouteIfCurrent rejects a late round's route only when no newer
// effective policy has superseded it. The generation check and the Reject are
// held under routeMu so an old worker cannot reject a freshly committed newer
// route between the check and the Reject.
func (s *Service) rejectLateRouteIfCurrent(policy core.RoutePolicy) {
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	if policy.Generation != 0 {
		s.mu.Lock()
		effectiveGeneration := s.routeEffective.Generation
		s.mu.Unlock()
		if effectiveGeneration > policy.Generation {
			return
		}
	}
	s.rejectLateRoute()
}

func (s *Service) currentEffectiveRoute() core.RoutePolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.routeEffective.Clone()
}

func (s *Service) postRound(res roundResult) {
	select {
	case s.roundResults <- res:
	case <-s.runCtx.Done():
	}
}

// applyRound applies a worker result if it is still current, then starts any
// pending round. It runs on the control loop.
func (s *Service) applyRound(ctx context.Context, res roundResult) {
	s.mu.Lock()
	stale := res.revision != s.roundRevision
	s.roundActive = false
	s.roundCancel = nil
	pending := s.pendingRound
	pendingPreferred := s.pendingPreferred
	pendingOrigin := s.pendingOrigin
	s.pendingRound = false
	s.pendingPreferred = ""
	s.pendingOrigin = originBaseline
	s.mu.Unlock()

	if !stale && !res.canceled {
		switch {
		case res.failClosed:
			// Any reconciliation pipeline failure must fail production closed:
			// reject the route (or stop the core if reject fails) before reporting
			// CORE_ERROR, so traffic never keeps using a disabled/removed node.
			s.setRouteState(RouteApplyUnavailable, core.Reason{Code: core.ReasonProbeUnavailable, Message: res.errMsg})
			s.failClosedReconcile(ctx, errors.New(res.errMsg))
		case res.empty:
			// Empty/fully-incompatible pool: close production (unless the core is
			// definitively stopped) and report NO_AVAILABLE, or CORE_ERROR if
			// closure cannot be confirmed.
			s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: res.errMsg})
			s.failClosedEmpty(ctx, res.errMsg)
		case res.balanced:
			// A newer membership reconcile may have superseded this round after
			// it was queued. commitEffectiveRoute refuses an older generation; in
			// that case this result is stale and must not publish state, scheduler
			// membership or retry.
			if !res.routeApplied.IsZero() && !s.commitEffectiveRoute(res.routeApplied) {
				break
			}
			if res.routeReject {
				s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: res.routeReason})
				s.updateSchedulerBalanced(nil)
				s.failClosedEmpty(ctx, res.errMsg)
				s.publishNodesChanged(nil, true)
				break
			}
			s.updateSchedulerBalanced(res.routeApplied.Members)
			s.markSocksVerified()
			s.clearSelectionInMemory()
			s.setRouteState(RouteApplyApplied, s.appliedReason(res.unloaded))
			s.setState(StateConnected, "")
			s.resetRetry()
			s.publishNodesChanged(nil, true)
			s.publishStatus()
		case res.connected:
			// Same stale guard as balanced: never publish CONNECTED/selection for
			// a result superseded by a newer verified policy.
			if !res.routeApplied.IsZero() && !s.commitEffectiveRoute(res.routeApplied) {
				break
			}
			s.setRouteState(RouteApplyApplied, s.appliedReason(res.unloaded))
			s.setSelection(ctx, res.nodeID, res.generation)
			s.registerNodeLoaded(res.nodeID)
			s.markSocksVerified()
			s.setState(StateConnected, "")
			s.resetRetry()
			s.updateSchedulerActive(res.nodeID)
			s.publishNodesChanged(nil, true)
			s.publishStatus()
		default:
			if res.backendFault {
				// A genuine backend fault is reconciled with a bounded core restart.
				s.stopCoreQuietly()
			}
			s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: res.errMsg})
			s.clearSelection(ctx)
			s.markSocksFailure(core.ReasonNoAvailableNodes, res.errMsg)
			s.updateSchedulerActive("")
			s.setError(res.state, res.errMsg)
			s.publishNodesChanged(nil, true)
			if res.bumpRetry {
				s.bumpRetry()
			}
		}
	}

	if pending && !s.isClosing() {
		s.startRoundOrigin(pendingPreferred, pendingOrigin)
	}
}

// appliedReason reports the applied routing reason, surfacing desired-but-unloaded
// nodes as an actionable manual-reconfiguration notice without changing state.
func (s *Service) appliedReason(unloaded []node.ID) core.Reason {
	if len(unloaded) == 0 {
		return core.Reason{Code: core.ReasonNone}
	}
	return core.Reason{
		Code:    core.ReasonConfigReadOnly,
		Message: unloadedNodesMessage(unloaded),
	}
}

func nodeIDs(nodes []node.Node) []node.ID {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]node.ID, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.ID)
	}
	return out
}

func unloadedNodesReason(nodes []node.Node) string {
	return unloadedNodesMessage(nodeIDs(nodes))
}

// unloadedNodesMessage is an actionable reason for desired nodes that are not
// prepared in the running core. It deliberately says no automatic reload was
// performed so clients can offer an explicit core restart/reconfiguration.
func unloadedNodesMessage(ids []node.ID) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, string(id))
	}
	return "node(s) " + strings.Join(names, ", ") +
		" are in the desired pool but not loaded in the running core; " +
		"an explicit core restart or reconfiguration is required to load them " +
		"(no automatic reload was performed)"
}

// corePoolResult is the usable node set for one round or mode apply, plus any
// desired-but-unloaded nodes that need an explicit manual core reconfiguration.
type corePoolResult struct {
	eligible []node.Node
	unloaded []node.Node
}

// ensureCore is the baseline lifecycle path used by ordinary sticky behavior and
// explicit connect/startup: it may start a stopped core or reload a ready one.
func (s *Service) ensureCore(ctx context.Context, pool []node.Node) ([]node.Node, error) {
	result, err := s.resolveCorePool(ctx, pool, originBaseline)
	return result.eligible, err
}

// resolveCorePool applies the lifecycle budget for one operation. It always
// filters the desired pool; only originBaseline may start/reload the core.
// Loaded-only origins reconcile against the actual loaded snapshot so desired
// nodes that are not prepared in the running core stay unapplied with an
// actionable reason instead of triggering an implicit reload.
func (s *Service) resolveCorePool(ctx context.Context, pool []node.Node, origin roundOrigin) (corePoolResult, error) {
	s.pruneNodeState(pool)
	eligible, excluded, warnings, err := s.filterSupported(ctx, pool)
	if err != nil {
		return corePoolResult{}, err
	}
	signature := membershipSignature(eligible)
	s.mu.Lock()
	s.excluded = excluded
	s.warnings = warnings
	previousSignature := s.membershipSig
	loadedNodes := cloneNodes(s.runtimeLoadedNodes)
	s.mu.Unlock()

	if len(eligible) == 0 {
		if origin.lifecycleAllowed() {
			if status, statusErr := s.core.Status(ctx); statusErr == nil && status.State != core.StateStopped {
				stopCtx, cancel := context.WithTimeout(context.Background(), s.config().CoreStopTimeout)
				_ = s.managedStop(stopCtx)
				cancel()
			}
			s.clearLoaded()
			s.setEligible(nil)
			s.sched.Update(healthcheck.Update{})
			s.setDeferredReconfig(false)
			return corePoolResult{}, nil
		}
		s.setEligible(nil)
		return corePoolResult{}, nil
	}

	status, statusErr := s.core.Status(ctx)
	ready := statusErr == nil && status.State.Ready()
	if ready && previousSignature == signature {
		// Membership is unchanged and already applied: skip a disruptive reload
		// and preserve scheduler state.
		s.setEligible(eligible)
		s.setLoaded(eligible)
		s.setDeferredReconfig(false)
		return corePoolResult{eligible: eligible}, nil
	}
	if ready && !origin.reloadReady {
		loaded, unloaded := splitLoadedNodes(eligible, loadedNodes)
		s.setEligible(loaded)
		s.updateScheduler(loaded)
		s.setDeferredReconfig(len(unloaded) > 0)
		return corePoolResult{eligible: loaded, unloaded: unloaded}, nil
	}
	if !origin.startStopped {
		loaded, unloaded := splitLoadedNodes(eligible, loadedNodes)
		s.setEligible(loaded)
		s.updateScheduler(loaded)
		s.setDeferredReconfig(len(unloaded) > 0)
		return corePoolResult{eligible: loaded, unloaded: unloaded}, nil
	}

	cfg := s.nextRuntimeConfig(eligible)
	if ready {
		// Serialize the reload with live policy applies and refresh the neutral
		// predeclared generation if a concurrent mode change already advanced it.
		s.routeMu.Lock()
		s.mu.Lock()
		currentRouteGen := s.routeEffective.Generation
		s.mu.Unlock()
		if cfg.Route.Generation <= currentRouteGen {
			cfg.Route.Generation = s.nextRouteGeneration()
		}
		reloadCtx, cancelReload := context.WithTimeout(ctx, s.config().CoreReloadTimeout)
		err := s.core.Reload(reloadCtx, cfg)
		cancelReload()
		if err == nil {
			s.commitPredeclaredRoute(cfg.Route)
		}
		s.routeMu.Unlock()
		if err != nil {
			return corePoolResult{}, err
		}
		// Commit the signature only after a successful apply so a failed reload is
		// retried rather than silently skipped.
		s.setMembershipSignature(signature)
		s.setAppliedGen(cfg.Generation)
		s.clearManagedStops()
		s.setEligible(eligible)
		s.setLoaded(eligible)
		s.updateScheduler(eligible)
		s.setDeferredReconfig(false)
		return corePoolResult{eligible: eligible}, nil
	}
	if statusErr == nil && status.State != core.StateStopped {
		stopCtx, cancel := context.WithTimeout(context.Background(), s.config().CoreStopTimeout)
		_ = s.managedStop(stopCtx)
		cancel()
	}
	startCtx, cancel := context.WithTimeout(ctx, s.config().CoreStartTimeout)
	s.routeMu.Lock()
	err = s.core.Start(startCtx, cfg)
	cancel()
	if err == nil {
		s.commitPredeclaredRoute(cfg.Route)
	}
	s.routeMu.Unlock()
	if err != nil {
		s.clearLoaded()
		return corePoolResult{}, err
	}
	s.setMembershipSignature(signature)
	s.setAppliedGen(cfg.Generation)
	s.clearManagedStops()
	s.setEligible(eligible)
	s.setLoaded(eligible)
	s.updateScheduler(eligible)
	s.setDeferredReconfig(false)
	return corePoolResult{eligible: eligible}, nil
}

// splitLoadedNodes returns desired eligible nodes already prepared in the
// running core, and the remaining desired-but-unloaded nodes.
func splitLoadedNodes(eligible, loaded []node.Node) ([]node.Node, []node.Node) {
	set := make(map[node.ID]struct{}, len(loaded))
	for _, n := range loaded {
		set[n.ID] = struct{}{}
	}
	loadedEligible := make([]node.Node, 0, len(eligible))
	var unloaded []node.Node
	for _, n := range eligible {
		if _, ok := set[n.ID]; ok {
			loadedEligible = append(loadedEligible, n)
			continue
		}
		unloaded = append(unloaded, n)
	}
	return loadedEligible, unloaded
}

func (s *Service) setEligible(nodes []node.Node) {
	s.mu.Lock()
	s.eligible = cloneNodes(nodes)
	s.poolResolved = true
	s.mu.Unlock()
}

// eligibleContainsLocked reports whether id is in the current eligible pool.
// Callers must hold s.mu. It is used to discard late observations for nodes
// that were removed while a health cycle was already in flight.
func (s *Service) eligibleContainsLocked(id node.ID) bool {
	for _, n := range s.eligible {
		if n.ID == id {
			return true
		}
	}
	return false
}

func (s *Service) setDeferredReconfig(deferred bool) {
	s.mu.Lock()
	s.deferredReconfig = deferred
	s.mu.Unlock()
}

func (s *Service) deferredReconfigPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deferredReconfig
}

func (s *Service) setMembershipSignature(signature string) {
	s.mu.Lock()
	s.membershipSig = signature
	s.mu.Unlock()
}

// coreDefinitivelyStopped reports whether the core is known to be stopped, which
// is the ONLY status that proves production cannot be routing. Any other state
// (Ready/Degraded/Starting/Stopping/Error) or a Status error is NOT proof that
// nothing is routing. It is the single predicate every fail-closed path uses.
func (s *Service) coreDefinitivelyStopped(ctx context.Context) bool {
	statusCtx, cancel := context.WithTimeout(ctx, s.config().CoreOpTimeout)
	status, err := s.core.Status(statusCtx)
	cancel()
	return err == nil && status.State == core.StateStopped
}

// closeProduction is the single fail-closed primitive shared by every path that
// must guarantee production traffic is not routed. It clears the reported
// selection and then:
//   - returns nil when the core is definitively stopped (nothing to reject), or
//   - rejects production on a detached bounded context and returns nil on success,
//   - or, if rejection cannot be verified, stops the core, sets CORE_ERROR with
//     the joined error chain and returns the failure.
//
// A non-nil return always means production closure could NOT be confirmed; the
// caller must not report a healthy/closed state.
func (s *Service) closeProduction(ctx context.Context, cause error) error {
	s.clearSelection(ctx)
	if s.coreDefinitivelyStopped(ctx) {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), s.config().CoreOpTimeout)
	rejectErr := s.sel.Invalidate(cleanupCtx)
	cancel()
	if rejectErr != nil {
		joined := rejectErr
		if cause != nil {
			joined = errors.Join(cause, rejectErr)
		}
		s.stopCoreFailClosed(joined)
		return joined
	}
	return nil
}

// failClosedReconcile is the single fail-closed recovery for ANY reconciliation
// pipeline error after the effective pool may have changed (Pool/List/Get/
// Capabilities/Supports/Validate/Reload/Start). It fails production closed via
// closeProduction and reports CORE_ERROR (or lets closeProduction report it when
// closure could not be verified).
func (s *Service) failClosedReconcile(ctx context.Context, cause error) {
	s.updateSchedulerActive("")
	if err := s.closeProduction(ctx, cause); err != nil {
		// CORE_ERROR already set by closeProduction.
		return
	}
	s.setError(StateCoreError, cause.Error())
	s.bumpRetry()
}

// filterSupported returns the nodes the core can load, deterministically limited
// by its advertised capacity and the configured maximum. It stores the runtime
// exclusion projection for reconciliation and caches per-node warnings so status
// paths avoid a core.Supports call per node. Snapshot reads use a separate pure
// projection and never depend on these cached maps.
func (s *Service) filterSupported(ctx context.Context, pool []node.Node) ([]node.Node, map[node.ID]string, map[node.ID][]string, error) {
	projection, err := s.evaluateEligibility(ctx, pool)
	if err != nil {
		return nil, nil, nil, err
	}
	eligible := make([]node.Node, 0, len(projection.eligible))
	excluded := make(map[node.ID]string, len(projection.excludedReason))
	for _, n := range pool {
		if _, ok := projection.eligible[n.ID]; ok {
			eligible = append(eligible, n)
			continue
		}
		if reason, ok := projection.excludedReason[n.ID]; ok {
			excluded[n.ID] = reason.Message
		}
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].ID < eligible[j].ID })
	s.mu.Lock()
	s.excludedState = projection.excludedState
	s.mu.Unlock()
	return eligible, excluded, projection.warnings, nil
}

func (s *Service) nextRuntimeConfig(nodes []node.Node) core.RuntimeConfig {
	s.mu.Lock()
	s.coreGen++
	generation := s.coreGen
	s.mu.Unlock()
	// Every new daemon-owned core process is prepared with a nonzero neutral
	// sticky policy. Live mode changes later reuse this machinery; an old
	// process is never reloaded just to enable routing.
	route := s.predeclaredRoutePolicy()
	return core.RuntimeConfig{
		Generation: generation,
		Nodes:      cloneNodes(nodes),
		Listener:   core.ListenerConfig{Socks5Address: s.config().SOCKS5Address},
		Route:      route,
	}
}

func (s *Service) updateScheduler(nodes []node.Node) {
	active, _ := s.sel.Active()
	s.sched.Update(healthcheck.Update{Nodes: cloneNodes(nodes), Active: active})
}

func (s *Service) updateSchedulerActive(active node.ID) {
	s.mu.Lock()
	eligible := cloneNodes(s.eligible)
	s.mu.Unlock()
	s.sched.Update(healthcheck.Update{Nodes: eligible, Active: active})
}

// handleMembershipChanged reconciles the pool after subscription or node
// membership changes. The core is reloaded with the new membership, but a
// healthy active node that is still eligible stays sticky; only an invalidated
// active node triggers a new selection.
func (s *Service) handleMembershipChanged(ctx context.Context) {
	s.publishSubscriptionsChanged(nil, true)
	s.publishNodesChanged(nil, true)
	// Any membership change invalidates cached pool-generation exclusions, even
	// while disconnected or restart-suppressed, so a later snapshot cannot reuse
	// a stale capacity/incompatibility decision. Per-node state is pruned here
	// too, so removed nodes cannot accumulate history in those states.
	s.clearEligibility()
	s.pruneNodeStateToAll(ctx)
	if s.isClosing() || !s.desiredConnected() {
		return
	}
	// While restart suppression is active (explicit RestartCore(false)), do not
	// reload or restart the core or reselect: only an explicit Connect/Reconnect
	// resumes connectivity. Membership events are still published above.
	if s.isRestartSuppressed() {
		return
	}
	// Stop any in-flight selection before mutating core membership so the
	// adapter is never reloaded underneath a running round.
	s.cancelRound()

	pool, err := s.store.Pool(ctx)
	if err != nil {
		// A pool read failure means the effective membership cannot be confirmed.
		// Fail production closed rather than leaving the old route live.
		s.failClosedReconcile(ctx, err)
		return
	}
	if len(pool) == 0 && s.configuredRouteMode() == core.RouteModeSticky {
		s.failClosedEmpty(ctx, "no enabled nodes")
		return
	}

	mode := s.configuredRouteMode()
	switch mode {
	case core.RouteModeSingle, core.RouteModeRoundRobin:
		// Policy-driven modes reconcile against the actual loaded runtime only:
		// a desired node that is not prepared in the running core must never
		// trigger an implicit reload, stop or start.
		result, err := s.resolveCorePool(ctx, pool, originLoadedOnly)
		if err != nil {
			s.failClosedReconcile(ctx, err)
			return
		}
		if mode == core.RouteModeRoundRobin {
			s.setRouteState(RouteApplyPending, core.Reason{Code: core.ReasonNone})
			s.reconcileBalancedPool(ctx, result.unloaded)
			return
		}
		pin := s.configuredPin()
		if len(result.eligible) == 0 || !containsNodeID(result.eligible, pin) {
			reason := "pinned node " + string(pin) + " is unavailable, disabled or incompatible"
			if containsNodeID(result.unloaded, pin) {
				reason = unloadedNodesReason(result.unloaded)
			}
			s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: reason})
			if closeErr := s.closeProduction(ctx, nil); closeErr != nil {
				return
			}
			s.updateSchedulerActive("")
			s.setError(StateNoAvailableNodes, reason)
			s.bumpRetry()
			s.publishNodesChanged(nil, true)
			s.publishStatus()
			return
		}
		s.setRouteState(RouteApplyPending, core.Reason{Code: core.ReasonNone})
		s.setState(StateConnecting, "")
		s.startRoundOrigin("", originLoadedOnly)
	default:
		eligible, err := s.ensureCore(ctx, pool)
		if err != nil {
			// Any reconciliation pipeline failure (Capabilities/Reload/Start/...)
			// must fail production closed before reporting CORE_ERROR.
			s.failClosedReconcile(ctx, err)
			return
		}
		if len(eligible) == 0 {
			s.failClosedEmpty(ctx, "no nodes are loadable by the configured core")
			return
		}

		active, ok := s.sel.Active()
		if ok && containsNodeID(eligible, active) {
			// Sticky: additions and removals elsewhere never preempt a healthy
			// active node. The core was reloaded with the new membership above,
			// which prepares a neutral sticky policy; restore the same verified
			// active node without a full reselection.
			if s.currentSelection() == nil {
				generation, _ := s.sel.ActiveGeneration()
				s.setSelection(ctx, active, generation)
			}
			if err := s.restoreStickyActive(ctx, active); err != nil {
				s.failClosedReconcile(ctx, err)
				return
			}
			s.setRouteState(RouteApplyApplied, core.Reason{Code: core.ReasonNone})
			s.updateSchedulerActive(active)
			if s.currentState() != StateConnected {
				s.setState(StateConnected, "")
			}
			s.resetRetry()
			s.publishNodesChanged(nil, true)
			s.publishStatus()
			return
		}
		if ok {
			// The active node left the pool or became disabled/incompatible. Fail
			// production closed via the shared primitive and publish FAILOVER before
			// starting the replacement round so status never reports CONNECTED with no
			// selection while a route may still exist.
			if err := s.closeProduction(ctx, nil); err != nil {
				return
			}
			s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonNoAvailableNodes, Message: "active node left the pool"})
			s.setState(StateFailover, "active node left the pool; selecting a replacement")
		}
		s.startRound("")
	}
}

// restoreStickyActive restores the confirmed sticky selection after a membership
// reload prepared a neutral sticky policy. It is a live Select, never a reload or
// restart.
func (s *Service) restoreStickyActive(ctx context.Context, active node.ID) error {
	if s.effectiveRouteMode() != core.RouteModeSticky {
		sticky := core.RoutePolicy{Mode: core.RouteModeSticky, Generation: s.nextRouteGeneration()}
		if err := s.applyLiveRoutePolicy(ctx, sticky); err != nil {
			return err
		}
		s.commitEffectiveRoute(sticky)
	}
	if err := s.core.Select(ctx, active); err != nil {
		return err
	}
	selected, err := s.core.Selected(ctx)
	if err != nil {
		return err
	}
	if selected.NodeID != active {
		return core.NewError(core.ErrorKindUnavailable, "daemon.restoreStickyActive", nil,
			"sticky selection confirmation mismatch")
	}
	return nil
}

// handleFault reconciles a local production-path/selection/core fault. A fault is
// never charged to a healthy remote node: it is fail-closed, and the core or
// selection is reconciled rather than cooling the node down.
func (s *Service) handleFault(ctx context.Context, fault *healthcheck.Fault) {
	if fault == nil || s.isClosing() {
		return
	}
	s.appendLog(core.LogWarn, "daemon", "local health-check fault", map[string]string{
		"kind":  string(fault.Kind),
		"error": fault.Error(),
	})
	if !s.desiredConnected() || s.isRestartSuppressed() {
		return
	}

	s.cancelRound()
	if err := s.closeProduction(ctx, nil); err != nil {
		// CORE_ERROR already set; production closure could not be confirmed.
		return
	}

	if fault.Kind == healthcheck.FaultCore {
		s.stopCoreFailClosed(fault.Err)
		return
	}
	s.setError(StateFailover, "local production path fault; reconnecting")
	s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonProbeUnavailable, Message: fault.Error()})
	s.bumpRetry()
	s.startRoundOrigin("", s.failoverOrigin())
}

// handleHealthObservation feeds a completed active-node cycle to the selector and
// persists the completed health for every node. Standby results never preempt the
// active node.
//
// The selector generation is the confirmed active generation, not the scheduler
// revision carried in CycleResult.Generation: the scheduler revision is unrelated
// to selection identity. The selector additionally ignores observations older than
// the current active selection via its activeSince guard.
func (s *Service) handleHealthObservation(ctx context.Context, result healthcheck.CycleResult) {
	if result.Completed {
		s.persistHealth(ctx, result)
	}
	if s.isClosing() || !s.desiredConnected() {
		return
	}
	if s.configuredRouteMode() == core.RouteModeRoundRobin {
		if result.Completed {
			s.reconcileBalancedHealth(ctx, result.NodeID)
		}
		return
	}
	active, ok := s.sel.Active()
	if !ok || result.NodeID != active {
		return
	}
	generation, _ := s.sel.ActiveGeneration()
	decision, err := s.sel.ObserveConnectivity(ctx, result.NodeID, selector.ConnectivityResult{
		Status:     result.Status,
		PrimaryOK:  result.PrimaryOK,
		FallbackOK: result.FallbackOK,
		At:         result.At,
		Generation: generation,
	})
	if err != nil {
		s.handleFault(ctx, healthcheck.NewFault(healthcheck.FaultCore, "daemon.observe", err))
		return
	}
	if decision.Failover {
		s.cancelRound()
		s.clearSelection(ctx)
		s.setState(StateFailover, "active node failed both connectivity targets")
		s.bumpRetry()
		s.startRoundOrigin("", s.failoverOrigin())
	}
}

// failoverOrigin keeps ordinary sticky failover on the baseline lifecycle budget
// but refuses a reload while a policy-driven manual reconfiguration is pending.
func (s *Service) failoverOrigin() roundOrigin {
	if s.deferredReconfigPending() || s.configuredRouteMode() != core.RouteModeSticky {
		return originLoadedOnly
	}
	return originBaseline
}

// handleCoreLifecycle reacts to supervised core lifecycle transitions. A crash,
// restart or degraded transition fails production closed and triggers recovery of
// desired state. It keys only on neutral event types, never adapter messages.
func (s *Service) handleCoreLifecycle(ctx context.Context, event core.LifecycleEvent) {
	s.publishCoreLifecycle(event)
	s.appendLog(core.LogInfo, "core", string(event.Type)+": "+event.Message, map[string]string{
		"generation": formatUint(event.Generation),
	})
	switch event.Type {
	case core.LifecycleExited:
		s.cancelRound()
		s.clearSelection(ctx)
		s.clearLoaded()
		s.setRouteState(RouteApplyUnavailable, core.Reason{Code: core.ReasonCoreError, Message: "core process exited"})
		s.setError(StateCoreError, "core process exited; awaiting supervised restart")
		s.bumpRetry()
	case core.LifecycleDegraded:
		// A degraded core is not safe to route through until production has been
		// re-verified. Fail closed and let the bounded retry loop reselect. Do NOT
		// start a round synchronously here: adapters emit a degraded event from a
		// failed reload rollback, and an immediate round would reload again and
		// storm (each failed reload re-emits degraded), bypassing backoff.
		s.cancelRound()
		s.clearSelection(ctx)
		s.clearLoaded()
		s.setRouteState(RouteApplyRejected, core.Reason{Code: core.ReasonCoreError, Message: "core degraded; production is fail-closed"})
		s.setError(StateFailover, "core degraded; production is fail-closed")
		s.bumpRetry()
	case core.LifecycleError:
		s.cancelRound()
		s.clearSelection(ctx)
		s.clearLoaded()
		s.setRouteState(RouteApplyUnavailable, core.Reason{Code: core.ReasonCoreError, Message: event.Message})
		s.setError(StateCoreError, event.Message)
		s.bumpRetry()
	case core.LifecycleStopped:
		if s.isClosing() {
			return
		}
		// A LifecycleStopped that matches a deliberate core.Stop() is expected:
		// consume the generation-tagged credit and leave the caller's state intact
		// (IDLE for RestartCore(restore=false), CONNECTING for a restore,
		// CORE_ERROR for fail-closed cleanup). An unmatched LifecycleStopped is an
		// unexpected stop and is surfaced as a core error. A delayed stop from a
		// previous core instance (older generation) is ignored. Crashes use
		// LifecycleExited and are never filtered here.
		if s.consumeManagedStop(event.Generation) {
			s.setRouteState(RouteApplyInactive, core.Reason{Code: core.ReasonCoreStopped})
			return
		}
		if s.isStaleLifecycleGeneration(event.Generation) {
			return
		}
		s.cancelRound()
		s.clearSelection(ctx)
		s.clearLoaded()
		s.setRouteState(RouteApplyUnavailable, core.Reason{Code: core.ReasonCoreError, Message: "core stopped unexpectedly"})
		s.setError(StateCoreError, "core stopped unexpectedly")
		s.bumpRetry()
	}
}

// handleSubscriptionTick requests an off-loop refresh of due enabled sources. A
// dedicated refresh goroutine (started in Start) performs the bounded network
// work, so the control loop stays responsive to commands, observations and
// retries. Refresh never triggers latency-only reselection.
func (s *Service) handleSubscriptionTick(ctx context.Context) {
	if s.isClosing() || ctx.Err() != nil {
		return
	}
	select {
	case s.refreshCh <- struct{}{}:
	default:
	}
}

// refreshLoop runs scheduled subscription refreshes off the control loop. It
// exits on shutdown.
func (s *Service) refreshLoop() {
	defer s.wg.Done()
	for {
		select {
		case <-s.runCtx.Done():
			return
		case <-s.refreshCh:
			if s.isClosing() {
				continue
			}
			if s.refreshDueSubscriptions() {
				s.signal(signal{kind: signalMembershipChanged})
			}
		}
	}
}

// refreshDueSubscriptions refreshes sources whose interval elapsed. It returns
// true when at least one source refreshed successfully.
func (s *Service) refreshDueSubscriptions() bool {
	base := s.backgroundCtx()
	ctx, cancel := context.WithTimeout(base, s.config().SubscriptionFetchTimeout*4)
	defer cancel()
	views, err := s.subs.ListSubscriptions(ctx)
	if err != nil {
		s.log.Warn("list subscriptions for scheduled refresh", "error", err)
		return false
	}
	now := s.clock.Now()
	refreshed := false
	for _, view := range views {
		if ctx.Err() != nil {
			break
		}
		if !view.Enabled {
			continue
		}
		interval := view.RefreshInterval
		if interval <= 0 {
			interval = s.config().SubscriptionRefresh
		}
		if !view.LastRefresh.IsZero() && now.Before(view.LastRefresh.Add(interval)) {
			continue
		}
		fetchCtx, fetchCancel := context.WithTimeout(ctx, s.config().SubscriptionFetchTimeout*3)
		_, refreshErr := s.subs.Refresh(fetchCtx, view.ID)
		fetchCancel()
		if refreshErr != nil {
			s.appendLog(core.LogWarn, "subscription", "scheduled refresh failed", map[string]string{
				"subscription_id": view.ID,
				"error":           refreshErr.Error(),
			})
			continue
		}
		refreshed = true
	}
	return refreshed
}

// observeCycle is invoked by the health scheduler on its own goroutines. It must
// never block or perform I/O on the control loop's behalf: it records last-known
// health under mu and forwards a signal to the loop.
func (s *Service) observeCycle(_ context.Context, result healthcheck.CycleResult) {
	s.mu.Lock()
	health, ok := s.lastHealth[result.NodeID]
	// Ignore a cycle that finished after the node left the eligible pool; it must
	// not re-create pruned history. Local faults are still forwarded below.
	inPool := !s.poolResolved || s.eligibleContainsLocked(result.NodeID)
	if inPool && result.Completed && (!ok || result.At.After(health.ConnectivityAt)) {
		health.NodeID = result.NodeID
		health.Status = result.Status
		health.PrimaryOK = result.PrimaryOK
		health.FallbackOK = result.FallbackOK
		health.ConnectivityAt = result.At
		health.ConsecutiveFailures = result.ConsecutiveFailures
		health.ThresholdReached = result.ThresholdReached
		health.LastFailure = result.Failure
		health.Ping = result.Ping
		health.PingAt = result.Ping.At
		s.lastHealth[result.NodeID] = health
	}
	s.mu.Unlock()

	if result.Fault != nil {
		s.signal(signal{kind: signalFault, fault: result.Fault})
		return
	}
	if !result.Completed {
		return
	}
	s.signalObservation(result)
}

// signalObservation forwards a completed cycle to the loop without blocking. If
// the bounded channel is full the observation is dropped; the scheduler will
// re-observe the node on its next cycle.
func (s *Service) signalObservation(result healthcheck.CycleResult) {
	select {
	case s.observations <- result:
	default:
	}
}

// failClosedEmpty closes production and enters NO_AVAILABLE_NODES when the
// effective pool is empty. If production closure cannot be confirmed it reports
// CORE_ERROR (via closeProduction) instead of NO_AVAILABLE_NODES.
func (s *Service) failClosedEmpty(ctx context.Context, reason string) {
	s.updateSchedulerActive("")
	if err := s.closeProduction(ctx, nil); err != nil {
		// CORE_ERROR already set; never claim NO_AVAILABLE while routing may exist.
		return
	}
	s.setError(StateNoAvailableNodes, reason)
	s.bumpRetry()
}

// stopCoreFailClosed stops the core when fail-closed rejection could not be
// verified. The desired state is unchanged; recovery restarts the core later.
func (s *Service) stopCoreFailClosed(cause error) {
	s.cancelRound()
	stopCtx, cancel := context.WithTimeout(context.Background(), s.config().CoreStopTimeout)
	err := s.managedStop(stopCtx)
	cancel()
	detail := "fail-closed state could not be verified; core stopped"
	if cause != nil {
		detail = "fail-closed state could not be verified; core stopped: " + cause.Error()
	}
	if err != nil {
		s.setError(StateCoreError, detail+"; core stop failed: "+err.Error())
	} else {
		s.setError(StateCoreError, detail)
	}
	s.bumpRetry()
}

// stopCoreQuietly stops the core so the retry loop can restart it cleanly after
// a backend fault. It does not change desired connectivity.
func (s *Service) stopCoreQuietly() {
	stopCtx, cancel := context.WithTimeout(context.Background(), s.config().CoreStopTimeout)
	_ = s.managedStop(stopCtx)
	cancel()
}

// clearSelection clears the confirmed selection and persists the cleared value on
// a bounded detached context so a canceled caller cannot skip it.
func (s *Service) clearSelection(ctx context.Context) {
	s.clearSelectionInMemory()
	writeCtx, cancel := s.persistCtx(ctx)
	_ = s.store.SetLastSelectedNode(writeCtx, "")
	cancel()
}

// clearSelectionInMemory clears the confirmed selection in memory and publishes
// the change without storage I/O. It is used when a round starts (the previous
// selection is no longer confirmed) so status never reports a stale selection.
func (s *Service) clearSelectionInMemory() {
	s.mu.Lock()
	wasSet := s.selection != nil
	s.selection = nil
	s.mu.Unlock()
	s.invalidateSocks(core.ReasonCoreStopped, "production selection cleared; SOCKS path is not verified")
	if wasSet {
		s.publishSelection("", 0)
	}
}

// setSelection records the confirmed active node, publishes the change and
// persists the last selection.
func (s *Service) setSelection(ctx context.Context, id node.ID, generation uint64) {
	selection := &Selection{NodeID: id, Generation: generation, SelectedAt: s.clock.Now()}
	s.mu.Lock()
	s.selection = selection
	s.mu.Unlock()
	s.publishSelection(string(id), generation)
	writeCtx, cancel := s.persistCtx(ctx)
	_ = s.store.SetLastSelectedNode(writeCtx, id)
	cancel()
}

// currentSelection returns a copy of the daemon's confirmed selection. It is the
// single source of truth for both Status.Selection and NodeView.Active.
func (s *Service) currentSelection() *Selection {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSelection(s.selection)
}

func (s *Service) desiredConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.desired == storage.DesiredConnected
}

func (s *Service) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

func (s *Service) currentState() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func findNode(nodes []node.Node, id node.ID) (node.Node, bool) {
	for _, n := range nodes {
		if n.ID == id {
			return n, true
		}
	}
	return node.Node{}, false
}

func containsNodeID(nodes []node.Node, id node.ID) bool {
	_, ok := findNode(nodes, id)
	return ok
}

func cloneNodes(nodes []node.Node) []node.Node {
	out := make([]node.Node, len(nodes))
	for i, n := range nodes {
		out[i] = n.Clone()
	}
	return out
}

func formatUint(value uint64) string {
	return fmt.Sprintf("%d", value)
}
