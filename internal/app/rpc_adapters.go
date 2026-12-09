package app

import (
	"context"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/daemon"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
)

// The Runtime satisfies contract.Daemon by delegating to the neutral daemon
// service and converting its DTOs. No policy decisions live here.

// Status returns the current redacted daemon status.
func (r *Runtime) Status(ctx context.Context) (contract.Status, error) {
	status, err := r.service.Status(ctx)
	if err != nil {
		return contract.Status{}, err
	}
	return statusFromDaemon(status), nil
}

// Snapshot returns an internally consistent view plus a replay cursor. Refresh
// operations owned by the composition root are merged into the same projection.
func (r *Runtime) Snapshot(ctx context.Context) (contract.Snapshot, error) {
	snapshot, err := r.service.Snapshot(ctx)
	if err != nil {
		return contract.Snapshot{}, err
	}
	converted := snapshotFromDaemon(snapshot)
	converted.Operations = append(converted.Operations, r.appOperations()...)
	return converted, nil
}

// Connect enables desired connectivity and starts an automatic selection round.
func (r *Runtime) Connect(ctx context.Context) (contract.Status, error) {
	status, err := r.service.Connect(ctx)
	if err != nil {
		return contract.Status{}, err
	}
	return statusFromDaemon(status), nil
}

// Disconnect persists explicit disconnect and fails production traffic closed.
func (r *Runtime) Disconnect(ctx context.Context) (contract.Status, error) {
	status, err := r.service.Disconnect(ctx)
	if err != nil {
		return contract.Status{}, err
	}
	return statusFromDaemon(status), nil
}

// Reconnect starts a fresh selection round, optionally preferring one node.
func (r *Runtime) Reconnect(ctx context.Context, nodeID string) (contract.Status, error) {
	status, err := r.service.Reconnect(ctx, nodeID)
	if err != nil {
		return contract.Status{}, err
	}
	return statusFromDaemon(status), nil
}

// ListNodes returns daemon-owned node views.
func (r *Runtime) ListNodes(ctx context.Context, opts contract.ListNodesOptions) ([]contract.Node, error) {
	views, err := r.service.ListNodes(ctx, daemon.ListNodesOptions{
		IncludeDisabled: opts.IncludeDisabled,
		Search:          opts.Search,
		SubscriptionID:  opts.SubscriptionID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]contract.Node, 0, len(views))
	for _, view := range views {
		out = append(out, nodeFromDaemon(view))
	}
	return out, nil
}

// GetNode returns one node view.
func (r *Runtime) GetNode(ctx context.Context, id string) (contract.Node, error) {
	view, err := r.service.GetNode(ctx, id)
	if err != nil {
		return contract.Node{}, err
	}
	return nodeFromDaemon(view), nil
}

// AddNode imports one manual URI and notifies reconciliation.
func (r *Runtime) AddNode(ctx context.Context, uri string) (contract.Node, bool, error) {
	view, created, err := r.service.AddNode(ctx, uri)
	if err != nil {
		return contract.Node{}, false, err
	}
	return nodeFromDaemon(view), created, nil
}

// SelectNode validates and applies a manual preference through a full round.
func (r *Runtime) SelectNode(ctx context.Context, id string) (contract.Status, error) {
	status, err := r.service.SelectNode(ctx, id)
	if err != nil {
		return contract.Status{}, err
	}
	return statusFromDaemon(status), nil
}

// EnableNode enables a stored node and notifies reconciliation.
func (r *Runtime) EnableNode(ctx context.Context, id string) (contract.Node, error) {
	view, err := r.service.EnableNode(ctx, id)
	if err != nil {
		return contract.Node{}, err
	}
	return nodeFromDaemon(view), nil
}

// DisableNode disables a stored node and notifies reconciliation.
func (r *Runtime) DisableNode(ctx context.Context, id string) (contract.Node, error) {
	view, err := r.service.DisableNode(ctx, id)
	if err != nil {
		return contract.Node{}, err
	}
	return nodeFromDaemon(view), nil
}

// TestNodes runs explicit per-node checks with real progress.
func (r *Runtime) TestNodes(ctx context.Context, req contract.TestRequest, emit func(contract.TestEvent) error) error {
	checks := append([]core.ProbeKind(nil), req.Checks...)
	daemonReq := daemon.TestRequest{
		All:         req.All,
		Checks:      checks,
		OperationID: req.OperationID,
	}
	if req.NodeID != "" {
		daemonReq.NodeIDs = []node.ID{node.ID(req.NodeID)}
	}
	return r.service.TestNodes(ctx, daemonReq, func(event daemon.TestEvent) error {
		return emit(testEventFromDaemon(event))
	})
}

// DiagnoseEndpoint streams a direct endpoint/SNI diagnostic. It works while the
// proxy core is stopped and never changes health, selection or routing.
func (r *Runtime) DiagnoseEndpoint(ctx context.Context, nodeID string, emit func(contract.EndpointDiagnosticEvent) error) error {
	return r.service.DiagnoseEndpoint(ctx, nodeID, func(event daemon.EndpointDiagnosticEvent) error {
		return emit(endpointDiagnosticEventFromDaemon(event))
	})
}

// SetRoutingPolicy applies a typed routing mode through the neutral daemon. The
// daemon owns balanced member derivation and generation allocation.
func (r *Runtime) SetRoutingPolicy(ctx context.Context, req contract.SetRoutingPolicyRequest) (contract.Status, error) {
	var pin *node.ID
	if req.PinnedID != nil {
		value := node.ID(*req.PinnedID)
		pin = &value
	}
	status, err := r.service.SetRoutingPolicy(ctx, daemon.RoutingPolicyRequest{
		Mode:               req.Mode,
		PinnedID:           pin,
		ExpectedGeneration: req.ExpectedGeneration,
	})
	if err != nil {
		return contract.Status{}, err
	}
	return statusFromDaemon(status), nil
}

// GetCoreStatus returns the neutral core status and truthful capabilities.
func (r *Runtime) GetCoreStatus(ctx context.Context) (core.Status, core.Capabilities, error) {
	return r.service.GetCoreStatus(ctx)
}

// GetCoreVersion returns the backend ID and version.
func (r *Runtime) GetCoreVersion(ctx context.Context) (string, string, error) {
	return r.service.GetCoreVersion(ctx)
}

// GetCoreCapabilities returns the backend identity, version and capabilities.
func (r *Runtime) GetCoreCapabilities(ctx context.Context) (string, string, core.Capabilities, error) {
	return r.service.GetCoreCapabilities(ctx)
}

// GetCoreDiagnostics returns truthful core diagnostics or UNKNOWN with a typed
// reason when the adapter does not implement the optional provider.
func (r *Runtime) GetCoreDiagnostics(ctx context.Context) (core.Diagnostics, error) {
	return r.service.GetCoreDiagnostics(ctx)
}

// RestartCore stops and restarts the supervised core.
func (r *Runtime) RestartCore(ctx context.Context, restoreConnectivity bool) (core.Status, contract.Status, error) {
	coreStatus, daemonStatus, err := r.service.RestartCore(ctx, restoreConnectivity)
	return coreStatus, statusFromDaemon(daemonStatus), err
}

// MonitorCapabilities truthfully reports optional streams.
func (r *Runtime) MonitorCapabilities(ctx context.Context) (contract.MonitorCapabilities, error) {
	caps, err := r.service.MonitorCapabilities(ctx)
	if err != nil {
		return contract.MonitorCapabilities{}, err
	}
	return monitorCapabilitiesFromDaemon(caps), nil
}

// WatchEvents replays and streams sequenced events.
func (r *Runtime) WatchEvents(ctx context.Context, after contract.EventCursor, maxReplay uint32) (<-chan contract.Event, error) {
	events, err := r.service.WatchEvents(ctx, cursorToDaemon(after), maxReplay)
	if err != nil {
		return nil, err
	}
	out := make(chan contract.Event, 64)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				converted := eventFromDaemon(event)
				select {
				case out <- converted:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// WatchLogs streams sanitized log records with level/source filtering.
func (r *Runtime) WatchLogs(ctx context.Context, after contract.EventCursor, minLevel core.LogLevel, source string, follow bool, buffer uint32) (<-chan contract.LogRecord, error) {
	logs, err := r.service.WatchLogs(ctx, cursorToDaemon(after), minLevel, source, follow, buffer)
	if err != nil {
		return nil, err
	}
	out := make(chan contract.LogRecord, 64)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case record, ok := <-logs:
				if !ok {
					return
				}
				converted := logRecordFromDaemon(record)
				select {
				case out <- converted:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// WatchTraffic streams real core traffic samples. UpBytes/DownBytes are byte
// deltas since the previous sample (internal/core.TrafficSample). The daemon
// owns one shared pump that adds the actual interval and coherent session
// counters; the app adapter passes them through unchanged. Clients derive a
// rate from the delta over the reported interval.
func (r *Runtime) WatchTraffic(ctx context.Context, interval time.Duration) (<-chan core.TrafficSample, error) {
	return r.service.WatchTraffic(ctx, interval)
}

// GetConfig returns the redacted effective configuration via the controller.
func (r *Runtime) GetConfig(ctx context.Context) (contract.ConfigView, error) {
	view, err := r.service.GetConfig(ctx)
	if err != nil {
		return contract.ConfigView{}, err
	}
	return configViewFromDaemon(view), nil
}

// UpdateConfig validates and persists edited settings, converting daemon DTOs
// to the neutral contract.
func (r *Runtime) UpdateConfig(ctx context.Context, expectedRevision uint64, updates []contract.ConfigUpdate) (contract.ConfigUpdateResult, error) {
	daemonUpdates := make([]daemon.ConfigUpdate, 0, len(updates))
	for _, update := range updates {
		daemonUpdates = append(daemonUpdates, daemon.ConfigUpdate{Key: update.Key, Value: update.Value})
	}
	result, err := r.service.UpdateConfig(ctx, expectedRevision, daemonUpdates)
	if err != nil {
		return contract.ConfigUpdateResult{}, err
	}
	return configUpdateResultFromDaemon(result), nil
}

// ReloadConfig validates and applies a configuration reload via the controller.
func (r *Runtime) ReloadConfig(ctx context.Context, yaml string, confirm bool) (contract.ReloadResult, error) {
	result, err := r.service.ReloadConfig(ctx, yaml, confirm)
	if err != nil {
		return contract.ReloadResult{}, err
	}
	return reloadResultFromDaemon(result), nil
}
