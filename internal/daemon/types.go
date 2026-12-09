// Package daemon implements Kurcl's serialized reconciliation state machine. It
// owns desired connectivity, runtime state, the sticky selector, health-check
// scheduling, subscription refresh scheduling and the sequenced event stream.
//
// The daemon is deliberately neutral: it depends only on core.Core, the
// selector, the health-check scheduler, the storage/subscription contracts and
// the neutral node model. It never imports a concrete core adapter, SQLite, the
// RPC server or the CLI. The composition root constructs it with real adapters.
package daemon

import (
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/subscription"
)

// State is the daemon lifecycle/reconciliation state exposed to clients.
type State string

const (
	StateStarting         State = "STARTING"
	StateIdle             State = "IDLE"
	StateConnecting       State = "CONNECTING"
	StateConnected        State = "CONNECTED"
	StateFailover         State = "FAILOVER"
	StateNoAvailableNodes State = "NO_AVAILABLE_NODES"
	StateCoreError        State = "CORE_ERROR"
	StateStopping         State = "STOPPING"
)

// Valid reports whether s is a known daemon state.
func (s State) Valid() bool {
	switch s {
	case StateStarting, StateIdle, StateConnecting, StateConnected,
		StateFailover, StateNoAvailableNodes, StateCoreError, StateStopping:
		return true
	}
	return false
}

// Snapshot is an internally consistent view of daemon status and the cursor a
// client passes to WatchEvents to resume without replaying already-seen events.
type Snapshot struct {
	Status           Status
	Nodes            []NodeView
	Subscriptions    []subscription.SubscriptionView
	CoreCapabilities core.Capabilities
	CoreDiagnostics  core.Diagnostics
	Pool             PoolSummary
	Operations       []Operation
	Cursor           EventCursor
}

// EventCursor identifies a position in the sequenced event stream.
type EventCursor struct {
	Sequence   uint64
	SnapshotID string
}

// Status is the redacted, RPC-safe daemon status view.
type Status struct {
	State         State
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
	PinnedID            node.ID
	ActiveID            node.ID
	Members             []node.ID
	SupportedModes      []core.RouteMode
	LiveMembership      bool
	Supported           bool
	CapabilityReason    string
}

// CoreStatus is a redacted core view.
type CoreStatus struct {
	ID        string
	Version   string
	State     core.State
	PID       int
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

// LogHistory reports the bounded daemon log retention window.
type LogHistory struct {
	Capacity      int
	Retained      int
	FirstSequence uint64
	LastSequence  uint64
	Dropped       uint64
}

// LogSourceStatus reports whether a log source is available.
type LogSourceStatus struct {
	Source string
	Status core.CapabilityStatus
}

// PoolSummary is one coherent projection of the node pool.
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

// Operation is a typed asynchronous operation projection. Accepted and
// completed are distinct states; progress is real completed/total.
type Operation struct {
	ID          string
	Kind        OperationKind
	State       OperationState
	EntityIDs   []string
	Progress    Progress
	AcceptedAt  time.Time
	StartedAt   time.Time
	CompletedAt time.Time
	Error       core.Reason
}

// OperationKind identifies an asynchronous operation.
type OperationKind string

const (
	OperationTest         OperationKind = "TEST"
	OperationRefresh      OperationKind = "REFRESH"
	OperationConnect      OperationKind = "CONNECT"
	OperationDisconnect   OperationKind = "DISCONNECT"
	OperationReconnect    OperationKind = "RECONNECT"
	OperationSelect       OperationKind = "SELECT"
	OperationRestartCore  OperationKind = "RESTART_CORE"
	OperationConfigReload OperationKind = "CONFIG_RELOAD"
)

// OperationState is the lifecycle of an accepted operation.
type OperationState string

const (
	OperationAccepted  OperationState = "ACCEPTED"
	OperationRunning   OperationState = "RUNNING"
	OperationSucceeded OperationState = "SUCCEEDED"
	OperationFailed    OperationState = "FAILED"
	OperationCanceled  OperationState = "CANCELED"
)

// Selection is the confirmed active node view.
type Selection struct {
	NodeID     node.ID
	Generation uint64
	SelectedAt time.Time
}

// NodeView is a node plus daemon-owned health/provenance/selection metadata.
// Credentials are stripped by the RPC layer, never by the daemon.
type NodeView struct {
	Node      node.Node
	Manual    bool
	SourceIDs []string
	Active    bool
	// BalancedMember and Pinned are persistent routing projections, distinct
	// from the current selection/cursor.
	BalancedMember bool
	Pinned         bool
	Health         Health
	Warnings       []string
	// Eligibility/LoadState are explicit projections. Imported != eligible !=
	// loaded != tested.
	Eligibility       NodeEligibility
	EligibilityReason core.Reason
	LoadState         NodeLoadState
	Compatibility     core.CapabilityStatus
	Tested            bool
	Loaded            bool
	InPool            bool
	CooldownUntil     time.Time
}

// NodeEligibility is the daemon's pool eligibility decision.
type NodeEligibility string

const (
	EligibilityEligible         NodeEligibility = "ELIGIBLE"
	EligibilityDisabled         NodeEligibility = "DISABLED"
	EligibilityIncompatible     NodeEligibility = "INCOMPATIBLE"
	EligibilityCapacityExcluded NodeEligibility = "CAPACITY_EXCLUDED"
	EligibilityNotInPool        NodeEligibility = "NOT_IN_POOL"
	EligibilityBlocked          NodeEligibility = "BLOCKED"
	EligibilityUnknown          NodeEligibility = "UNKNOWN"
)

// NodeLoadState reports whether the node is actually loaded in the core.
type NodeLoadState string

const (
	LoadStateLoaded    NodeLoadState = "LOADED"
	LoadStateNotLoaded NodeLoadState = "NOT_LOADED"
	LoadStateUnknown   NodeLoadState = "UNKNOWN"
)

// Health is the last known completed health plus independent in-progress state.
type Health struct {
	State       selector.HealthStatus
	Reason      string
	Latency     *time.Duration
	LastChecked time.Time
	InProgress  bool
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
	NodeID         node.ID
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
	FailureReason  string
	FailureCode    core.Reason
}

// ListNodesOptions filters a node listing.
type ListNodesOptions struct {
	IncludeDisabled bool
	Search          string
	SubscriptionID  string
}

// TestRequest asks the daemon to run explicit per-node checks.
type TestRequest struct {
	NodeIDs     []node.ID
	All         bool
	Checks      []core.ProbeKind
	OperationID string
}

// TestEvent reports real progress and per-check results for a node test.
type TestEvent struct {
	NodeID    node.ID
	Check     core.ProbeKind
	Progress  Progress
	Result    *TestResult
	Error     string
	Done      bool
	Operation *Operation
}

// Progress is a real completed/total counter.
type Progress struct {
	Completed uint32
	Total     uint32
}

// TestResult is a completed single-check result.
type TestResult struct {
	NodeID         node.ID
	Kind           core.ProbeKind
	Status         selector.HealthStatus
	Outcome        core.CheckOutcome
	Latency        *time.Duration
	StatusCode     int
	ExpectedStatus int
	Target         string
	At             time.Time
	Failure        string
	FailureCode    core.Reason
	Duration       time.Duration
	SamplesTotal   int
	SamplesFailed  int
}

// ConfigView is the redacted effective configuration with typed read-only
// metadata. Full-policy editing is not implemented; ReadOnly is always true.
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

// ConfigCategory groups typed read-only settings.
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

// ConfigUpdateResult is the outcome of saving edited settings. Saved is false
// when the candidate matched the on-disk file. Edits never affect the running
// runtime: differring settings are reported through RestartRequired.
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

// ReloadResult reports the outcome of a configuration reload.
//
// Applied must be true only when runtime settings were actually applied; a
// controller that can only update the file must leave it false and report
// RestartRequired. RestartRequired lists settings that could not be applied live
// (for example core type, selector policy or listener address) so clients can
// tell the user to restart. MembershipChanged tells the daemon whether to
// reconcile the node pool; it is ignored unless Applied is true.
type ReloadResult struct {
	Applied bool
	// RequiresConfirmation is set when the change would break live connections
	// or replace the core process and the caller did not confirm it. Nothing is
	// applied or written in that case.
	RequiresConfirmation bool
	// Disruptive names each change that would break connections.
	Disruptive        []string
	RestartRequired   []string
	MembershipChanged bool
	Warnings          []string
	Status            Status
	Revision          uint64
	ApplyState        ConfigApplyState
}

// MonitorCapabilities truthfully reports optional streams. Logs is always true
// because daemon logs are independent of the core; CoreLogs reports the separate
// core stream availability.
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
