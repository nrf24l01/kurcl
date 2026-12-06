package daemon

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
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
}

// startRound requests a selection round. If a round is already running it is
// invalidated (revision bump + cancellation) and the newest request becomes
// pending; the new round starts when the obsolete goroutine exits. This keeps
// at most one round touching the core while allowing the control loop to stay
// responsive to newer commands.
func (s *Service) startRound(preferred node.ID) {
	s.mu.Lock()
	if s.runCtx == nil || s.closing || s.desired != storage.DesiredConnected || s.restartSuppressed {
		s.mu.Unlock()
		return
	}
	if s.roundActive {
		s.roundRevision++
		cancel := s.roundCancel
		s.pendingRound = true
		s.pendingPreferred = preferred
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
	go s.runRound(ctx, revision, preferred)
}

// cancelRound invalidates and cancels any in-flight or pending round. It does
// not wait for the worker to exit; stale results are discarded by revision.
func (s *Service) cancelRound() {
	s.mu.Lock()
	s.roundRevision++
	cancel := s.roundCancel
	s.pendingRound = false
	s.pendingPreferred = ""
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// runRound performs all long-running selection I/O off the control loop.
func (s *Service) runRound(ctx context.Context, revision uint64, preferred node.ID) {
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

	eligible, err := s.ensureCore(ctx, pool)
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
	if len(eligible) == 0 {
		res.state = StateNoAvailableNodes
		res.empty = true
		res.errMsg = "no nodes are loadable by the configured core"
		res.bumpRetry = true
		return
	}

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
	s.pendingRound = false
	s.pendingPreferred = ""
	s.mu.Unlock()

	if !stale && !res.canceled {
		if res.failClosed {
			// Any reconciliation pipeline failure must fail production closed:
			// reject the route (or stop the core if reject fails) before reporting
			// CORE_ERROR, so traffic never keeps using a disabled/removed node.
			s.failClosedReconcile(ctx, errors.New(res.errMsg))
		} else if res.empty {
			// Empty/fully-incompatible pool: close production (unless the core is
			// definitively stopped) and report NO_AVAILABLE, or CORE_ERROR if
			// closure cannot be confirmed.
			s.failClosedEmpty(ctx, res.errMsg)
		} else if res.connected {
			s.setSelection(ctx, res.nodeID, res.generation)
			s.registerNodeLoaded(res.nodeID)
			s.markSocksVerified()
			s.setState(StateConnected, "")
			s.resetRetry()
			s.updateSchedulerActive(res.nodeID)
		} else {
			if res.backendFault {
				// A genuine backend fault is reconciled with a bounded core restart.
				s.stopCoreQuietly()
			}
			s.clearSelection(ctx)
			s.markSocksFailure(core.ReasonNoAvailableNodes, res.errMsg)
			s.updateSchedulerActive("")
			s.setError(res.state, res.errMsg)
			if res.bumpRetry {
				s.bumpRetry()
			}
		}
	}

	if pending && !s.isClosing() {
		s.startRound(pendingPreferred)
	}
}

// ensureCore starts or reloads the core with the eligible node set. Incompatible
// and over-capacity nodes are excluded with visible reasons; they never fail the
// whole pool. An absent binary or unreachable network is a core error. A reload
// failure is failed closed so a rolled-back config can never route traffic to a
// removed or disabled node.
func (s *Service) ensureCore(ctx context.Context, pool []node.Node) ([]node.Node, error) {
	eligible, excluded, warnings, err := s.filterSupported(ctx, pool)
	if err != nil {
		return nil, err
	}
	signature := membershipSignature(eligible)
	s.mu.Lock()
	s.eligible = cloneNodes(eligible)
	s.excluded = excluded
	s.warnings = warnings
	previousSignature := s.membershipSig
	s.mu.Unlock()

	if len(eligible) == 0 {
		if status, statusErr := s.core.Status(ctx); statusErr == nil && status.State != core.StateStopped {
			stopCtx, cancel := context.WithTimeout(context.Background(), s.cfg.CoreStopTimeout)
			_ = s.managedStop(stopCtx)
			cancel()
		}
		s.clearLoaded()
		s.sched.Update(healthcheck.Update{})
		return nil, nil
	}

	cfg := s.nextRuntimeConfig(eligible)
	status, statusErr := s.core.Status(ctx)
	if statusErr == nil && status.State.Ready() {
		if previousSignature == signature {
			// Membership is unchanged and already applied: skip a disruptive
			// reload and preserve scheduler state.
			return eligible, nil
		}
		reloadCtx, cancelReload := context.WithTimeout(ctx, s.cfg.CoreReloadTimeout)
		err := s.core.Reload(reloadCtx, cfg)
		cancelReload()
		if err != nil {
			return nil, err
		}
		// Commit the signature only after a successful apply so a failed reload is
		// retried rather than silently skipped.
		s.setMembershipSignature(signature)
		s.setAppliedGen(cfg.Generation)
		s.clearManagedStops()
		s.setLoaded(eligible)
		s.updateScheduler(eligible)
		return eligible, nil
	}
	if statusErr == nil && status.State != core.StateStopped {
		stopCtx, cancel := context.WithTimeout(context.Background(), s.cfg.CoreStopTimeout)
		_ = s.managedStop(stopCtx)
		cancel()
	}
	startCtx, cancel := context.WithTimeout(ctx, s.cfg.CoreStartTimeout)
	err = s.core.Start(startCtx, cfg)
	cancel()
	if err != nil {
		s.clearLoaded()
		return nil, err
	}
	s.setMembershipSignature(signature)
	s.setAppliedGen(cfg.Generation)
	s.clearManagedStops()
	s.setLoaded(eligible)
	s.updateScheduler(eligible)
	return eligible, nil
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
	statusCtx, cancel := context.WithTimeout(ctx, s.cfg.CoreOpTimeout)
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
	cleanupCtx, cancel := context.WithTimeout(context.Background(), s.cfg.CoreOpTimeout)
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
// by its advertised capacity and the configured maximum. It also caches per-node
// warnings so status paths avoid a core.Supports call per node.
func (s *Service) filterSupported(ctx context.Context, pool []node.Node) ([]node.Node, map[node.ID]string, map[node.ID][]string, error) {
	capCtx, cancelCaps := context.WithTimeout(ctx, s.cfg.CoreOpTimeout)
	capabilities, err := s.core.Capabilities(capCtx)
	cancelCaps()
	if err != nil {
		return nil, nil, nil, err
	}
	diagnostics, _ := s.CoreDiagnostics(ctx)
	versionBlocked := diagnostics.VersionCheck.Support == core.SupportUnknown ||
		diagnostics.VersionCheck.Availability == core.AvailabilityBlocked ||
		diagnostics.VersionCheck.Availability == core.AvailabilityUnknown
	excluded := make(map[node.ID]string)
	excludedState := make(map[node.ID]core.SupportState)
	warnings := make(map[node.ID][]string, len(pool))
	eligible := make([]node.Node, 0, len(pool))
	for _, n := range pool {
		result := s.core.Supports(n)
		if !result.Supported {
			reason := result.Reason
			if reason == "" {
				reason = "incompatible with the configured core"
			}
			excluded[n.ID] = reason
			excludedState[n.ID] = core.SupportUnsupported
			if versionBlocked {
				// A closed version/capability gate is not proof that the node is
				// incompatible. Keep the exclusion but report UNKNOWN.
				excludedState[n.ID] = core.SupportUnknown
			}
			warnings[n.ID] = append([]string(nil), result.Warnings...)
			continue
		}
		if len(result.Warnings) > 0 {
			warnings[n.ID] = append([]string(nil), result.Warnings...)
		}
		eligible = append(eligible, n)
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].ID < eligible[j].ID })

	limit := capabilities.MaxNodes
	if s.cfg.MaxNodes > 0 && (limit <= 0 || s.cfg.MaxNodes < limit) {
		limit = s.cfg.MaxNodes
	}
	if limit > 0 && len(eligible) > limit {
		for _, n := range eligible[limit:] {
			excluded[n.ID] = fmt.Sprintf("excluded: core node capacity reached (%d nodes)", limit)
			excludedState[n.ID] = core.SupportSupported
		}
		eligible = eligible[:limit]
	}
	s.mu.Lock()
	s.excludedState = excludedState
	s.mu.Unlock()
	return eligible, excluded, warnings, nil
}

func (s *Service) nextRuntimeConfig(nodes []node.Node) core.RuntimeConfig {
	s.mu.Lock()
	s.coreGen++
	generation := s.coreGen
	s.mu.Unlock()
	return core.RuntimeConfig{
		Generation: generation,
		Nodes:      cloneNodes(nodes),
		Listener:   core.ListenerConfig{Socks5Address: s.cfg.SOCKS5Address},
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
	if len(pool) == 0 {
		s.failClosedEmpty(ctx, "no enabled nodes")
		return
	}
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
		// active node. The core was reloaded with the new membership above.
		s.updateSchedulerActive(active)
		if s.currentState() != StateConnected {
			s.setState(StateConnected, "")
		}
		s.resetRetry()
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
		s.setState(StateFailover, "active node left the pool; selecting a replacement")
	}
	s.startRound("")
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
	s.bumpRetry()
	s.startRound("")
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
		s.startRound("")
	}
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
		s.setError(StateFailover, "core degraded; production is fail-closed")
		s.bumpRetry()
	case core.LifecycleError:
		s.cancelRound()
		s.clearSelection(ctx)
		s.clearLoaded()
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
			return
		}
		if s.isStaleLifecycleGeneration(event.Generation) {
			return
		}
		s.cancelRound()
		s.clearSelection(ctx)
		s.clearLoaded()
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
	ctx, cancel := context.WithTimeout(base, s.cfg.SubscriptionFetchTimeout*4)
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
			interval = s.cfg.SubscriptionRefresh
		}
		if !view.LastRefresh.IsZero() && now.Before(view.LastRefresh.Add(interval)) {
			continue
		}
		fetchCtx, fetchCancel := context.WithTimeout(ctx, s.cfg.SubscriptionFetchTimeout*3)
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
	if result.Completed && (!ok || result.At.After(health.ConnectivityAt)) {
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
	stopCtx, cancel := context.WithTimeout(context.Background(), s.cfg.CoreStopTimeout)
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
	stopCtx, cancel := context.WithTimeout(context.Background(), s.cfg.CoreStopTimeout)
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
