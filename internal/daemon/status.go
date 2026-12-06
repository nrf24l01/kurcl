package daemon

import (
	"context"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
)

// Status returns the current redacted daemon status. Desired connectivity, the
// actual core state and the confirmed selection are kept distinct.
func (s *Service) Status(ctx context.Context) (Status, error) {
	sequence, _ := s.hub.Latest()
	return s.statusWithSequence(ctx, sequence)
}

// statusWithSequence builds a status stamped with an already-captured event
// sequence, so Snapshot can keep its cursor and data coherent.
func (s *Service) statusWithSequence(ctx context.Context, sequence uint64) (Status, error) {
	s.mu.Lock()
	state := s.state
	desired := s.desired
	selection := cloneSelection(s.selection)
	lastError := s.lastError
	startedAt := s.startedAt
	s.mu.Unlock()

	coreStatus := CoreStatus{ID: s.core.ID(), State: core.StateError}
	if live, err := s.core.Status(ctx); err == nil {
		coreStatus = CoreStatus{
			ID:        live.CoreID,
			Version:   live.Version,
			State:     live.State,
			PID:       live.PID,
			Listeners: append([]core.ListenerStatus(nil), live.Listeners...),
			Since:     live.Since,
			LastError: live.LastError,
		}
		if coreStatus.ID == "" {
			coreStatus.ID = s.core.ID()
		}
	} else {
		coreStatus.LastError = err.Error()
	}

	out := Status{
		State:         state,
		Desired:       desired,
		Core:          coreStatus,
		Selection:     selection,
		SOCKS5Address: s.cfg.SOCKS5Address,
		EventSequence: sequence,
		AppVersion:    s.cfg.AppVersion,
		ConfigPath:    s.cfg.ConfigPath,
		LastError:     lastError,
	}
	if !startedAt.IsZero() {
		out.Uptime = s.clock.Now().Sub(startedAt)
	}
	return out, nil
}

// Snapshot returns an internally consistent view plus a replay cursor.
//
// The cursor is captured before any data is read, so every change that happens
// while the snapshot is being built is published at a sequence strictly greater
// than the cursor and will be replayed to a client resuming from it. Status and
// NodeView.Active share one selection snapshot so they can never disagree.
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	sequence, snapshotID := s.hub.Latest()
	status, err := s.statusWithSequence(ctx, sequence)
	if err != nil {
		return Snapshot{}, err
	}
	records, err := s.store.ListNodes(ctx, true)
	if err != nil {
		return Snapshot{}, err
	}
	selection := status.Selection
	nodes := make([]NodeView, 0, len(records))
	for _, record := range records {
		nodes = append(nodes, s.buildNodeWithSelection(ctx, record, selection))
	}
	subs, err := s.subs.ListSubscriptions(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	capabilities, _ := s.core.Capabilities(ctx)
	return Snapshot{
		Status:           status,
		Nodes:            nodes,
		Subscriptions:    subs,
		CoreCapabilities: capabilities,
		Cursor:           EventCursor{Sequence: sequence, SnapshotID: snapshotID},
	}, nil
}

// buildNodeWithSelection builds a node view using the caller-supplied selection
// snapshot as the single source of truth for the active marker.
func (s *Service) buildNodeWithSelection(ctx context.Context, record storage.NodeRecord, selection *Selection) NodeView {
	active := selection != nil && selection.NodeID == record.Node.ID
	return NodeView{
		Node:      record.Node,
		Manual:    record.Manual,
		SourceIDs: append([]string(nil), record.Node.Metadata.SubscriptionIDs...),
		Active:    active,
		Health:    s.healthFor(ctx, record.Node),
		Warnings:  s.nodeWarnings(record.Node),
	}
}

// healthFor returns the last known health for a node, preferring the in-memory
// scheduler snapshot and cached checks and falling back to persisted records
// (for example after a restart). This avoids a per-node ListHealth call once
// checks have run.
func (s *Service) healthFor(ctx context.Context, n node.Node) Health {
	health := Health{State: selector.HealthUnknown}
	if !n.Enabled {
		health.State = selector.HealthDisabled
		return health
	}

	s.mu.Lock()
	snapshot, ok := s.lastHealth[n.ID]
	checks := append([]HealthResult(nil), s.lastChecks[n.ID]...)
	s.mu.Unlock()

	if ok {
		health.State = snapshot.Status
		health.Reason = snapshot.LastFailure
		health.LastChecked = snapshot.ConnectivityAt
		if snapshot.Ping.Valid && snapshot.Ping.Latency > 0 {
			latency := snapshot.Ping.Latency
			health.Latency = &latency
		}
		health.Checks = checks
	} else {
		records, err := s.store.ListHealth(ctx, n.ID)
		if err != nil {
			return health
		}
		s.applyPersistedHealth(&health, records)
	}

	// In-progress state is independent of the last completed health.
	if live, ok := s.checker.Snapshot(n.ID); ok && live.InProgress {
		health.InProgress = true
	}
	return health
}

// applyPersistedHealth reconstructs health from persisted records with explicit
// precedence (never map iteration order) so DEGRADED is stable across reads.
func (s *Service) applyPersistedHealth(health *Health, records []storage.HealthRecord) {
	var vpnHealthy, vpnUnhealthy, fallbackHealthy bool
	for _, record := range records {
		result := HealthResult{
			NodeID:        record.NodeID,
			Check:         core.ProbeKind(record.CheckType),
			State:         selector.HealthStatus(record.State),
			At:            record.At,
			Duration:      record.Duration,
			StatusCode:    record.StatusCode,
			ErrorCategory: record.ErrorCategory,
			Target:        record.Target,
			InProgress:    record.InProgress,
			SamplesTotal:  uint32(record.SamplesTotal),
			SamplesFailed: uint32(record.SamplesFailed),
			FailureReason: record.FailureReason,
		}
		if record.HasLatency && record.Latency > 0 {
			latency := record.Latency
			result.Latency = &latency
			if record.CheckType == string(core.ProbePing) {
				health.Latency = &latency
			}
		}
		health.Checks = append(health.Checks, result)
		if record.At.After(health.LastChecked) {
			health.LastChecked = record.At
		}
		switch record.CheckType {
		case string(core.ProbeVPNConnect):
			switch record.State {
			case string(selector.HealthHealthy):
				vpnHealthy = true
			case string(selector.HealthUnhealthy):
				vpnUnhealthy = true
				if health.Reason == "" {
					health.Reason = record.FailureReason
				}
			}
		case string(core.ProbeFallbackConnect):
			if record.State == string(selector.HealthHealthy) {
				fallbackHealthy = true
			}
		}
	}
	switch {
	case vpnHealthy:
		health.State = selector.HealthHealthy
	case fallbackHealthy:
		health.State = selector.HealthDegraded
	case vpnUnhealthy:
		health.State = selector.HealthUnhealthy
	}
}

// nodeWarnings reports actionable incompatibility reasons for a node, preferring
// the cached result computed during filtering.
func (s *Service) nodeWarnings(n node.Node) []string {
	s.mu.Lock()
	reason, excluded := s.excluded[n.ID]
	cached := append([]string(nil), s.warnings[n.ID]...)
	s.mu.Unlock()
	if excluded {
		return append([]string{reason}, cached...)
	}
	if cached != nil {
		return cached
	}
	result := s.core.Supports(n)
	if result.Supported {
		return append([]string(nil), result.Warnings...)
	}
	warnings := append([]string(nil), result.Warnings...)
	if result.Reason != "" {
		warnings = append(warnings, result.Reason)
	}
	return warnings
}

func cloneSelection(selection *Selection) *Selection {
	if selection == nil {
		return nil
	}
	copy := *selection
	return &copy
}
