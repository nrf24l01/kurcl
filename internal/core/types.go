package core

import (
	"fmt"
	"net/url"
	"time"

	"github.com/nrf24l01/kurcl/internal/node"
)

// State is the lifecycle state of a core instance.
type State string

const (
	StateStopped  State = "stopped"
	StateStarting State = "starting"
	StateReady    State = "ready"
	StateDegraded State = "degraded"
	StateError    State = "error"
	StateStopping State = "stopping"
)

// Ready reports whether production traffic may be routed.
func (s State) Ready() bool { return s == StateReady || s == StateDegraded }

// SupportResult explains whether a node can be represented by a core.
type SupportResult struct {
	Supported bool
	Reason    string
	Missing   []string
	Warnings  []string
}

// ProtocolCapability describes protocol support for a core.
type ProtocolCapability struct {
	Supported bool
	Reason    string
	Missing   []string
}

// ReloadCapability describes reload behavior. Atomic means a failed reload
// leaves the old config fully active. DisruptsSessions means existing
// application connections may be reset by a successful reload.
type ReloadCapability struct {
	Supported        bool
	Atomic           bool
	DisruptsSessions bool
	Reason           string
}

// StreamCapabilities describes optional observable streams.
type StreamCapabilities struct {
	Traffic   bool
	Logs      bool
	Lifecycle bool
}

// ProbeCapabilities describes probe guarantees. Latency means the adapter can
// measure proxied application-level latency with the requested semantics.
type ProbeCapabilities struct {
	Supported       bool
	ExactHTTPStatus bool
	Latency         bool
	Reason          string
}

// RejectCapability describes fail-closed behavior. StopsListener means Reject
// stops the production listener because the backend cannot safely route to a
// reject target.
type RejectCapability struct {
	Supported     bool
	StopsListener bool
	Reason        string
}

// Capabilities is a truthful inventory of what a core implementation supports.
// Optional features must be reported, never silently simulated.
type Capabilities struct {
	Protocols    map[node.Protocol]ProtocolCapability
	Reload       ReloadCapability
	Streams      StreamCapabilities
	Probe        ProbeCapabilities
	Select       bool
	Reject       RejectCapability
	Routing      RoutingCapability
	UDPAssociate bool
	// MixedProxy reports that the application listener serves SOCKS5 and an
	// HTTP proxy (CONNECT and absolute-URI) on the same address. Clients may
	// configure either protocol against ListenerConfig.Socks5Address.
	MixedProxy bool
	MaxNodes   int
}

// ListenerConfig holds generic application listener settings.
type ListenerConfig struct {
	// Socks5Address is the single application listener. Adapters that advertise
	// MixedProxy serve SOCKS5 and HTTP proxy on this one address.
	Socks5Address string
	AllowUDP      bool
}

// RuntimeConfig is the normalized configuration passed to a core. It contains
// no backend-specific YAML or controller settings.
type RuntimeConfig struct {
	Generation uint64
	Nodes      []node.Node
	Listener   ListenerConfig
	// Route carries the desired neutral routing policy for initial start and
	// recovery. A zero Route preserves the pre-routing sticky-selection
	// contract. Backends that can only apply a policy with a new configuration
	// must leave it unapplied rather than reload automatically.
	Route RoutePolicy
}

// Clone returns a deep copy.
func (c RuntimeConfig) Clone() RuntimeConfig {
	original := c.Nodes
	c.Nodes = make([]node.Node, len(original))
	for i, n := range original {
		c.Nodes[i] = n.Clone()
	}
	c.Route = c.Route.Clone()
	return c
}

// ListenerStatus reports a production listener.
type ListenerStatus struct {
	Name       string
	Network    string
	Address    string
	Listening  bool
	VerifiedAt time.Time
}

// Status is a point-in-time core snapshot.
type Status struct {
	CoreID    string
	State     State
	Version   string
	PID       int
	Selected  node.ID
	Listeners []ListenerStatus
	Since     time.Time
	LastError string
}

// Selection identifies the confirmed production selection.
type Selection struct {
	NodeID     node.ID
	Generation uint64
}

// ProbeKind is one of exactly three logical health checks.
type ProbeKind string

const (
	ProbeVPNConnect      ProbeKind = "vpn_connect"
	ProbeFallbackConnect ProbeKind = "fallback_connect"
	ProbePing            ProbeKind = "ping"
)

// Aggregate is the aggregation used for ping samples.
type Aggregate string

const AggregateMedian Aggregate = "median"

// ProbeFailureCategory is a safe, loggable probe failure classification.
type ProbeFailureCategory string

const (
	ProbeFailureNone       ProbeFailureCategory = ""
	ProbeFailureTimeout    ProbeFailureCategory = "timeout"
	ProbeFailureNetwork    ProbeFailureCategory = "network"
	ProbeFailureDNS        ProbeFailureCategory = "dns"
	ProbeFailureTLS        ProbeFailureCategory = "tls"
	ProbeFailureHTTPStatus ProbeFailureCategory = "http_status"
	ProbeFailureCore       ProbeFailureCategory = "core"
	ProbeFailureCanceled   ProbeFailureCategory = "canceled"
	ProbeFailureRejected   ProbeFailureCategory = "rejected"
)

// ProbeRequest identifies a node, target, timeout and measurement semantics.
type ProbeRequest struct {
	NodeID               node.ID
	Kind                 ProbeKind
	URL                  string
	ExpectedStatus       int
	Timeout              time.Duration
	Samples              int
	Aggregate            Aggregate
	VerifyProductionPath bool
}

// Validate checks transport-level probe parameters.
func (r ProbeRequest) Validate() error {
	if r.NodeID == "" {
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", nil, "node id is required")
	}
	switch r.Kind {
	case ProbeVPNConnect, ProbeFallbackConnect, ProbePing:
	default:
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", nil, fmt.Sprintf("unknown probe kind %q", r.Kind))
	}
	parsed, err := url.Parse(r.URL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", err, "url must be an absolute http(s) URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", nil, "url must use http or https")
	}
	if r.ExpectedStatus < 100 || r.ExpectedStatus > 599 {
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", nil, "expected status must be 100-599")
	}
	if r.Timeout <= 0 {
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", nil, "timeout must be positive")
	}
	if r.Samples <= 0 {
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", nil, "samples must be positive")
	}
	if r.Aggregate != AggregateMedian {
		return NewError(ErrorKindInvalidConfig, "ProbeRequest.Validate", nil, "aggregate must be median")
	}
	return nil
}

// ProbeSample is one measurement. Failure is set when the sample did not
// produce a valid status/latency.
type ProbeSample struct {
	Latency    time.Duration
	StatusCode int
	OK         bool
	Failure    ProbeFailureCategory
}

// ProbeResult is the outcome of a probe. Target-level failures are reported in
// Failure rather than as a Go error. Latency is valid only when HasLatency.
type ProbeResult struct {
	NodeID     node.ID
	Kind       ProbeKind
	Target     string
	StartedAt  time.Time
	FinishedAt time.Time
	StatusCode int
	Samples    []ProbeSample
	Latency    time.Duration
	HasLatency bool
	Failure    ProbeFailureCategory
}

// TrafficSample is a non-blocking observation of traffic.
//
// UpBytes and DownBytes are the true byte delta since the previously emitted
// sample (never a 1-second source blip). Interval is the actual elapsed time
// between those samples; zero means unknown (for example the first sample after
// a stream (re)start) and must not be treated as 1 ms.
//
// Adapters that can read monotonic source counters set HasTotals with UpTotal/
// DownTotal. CounterReset marks a sample where the source counters restarted
// (for example a core restart) and CounterEpoch increments on each reset. The
// daemon uses totals, when present, to derive coherent session counters and
// never sums repeated totals.
//
// SessionUpBytes and SessionDownBytes are daemon-owned. Adapters leave them
// zero. They are coherent across subscribers, continue across subscriber churn
// and reset only when the daemon restarts.
type TrafficSample struct {
	At                time.Time
	UpBytes           uint64
	DownBytes         uint64
	ActiveConnections int
	Interval          time.Duration
	SessionUpBytes    uint64
	SessionDownBytes  uint64
	HasTotals         bool
	UpTotal           uint64
	DownTotal         uint64
	CounterReset      bool
	CounterEpoch      uint64
}

// LogLevel is a normalized core log level.
type LogLevel string

const (
	LogDebug LogLevel = "debug"
	LogInfo  LogLevel = "info"
	LogWarn  LogLevel = "warn"
	LogError LogLevel = "error"
)

// LogEntry is a sanitized core log line. Adapters must redact credentials.
type LogEntry struct {
	At      time.Time
	Level   LogLevel
	Source  string
	Message string
	Fields  map[string]string
}

// LifecycleEventType is a normalized core lifecycle event.
type LifecycleEventType string

const (
	LifecycleStarting LifecycleEventType = "starting"
	LifecycleReady    LifecycleEventType = "ready"
	LifecycleReloaded LifecycleEventType = "reloaded"
	LifecycleDegraded LifecycleEventType = "degraded"
	LifecycleError    LifecycleEventType = "error"
	LifecycleExited   LifecycleEventType = "exited"
	LifecycleStopped  LifecycleEventType = "stopped"
)

// LifecycleEvent is emitted by a core adapter. Channel delivery is best-effort
// and bounded; consumers resnapshot on gaps.
type LifecycleEvent struct {
	At         time.Time
	Type       LifecycleEventType
	Generation uint64
	Message    string
}
