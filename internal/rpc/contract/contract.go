// Package contract defines the neutral boundary between the gRPC server and the
// daemon. It contains no gRPC, SQLite, Mihomo or daemon implementation imports.
//
// The daemon owns state, reconciliation and persistence. The RPC layer only
// converts these DTOs to protobuf, enforces redaction and exposes typed errors.
package contract

import (
	"context"
	"errors"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
)

// ErrUnsupported marks an optional operation the backend cannot provide. The
// RPC layer maps it to codes.Unimplemented and ERROR_CODE_UNSUPPORTED. It must
// never be used to hide an implementation bug.
var ErrUnsupported = errors.New("contract: unsupported")

// DaemonState is the daemon control-plane state.
type DaemonState string

const (
	DaemonStarting         DaemonState = "STARTING"
	DaemonIdle             DaemonState = "IDLE"
	DaemonConnecting       DaemonState = "CONNECTING"
	DaemonConnected        DaemonState = "CONNECTED"
	DaemonFailover         DaemonState = "FAILOVER"
	DaemonNoAvailableNodes DaemonState = "NO_AVAILABLE_NODES"
	DaemonCoreError        DaemonState = "CORE_ERROR"
	DaemonStopping         DaemonState = "STOPPING"
	DaemonStateUnspecified DaemonState = "UNSPECIFIED"
)

// Status is the point-in-time daemon snapshot. Desired connectivity is kept
// distinct from the actual core state and node selection.
type Status struct {
	State         DaemonState
	Desired       storage.DesiredConnectivity
	Core          CoreStatus
	Selection     *Selection
	SOCKS5Address string
	Uptime        time.Duration
	EventSequence uint64
	AppVersion    string
	ConfigPath    string
	LastError     string
}

// CoreStatus is the daemon's view of the running core.
type CoreStatus struct {
	ID        string
	Version   string
	State     core.State
	Listeners []core.ListenerStatus
	Since     time.Time
	LastError string
}

// Selection identifies the confirmed production selection.
type Selection struct {
	NodeID     string
	Generation uint64
	SelectedAt time.Time
}

// EventCursor is a replay cursor. SnapshotID changes when a client must
// resnapshot because history is no longer valid.
type EventCursor struct {
	Sequence   uint64
	SnapshotID string
}

// Snapshot is one internally consistent daemon revision.
type Snapshot struct {
	Status           Status
	Nodes            []Node
	Subscriptions    []subscription.SubscriptionView
	CoreCapabilities core.Capabilities
	Cursor           EventCursor
}

// Node is a node plus daemon-owned health/provenance/selection metadata.
type Node struct {
	Node      node.Node
	Manual    bool
	SourceIDs []string
	Active    bool
	Health    Health
	Warnings  []string
}

// Health is the last known completed health plus independent in-progress state.
type Health struct {
	State       selector.HealthStatus
	Reason      string
	Latency     *time.Duration
	LastChecked time.Time
	Checks      []HealthResult
}

// ProbeSample is one measurement. Latency is nil when no valid sample exists.
type ProbeSample struct {
	Latency    *time.Duration
	StatusCode int
	OK         bool
	Failure    string
}

// HealthResult is one logical check result. InProgress never overwrites the
// last completed health state.
type HealthResult struct {
	NodeID        string
	Check         core.ProbeKind
	State         selector.HealthStatus
	At            time.Time
	Duration      time.Duration
	Latency       *time.Duration
	StatusCode    int
	ErrorCategory string
	Target        string
	InProgress    bool
	SamplesTotal  uint32
	SamplesFailed uint32
	Samples       []ProbeSample
	FailureReason string
}

// ListNodesOptions filters a node listing.
type ListNodesOptions struct {
	IncludeDisabled bool
	Search          string
	SubscriptionID  string
}

// Progress is a real completed/total counter.
type Progress struct {
	Completed uint32
	Total     uint32
}

// TestRequest identifies a node test target.
type TestRequest struct {
	NodeID string
	All    bool
	Checks []core.ProbeKind
}

// TestEvent reports real probe progress and results.
type TestEvent struct {
	NodeID   string
	Check    core.ProbeKind
	Progress Progress
	Result   *HealthResult
	Error    string
	Done     bool
}

// AddSubscriptionRequest creates a subscription source. URL is secret and must
// never appear in responses or logs.
type AddSubscriptionRequest struct {
	URL             string
	Name            string
	RefreshInterval time.Duration
}

// RemoveSubscriptionResult reports source removal and orphan collection.
type RemoveSubscriptionResult struct {
	Removed      bool
	RemovedNodes uint32
}

// RefreshRequest identifies one or all subscriptions.
type RefreshRequest struct {
	SubscriptionID string
	All            bool
}

// RefreshEvent reports real refresh progress and the committed result.
type RefreshEvent struct {
	SubscriptionID string
	Progress       Progress
	Subscription   *subscription.SubscriptionView
	Error          string
	Done           bool
}

// ConfigView is the redacted effective configuration.
type ConfigView struct {
	YAML     string
	Path     string
	Warnings []string
}

// ReloadResult reports a safe configuration reload.
type ReloadResult struct {
	Applied  bool
	Warnings []string
	Status   Status
}

// EventKind identifies the Event payload.
type EventKind string

const (
	EventStatusChanged        EventKind = "status_changed"
	EventSelectionChanged     EventKind = "selection_changed"
	EventNodesChanged         EventKind = "nodes_changed"
	EventSubscriptionsChanged EventKind = "subscriptions_changed"
	EventCoreLifecycle        EventKind = "core_lifecycle"
	EventLog                  EventKind = "log"
	EventTraffic              EventKind = "traffic"
	EventResyncRequired       EventKind = "resync_required"
)

// Event is the sequenced event envelope. Sequence is monotonic per daemon.
type Event struct {
	Sequence   uint64
	At         time.Time
	SnapshotID string
	Kind       EventKind

	Status               *Status
	Selection            *Selection
	NodesChanged         *NodesChanged
	SubscriptionsChanged *SubscriptionsChanged
	CoreLifecycle        *CoreLifecycleEvent
	Log                  *LogRecord
	Traffic              *core.TrafficSample
	Resync               *ResyncRequired
}

// NodesChanged reports a node membership/state revision.
type NodesChanged struct {
	Revision       uint64
	ChangedNodeIDs []string
	FullResync     bool
}

// SubscriptionsChanged reports a subscription membership revision.
type SubscriptionsChanged struct {
	Revision               uint64
	ChangedSubscriptionIDs []string
	FullResync             bool
}

// CoreLifecycleEvent is a normalized core lifecycle transition.
type CoreLifecycleEvent struct {
	At         time.Time
	CoreID     string
	Event      string
	Generation uint64
	Message    string
}

// ResyncRequired tells a client to call Snapshot and resume from Latest.
type ResyncRequired struct {
	Reason string
	Latest EventCursor
}

// LogRecord is a sanitized daemon/core log line with a monotonic sequence.
type LogRecord struct {
	At       time.Time
	Level    core.LogLevel
	Source   string
	Message  string
	Fields   map[string]string
	Sequence uint64
}

// MonitorCapabilities truthfully reports optional streams.
type MonitorCapabilities struct {
	Traffic   bool
	Logs      bool
	Lifecycle bool
}

// Daemon provides status and desired-connectivity operations.
type Daemon interface {
	Status(ctx context.Context) (Status, error)
	Snapshot(ctx context.Context) (Snapshot, error)
	Connect(ctx context.Context) (Status, error)
	Disconnect(ctx context.Context) (Status, error)
	Reconnect(ctx context.Context, nodeID string) (Status, error)
}

// Nodes provides node registry operations. Test streams real progress.
type Nodes interface {
	ListNodes(ctx context.Context, opts ListNodesOptions) ([]Node, error)
	GetNode(ctx context.Context, id string) (Node, error)
	AddNode(ctx context.Context, uri string) (Node, bool, error)
	SelectNode(ctx context.Context, id string) (Status, error)
	EnableNode(ctx context.Context, id string) (Node, error)
	DisableNode(ctx context.Context, id string) (Node, error)
	TestNodes(ctx context.Context, req TestRequest, emit func(TestEvent) error) error
}

// Subscriptions provides subscription operations. Refresh streams real progress.
type Subscriptions interface {
	ListSubscriptions(ctx context.Context) ([]subscription.SubscriptionView, error)
	AddSubscription(ctx context.Context, req AddSubscriptionRequest) (subscription.SubscriptionView, uint32, error)
	RemoveSubscription(ctx context.Context, id string, keepManual bool) (RemoveSubscriptionResult, error)
	EnableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error)
	DisableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error)
	RefreshSubscriptions(ctx context.Context, req RefreshRequest, emit func(RefreshEvent) error) error
}

// Core provides core status, capabilities and restart.
type Core interface {
	GetCoreStatus(ctx context.Context) (core.Status, core.Capabilities, error)
	GetCoreVersion(ctx context.Context) (coreID string, version string, err error)
	GetCoreCapabilities(ctx context.Context) (coreID string, version string, caps core.Capabilities, err error)
	RestartCore(ctx context.Context, restoreConnectivity bool) (core.Status, Status, error)
}

// Config provides redacted configuration and safe reload.
type Config interface {
	GetConfig(ctx context.Context) (ConfigView, error)
	ReloadConfig(ctx context.Context, yaml string) (ReloadResult, error)
}

// Monitor provides sequenced events and optional traffic/log streams.
type Monitor interface {
	MonitorCapabilities(ctx context.Context) (MonitorCapabilities, error)
	WatchEvents(ctx context.Context, after EventCursor, maxReplay uint32) (<-chan Event, error)
	WatchTraffic(ctx context.Context, interval time.Duration) (<-chan core.TrafficSample, error)
	WatchLogs(ctx context.Context, after EventCursor, min core.LogLevel, source string, follow bool, buffer uint32) (<-chan LogRecord, error)
}

// Dependencies is the complete daemon surface required by the RPC server.
type Dependencies struct {
	Daemon        Daemon
	Nodes         Nodes
	Subscriptions Subscriptions
	Core          Core
	Config        Config
	Monitor       Monitor
}

// Validate checks that every required dependency is present.
func (d Dependencies) Validate() error {
	switch {
	case d.Daemon == nil:
		return errors.New("rpc: daemon dependency is required")
	case d.Nodes == nil:
		return errors.New("rpc: nodes dependency is required")
	case d.Subscriptions == nil:
		return errors.New("rpc: subscriptions dependency is required")
	case d.Core == nil:
		return errors.New("rpc: core dependency is required")
	case d.Config == nil:
		return errors.New("rpc: config dependency is required")
	case d.Monitor == nil:
		return errors.New("rpc: monitor dependency is required")
	}
	return nil
}
