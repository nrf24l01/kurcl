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

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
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
	SOCKS5Address string
	Uptime        time.Duration
	EventSequence uint64
	AppVersion    string
	ConfigPath    string
	LastError     string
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
	Health    Health
	Warnings  []string
}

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
	NodeID        node.ID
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
	FailureReason string
}

// ListNodesOptions filters a node listing.
type ListNodesOptions struct {
	IncludeDisabled bool
	Search          string
	SubscriptionID  string
}

// TestRequest asks the daemon to run explicit per-node checks.
type TestRequest struct {
	NodeIDs []node.ID
	All     bool
	Checks  []core.ProbeKind
}

// TestEvent reports real progress and per-check results for a node test.
type TestEvent struct {
	NodeID   node.ID
	Check    core.ProbeKind
	Progress Progress
	Result   *TestResult
	Error    string
	Done     bool
}

// Progress is a real completed/total counter.
type Progress struct {
	Completed uint32
	Total     uint32
}

// TestResult is a completed single-check result.
type TestResult struct {
	NodeID        node.ID
	Kind          core.ProbeKind
	Status        selector.HealthStatus
	Latency       *time.Duration
	StatusCode    int
	Target        string
	At            time.Time
	Failure       string
	Duration      time.Duration
	SamplesTotal  int
	SamplesFailed int
}

// ConfigView is the redacted effective configuration.
type ConfigView struct {
	YAML     string
	Path     string
	Warnings []string
}

// ReloadResult reports the outcome of a configuration reload.
//
// Applied must be true only when runtime settings were actually applied; a
// controller that can only update the file must leave it false and report
// RestartRequired. RestartRequired lists settings that could not be applied live
// (for example core type, selector policy or listener address) so clients can
// tell the user to restart. MembershipChanged tells the daemon whether to
// reconcile the node pool; it is ignored unless Applied is true.
type ReloadResult struct {
	Applied           bool
	RestartRequired   []string
	MembershipChanged bool
	Warnings          []string
	Status            Status
}

// MonitorCapabilities truthfully reports optional streams.
type MonitorCapabilities struct {
	Traffic   bool
	Logs      bool
	Lifecycle bool
}
