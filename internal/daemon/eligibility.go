package daemon

import (
	"context"
	"sort"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/storage"
)

// eligibilityProjection is a pure, snapshot-local decision about which pool
// nodes the configured core can currently load. It is computed from one
// capabilities/diagnostics read and never mutates runtime policy, so a status
// read cannot change reconciliation behaviour.
type eligibilityProjection struct {
	eligible       map[node.ID]struct{}
	excludedReason map[node.ID]core.Reason
	excludedState  map[node.ID]core.SupportState
	warnings       map[node.ID][]string
	support        map[node.ID]core.SupportResult
}

func newEligibilityProjection() eligibilityProjection {
	return eligibilityProjection{
		eligible:       make(map[node.ID]struct{}),
		excludedReason: make(map[node.ID]core.Reason),
		excludedState:  make(map[node.ID]core.SupportState),
		warnings:       make(map[node.ID][]string),
		support:        make(map[node.ID]core.SupportResult),
	}
}

// versionUncertain reports whether the adapter's version/capability gate has not
// produced a trustworthy static-support decision. Only a real version gate
// (blocked availability, or an explicit version mismatch/unverified/detection
// failure) qualifies; a missing diagnostics provider is not a version gate and
// must not hide a definitive Supports=false.
func versionUncertain(diagnostics core.Diagnostics) bool {
	check := diagnostics.VersionCheck
	if check.Availability == core.AvailabilityBlocked {
		return true
	}
	switch check.Reason.Code {
	case core.ReasonVersionMismatch, core.ReasonVersionUnverified, core.ReasonVersionDetectionFailed:
		return true
	}
	return false
}

func versionReason(diagnostics core.Diagnostics) core.Reason {
	reason := diagnostics.VersionCheck.Reason
	if reason.Code == "" {
		reason = core.Reason{Code: core.ReasonCapabilityUnknown, Message: "core version/capability gate is not verified"}
	}
	return reason
}

// evaluateEligibility computes the projection for a pool without touching
// runtime state. Capacity is applied deterministically by node ID so two
// snapshots at the same pool revision agree.
func (s *Service) evaluateEligibility(ctx context.Context, pool []node.Node) (eligibilityProjection, error) {
	projection := newEligibilityProjection()
	capCtx, cancel := context.WithTimeout(ctx, s.config().CoreOpTimeout)
	capabilities, err := s.core.Capabilities(capCtx)
	cancel()
	if err != nil {
		return projection, err
	}
	diagnostics, _ := s.CoreDiagnostics(ctx)
	uncertain := versionUncertain(diagnostics)
	gateReason := versionReason(diagnostics)

	eligible := make([]node.Node, 0, len(pool))
	for _, n := range pool {
		result := s.core.Supports(n)
		projection.support[n.ID] = result
		if len(result.Warnings) > 0 {
			projection.warnings[n.ID] = append([]string(nil), result.Warnings...)
		}
		if result.Supported {
			eligible = append(eligible, n)
			continue
		}
		if uncertain {
			projection.excludedState[n.ID] = core.SupportUnknown
			projection.excludedReason[n.ID] = gateReason
			continue
		}
		message := result.Reason
		if message == "" {
			message = "incompatible with the configured core"
		}
		projection.excludedState[n.ID] = core.SupportUnsupported
		projection.excludedReason[n.ID] = core.Reason{Code: core.ReasonNodeIncompatible, Message: message}
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].ID < eligible[j].ID })

	limit := capabilities.MaxNodes
	if s.config().MaxNodes > 0 && (limit <= 0 || s.config().MaxNodes < limit) {
		limit = s.config().MaxNodes
	}
	if limit > 0 && len(eligible) > limit {
		for _, n := range eligible[limit:] {
			projection.excludedState[n.ID] = core.SupportSupported
			projection.excludedReason[n.ID] = core.Reason{
				Code:    core.ReasonNodeCapacityExceeded,
				Message: "excluded: core node capacity reached",
			}
		}
		eligible = eligible[:limit]
	}
	for _, n := range eligible {
		projection.eligible[n.ID] = struct{}{}
	}
	return projection, nil
}

// eligibilityForPool evaluates the currently stored effective pool. It is used
// for single-node reads where no snapshot record set is available.
func (s *Service) eligibilityForPool(ctx context.Context) (eligibilityProjection, error) {
	pool, err := s.store.Pool(ctx)
	if err != nil {
		return newEligibilityProjection(), err
	}
	return s.evaluateEligibility(ctx, pool)
}

// eligibilityForRecords evaluates the pool implied by a node listing. Disabled
// and out-of-pool records are excluded from the pool input, matching the
// effective-pool definition.
func (s *Service) eligibilityForRecords(ctx context.Context, records []storage.NodeRecord) (eligibilityProjection, error) {
	pool := make([]node.Node, 0, len(records))
	for _, record := range records {
		if record.Node.Enabled && record.InPool {
			pool = append(pool, record.Node)
		}
	}
	return s.evaluateEligibility(ctx, pool)
}

// clearEligibility drops cached runtime exclusion decisions so a later
// reconciliation cannot project a stale pool generation. Snapshot projections
// are already pure, so this only affects cached warning helpers.
func (s *Service) clearEligibility() {
	s.mu.Lock()
	s.eligible = nil
	s.excluded = make(map[node.ID]string)
	s.excludedState = make(map[node.ID]core.SupportState)
	s.warnings = make(map[node.ID][]string)
	s.mu.Unlock()
}

// pruneNodeState bounds per-node in-memory health/check/load maps to the current
// pool so long-lived daemons importing and removing many unique nodes do not
// retain unbounded history.
func (s *Service) pruneNodeState(pool []node.Node) {
	keep := make(map[node.ID]struct{}, len(pool))
	for _, n := range pool {
		keep[n.ID] = struct{}{}
	}
	s.pruneNodeStateIDs(keep)
}

// pruneNodeStateToAll bounds per-node state to every stored node, including
// disabled/orphaned records still visible in the UI. It is safe to call while
// disconnected or restart-suppressed.
func (s *Service) pruneNodeStateToAll(ctx context.Context) {
	records, err := s.store.ListNodes(ctx, true)
	if err != nil {
		return
	}
	keep := make(map[node.ID]struct{}, len(records))
	for _, record := range records {
		keep[record.Node.ID] = struct{}{}
	}
	s.pruneNodeStateIDs(keep)
}

func (s *Service) pruneNodeStateIDs(keep map[node.ID]struct{}) {
	s.mu.Lock()
	for id := range s.lastHealth {
		if _, ok := keep[id]; !ok {
			delete(s.lastHealth, id)
		}
	}
	for id := range s.lastChecks {
		if _, ok := keep[id]; !ok {
			delete(s.lastChecks, id)
		}
	}
	for id := range s.loaded {
		if _, ok := keep[id]; !ok {
			delete(s.loaded, id)
		}
	}
	s.mu.Unlock()
}
