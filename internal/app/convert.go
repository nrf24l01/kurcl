package app

import (
	"time"

	"github.com/nrf24l01/kurcl/internal/config"
	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/daemon"
	"github.com/nrf24l01/kurcl/internal/healthcheck"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/subscription"
)

// daemonConfig maps the user configuration onto the neutral daemon service
// configuration. Health and selector policy stay in their neutral packages; the
// daemon builds the checker/selector/scheduler itself.
func daemonConfig(cfg config.Config, paths config.Paths, version string) daemon.Config {
	return daemon.Config{
		Health:                   healthConfig(cfg.Healthcheck),
		Selector:                 selectorConfig(cfg),
		SubscriptionRefresh:      cfg.Subscriptions.RefreshInterval.Duration(),
		SubscriptionFetchTimeout: cfg.Subscriptions.FetchTimeout.Duration(),
		SubscriptionTick:         30 * time.Second,
		SOCKS5Address:            cfg.SOCKS5.Address(),
		MaxNodes:                 cfg.Core.MaxNodes,
		RetryInitial:             time.Second,
		RetryMax:                 30 * time.Second,
		CoreStartTimeout:         30 * time.Second,
		// Keep the core stop budget below the unit's TimeoutStopSec so the
		// whole shutdown (RPC drain + core termination + DB close) fits.
		CoreStopTimeout: 6 * time.Second,
		CoreOpTimeout:   5 * time.Second,
		EventCapacity:   1024,
		EventQueue:      256,
		AppVersion:      version,
		ConfigPath:      paths.ConfigFile,
		CoreBinaryPath:  cfg.Core.Binary,
	}
}

func healthConfig(c config.HealthcheckConfig) healthcheck.Config {
	return healthcheck.Config{
		ActiveInterval:   c.ActiveInterval.Duration(),
		StandbyInterval:  c.StandbyInterval.Duration(),
		Concurrency:      c.Concurrency,
		FailureThreshold: c.FailureThreshold,
		MaxResultAge:     c.MaxResultAge.Duration(),
		VPNConnect: healthcheck.TargetConfig{
			URL:            c.VPNConnect.URL,
			ExpectedStatus: c.VPNConnect.ExpectedStatus,
			Timeout:        c.VPNConnect.Timeout.Duration(),
			Samples:        1,
			Aggregate:      core.AggregateMedian,
		},
		FallbackConnect: healthcheck.TargetConfig{
			URL:            c.FallbackConnect.URL,
			ExpectedStatus: c.FallbackConnect.ExpectedStatus,
			Timeout:        c.FallbackConnect.Timeout.Duration(),
			Samples:        1,
			Aggregate:      core.AggregateMedian,
		},
		Ping: healthcheck.TargetConfig{
			URL:            c.Ping.URL,
			ExpectedStatus: c.Ping.ExpectedStatus,
			Timeout:        c.Ping.Timeout.Duration(),
			Samples:        c.Ping.Samples,
			Aggregate:      core.AggregateMedian,
		},
	}
}

func selectorConfig(cfg config.Config) selector.Config {
	out := selector.DefaultConfig()
	out.Strategy = selector.Strategy(cfg.Selector.Strategy)
	out.SelectionTimeout = cfg.Selector.SelectionTimeout.Duration()
	out.MaxResultAge = cfg.Healthcheck.MaxResultAge.Duration()
	out.CooldownInitial = cfg.Selector.Cooldown.Initial.Duration()
	out.CooldownMaximum = cfg.Selector.Cooldown.Maximum.Duration()
	out.FailureThreshold = cfg.Healthcheck.FailureThreshold
	out.ProbeConcurrency = cfg.Healthcheck.Concurrency
	out.PingTargets = uniqueTargets(cfg.Healthcheck.Ping.URL, cfg.Healthcheck.FallbackConnect.URL)
	return out
}

func uniqueTargets(values ...string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

// statusFromDaemon converts a neutral daemon status to the RPC contract.
func statusFromDaemon(status daemon.Status) contract.Status {
	return contract.Status{
		State:         contract.DaemonState(status.State),
		Desired:       status.Desired,
		Core:          coreStatusFromDaemon(status.Core),
		Selection:     selectionFromDaemon(status.Selection),
		SOCKS5Address: status.SOCKS5Address,
		SOCKS5:        socks5FromDaemon(status.SOCKS5),
		Uptime:        status.Uptime,
		EventSequence: status.EventSequence,
		Revision:      status.Revision,
		AppVersion:    status.AppVersion,
		ConfigPath:    status.ConfigPath,
		LastError:     status.LastError,
		RetryPhase:    status.RetryPhase,
		RetryAt:       status.RetryAt,
		RetryAttempt:  status.RetryAttempt,
		TrafficStream: copyCapabilityStatus(status.TrafficStream),
		LogStream:     copyCapabilityStatus(status.LogStream),
		LogHistory:    logHistoryFromDaemon(status.LogHistory),
		LogSources:    logSourcesFromDaemon(status.LogSources),
		Routing:       routingStatusFromDaemon(status.Routing),
	}
}

func routingStatusFromDaemon(status daemon.RoutingStatus) contract.RoutingStatus {
	members := make([]string, 0, len(status.Members))
	for _, id := range status.Members {
		members = append(members, string(id))
	}
	modes := append([]core.RouteMode(nil), status.SupportedModes...)
	return contract.RoutingStatus{
		ConfiguredMode:      status.ConfiguredMode,
		EffectiveMode:       status.EffectiveMode,
		Generation:          status.Generation,
		EffectiveGeneration: status.EffectiveGeneration,
		State:               contract.RouteApplyState(status.State),
		Reason:              status.Reason,
		PinnedID:            string(status.PinnedID),
		ActiveID:            string(status.ActiveID),
		Members:             members,
		SupportedModes:      modes,
		LiveMembership:      status.LiveMembership,
		Supported:           status.Supported,
		CapabilityReason:    status.CapabilityReason,
	}
}

func socks5FromDaemon(status daemon.Socks5Status) contract.Socks5Status {
	return contract.Socks5Status{
		ConfiguredAddress: status.ConfiguredAddress,
		State:             status.State,
		VerifiedAt:        status.VerifiedAt,
		LastResult:        status.LastResult,
		Reason:            status.Reason,
	}
}

func logHistoryFromDaemon(history daemon.LogHistory) contract.LogHistory {
	return contract.LogHistory{
		Capacity:      history.Capacity,
		Retained:      history.Retained,
		FirstSequence: history.FirstSequence,
		LastSequence:  history.LastSequence,
		Dropped:       history.Dropped,
	}
}

func logSourcesFromDaemon(sources []daemon.LogSourceStatus) []contract.LogSourceStatus {
	out := make([]contract.LogSourceStatus, len(sources))
	for i, source := range sources {
		out[i] = contract.LogSourceStatus{Source: source.Source, Status: copyCapabilityStatus(source.Status)}
	}
	return out
}

func copyCapabilityStatus(status core.CapabilityStatus) core.CapabilityStatus {
	return status
}

func operationFromDaemon(op daemon.Operation) contract.Operation {
	return contract.Operation{
		ID:          op.ID,
		Kind:        string(op.Kind),
		State:       string(op.State),
		EntityIDs:   append([]string(nil), op.EntityIDs...),
		Progress:    contract.Progress{Completed: op.Progress.Completed, Total: op.Progress.Total},
		AcceptedAt:  op.AcceptedAt,
		StartedAt:   op.StartedAt,
		CompletedAt: op.CompletedAt,
		Error:       op.Error,
	}
}

func operationsFromDaemon(operations []daemon.Operation) []contract.Operation {
	out := make([]contract.Operation, len(operations))
	for i, op := range operations {
		out[i] = operationFromDaemon(op)
	}
	return out
}

func coreStatusFromDaemon(status daemon.CoreStatus) contract.CoreStatus {
	return contract.CoreStatus{
		ID:        status.ID,
		Version:   status.Version,
		State:     status.State,
		Listeners: append([]core.ListenerStatus(nil), status.Listeners...),
		Since:     status.Since,
		LastError: status.LastError,
	}
}

func selectionFromDaemon(selection *daemon.Selection) *contract.Selection {
	if selection == nil {
		return nil
	}
	return &contract.Selection{
		NodeID:     string(selection.NodeID),
		Generation: selection.Generation,
		SelectedAt: selection.SelectedAt,
	}
}

func cursorFromDaemon(cursor daemon.EventCursor) contract.EventCursor {
	return contract.EventCursor{Sequence: cursor.Sequence, SnapshotID: cursor.SnapshotID}
}

func cursorToDaemon(cursor contract.EventCursor) daemon.EventCursor {
	return daemon.EventCursor{Sequence: cursor.Sequence, SnapshotID: cursor.SnapshotID}
}

func snapshotFromDaemon(snapshot daemon.Snapshot) contract.Snapshot {
	nodes := make([]contract.Node, 0, len(snapshot.Nodes))
	for _, view := range snapshot.Nodes {
		nodes = append(nodes, nodeFromDaemon(view))
	}
	return contract.Snapshot{
		Status:           statusFromDaemon(snapshot.Status),
		Nodes:            nodes,
		Subscriptions:    append([]subscription.SubscriptionView(nil), snapshot.Subscriptions...),
		CoreCapabilities: snapshot.CoreCapabilities,
		CoreDiagnostics:  snapshot.CoreDiagnostics,
		Pool:             poolFromDaemon(snapshot.Pool),
		Operations:       operationsFromDaemon(snapshot.Operations),
		Cursor:           cursorFromDaemon(snapshot.Cursor),
	}
}

func poolFromDaemon(pool daemon.PoolSummary) contract.PoolSummary {
	return contract.PoolSummary{
		Imported:     pool.Imported,
		Eligible:     pool.Eligible,
		Loaded:       pool.Loaded,
		Tested:       pool.Tested,
		Healthy:      pool.Healthy,
		Degraded:     pool.Degraded,
		Failed:       pool.Failed,
		Untested:     pool.Untested,
		Incompatible: pool.Incompatible,
		Disabled:     pool.Disabled,
	}
}

func nodeFromDaemon(view daemon.NodeView) contract.Node {
	return contract.Node{
		Node:              view.Node,
		Manual:            view.Manual,
		SourceIDs:         append([]string(nil), view.SourceIDs...),
		Active:            view.Active,
		BalancedMember:    view.BalancedMember,
		Pinned:            view.Pinned,
		Health:            healthFromDaemon(view.Health),
		Warnings:          append([]string(nil), view.Warnings...),
		Eligibility:       string(view.Eligibility),
		EligibilityReason: view.EligibilityReason,
		LoadState:         string(view.LoadState),
		Compatibility:     view.Compatibility,
		Tested:            view.Tested,
		Loaded:            view.Loaded,
		InPool:            view.InPool,
		CooldownUntil:     view.CooldownUntil,
	}
}

func healthFromDaemon(health daemon.Health) contract.Health {
	checks := make([]contract.HealthResult, 0, len(health.Checks))
	for _, check := range health.Checks {
		checks = append(checks, healthResultFromDaemon(check))
	}
	return contract.Health{
		State:       health.State,
		Reason:      health.Reason,
		Latency:     copyDuration(health.Latency),
		LastChecked: health.LastChecked,
		Checks:      checks,
	}
}

func healthResultFromDaemon(result daemon.HealthResult) contract.HealthResult {
	return contract.HealthResult{
		NodeID:         string(result.NodeID),
		Check:          result.Check,
		State:          result.State,
		Outcome:        result.Outcome,
		At:             result.At,
		Duration:       result.Duration,
		Latency:        copyDuration(result.Latency),
		StatusCode:     result.StatusCode,
		ExpectedStatus: result.ExpectedStatus,
		ErrorCategory:  result.ErrorCategory,
		Target:         result.Target,
		InProgress:     result.InProgress,
		Stale:          result.Stale,
		SamplesTotal:   result.SamplesTotal,
		SamplesFailed:  result.SamplesFailed,
		FailureReason:  result.FailureReason,
		FailureCode:    result.FailureCode,
	}
}

func testEventFromDaemon(event daemon.TestEvent) contract.TestEvent {
	out := contract.TestEvent{
		NodeID:   string(event.NodeID),
		Check:    event.Check,
		Progress: contract.Progress{Completed: event.Progress.Completed, Total: event.Progress.Total},
		Error:    event.Error,
		Done:     event.Done,
	}
	if event.Result != nil {
		result := healthResultFromTestResult(*event.Result)
		out.Result = &result
	}
	if event.Operation != nil {
		op := operationFromDaemon(*event.Operation)
		out.Operation = &op
	}
	return out
}

func healthResultFromTestResult(result daemon.TestResult) contract.HealthResult {
	outcome := result.Outcome
	if outcome == "" {
		outcome = core.CheckFail
		if result.Status == selector.HealthHealthy || result.Status == selector.HealthDegraded {
			outcome = core.CheckPass
		}
	}
	return contract.HealthResult{
		NodeID:         string(result.NodeID),
		Check:          result.Kind,
		State:          result.Status,
		Outcome:        outcome,
		At:             result.At,
		Duration:       result.Duration,
		Latency:        copyDuration(result.Latency),
		StatusCode:     result.StatusCode,
		ExpectedStatus: result.ExpectedStatus,
		ErrorCategory:  result.Failure,
		Target:         result.Target,
		SamplesTotal:   uint32(result.SamplesTotal),
		SamplesFailed:  uint32(result.SamplesFailed),
		FailureReason:  result.Failure,
		FailureCode:    result.FailureCode,
	}
}

func eventFromDaemon(event daemon.Event) contract.Event {
	out := contract.Event{
		Sequence:   event.Sequence,
		At:         event.At,
		SnapshotID: event.SnapshotID,
		Kind:       contract.EventKind(event.Kind),
	}
	if event.Status != nil {
		status := statusFromDaemon(*event.Status)
		out.Status = &status
	}
	if event.Selection != nil {
		out.Selection = selectionFromDaemon(event.Selection)
	}
	if event.NodesChanged != nil {
		changed := make([]string, 0, len(event.NodesChanged.ChangedNodeIDs))
		for _, id := range event.NodesChanged.ChangedNodeIDs {
			changed = append(changed, string(id))
		}
		out.NodesChanged = &contract.NodesChanged{
			Revision:       event.NodesChanged.Revision,
			ChangedNodeIDs: changed,
			FullResync:     event.NodesChanged.FullResync,
		}
	}
	if event.SubscriptionsChanged != nil {
		out.SubscriptionsChanged = &contract.SubscriptionsChanged{
			Revision:               event.SubscriptionsChanged.Revision,
			ChangedSubscriptionIDs: append([]string(nil), event.SubscriptionsChanged.ChangedSubscriptionIDs...),
			FullResync:             event.SubscriptionsChanged.FullResync,
		}
	}
	if event.CoreLifecycle != nil {
		out.CoreLifecycle = &contract.CoreLifecycleEvent{
			At:         event.CoreLifecycle.At,
			CoreID:     event.CoreLifecycle.CoreID,
			Event:      event.CoreLifecycle.Event,
			Generation: event.CoreLifecycle.Generation,
			Message:    event.CoreLifecycle.Message,
		}
	}
	if event.Log != nil {
		record := logRecordFromDaemon(*event.Log)
		out.Log = &record
	}
	if event.Traffic != nil {
		sample := *event.Traffic
		out.Traffic = &sample
	}
	if event.Resync != nil {
		out.Resync = &contract.ResyncRequired{
			Reason:       event.Resync.Reason,
			Latest:       cursorFromDaemon(event.Resync.Latest),
			ReasonDetail: core.Reason{Code: core.ReasonCapabilityUnknown, Message: event.Resync.Reason},
		}
	}
	return out
}

func logRecordFromDaemon(record daemon.LogRecord) contract.LogRecord {
	return contract.LogRecord{
		At:            record.At,
		Level:         record.Level,
		Source:        record.Source,
		Message:       record.Message,
		Fields:        cloneFields(record.Fields),
		Sequence:      record.Sequence,
		Truncated:     record.Truncated,
		DroppedBefore: record.DroppedBefore,
	}
}

func monitorCapabilitiesFromDaemon(caps daemon.MonitorCapabilities) contract.MonitorCapabilities {
	return contract.MonitorCapabilities{
		Traffic:         caps.Traffic,
		Logs:            caps.Logs,
		Lifecycle:       caps.Lifecycle,
		TrafficStatus:   caps.TrafficStatus,
		LogStatus:       caps.LogStatus,
		CoreLogsStatus:  caps.CoreLogsStatus,
		LifecycleStatus: caps.LifecycleStatus,
		LogSources:      logSourcesFromDaemon(caps.LogSources),
		LogHistory:      logHistoryFromDaemon(caps.LogHistory),
	}
}

func configViewFromDaemon(view daemon.ConfigView) contract.ConfigView {
	categories := make([]contract.ConfigCategory, 0, len(view.Categories))
	for _, category := range view.Categories {
		fields := make([]contract.ConfigField, 0, len(category.Fields))
		for _, field := range category.Fields {
			fields = append(fields, contract.ConfigField{
				Key: field.Key, Label: field.Label, Value: field.Value,
				ReadOnly: field.ReadOnly, Secret: field.Secret,
				Kind: field.Kind, Options: append([]string(nil), field.Options...),
			})
		}
		categories = append(categories, contract.ConfigCategory{Name: category.Name, Label: category.Label, Fields: fields})
	}
	return contract.ConfigView{
		YAML:            view.YAML,
		Path:            view.Path,
		Warnings:        append([]string(nil), view.Warnings...),
		Revision:        view.Revision,
		ReadOnly:        view.ReadOnly,
		Categories:      categories,
		Status:          contract.ConfigApplyState(view.Status),
		RestartRequired: append([]string(nil), view.RestartRequired...),
	}
}

func reloadResultFromDaemon(result daemon.ReloadResult) contract.ReloadResult {
	// Warnings keep the human-readable explanation; RestartRequired is also
	// exposed as typed fields for the UI.
	warnings := make([]string, 0, len(result.Warnings)+len(result.RestartRequired))
	for _, item := range result.RestartRequired {
		warnings = append(warnings, "restart required: "+item)
	}
	warnings = append(warnings, result.Warnings...)
	return contract.ReloadResult{
		Applied:              result.Applied,
		RequiresConfirmation: result.RequiresConfirmation,
		Disruptive:           append([]string(nil), result.Disruptive...),
		Warnings:             warnings,
		Status:               statusFromDaemon(result.Status),
		Revision:             result.Revision,
		ApplyState:           contract.ConfigApplyState(result.ApplyState),
		RestartRequired:      append([]string(nil), result.RestartRequired...),
	}
}

func copyDuration(value *time.Duration) *time.Duration {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneFields(fields map[string]string) map[string]string {
	if len(fields) == 0 {
		return nil
	}
	out := make(map[string]string, len(fields))
	for key, value := range fields {
		out[key] = value
	}
	return out
}

func configUpdateResultFromDaemon(result daemon.ConfigUpdateResult) contract.ConfigUpdateResult {
	return contract.ConfigUpdateResult{
		Saved:           result.Saved,
		Revision:        result.Revision,
		Warnings:        append([]string(nil), result.Warnings...),
		ApplyState:      contract.ConfigApplyState(result.ApplyState),
		RestartRequired: append([]string(nil), result.RestartRequired...),
		View:            configViewFromDaemon(result.View),
		Status:          statusFromDaemon(result.Status),
	}
}
