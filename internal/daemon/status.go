package daemon

import (
	"context"
	"time"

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
	retryAt := s.retryAt
	retryAttempt := s.retryAttempt
	socksVerifiedAt := s.socksVerifiedAt
	socksLastResult := s.socksLastResult
	socksLastReason := s.socksLastReason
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

	retryPhase := "idle"
	if !retryAt.IsZero() {
		retryPhase = "backoff"
	}
	out := Status{
		State:         state,
		Desired:       desired,
		Core:          coreStatus,
		Selection:     selection,
		SOCKS5Address: s.cfg.SOCKS5Address,
		SOCKS5:        s.socksStatus(coreStatus, socksVerifiedAt, socksLastResult, socksLastReason),
		EventSequence: sequence,
		Revision:      sequence,
		AppVersion:    s.cfg.AppVersion,
		ConfigPath:    s.cfg.ConfigPath,
		LastError:     lastError,
		RetryPhase:    retryPhase,
		RetryAt:       retryAt,
		RetryAttempt:  retryAttempt,
		LogHistory:    s.logHistory(),
	}
	if !startedAt.IsZero() {
		out.Uptime = s.clock.Now().Sub(startedAt)
	}
	return out, nil
}

func (s *Service) socksStatus(coreStatus CoreStatus, verifiedAt time.Time, lastResult core.CheckOutcome, reason core.Reason) Socks5Status {
	status := Socks5Status{
		ConfiguredAddress: s.cfg.SOCKS5Address,
		State:             core.ListenerStateConfigured,
		VerifiedAt:        verifiedAt,
		LastResult:        lastResult,
		Reason:            reason,
	}
	if lastResult == "" {
		status.LastResult = core.CheckNotRun
	}
	switch coreStatus.State {
	case core.StateReady, core.StateDegraded:
		status.State = core.ListenerStateListening
	case core.StateStopped:
		status.State = core.ListenerStateStopped
	case core.StateError:
		status.State = core.ListenerStateError
	default:
		status.State = core.ListenerStateUnknown
	}
	for _, listener := range coreStatus.Listeners {
		if listener.Name != "socks5" {
			continue
		}
		if listener.Listening {
			status.State = core.ListenerStateListening
			if !listener.VerifiedAt.IsZero() {
				status.State = core.ListenerStateVerified
				status.VerifiedAt = listener.VerifiedAt
			}
		} else if coreStatus.State != core.StateError {
			status.State = core.ListenerStateStopped
		}
	}
	return status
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
	// While explicitly disconnected, no selection round has run. Still evaluate
	// static eligibility so imported != eligible remains observable without
	// starting the core or changing sticky/fail-closed behavior.
	if !s.desiredConnected() && len(records) > 0 {
		pool := make([]node.Node, 0, len(records))
		for _, record := range records {
			if record.Node.Enabled && record.InPool {
				pool = append(pool, record.Node)
			}
		}
		_, _, _, _ = s.filterSupported(ctx, pool)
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
	diagnostics, _ := s.CoreDiagnostics(ctx)
	monitor, _ := s.monitorCapabilitiesWith(ctx, capabilities)
	status.TrafficStream = monitor.TrafficStatus
	status.LogStream = monitor.LogStatus
	status.LogSources = cloneLogSources(monitor.LogSources)
	status.LogHistory = monitor.LogHistory
	operations := s.listOperations()
	return Snapshot{
		Status:           status,
		Nodes:            nodes,
		Subscriptions:    subs,
		CoreCapabilities: capabilities,
		CoreDiagnostics:  diagnostics,
		Pool:             summarizePool(nodes),
		Operations:       operations,
		Cursor:           EventCursor{Sequence: sequence, SnapshotID: snapshotID},
	}, nil
}

// buildNodeWithSelection builds a node view using the caller-supplied selection
// snapshot as the single source of truth for the active marker.
func (s *Service) buildNodeWithSelection(ctx context.Context, record storage.NodeRecord, selection *Selection) NodeView {
	active := selection != nil && selection.NodeID == record.Node.ID
	s.mu.Lock()
	excludedReason, excluded := s.excluded[record.Node.ID]
	excludedState := s.excludedState[record.Node.ID]
	eligibleSet := nodeSet(s.eligible)
	_, eligible := eligibleSet[record.Node.ID]
	loaded := s.loaded[record.Node.ID]
	warnings := append([]string(nil), s.warnings[record.Node.ID]...)
	s.mu.Unlock()

	view := NodeView{
		Node:      record.Node,
		Manual:    record.Manual,
		SourceIDs: append([]string(nil), record.Node.Metadata.SubscriptionIDs...),
		Active:    active,
		Health:    s.healthFor(ctx, record.Node),
		Warnings:  mergeStrings(warnings, s.nodeWarnings(record.Node)),
		InPool:    record.InPool,
		Loaded:    loaded,
	}
	if !record.Node.Enabled {
		view.Eligibility = EligibilityDisabled
		view.EligibilityReason = core.Reason{Code: core.ReasonNodeDisabled, Message: "node is administratively disabled"}
	} else if !record.InPool {
		view.Eligibility = EligibilityNotInPool
		view.EligibilityReason = core.Reason{Code: core.ReasonNodeNotInPool, Message: "node is not referenced by an enabled source"}
	} else if excluded {
		reasonCode := core.ReasonNodeIncompatible
		switch excludedState {
		case core.SupportUnknown:
			view.Eligibility = EligibilityUnknown
			reasonCode = core.ReasonCapabilityUnknown
		case core.SupportSupported:
			view.Eligibility = EligibilityCapacityExcluded
			reasonCode = core.ReasonNodeCapacityExceeded
		default:
			view.Eligibility = EligibilityIncompatible
		}
		view.EligibilityReason = core.Reason{Code: reasonCode, Message: excludedReason}
	} else if eligible {
		view.Eligibility = EligibilityEligible
		view.EligibilityReason = core.Reason{Code: core.ReasonNone}
	} else {
		view.Eligibility = EligibilityUnknown
		view.EligibilityReason = core.Reason{Code: core.ReasonCapabilityUnknown, Message: "eligibility has not been evaluated"}
	}

	support := s.core.Supports(record.Node)
	compat := core.CapabilityStatus{Name: "node", Support: core.SupportUnknown}
	if support.Supported {
		compat.Support = core.SupportSupported
		compat.Reason = core.Reason{Code: core.ReasonNone}
	} else {
		compat.Support = core.SupportUnsupported
		if excludedState == core.SupportUnknown {
			compat.Support = core.SupportUnknown
		}
		compat.Reason = core.Reason{Code: core.ReasonNodeIncompatible, Message: support.Reason}
	}
	if !support.Supported && !excluded {
		// Supports is not authoritative before the adapter version check has
		// run. Do not claim UNSUPPORTED without a completed capability decision.
		compat.Support = core.SupportUnknown
		compat.Reason = core.Reason{Code: core.ReasonCapabilityUnknown, Message: support.Reason}
	}
	view.Compatibility = compat
	view.Tested = !view.Health.LastChecked.IsZero() || len(view.Health.Checks) > 0
	switch {
	case loaded:
		view.LoadState = LoadStateLoaded
	case view.Eligibility == EligibilityEligible:
		view.LoadState = LoadStateNotLoaded
	default:
		view.LoadState = LoadStateUnknown
	}
	if until, ok := s.sel.Cooldown(record.Node.ID); ok {
		view.CooldownUntil = until
	}
	return view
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

	// In-progress state is independent of the last completed health. Staleness is
	// also exposed per check; neither overwrites the aggregate health state.
	if live, ok := s.checker.Snapshot(n.ID); ok {
		if live.InProgress {
			health.InProgress = true
			for i := range health.Checks {
				health.Checks[i].Outcome = core.CheckChecking
			}
		} else if !live.Fresh && !live.ConnectivityAt.IsZero() {
			for i := range health.Checks {
				if health.Checks[i].Outcome != core.CheckNotRun && health.Checks[i].Outcome != core.CheckNotNeeded {
					health.Checks[i].Outcome = core.CheckStale
					health.Checks[i].Stale = true
					health.Checks[i].FailureCode = core.Reason{Code: core.ReasonCheckStale}
				}
			}
		}
	}
	return health
}

func inferCheckOutcome(result HealthResult) core.CheckOutcome {
	if result.InProgress {
		return core.CheckChecking
	}
	switch result.State {
	case selector.HealthHealthy:
		return core.CheckPass
	case selector.HealthUnhealthy:
		return core.CheckFail
	case selector.HealthDisabled:
		return core.CheckSkipped
	case selector.HealthIncompatible:
		return core.CheckUnsupported
	}
	if result.FailureReason != "" {
		return core.CheckFail
	}
	return core.CheckNotRun
}

// applyPersistedHealth reconstructs health from persisted records with explicit
// precedence (never map iteration order) so DEGRADED is stable across reads.
func (s *Service) applyPersistedHealth(health *Health, records []storage.HealthRecord) {
	var vpnHealthy, vpnUnhealthy, fallbackHealthy bool
	for _, record := range records {
		result := HealthResult{
			NodeID:         record.NodeID,
			Check:          core.ProbeKind(record.CheckType),
			State:          selector.HealthStatus(record.State),
			Outcome:        core.CheckOutcome(record.Outcome),
			At:             record.At,
			Duration:       record.Duration,
			StatusCode:     record.StatusCode,
			ExpectedStatus: record.ExpectedStatus,
			ErrorCategory:  record.ErrorCategory,
			Target:         record.Target,
			InProgress:     record.InProgress,
			SamplesTotal:   uint32(record.SamplesTotal),
			SamplesFailed:  uint32(record.SamplesFailed),
			FailureReason:  record.FailureReason,
		}
		if result.Outcome == "" {
			result.Outcome = inferCheckOutcome(result)
		}
		if result.FailureReason != "" {
			result.FailureCode = core.Reason{Code: core.ReasonCheckNotRun, Message: result.FailureReason}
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
