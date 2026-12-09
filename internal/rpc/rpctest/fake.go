// Package rpctest provides a controllable neutral backend for RPC tests. It is
// not a production daemon and never imports a concrete core adapter.
package rpctest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/subscription"
)

// Fake implements contract.Dependencies with configurable values and hooks.
type Fake struct {
	mu sync.Mutex

	StatusValue        contract.Status
	SnapshotValue      *contract.Snapshot
	NodesValue         []contract.Node
	SubscriptionsValue []subscription.SubscriptionView
	CoreStatusValue    core.Status
	CapabilitiesValue  core.Capabilities
	// DiagnosticsValue, when set, is returned by GetCoreDiagnostics. Otherwise a
	// minimal ready diagnostics value is derived from CoreStatusValue.
	DiagnosticsValue *core.Diagnostics
	ConfigValue      contract.ConfigView
	// ConfigUpdateValue, when set, is returned by UpdateConfig. An error set in
	// ConfigUpdateErr takes precedence, so tests can exercise rejection.
	// ReloadResult, when set, is returned by ReloadConfig instead of the default
	// applied result.
	ReloadResult contract.ReloadResult

	ConfigUpdateValue contract.ConfigUpdateResult
	ConfigUpdateErr   error
	ConfigUpdates     []contract.ConfigUpdate
	MonitorCapsValue  contract.MonitorCapabilities

	Errors map[string]error
	Calls  []string

	TestEvents    []contract.TestEvent
	RefreshEvents []contract.RefreshEvent
	// EndpointDiagnosticEvents are emitted by DiagnoseEndpoint. When empty and
	// no func is set, the fake returns typed ErrUnsupported rather than a
	// fabricated success.
	EndpointDiagnosticEvents []contract.EndpointDiagnosticEvent

	TestFunc                func(context.Context, contract.TestRequest, func(contract.TestEvent) error) error
	RefreshFunc             func(context.Context, contract.RefreshRequest, func(contract.RefreshEvent) error) error
	EndpointDiagnosticsFunc func(context.Context, string, func(contract.EndpointDiagnosticEvent) error) error
	RoutingFunc             func(context.Context, contract.SetRoutingPolicyRequest) (contract.Status, error)
	WatchEventsFunc         func(context.Context, contract.EventCursor, uint32) (<-chan contract.Event, error)
	WatchTrafficFunc        func(context.Context, time.Duration) (<-chan core.TrafficSample, error)
	WatchLogsFunc           func(context.Context, contract.EventCursor, core.LogLevel, string, bool, uint32) (<-chan contract.LogRecord, error)

	eventLog  []contract.Event
	watchers  map[uint64]chan contract.Event
	nextWatch uint64
}

// New returns a fake with truthful-enough default values for handler tests.
func New() *Fake {
	return &Fake{
		StatusValue: contract.Status{
			State:         contract.DaemonIdle,
			Desired:       storage.DesiredDisconnected,
			Core:          contract.CoreStatus{ID: "fake", Version: "fake-1", State: core.StateReady},
			SOCKS5Address: "127.0.0.1:1080",
			AppVersion:    "test",
			ConfigPath:    "/tmp/kurcl/config.yaml",
		},
		CoreStatusValue: core.Status{CoreID: "fake", Version: "fake-1", State: core.StateReady},
		CapabilitiesValue: core.Capabilities{
			Protocols: map[node.Protocol]core.ProtocolCapability{
				node.ProtocolVLESS: {Supported: true},
			},
			Streams:  core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
			Select:   true,
			Reject:   core.RejectCapability{Supported: true},
			MaxNodes: 10,
		},
		MonitorCapsValue: contract.MonitorCapabilities{Traffic: true, Logs: true, Lifecycle: true},
		Errors:           make(map[string]error),
		watchers:         make(map[uint64]chan contract.Event),
	}
}

// Dependencies returns the fake as the server dependency set.
func (f *Fake) Dependencies() contract.Dependencies {
	return contract.Dependencies{
		Daemon:              f,
		Nodes:               f,
		Subscriptions:       f,
		Core:                f,
		Config:              f,
		Monitor:             f,
		EndpointDiagnostics: f,
		Routing:             f,
	}
}

func (f *Fake) record(method string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, method)
	return f.Errors[method]
}

// CallCount returns how often a method was called.
func (f *Fake) CallCount(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, call := range f.Calls {
		if call == method {
			count++
		}
	}
	return count
}

// SetError sets a method error.
func (f *Fake) SetError(method string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Errors[method] = err
}

// PublishEvent appends an event and broadcasts it to watchers.
func (f *Fake) PublishEvent(event contract.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if event.At.IsZero() {
		event.At = time.Now()
	}
	f.eventLog = append(f.eventLog, event)
	for _, watcher := range f.watchers {
		select {
		case watcher <- event:
		default:
		}
	}
}

func (f *Fake) Status(context.Context) (contract.Status, error) {
	if err := f.record("Status"); err != nil {
		return contract.Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.StatusValue, nil
}

func (f *Fake) Snapshot(context.Context) (contract.Snapshot, error) {
	if err := f.record("Snapshot"); err != nil {
		return contract.Snapshot{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SnapshotValue != nil {
		snapshot := *f.SnapshotValue
		snapshot.Nodes = append([]contract.Node(nil), snapshot.Nodes...)
		snapshot.Subscriptions = append([]subscription.SubscriptionView(nil), snapshot.Subscriptions...)
		return snapshot, nil
	}
	status := f.StatusValue
	status.EventSequence = f.lastSequenceLocked()
	return contract.Snapshot{
		Status:           status,
		Nodes:            append([]contract.Node(nil), f.NodesValue...),
		Subscriptions:    append([]subscription.SubscriptionView(nil), f.SubscriptionsValue...),
		CoreCapabilities: f.CapabilitiesValue,
		Cursor:           contract.EventCursor{Sequence: status.EventSequence, SnapshotID: "snap"},
	}, nil
}

func (f *Fake) Connect(context.Context) (contract.Status, error) {
	if err := f.record("Connect"); err != nil {
		return contract.Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.StatusValue.Desired = storage.DesiredConnected
	f.StatusValue.State = contract.DaemonConnected
	return f.StatusValue, nil
}

func (f *Fake) Disconnect(context.Context) (contract.Status, error) {
	if err := f.record("Disconnect"); err != nil {
		return contract.Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.StatusValue.Desired = storage.DesiredDisconnected
	f.StatusValue.State = contract.DaemonIdle
	f.StatusValue.Selection = nil
	return f.StatusValue, nil
}

func (f *Fake) Reconnect(_ context.Context, nodeID string) (contract.Status, error) {
	if err := f.record("Reconnect"); err != nil {
		return contract.Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if nodeID != "" {
		f.StatusValue.Selection = &contract.Selection{NodeID: nodeID, Generation: 1, SelectedAt: time.Now()}
		f.StatusValue.State = contract.DaemonConnected
	}
	return f.StatusValue, nil
}

func (f *Fake) ListNodes(_ context.Context, opts contract.ListNodesOptions) ([]contract.Node, error) {
	if err := f.record("ListNodes"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]contract.Node, 0, len(f.NodesValue))
	for _, value := range f.NodesValue {
		if !opts.IncludeDisabled && !value.Node.Enabled {
			continue
		}
		if opts.SubscriptionID != "" && !contains(value.SourceIDs, opts.SubscriptionID) {
			continue
		}
		if opts.Search != "" {
			search := strings.ToLower(opts.Search)
			if !strings.Contains(strings.ToLower(value.Node.Name), search) &&
				!strings.Contains(strings.ToLower(value.Node.Server), search) {
				continue
			}
		}
		out = append(out, cloneNode(value))
	}
	return out, nil
}

func (f *Fake) GetNode(_ context.Context, id string) (contract.Node, error) {
	if err := f.record("GetNode"); err != nil {
		return contract.Node{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, value := range f.NodesValue {
		if string(value.Node.ID) == id {
			return cloneNode(value), nil
		}
	}
	return contract.Node{}, fmt.Errorf("%w: node %s", storage.ErrNotFound, id)
}

func (f *Fake) AddNode(_ context.Context, uri string) (contract.Node, bool, error) {
	if err := f.record("AddNode"); err != nil {
		return contract.Node{}, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.TrimSpace(uri) == "" {
		return contract.Node{}, false, fmt.Errorf("%w: uri", storage.ErrInvalid)
	}
	value := contract.Node{Node: node.Node{ID: node.ID("manual-node"), Name: "manual"}, Manual: true}
	value.Node.Enabled = true
	f.NodesValue = append(f.NodesValue, value)
	return cloneNode(value), true, nil
}

func (f *Fake) SelectNode(_ context.Context, id string) (contract.Status, error) {
	if err := f.record("SelectNode"); err != nil {
		return contract.Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for i := range f.NodesValue {
		f.NodesValue[i].Active = string(f.NodesValue[i].Node.ID) == id
		if f.NodesValue[i].Active {
			found = true
			f.NodesValue[i].Health.State = selector.HealthHealthy
		}
	}
	if !found {
		return contract.Status{}, fmt.Errorf("%w: node %s", storage.ErrNotFound, id)
	}
	f.StatusValue.Selection = &contract.Selection{NodeID: id, Generation: 1, SelectedAt: time.Now()}
	f.StatusValue.State = contract.DaemonConnected
	return f.StatusValue, nil
}

func (f *Fake) EnableNode(ctx context.Context, id string) (contract.Node, error) {
	return f.setEnabled(ctx, "EnableNode", id, true)
}

func (f *Fake) DisableNode(ctx context.Context, id string) (contract.Node, error) {
	return f.setEnabled(ctx, "DisableNode", id, false)
}

func (f *Fake) setEnabled(_ context.Context, method, id string, enabled bool) (contract.Node, error) {
	if err := f.record(method); err != nil {
		return contract.Node{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.NodesValue {
		if string(f.NodesValue[i].Node.ID) == id {
			f.NodesValue[i].Node.Enabled = enabled
			return cloneNode(f.NodesValue[i]), nil
		}
	}
	return contract.Node{}, fmt.Errorf("%w: node %s", storage.ErrNotFound, id)
}

func (f *Fake) TestNodes(ctx context.Context, req contract.TestRequest, emit func(contract.TestEvent) error) error {
	if err := f.record("TestNodes"); err != nil {
		return err
	}
	if f.TestFunc != nil {
		return f.TestFunc(ctx, req, emit)
	}
	f.mu.Lock()
	events := append([]contract.TestEvent(nil), f.TestEvents...)
	f.mu.Unlock()
	if len(events) == 0 {
		return emit(contract.TestEvent{NodeID: req.NodeID, Progress: contract.Progress{Completed: 1, Total: 1}, Done: true})
	}
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := emit(event); err != nil {
			return err
		}
	}
	return nil
}

func (f *Fake) DiagnoseEndpoint(ctx context.Context, nodeID string, emit func(contract.EndpointDiagnosticEvent) error) error {
	if err := f.record("DiagnoseEndpoint"); err != nil {
		return err
	}
	if f.EndpointDiagnosticsFunc != nil {
		return f.EndpointDiagnosticsFunc(ctx, nodeID, emit)
	}
	f.mu.Lock()
	events := append([]contract.EndpointDiagnosticEvent(nil), f.EndpointDiagnosticEvents...)
	f.mu.Unlock()
	if len(events) == 0 {
		return contract.ErrUnsupported
	}
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := emit(event); err != nil {
			return err
		}
	}
	return nil
}

func (f *Fake) SetRoutingPolicy(ctx context.Context, req contract.SetRoutingPolicyRequest) (contract.Status, error) {
	if err := f.record("SetRoutingPolicy"); err != nil {
		return contract.Status{}, err
	}
	if f.RoutingFunc != nil {
		return f.RoutingFunc(ctx, req)
	}
	f.mu.Lock()
	status := f.StatusValue
	f.mu.Unlock()
	status.Routing.ConfiguredMode = req.Mode
	if req.PinnedID != nil {
		status.Routing.PinnedID = *req.PinnedID
	}
	status.Routing.Generation++
	status.Routing.State = contract.RouteApplyApplied
	return status, nil
}

func (f *Fake) ListSubscriptions(context.Context) ([]subscription.SubscriptionView, error) {
	if err := f.record("ListSubscriptions"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]subscription.SubscriptionView(nil), f.SubscriptionsValue...), nil
}

func (f *Fake) AddSubscription(_ context.Context, req contract.AddSubscriptionRequest) (subscription.SubscriptionView, uint32, error) {
	if err := f.record("AddSubscription"); err != nil {
		return subscription.SubscriptionView{}, 0, err
	}
	view := subscription.SubscriptionView{
		ID: "sub-added", Name: req.Name, RedactedURL: "https://example.com",
		Enabled: true, RefreshInterval: req.RefreshInterval, NodeCount: 1,
		Revision: 1, FetchMode: req.FetchMode,
	}
	if req.Enabled != nil {
		view.Enabled = *req.Enabled
	}
	if view.FetchMode == "" {
		view.FetchMode = "direct"
	}
	f.mu.Lock()
	f.SubscriptionsValue = append(f.SubscriptionsValue, view)
	f.mu.Unlock()
	return view, 1, nil
}

func (f *Fake) EditSubscription(_ context.Context, req contract.EditSubscriptionRequest) (subscription.SubscriptionView, error) {
	if err := f.record("EditSubscription"); err != nil {
		return subscription.SubscriptionView{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.SubscriptionsValue {
		if f.SubscriptionsValue[i].ID != req.SubscriptionID {
			continue
		}
		if req.ExpectedRevision != 0 && f.SubscriptionsValue[i].Revision != req.ExpectedRevision {
			return subscription.SubscriptionView{}, storage.ErrRevisionConflict
		}
		if req.Name != nil {
			f.SubscriptionsValue[i].Name = *req.Name
		}
		if req.Enabled != nil {
			f.SubscriptionsValue[i].Enabled = *req.Enabled
		}
		if req.RefreshInterval != nil {
			f.SubscriptionsValue[i].RefreshInterval = *req.RefreshInterval
		}
		if req.FetchMode != nil {
			f.SubscriptionsValue[i].FetchMode = *req.FetchMode
		}
		if req.ReplaceURL && req.URL != nil {
			f.SubscriptionsValue[i].RedactedURL = "https://example.com/replaced"
		}
		f.SubscriptionsValue[i].Revision++
		return f.SubscriptionsValue[i], nil
	}
	return subscription.SubscriptionView{}, fmt.Errorf("%w: subscription %s", storage.ErrNotFound, req.SubscriptionID)
}

func (f *Fake) RemoveSubscription(_ context.Context, id string, _ bool) (contract.RemoveSubscriptionResult, error) {
	if err := f.record("RemoveSubscription"); err != nil {
		return contract.RemoveSubscriptionResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, sub := range f.SubscriptionsValue {
		if sub.ID == id {
			f.SubscriptionsValue = append(f.SubscriptionsValue[:i], f.SubscriptionsValue[i+1:]...)
			return contract.RemoveSubscriptionResult{Removed: true, RemovedNodes: 1}, nil
		}
	}
	return contract.RemoveSubscriptionResult{}, fmt.Errorf("%w: subscription %s", storage.ErrNotFound, id)
}

func (f *Fake) EnableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error) {
	return f.setSubscriptionEnabled(ctx, "EnableSubscription", id, true)
}

func (f *Fake) DisableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error) {
	return f.setSubscriptionEnabled(ctx, "DisableSubscription", id, false)
}

func (f *Fake) setSubscriptionEnabled(_ context.Context, method, id string, enabled bool) (subscription.SubscriptionView, error) {
	if err := f.record(method); err != nil {
		return subscription.SubscriptionView{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, sub := range f.SubscriptionsValue {
		if sub.ID == id {
			f.SubscriptionsValue[i].Enabled = enabled
			return f.SubscriptionsValue[i], nil
		}
	}
	return subscription.SubscriptionView{}, fmt.Errorf("%w: subscription %s", storage.ErrNotFound, id)
}

func (f *Fake) RefreshSubscriptions(ctx context.Context, req contract.RefreshRequest, emit func(contract.RefreshEvent) error) error {
	if err := f.record("RefreshSubscriptions"); err != nil {
		return err
	}
	if f.RefreshFunc != nil {
		return f.RefreshFunc(ctx, req, emit)
	}
	f.mu.Lock()
	events := append([]contract.RefreshEvent(nil), f.RefreshEvents...)
	f.mu.Unlock()
	if len(events) == 0 {
		return emit(contract.RefreshEvent{SubscriptionID: req.SubscriptionID, Progress: contract.Progress{Completed: 1, Total: 1}, Done: true})
	}
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := emit(event); err != nil {
			return err
		}
	}
	return nil
}

func (f *Fake) GetCoreStatus(context.Context) (core.Status, core.Capabilities, error) {
	if err := f.record("CoreStatus"); err != nil {
		return core.Status{}, core.Capabilities{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.CoreStatusValue, f.CapabilitiesValue, nil
}

func (f *Fake) GetCoreVersion(context.Context) (string, string, error) {
	if err := f.record("CoreVersion"); err != nil {
		return "", "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.CoreStatusValue.CoreID, f.CoreStatusValue.Version, nil
}

func (f *Fake) GetCoreCapabilities(context.Context) (string, string, core.Capabilities, error) {
	if err := f.record("CoreCapabilities"); err != nil {
		return "", "", core.Capabilities{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.CoreStatusValue.CoreID, f.CoreStatusValue.Version, f.CapabilitiesValue, nil
}

func (f *Fake) GetCoreDiagnostics(context.Context) (core.Diagnostics, error) {
	if err := f.record("CoreDiagnostics"); err != nil {
		return core.Diagnostics{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.DiagnosticsValue != nil {
		return *f.DiagnosticsValue, nil
	}
	return core.Diagnostics{
		CoreID:           f.CoreStatusValue.CoreID,
		InstalledVersion: f.CoreStatusValue.Version,
		ProcessState:     f.CoreStatusValue.State,
		VersionCheck: core.CapabilityStatus{
			Name: "version_check", Support: core.SupportSupported, Availability: core.AvailabilityReady,
			Reason: core.Reason{Code: core.ReasonNone},
		},
	}, nil
}

func (f *Fake) RestartCore(context.Context, bool) (core.Status, contract.Status, error) {
	if err := f.record("RestartCore"); err != nil {
		return core.Status{}, contract.Status{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.CoreStatusValue, f.StatusValue, nil
}

func (f *Fake) GetConfig(context.Context) (contract.ConfigView, error) {
	if err := f.record("GetConfig"); err != nil {
		return contract.ConfigView{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ConfigValue, nil
}

func (f *Fake) ReloadConfig(_ context.Context, _ string, confirm bool) (contract.ReloadResult, error) {
	if err := f.record("ReloadConfig"); err != nil {
		return contract.ReloadResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ReloadResult.RequiresConfirmation && !confirm {
		return f.ReloadResult, nil
	}
	if f.ReloadResult.ApplyState != "" || f.ReloadResult.Disruptive != nil {
		return f.ReloadResult, nil
	}
	return contract.ReloadResult{Applied: true, Status: f.StatusValue}, nil
}

func (f *Fake) UpdateConfig(_ context.Context, expectedRevision uint64, updates []contract.ConfigUpdate) (contract.ConfigUpdateResult, error) {
	if err := f.record("UpdateConfig"); err != nil {
		return contract.ConfigUpdateResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ConfigUpdateErr != nil {
		return contract.ConfigUpdateResult{}, f.ConfigUpdateErr
	}
	f.ConfigUpdates = append([]contract.ConfigUpdate(nil), updates...)
	result := f.ConfigUpdateValue
	if result.Revision == 0 {
		result.Revision = expectedRevision
	}
	return result, nil
}

func (f *Fake) MonitorCapabilities(context.Context) (contract.MonitorCapabilities, error) {
	if err := f.record("MonitorCapabilities"); err != nil {
		return contract.MonitorCapabilities{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.MonitorCapsValue, nil
}

func (f *Fake) WatchEvents(ctx context.Context, after contract.EventCursor, _ uint32) (<-chan contract.Event, error) {
	if err := f.record("WatchEvents"); err != nil {
		return nil, err
	}
	if f.WatchEventsFunc != nil {
		return f.WatchEventsFunc(ctx, after, 0)
	}
	f.mu.Lock()
	live := make(chan contract.Event, 32)
	f.nextWatch++
	id := f.nextWatch
	f.watchers[id] = live
	replay := make([]contract.Event, 0, len(f.eventLog))
	for _, event := range f.eventLog {
		if event.Sequence > after.Sequence {
			replay = append(replay, event)
		}
	}
	f.mu.Unlock()

	out := make(chan contract.Event, len(replay)+16)
	go func() {
		defer close(out)
		defer func() {
			f.mu.Lock()
			delete(f.watchers, id)
			f.mu.Unlock()
		}()
		for _, event := range replay {
			select {
			case <-ctx.Done():
				return
			case out <- event:
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-live:
				select {
				case <-ctx.Done():
					return
				case out <- event:
				}
			}
		}
	}()
	return out, nil
}

func (f *Fake) WatchTraffic(ctx context.Context, interval time.Duration) (<-chan core.TrafficSample, error) {
	if err := f.record("WatchTraffic"); err != nil {
		return nil, err
	}
	if f.WatchTrafficFunc != nil {
		return f.WatchTrafficFunc(ctx, interval)
	}
	ch := make(chan core.TrafficSample)
	go func() {
		defer close(ch)
		<-ctx.Done()
	}()
	return ch, nil
}

func (f *Fake) WatchLogs(ctx context.Context, _ contract.EventCursor, _ core.LogLevel, _ string, _ bool, _ uint32) (<-chan contract.LogRecord, error) {
	if err := f.record("WatchLogs"); err != nil {
		return nil, err
	}
	if f.WatchLogsFunc != nil {
		return f.WatchLogsFunc(ctx, contract.EventCursor{}, core.LogInfo, "", false, 0)
	}
	ch := make(chan contract.LogRecord)
	go func() {
		defer close(ch)
		<-ctx.Done()
	}()
	return ch, nil
}

// WatcherCount reports active event watchers.
func (f *Fake) WatcherCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.watchers)
}

func (f *Fake) lastSequenceLocked() uint64 {
	if len(f.eventLog) == 0 {
		return 0
	}
	return f.eventLog[len(f.eventLog)-1].Sequence
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func cloneNode(value contract.Node) contract.Node {
	value.Node = value.Node.Clone()
	value.SourceIDs = append([]string(nil), value.SourceIDs...)
	value.Warnings = append([]string(nil), value.Warnings...)
	return value
}

// AssertDependencies is a compile-time proof that Fake implements the full
// contract. It is used by tests.
var _ contract.Dependencies = contract.Dependencies{
	Daemon:              (*Fake)(nil),
	Nodes:               (*Fake)(nil),
	Subscriptions:       (*Fake)(nil),
	Core:                (*Fake)(nil),
	Config:              (*Fake)(nil),
	Monitor:             (*Fake)(nil),
	EndpointDiagnostics: (*Fake)(nil),
}
