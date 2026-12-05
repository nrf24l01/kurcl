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
	s.mu.Lock()
	state := s.state
	desired := s.desired
	selection := cloneSelection(s.selection)
	lastError := s.lastError
	startedAt := s.startedAt
	s.mu.Unlock()

	status := CoreStatus{ID: s.core.ID(), State: core.StateError}
	if live, err := s.core.Status(ctx); err == nil {
		status = CoreStatus{
			ID:        live.CoreID,
			Version:   live.Version,
			State:     live.State,
			PID:       live.PID,
			Listeners: append([]core.ListenerStatus(nil), live.Listeners...),
			Since:     live.Since,
			LastError: live.LastError,
		}
		if status.ID == "" {
			status.ID = s.core.ID()
		}
	} else {
		status.LastError = err.Error()
	}
	sequence, _ := s.hub.Latest()

	out := Status{
		State:         state,
		Desired:       desired,
		Core:          status,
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
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	status, err := s.Status(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	records, err := s.store.ListNodes(ctx, true)
	if err != nil {
		return Snapshot{}, err
	}
	nodes := make([]NodeView, 0, len(records))
	for _, record := range records {
		nodes = append(nodes, s.buildNode(ctx, record))
	}
	subs, err := s.subs.ListSubscriptions(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	capabilities, _ := s.core.Capabilities(ctx)
	sequence, snapshotID := s.hub.Latest()
	status.EventSequence = sequence
	return Snapshot{
		Status:           status,
		Nodes:            nodes,
		Subscriptions:    subs,
		CoreCapabilities: capabilities,
		Cursor:           EventCursor{Sequence: sequence, SnapshotID: snapshotID},
	}, nil
}

func (s *Service) buildNode(ctx context.Context, record storage.NodeRecord) NodeView {
	activeID, _ := s.sel.Active()
	return NodeView{
		Node:      record.Node,
		Manual:    record.Manual,
		SourceIDs: append([]string(nil), record.Node.Metadata.SubscriptionIDs...),
		Active:    activeID != "" && record.Node.ID == activeID,
		Health:    s.healthFor(ctx, record.Node),
		Warnings:  s.nodeWarnings(record.Node),
	}
}

// healthFor returns the last known health for a node, preferring the in-memory
// scheduler snapshot and falling back to persisted records.
func (s *Service) healthFor(ctx context.Context, n node.Node) Health {
	health := Health{State: selector.HealthUnknown}
	if !n.Enabled {
		health.State = selector.HealthDisabled
		return health
	}
	s.mu.Lock()
	snapshot, ok := s.lastHealth[n.ID]
	activeID := ""
	if s.selection != nil {
		activeID = string(s.selection.NodeID)
	}
	s.mu.Unlock()
	_ = activeID

	if ok {
		health.State = snapshot.Status
		health.Reason = snapshot.LastFailure
		health.LastChecked = snapshot.ConnectivityAt
		if snapshot.Ping.Valid && snapshot.Ping.Latency > 0 {
			latency := snapshot.Ping.Latency
			health.Latency = &latency
		}
	}
	records, err := s.store.ListHealth(ctx, n.ID)
	if err != nil {
		return health
	}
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
		}
		health.Checks = append(health.Checks, result)
		if record.At.After(health.LastChecked) {
			health.LastChecked = record.At
		}
	}
	if health.State == selector.HealthUnknown {
		for _, record := range records {
			switch {
			case record.CheckType == string(core.ProbeVPNConnect) && record.State == string(selector.HealthHealthy):
				health.State = selector.HealthHealthy
			case record.CheckType == string(core.ProbeFallbackConnect) && record.State == string(selector.HealthHealthy) && health.State != selector.HealthHealthy:
				health.State = selector.HealthDegraded
			case record.CheckType == string(core.ProbeVPNConnect) && record.State == string(selector.HealthUnhealthy):
				health.State = selector.HealthUnhealthy
				health.Reason = record.FailureReason
			}
		}
	}
	return health
}

// nodeWarnings reports actionable incompatibility reasons for a node.
func (s *Service) nodeWarnings(n node.Node) []string {
	s.mu.Lock()
	reason, excluded := s.excluded[n.ID]
	s.mu.Unlock()
	if excluded {
		return []string{reason}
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
