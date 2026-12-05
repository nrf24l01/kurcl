package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// Connect enables desired connectivity, persists it and starts an automatic
// selection round. It does not require an immediate successful selection:
// CONNECTING/FAILOVER/NO_AVAILABLE_NODES are valid results.
func (s *Service) Connect(ctx context.Context) (Status, error) {
	if err := s.store.SetDesiredConnectivity(ctx, storage.DesiredConnected); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	s.desired = storage.DesiredConnected
	s.mu.Unlock()
	s.setState(StateConnecting, "")
	s.startRound("")
	return s.Status(ctx)
}

// Disconnect persists explicit disconnect and fails production traffic closed.
// It leaves the control plane and the core process available for a later
// connect, unless fail-closed cleanup itself cannot be verified.
func (s *Service) Disconnect(ctx context.Context) (Status, error) {
	s.cancelRound()
	if err := s.store.SetDesiredConnectivity(ctx, storage.DesiredDisconnected); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	s.desired = storage.DesiredDisconnected
	s.mu.Unlock()
	s.setState(StateStopping, "")
	err := s.submit(ctx, func(opCtx context.Context) {
		defer s.setState(StateIdle, "")
		if status, statusErr := s.core.Status(opCtx); statusErr == nil && status.State.Ready() {
			if rejectErr := s.sel.Invalidate(opCtx); rejectErr != nil {
				s.stopCoreFailClosed(rejectErr)
				return
			}
		}
		s.clearSelection(opCtx)
		s.sched.Update(healthcheck.Update{})
		s.publishNodesChanged(nil, true)
	})
	if err != nil {
		return s.Status(ctx)
	}
	return s.Status(ctx)
}

// Reconnect starts a fresh selection round. A non-empty nodeID is a validated
// manual preference; it becomes sticky only after a successful probe, select,
// confirmation and production-path verification.
func (s *Service) Reconnect(ctx context.Context, nodeID string) (Status, error) {
	s.cancelRound()
	if err := s.store.SetDesiredConnectivity(ctx, storage.DesiredConnected); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	s.desired = storage.DesiredConnected
	s.mu.Unlock()
	s.setState(StateConnecting, "")
	if nodeID != "" {
		record, err := s.store.GetNode(ctx, node.ID(nodeID))
		if err != nil {
			return Status{}, err
		}
		if !record.Node.Enabled {
			return Status{}, fmt.Errorf("node %s is disabled", nodeID)
		}
	}
	s.startRound(node.ID(nodeID))
	return s.Status(ctx)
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
	s.cancelRound()
	var opErr error
	err := s.submit(ctx, func(opCtx context.Context) {
		s.clearSelection(opCtx)
		_ = s.sel.Invalidate(opCtx)
		stopCtx, cancel := context.WithTimeout(context.Background(), s.cfg.CoreStopTimeout)
		stopErr := s.core.Stop(stopCtx)
		cancel()
		if stopErr != nil {
			s.setError(StateCoreError, stopErr.Error())
			opErr = stopErr
			return
		}
		if restore && s.desiredConnected() {
			s.setState(StateConnecting, "")
		} else {
			s.setState(StateIdle, "")
		}
	})
	if err == nil && restore && s.desiredConnected() {
		s.startRound("")
	}
	coreStatus, _ := s.core.Status(ctx)
	daemonStatus, _ := s.Status(ctx)
	return coreStatus, daemonStatus, errors.Join(err, opErr)
}

// ListNodes returns node views filtered by the request.
func (s *Service) ListNodes(ctx context.Context, opts ListNodesOptions) ([]NodeView, error) {
	records, err := s.store.ListNodes(ctx, opts.IncludeDisabled)
	if err != nil {
		return nil, err
	}
	out := make([]NodeView, 0, len(records))
	for _, record := range records {
		if opts.SubscriptionID != "" && !hasSource(record.Node, opts.SubscriptionID) {
			continue
		}
		if opts.Search != "" && !matchesSearch(record.Node, opts.Search) {
			continue
		}
		out = append(out, s.buildNode(ctx, record))
	}
	return out, nil
}

// GetNode returns one node view.
func (s *Service) GetNode(ctx context.Context, id string) (NodeView, error) {
	record, err := s.store.GetNode(ctx, node.ID(id))
	if err != nil {
		return NodeView{}, err
	}
	return s.buildNode(ctx, record), nil
}

// AddNode imports a manual node URI, persists it and notifies reconciliation.
func (s *Service) AddNode(ctx context.Context, uri string) (NodeView, bool, error) {
	record, created, err := s.subs.AddManualNode(ctx, uri)
	if err != nil {
		return NodeView{}, false, err
	}
	s.signal(signal{kind: signalMembershipChanged})
	return s.buildNode(ctx, record), created, nil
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
	return s.buildNode(ctx, record), nil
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
