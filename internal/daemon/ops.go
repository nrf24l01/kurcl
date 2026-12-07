package daemon

import (
	"context"
	"fmt"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// Connect enables desired connectivity, persists it and starts an automatic
// selection round. Persistence, the in-memory desired value and the state
// transition all happen on the serialized control loop, so concurrent
// connect/disconnect commands linearize by arrival order. It does not require an
// immediate successful selection: CONNECTING/FAILOVER/NO_AVAILABLE_NODES are
// valid results.
func (s *Service) Connect(ctx context.Context) (Status, error) {
	var opErr error
	err := s.submit(ctx, func(opCtx context.Context) {
		if s.isClosing() {
			return
		}
		writeCtx, cancel := s.persistCtx(opCtx)
		defer cancel()
		if persistErr := s.store.SetDesiredConnectivity(writeCtx, storage.DesiredConnected); persistErr != nil {
			opErr = persistErr
			s.setError(StateCoreError, "could not persist desired connectivity")
			return
		}
		s.setDesired(storage.DesiredConnected)
		s.setRestartSuppressed(false)
		s.setState(StateConnecting, "")
		s.startRoundOrigin("", s.connectOrigin())
	})
	if err == nil && opErr != nil {
		err = opErr
	}
	status, _ := s.Status(ctx)
	return status, err
}

// Disconnect persists explicit disconnect and fails production traffic closed.
// It leaves the control plane and the core process available for a later connect,
// unless fail-closed cleanup itself cannot be verified. Cleanup uses a detached
// bounded context so a canceled RPC cannot skip it, and a fail-closed failure is
// reported as CORE_ERROR rather than being masked as IDLE.
func (s *Service) Disconnect(ctx context.Context) (Status, error) {
	var opErr error
	err := s.submit(ctx, func(opCtx context.Context) {
		if s.isClosing() {
			return
		}
		writeCtx, cancel := s.persistCtx(opCtx)
		if persistErr := s.store.SetDesiredConnectivity(writeCtx, storage.DesiredDisconnected); persistErr != nil {
			cancel()
			opErr = persistErr
			s.setError(StateCoreError, "could not persist desired connectivity")
			return
		}
		cancel()
		s.setDesired(storage.DesiredDisconnected)
		s.cancelRound()

		// Fail closed via the shared primitive: only a definitively stopped core
		// (core.StateStopped) proves there is nothing to reject. Every other state
		// or a Status error may still be routing and MUST be rejected. If closure
		// cannot be verified, closeProduction stops the core and reports
		// CORE_ERROR; never report IDLE in that case.
		if closeErr := s.closeProduction(opCtx, nil); closeErr != nil {
			opErr = closeErr
			return
		}

		s.sched.Update(healthcheck.Update{})
		s.setRouteState(RouteApplyInactive, core.Reason{Code: core.ReasonNone})
		s.publishNodesChanged(nil, true)
		s.setState(StateIdle, "")
	})
	if err == nil && opErr != nil {
		err = opErr
	}
	status, _ := s.Status(ctx)
	return status, err
}

// Reconnect starts a fresh selection round. A non-empty nodeID is validated
// before any state transition: an unknown or disabled node leaves the daemon in
// its previous coherent state and returns an error instead of wedging CONNECTING.
func (s *Service) Reconnect(ctx context.Context, nodeID string) (Status, error) {
	var opErr error
	err := s.submit(ctx, func(opCtx context.Context) {
		if s.isClosing() {
			return
		}
		if guardErr := s.reconnectRouteGuard(nodeID); guardErr != nil {
			opErr = guardErr
			return
		}
		if s.configuredRouteMode() != core.RouteModeSticky {
			// Single/balanced revalidation must not leave the previous production
			// route live while the pin or members are re-verified.
			if closeErr := s.closeProduction(opCtx, nil); closeErr != nil {
				opErr = closeErr
				return
			}
		}
		var preferred node.ID
		if nodeID != "" {
			readCtx, cancelRead := s.persistCtx(opCtx)
			record, getErr := s.store.GetNode(readCtx, node.ID(nodeID))
			cancelRead()
			if getErr != nil {
				opErr = getErr
				return
			}
			if !record.Node.Enabled {
				opErr = fmt.Errorf("node %s is disabled", nodeID)
				return
			}
			preferred = node.ID(nodeID)
		}

		writeCtx, cancel := s.persistCtx(opCtx)
		if persistErr := s.store.SetDesiredConnectivity(writeCtx, storage.DesiredConnected); persistErr != nil {
			cancel()
			opErr = persistErr
			s.setError(StateCoreError, "could not persist desired connectivity")
			return
		}
		cancel()
		s.setDesired(storage.DesiredConnected)
		s.setRestartSuppressed(false)
		s.setState(StateConnecting, "")
		s.startRoundOrigin(preferred, s.connectOrigin())
	})
	if err == nil && opErr != nil {
		err = opErr
	}
	status, _ := s.Status(ctx)
	return status, err
}

// SelectNode validates a manual node preference and starts a fresh selection
// round. It is equivalent to Reconnect with a specific node.
func (s *Service) SelectNode(ctx context.Context, id string) (Status, error) {
	return s.Reconnect(ctx, id)
}

// RestartCore stops and restarts the supervised core. When restore is true and
// desired connectivity is enabled, a fresh selection round runs afterwards;
// otherwise the core is left stopped and desired connectivity is unchanged.
func (s *Service) RestartCore(ctx context.Context, restore bool) (core.Status, Status, error) {
	var opErr error
	err := s.submit(ctx, func(opCtx context.Context) {
		s.cancelRound()
		s.clearSelection(opCtx)

		cleanupCtx, cancelCleanup := s.detachedOp()
		invalidateErr := s.sel.Invalidate(cleanupCtx)
		cancelCleanup()
		if invalidateErr != nil {
			s.setError(StateCoreError, "fail-closed state could not be verified; stopping core: "+invalidateErr.Error())
		}

		stopCtx, cancelStop := context.WithTimeout(context.Background(), s.cfg.CoreStopTimeout)
		stopErr := s.managedStop(stopCtx)
		cancelStop()
		if stopErr != nil {
			opErr = stopErr
			s.setError(StateCoreError, stopErr.Error())
			return
		}
		// The core is now intentionally stopped: no active health target, and no
		// selected route. Desired connectivity is left unchanged.
		s.sched.Update(healthcheck.Update{})
		if restore && s.desiredConnected() {
			s.setRestartSuppressed(false)
			s.setRouteState(RouteApplyPending, core.Reason{Code: core.ReasonNone})
			s.setState(StateConnecting, "")
			s.startRound("")
			return
		}
		// Explicit no-restore: leave the core stopped, state IDLE (not an error),
		// and suppress implicit reselection until an explicit Connect/Reconnect.
		s.clearLoaded()
		s.setRestartSuppressed(true)
		s.setRouteState(RouteApplyInactive, core.Reason{Code: core.ReasonCoreStopped})
		s.setState(StateIdle, "")
	})
	if err == nil && opErr != nil {
		err = opErr
	}
	coreStatus, _ := s.core.Status(ctx)
	daemonStatus, _ := s.Status(ctx)
	return coreStatus, daemonStatus, err
}

// ListNodes returns node views filtered by the request.
func (s *Service) ListNodes(ctx context.Context, opts ListNodesOptions) ([]NodeView, error) {
	records, err := s.store.ListNodes(ctx, opts.IncludeDisabled)
	if err != nil {
		return nil, err
	}
	selection := s.currentSelection()
	projection, projErr := s.eligibilityForRecords(ctx, records)
	if projErr != nil {
		projection = newEligibilityProjection()
	}
	out := make([]NodeView, 0, len(records))
	for _, record := range records {
		if opts.SubscriptionID != "" && !hasSource(record.Node, opts.SubscriptionID) {
			continue
		}
		if opts.Search != "" && !matchesSearch(record.Node, opts.Search) {
			continue
		}
		out = append(out, s.buildNodeWithSelection(ctx, record, selection, projection))
	}
	return out, nil
}

// GetNode returns one node view.
func (s *Service) GetNode(ctx context.Context, id string) (NodeView, error) {
	record, err := s.store.GetNode(ctx, node.ID(id))
	if err != nil {
		return NodeView{}, err
	}
	projection, projErr := s.eligibilityForPool(ctx)
	if projErr != nil {
		projection = newEligibilityProjection()
	}
	return s.buildNodeWithSelection(ctx, record, s.currentSelection(), projection), nil
}

// AddNode imports a manual node URI, persists it and notifies reconciliation.
func (s *Service) AddNode(ctx context.Context, uri string) (NodeView, bool, error) {
	record, created, err := s.subs.AddManualNode(ctx, uri)
	if err != nil {
		return NodeView{}, false, err
	}
	s.signal(signal{kind: signalMembershipChanged})
	projection, projErr := s.eligibilityForPool(ctx)
	if projErr != nil {
		projection = newEligibilityProjection()
	}
	return s.buildNodeWithSelection(ctx, record, s.currentSelection(), projection), created, nil
}

// NotifyPoolChanged tells the daemon that subscription or node membership
// changed outside its own operations (for example an RPC subscription add,
// remove, enable, disable or refresh, or a node enable/disable). It never
// triggers a latency-only reselection: a healthy active node stays sticky.
func (s *Service) NotifyPoolChanged() {
	s.signal(signal{kind: signalMembershipChanged})
}

// EnableNode enables a stored node and notifies reconciliation.
func (s *Service) EnableNode(ctx context.Context, id string) (NodeView, error) {
	return s.setNodeEnabled(ctx, id, true)
}

// DisableNode disables a stored node and notifies reconciliation.
func (s *Service) DisableNode(ctx context.Context, id string) (NodeView, error) {
	return s.setNodeEnabled(ctx, id, false)
}

func (s *Service) setNodeEnabled(ctx context.Context, id string, enabled bool) (NodeView, error) {
	if err := s.subs.SetNodeEnabled(ctx, node.ID(id), enabled); err != nil {
		return NodeView{}, err
	}
	record, err := s.store.GetNode(ctx, node.ID(id))
	if err != nil {
		return NodeView{}, err
	}
	s.signal(signal{kind: signalMembershipChanged})
	projection, projErr := s.eligibilityForPool(ctx)
	if projErr != nil {
		projection = newEligibilityProjection()
	}
	return s.buildNodeWithSelection(ctx, record, s.currentSelection(), projection), nil
}

func hasSource(n node.Node, subscriptionID string) bool {
	for _, id := range n.Metadata.SubscriptionIDs {
		if id == subscriptionID {
			return true
		}
	}
	return false
}

func matchesSearch(n node.Node, search string) bool {
	if search == "" {
		return true
	}
	needle := lower(search)
	return containsFold(n.Name, needle) || containsFold(string(n.ID), needle) || containsFold(string(n.Protocol), needle)
}

func lower(value string) string {
	out := make([]byte, len(value))
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return string(out)
}

func containsFold(value, needle string) bool {
	return len(needle) == 0 || indexFold(value, needle) >= 0
}

func indexFold(value, needle string) int {
	lv := lower(value)
	for i := 0; i+len(needle) <= len(lv); i++ {
		if lv[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
