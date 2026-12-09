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

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/subscription"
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
	Routing       RoutingStatus
	SOCKS5Address string
	SOCKS5        Socks5Status
	Uptime        time.Duration
	EventSequence uint64
	Revision      uint64
	AppVersion    string
	ConfigPath    string
	LastError     string
	RetryPhase    string
	RetryAt       time.Time
	RetryAttempt  int
	TrafficStream core.CapabilityStatus
	LogStream     core.CapabilityStatus
	LogHistory    LogHistory
	LogSources    []LogSourceStatus
}

// RouteApplyState reports whether the configured routing mode is active.
type RouteApplyState string

const (
	RouteApplyApplied     RouteApplyState = "APPLIED"
	RouteApplyInactive    RouteApplyState = "INACTIVE"
	RouteApplyPending     RouteApplyState = "PENDING"
	RouteApplyRejected    RouteApplyState = "REJECTED"
	RouteApplyUnavailable RouteApplyState = "UNAVAILABLE"
)

// RoutingStatus is the daemon-owned routing projection. Configured intent is
// distinct from the effective adapter policy; balanced mode lists members and
// never fabricates a single active node.
type RoutingStatus struct {
	ConfiguredMode      core.RouteMode
	EffectiveMode       core.RouteMode
	Generation          uint64
	EffectiveGeneration uint64
	State               RouteApplyState
	Reason              core.Reason
	PinnedID            string
	ActiveID            string
	Members             []string
	SupportedModes      []core.RouteMode
	LiveMembership      bool
	Supported           bool
	CapabilityReason    string
}

// SetRoutingPolicyRequest is the typed mode/pin/CAS request. Callers cannot
// inject adapter generations or balanced member lists.
type SetRoutingPolicyRequest struct {
	Mode               core.RouteMode
	PinnedID           *string
	ExpectedGeneration *uint64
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

// Socks5Status separates configured from observed/verified listener state.
type Socks5Status struct {
	ConfiguredAddress string
	State             core.ListenerState
	VerifiedAt        time.Time
	LastResult        core.CheckOutcome
	Reason            core.Reason
}

// LogHistory is bounded log retention metadata.
type LogHistory struct {
	Capacity      int
	Retained      int
	FirstSequence uint64
	LastSequence  uint64
	Dropped       uint64
}

// LogSourceStatus reports one log source's availability.
type LogSourceStatus struct {
	Source string
	Status core.CapabilityStatus
}

// PoolSummary is one coherent pool projection.
type PoolSummary struct {
	Imported     uint32
	Eligible     uint32
	Loaded       uint32
	Tested       uint32
	Healthy      uint32
	Degraded     uint32
	Failed       uint32
	Untested     uint32
	Incompatible uint32
	Disabled     uint32
}

// Operation is a typed asynchronous operation projection.
type Operation struct {
	ID          string
	Kind        string
	State       string
	EntityIDs   []string
	Progress    Progress
	AcceptedAt  time.Time
	StartedAt   time.Time
	CompletedAt time.Time
	Error       core.Reason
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
	CoreDiagnostics  core.Diagnostics
	Pool             PoolSummary
	Operations       []Operation
	Cursor           EventCursor
}

// Node is a node plus daemon-owned health/provenance/selection metadata.
type Node struct {
	Node              node.Node
	Manual            bool
	SourceIDs         []string
	Active            bool
	BalancedMember    bool
	Pinned            bool
	Health            Health
	Warnings          []string
	Eligibility       string
	EligibilityReason core.Reason
	LoadState         string
	Compatibility     core.CapabilityStatus
	Tested            bool
	Loaded            bool
	InPool            bool
	CooldownUntil     time.Time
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
	NodeID         string
	Check          core.ProbeKind
	State          selector.HealthStatus
	Outcome        core.CheckOutcome
	At             time.Time
	Duration       time.Duration
	Latency        *time.Duration
	StatusCode     int
	ExpectedStatus int
	ErrorCategory  string
	Target         string
	InProgress     bool
	Stale          bool
	SamplesTotal   uint32
	SamplesFailed  uint32
	Samples        []ProbeSample
	FailureReason  string
	FailureCode    core.Reason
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
	NodeID      string
	All         bool
	Checks      []core.ProbeKind
	OperationID string
}

// TestEvent reports real probe progress and results.
type TestEvent struct {
	NodeID    string
	Check     core.ProbeKind
	Progress  Progress
	Result    *HealthResult
	Error     string
	Done      bool
	Operation *Operation
}

// EndpointDiagnosticEvent is one direct endpoint/SNI diagnostic observation or
// the terminal final result. Scheme/Stage values mirror the runner's structured
// stages; clients must treat Final as the authoritative summary. It is separate
// from HealthResult and never changes health, latency, selection or routing.
type EndpointDiagnosticEvent struct {
	NodeID  string
	Scheme  string
	Stage   string
	Address string
	Port    uint32
	Text    string
	Elapsed time.Duration
	Status  *int
	Final   *EndpointDiagnosticResult
}

// EndpointDiagnosticAttempt is the structured outcome of one address/scheme
// pair. Outcome is "complete" only when a complete HTTP response was received.
type EndpointDiagnosticAttempt struct {
	Scheme       string
	Address      string
	Port         uint32
	Outcome      string
	Status       *int
	ExitCode     int
	Error        string
	Elapsed      time.Duration
	NameLookup   time.Duration
	Connect      time.Duration
	TLSHandshake time.Duration
	FirstByte    time.Duration
	TimedOut     bool
	Canceled     bool
	Truncated    bool
}

// EndpointDiagnosticResult is the bounded summary of one direct diagnostic.
type EndpointDiagnosticResult struct {
	NodeID            string
	Name              string
	Addresses         []string
	Attempts          []EndpointDiagnosticAttempt
	ResolveError      string
	Unavailable       bool
	UnavailableReason string
	Canceled          bool
	TimedOut          bool
	Truncated         bool
	Elapsed           time.Duration
}

// AddSubscriptionRequest creates a subscription source. URL is secret and must
// never appear in responses or logs.
type AddSubscriptionRequest struct {
	URL             string
	Name            string
	RefreshInterval time.Duration
	Enabled         *bool
	FetchMode       string
}

// EditSubscriptionRequest is a revision-checked partial update. URL is only
// applied with ReplaceURL; an empty value retains the server-side secret.
type EditSubscriptionRequest struct {
	SubscriptionID   string
	ExpectedRevision uint64
	Name             *string
	Enabled          *bool
	RefreshInterval  *time.Duration
	FetchMode        *string
	URL              *string
	ReplaceURL       bool
}

// RemoveSubscriptionResult reports source removal, orphan collection and the
// actual post-removal impact on the active node. ActiveNodeImpactKnown is false
// when the impact could not be determined; clients must then warn instead of
// showing "no impact".
type RemoveSubscriptionResult struct {
	Removed               bool
	RemovedNodes          uint32
	ActiveNodeAffected    bool
	ActiveNodeImpactKnown bool
	ActiveNodeID          string
}

// RefreshRequest identifies one or all subscriptions.
type RefreshRequest struct {
	SubscriptionID string
	All            bool
	OperationID    string
}

// RefreshEvent reports real refresh progress and the committed result.
type RefreshEvent struct {
	SubscriptionID string
	Progress       Progress
	Subscription   *subscription.SubscriptionView
	Error          string
	Done           bool
	Operation      *Operation
}

// ConfigView is the redacted effective configuration with read-only metadata.
type ConfigView struct {
	YAML            string
	Path            string
	Warnings        []string
	Revision        uint64
	ReadOnly        bool
	Categories      []ConfigCategory
	Status          ConfigApplyState
	RestartRequired []string
}

// ConfigCategory groups read-only settings.
type ConfigCategory struct {
	Name   string
	Label  string
	Fields []ConfigField
}

// ConfigField is one redacted setting value. Kind/Options are editor hints.
type ConfigField struct {
	Key      string
	Label    string
	Value    string
	ReadOnly bool
	Secret   bool
	Kind     string
	Options  []string
}

// ConfigUpdate is one typed setting change from an editor.
type ConfigUpdate struct {
	Key   string
	Value string
}

// ConfigUpdateResult is the outcome of saving edited settings.
type ConfigUpdateResult struct {
	Saved           bool
	Revision        uint64
	Warnings        []string
	ApplyState      ConfigApplyState
	RestartRequired []string
	View            ConfigView
	Status          Status
}

// ConfigApplyState reports whether a configuration is active/applied.
type ConfigApplyState string

const (
	ConfigApplied          ConfigApplyState = "APPLIED"
	ConfigNotApplied       ConfigApplyState = "NOT_APPLIED"
	ConfigRestartRequired  ConfigApplyState = "RESTART_REQUIRED"
	ConfigValidationFailed ConfigApplyState = "VALIDATION_FAILED"
	ConfigApplyUnknown     ConfigApplyState = "UNKNOWN"
)

// ReloadResult reports a safe configuration reload.
type ReloadResult struct {
	Applied              bool
	RequiresConfirmation bool
	Disruptive           []string
	Warnings             []string
	Status               Status
	Revision             uint64
	ApplyState           ConfigApplyState
	RestartRequired      []string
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
	Reason       string
	Latest       EventCursor
	ReasonDetail core.Reason
}

// LogRecord is a sanitized daemon/core log line with a monotonic sequence.
type LogRecord struct {
	At            time.Time
	Level         core.LogLevel
	Source        string
	Message       string
	Fields        map[string]string
	Sequence      uint64
	Truncated     bool
	DroppedBefore uint64
}

// MonitorCapabilities truthfully reports optional streams. Logs is always true
// because daemon logs are independent of the core.
type MonitorCapabilities struct {
	Traffic         bool
	Logs            bool
	Lifecycle       bool
	TrafficStatus   core.CapabilityStatus
	LogStatus       core.CapabilityStatus
	CoreLogsStatus  core.CapabilityStatus
	LifecycleStatus core.CapabilityStatus
	LogSources      []LogSourceStatus
	LogHistory      LogHistory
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
	EditSubscription(ctx context.Context, req EditSubscriptionRequest) (subscription.SubscriptionView, error)
	RemoveSubscription(ctx context.Context, id string, keepManual bool) (RemoveSubscriptionResult, error)
	EnableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error)
	DisableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error)
	RefreshSubscriptions(ctx context.Context, req RefreshRequest, emit func(RefreshEvent) error) error
}

// Core provides core status, capabilities, diagnostics and restart.
type Core interface {
	GetCoreStatus(ctx context.Context) (core.Status, core.Capabilities, error)
	GetCoreVersion(ctx context.Context) (coreID string, version string, err error)
	GetCoreCapabilities(ctx context.Context) (coreID string, version string, caps core.Capabilities, err error)
	GetCoreDiagnostics(ctx context.Context) (core.Diagnostics, error)
	RestartCore(ctx context.Context, restoreConnectivity bool) (core.Status, Status, error)
}

// Config provides redacted configuration, safe reload and typed editing.
type Config interface {
	GetConfig(ctx context.Context) (ConfigView, error)
	ReloadConfig(ctx context.Context, yaml string, confirm bool) (ReloadResult, error)
	UpdateConfig(ctx context.Context, expectedRevision uint64, updates []ConfigUpdate) (ConfigUpdateResult, error)
}

// Monitor provides sequenced events and optional traffic/log streams.
type Monitor interface {
	MonitorCapabilities(ctx context.Context) (MonitorCapabilities, error)
	WatchEvents(ctx context.Context, after EventCursor, maxReplay uint32) (<-chan Event, error)
	WatchTraffic(ctx context.Context, interval time.Duration) (<-chan core.TrafficSample, error)
	WatchLogs(ctx context.Context, after EventCursor, min core.LogLevel, source string, follow bool, buffer uint32) (<-chan LogRecord, error)
}

// EndpointDiagnostics is the optional direct endpoint/SNI diagnostic surface.
// Implementations must reject unsupported backends with ErrUnsupported rather
// than fabricate a successful result. It is deliberately not part of Nodes so
// legacy fake node dependencies keep compiling.
type EndpointDiagnostics interface {
	DiagnoseEndpoint(ctx context.Context, nodeID string, emit func(EndpointDiagnosticEvent) error) error
}

// Routing is the optional typed routing-mode control surface. Implementations
// must reject unsupported live machinery rather than reload/restart the core.
type Routing interface {
	SetRoutingPolicy(ctx context.Context, req SetRoutingPolicyRequest) (Status, error)
}

// Dependencies is the complete daemon surface required by the RPC server.
type Dependencies struct {
	Daemon        Daemon
	Nodes         Nodes
	Subscriptions Subscriptions
	Core          Core
	Config        Config
	Monitor       Monitor
	// EndpointDiagnostics is optional. When nil, NodeService.Diagnose returns a
	// typed Unimplemented error instead of pretending diagnostics succeeded.
	EndpointDiagnostics EndpointDiagnostics
	// Routing is optional. When nil, DaemonService.SetRoutingPolicy returns a
	// typed Unimplemented error instead of pretending the mode was applied.
	Routing Routing
}

// Validate checks that every required dependency is present.
// Config edit errors are typed so the RPC layer can return precise codes.
var (
	ErrConfigConflict   = errors.New("configuration revision conflict")
	ErrConfigValidation = errors.New("configuration is invalid")
)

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
