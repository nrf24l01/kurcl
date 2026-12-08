// Package viewmodel is the immutable projection layer between the generated
// kurcl.v1 protobuf messages and the TUI pages.
//
// Pages consume only these values. They must not render protobuf messages
// directly, import a backend adapter, read SQLite, or start a core process.
// Root owns the authoritative Snapshot; pages receive it through
// pages.Page.SetSnapshot.
package viewmodel

import "time"

// State is a daemon lifecycle state (DaemonState without its enum prefix).
type State string

const (
	StateUnspecified State = "UNSPECIFIED"
	StateStarting    State = "STARTING"
	StateIdle        State = "IDLE"
	StateConnecting  State = "CONNECTING"
	StateConnected   State = "CONNECTED"
	StateFailover    State = "FAILOVER"
	StateNoAvailable State = "NO_AVAILABLE_NODES"
	StateCoreError   State = "CORE_ERROR"
	StateStopping    State = "STOPPING"
)

// Desired is the persisted desired-connectivity state.
type Desired string

const (
	DesiredUnspecified  Desired = "UNSPECIFIED"
	DesiredAuto         Desired = "AUTO"
	DesiredDisconnected Desired = "DISCONNECTED"
)

// CoreState is a core process lifecycle state.
type CoreState string

const (
	CoreStateUnspecified CoreState = "UNSPECIFIED"
	CoreStateStopped     CoreState = "STOPPED"
	CoreStateStarting    CoreState = "STARTING"
	CoreStateReady       CoreState = "READY"
	CoreStateDegraded    CoreState = "DEGRADED"
	CoreStateError       CoreState = "ERROR"
	CoreStateStopping    CoreState = "STOPPING"
)

// Health is the node-level aggregate health state.
type Health string

const (
	HealthUnspecified  Health = "UNSPECIFIED"
	HealthUnknown      Health = "UNKNOWN"
	HealthHealthy      Health = "HEALTHY"
	HealthDegraded     Health = "DEGRADED"
	HealthUnhealthy    Health = "UNHEALTHY"
	HealthIncompatible Health = "INCOMPATIBLE"
	HealthDisabled     Health = "DISABLED"
)

// CheckKind identifies one logical health check.
type CheckKind string

const (
	CheckKindUnspecified CheckKind = "UNSPECIFIED"
	CheckKindVPN         CheckKind = "VPN_CONNECT"
	CheckKindFallback    CheckKind = "FALLBACK_CONNECT"
	CheckKindPing        CheckKind = "PING"
)

// Protocol is the proxy protocol label.
type Protocol string

const (
	ProtocolUnspecified  Protocol = "UNSPECIFIED"
	ProtocolVLESS        Protocol = "VLESS"
	ProtocolVMess        Protocol = "VMESS"
	ProtocolTrojan       Protocol = "TROJAN"
	ProtocolHysteria2    Protocol = "HYSTERIA2"
	ProtocolShadowsocks  Protocol = "SHADOWSOCKS"
	ProtocolTUIC         Protocol = "TUIC"
	ProtocolAnyTLS       Protocol = "ANYTLS"
	ProtocolMieru        Protocol = "MIERU"
	ProtocolSudoku       Protocol = "SUDOKU"
	ProtocolSnell        Protocol = "SNELL"
	ProtocolShadowsocksR Protocol = "SHADOWSOCKSR"
	ProtocolHysteria     Protocol = "HYSTERIA"
	ProtocolShadowQUIC   Protocol = "SHADOWQUIC"
	ProtocolWireGuard    Protocol = "WIREGUARD"
	ProtocolMASQUE       Protocol = "MASQUE"
	ProtocolOpenVPN      Protocol = "OPENVPN"
)

// Transport is the proxy transport label.
type Transport string

const (
	TransportUnspecified Transport = "UNSPECIFIED"
	TransportTCP         Transport = "TCP"
	TransportWS          Transport = "WS"
	TransportGRPC        Transport = "GRPC"
	TransportHTTP        Transport = "HTTP"
	TransportH2          Transport = "H2"
	TransportXHTTP       Transport = "XHTTP"
	TransportQUIC        Transport = "QUIC"
	TransportKCP         Transport = "KCP"
)

// Security is the transport security mode.
type Security string

const (
	SecurityUnspecified Security = "UNSPECIFIED"
	SecurityNone        Security = "NONE"
	SecurityTLS         Security = "TLS"
	SecurityReality     Security = "REALITY"
)

// LogLevel is the structured log level.
type LogLevel string

const (
	LogLevelUnspecified LogLevel = "UNSPECIFIED"
	LogLevelDebug       LogLevel = "DEBUG"
	LogLevelInfo        LogLevel = "INFO"
	LogLevelWarn        LogLevel = "WARN"
	LogLevelError       LogLevel = "ERROR"
)

// CapabilitySupport answers "can this adapter do it at all?".
type CapabilitySupport string

const (
	SupportUnspecified CapabilitySupport = "UNSPECIFIED"
	SupportSupported   CapabilitySupport = "SUPPORTED"
	SupportUnsupported CapabilitySupport = "UNSUPPORTED"
	SupportUnknown     CapabilitySupport = "UNKNOWN"
)

// Availability answers "can it do it right now?".
type Availability string

const (
	AvailabilityUnspecified Availability = "UNSPECIFIED"
	AvailabilityReady       Availability = "READY"
	AvailabilityStopped     Availability = "STOPPED"
	AvailabilityBlocked     Availability = "BLOCKED"
	AvailabilityError       Availability = "ERROR"
	AvailabilityUnknown     Availability = "UNKNOWN"
)

// ReasonCode is a stable machine-readable reason. Pages switch on this, never
// on the human-readable message.
type ReasonCode string

const (
	ReasonNone                   ReasonCode = "NONE"
	ReasonDiagnosticsUnavailable ReasonCode = "DIAGNOSTICS_UNAVAILABLE"
	ReasonVersionMismatch        ReasonCode = "VERSION_MISMATCH"
	ReasonVersionUnverified      ReasonCode = "VERSION_UNVERIFIED"
	ReasonVersionDetectionFailed ReasonCode = "VERSION_DETECTION_FAILED"
	ReasonBinaryNotFound         ReasonCode = "BINARY_NOT_FOUND"
	ReasonBinaryNotExecutable    ReasonCode = "BINARY_NOT_EXECUTABLE"
	ReasonCoreStopped            ReasonCode = "CORE_STOPPED"
	ReasonCoreStarting           ReasonCode = "CORE_STARTING"
	ReasonCoreError              ReasonCode = "CORE_ERROR"
	ReasonCapabilityUnsupported  ReasonCode = "CAPABILITY_UNSUPPORTED"
	ReasonCapabilityUnknown      ReasonCode = "CAPABILITY_UNKNOWN"
	ReasonValidationFailed       ReasonCode = "VALIDATION_FAILED"
	ReasonStartFailed            ReasonCode = "START_FAILED"
	ReasonNodeIncompatible       ReasonCode = "NODE_INCOMPATIBLE"
	ReasonNodeDisabled           ReasonCode = "NODE_DISABLED"
	ReasonNodeCapacityExceeded   ReasonCode = "NODE_CAPACITY_EXCEEDED"
	ReasonNodeNotInPool          ReasonCode = "NODE_NOT_IN_POOL"
	ReasonNodeNotTested          ReasonCode = "NODE_NOT_TESTED"
	ReasonProbeUnsupported       ReasonCode = "PROBE_UNSUPPORTED"
	ReasonProbeUnavailable       ReasonCode = "PROBE_UNAVAILABLE"
	ReasonStreamUnsupported      ReasonCode = "STREAM_UNSUPPORTED"
	ReasonStreamUnavailable      ReasonCode = "STREAM_UNAVAILABLE"
	ReasonConfigReadOnly         ReasonCode = "CONFIG_READ_ONLY"
	ReasonRevisionConflict       ReasonCode = "REVISION_CONFLICT"
	ReasonFetchModeUnavailable   ReasonCode = "FETCH_MODE_UNAVAILABLE"
	ReasonTrafficUnavailable     ReasonCode = "TRAFFIC_UNAVAILABLE"
	ReasonLogsUnavailable        ReasonCode = "LOGS_UNAVAILABLE"
	ReasonCooldownActive         ReasonCode = "COOLDOWN_ACTIVE"
	ReasonPrimarySucceeded       ReasonCode = "PRIMARY_SUCCEEDED"
	ReasonCheckStale             ReasonCode = "CHECK_STALE"
	ReasonCheckNotRun            ReasonCode = "CHECK_NOT_RUN"
	ReasonNoAvailableNodes       ReasonCode = "NO_AVAILABLE_NODES"
)

// CheckOutcome is the authoritative per-check result.
type CheckOutcome string

const (
	CheckOutcomeUnspecified CheckOutcome = "UNSPECIFIED"
	CheckOutcomeNotRun      CheckOutcome = "NOT_RUN"
	CheckOutcomeChecking    CheckOutcome = "CHECKING"
	CheckOutcomePass        CheckOutcome = "PASS"
	CheckOutcomeFail        CheckOutcome = "FAIL"
	CheckOutcomeSkipped     CheckOutcome = "SKIPPED"
	CheckOutcomeStale       CheckOutcome = "STALE"
	CheckOutcomeUnsupported CheckOutcome = "UNSUPPORTED"
	CheckOutcomeUnavailable CheckOutcome = "UNAVAILABLE"
	CheckOutcomeNotNeeded   CheckOutcome = "NOT_NEEDED"
)

// Eligibility is the node's pool eligibility.
type Eligibility string

const (
	EligibilityUnspecified  Eligibility = "UNSPECIFIED"
	EligibilityEligible     Eligibility = "ELIGIBLE"
	EligibilityDisabled     Eligibility = "DISABLED"
	EligibilityIncompatible Eligibility = "INCOMPATIBLE"
	EligibilityCapacity     Eligibility = "CAPACITY_EXCLUDED"
	EligibilityNotInPool    Eligibility = "NOT_IN_POOL"
	EligibilityBlocked      Eligibility = "BLOCKED"
	EligibilityUnknown      Eligibility = "UNKNOWN"
)

// LoadState is whether the running core accepted the node.
type LoadState string

const (
	LoadStateUnspecified LoadState = "UNSPECIFIED"
	LoadStateLoaded      LoadState = "LOADED"
	LoadStateNotLoaded   LoadState = "NOT_LOADED"
	LoadStateUnknown     LoadState = "UNKNOWN"
)

// ListenerState is the SOCKS5 listener verification state.
type ListenerState string

const (
	ListenerUnspecified ListenerState = "UNSPECIFIED"
	ListenerConfigured  ListenerState = "CONFIGURED"
	ListenerListening   ListenerState = "LISTENING"
	ListenerVerified    ListenerState = "VERIFIED"
	ListenerStopped     ListenerState = "STOPPED"
	ListenerError       ListenerState = "ERROR"
	ListenerUnknown     ListenerState = "UNKNOWN"
)

// OperationState separates acceptance from completion.
type OperationState string

const (
	OperationUnspecified OperationState = "UNSPECIFIED"
	OperationAccepted    OperationState = "ACCEPTED"
	OperationRunning     OperationState = "RUNNING"
	OperationSucceeded   OperationState = "SUCCEEDED"
	OperationFailed      OperationState = "FAILED"
	OperationCanceled    OperationState = "CANCELED"
)

// RouteMode is the daemon-owned routing policy mode. The zero value is the
// legacy sticky default when no routing status is reported.
type RouteMode string

const (
	RouteModeUnspecified RouteMode = "UNSPECIFIED"
	RouteModeSticky      RouteMode = "STICKY"
	RouteModeSingle      RouteMode = "SINGLE"
	RouteModeRoundRobin  RouteMode = "ROUND_ROBIN"
)

// RouteApplyState is the routing policy apply state. APPLIED means the live
// effective route was verified; INACTIVE means logical intent was saved while
// disconnected; PENDING is never presented as APPLIED.
type RouteApplyState string

const (
	RouteApplyStateUnspecified RouteApplyState = "UNSPECIFIED"
	RouteApplyStateApplied     RouteApplyState = "APPLIED"
	RouteApplyStateInactive    RouteApplyState = "INACTIVE"
	RouteApplyStatePending     RouteApplyState = "PENDING"
	RouteApplyStateRejected    RouteApplyState = "REJECTED"
	RouteApplyStateUnavailable RouteApplyState = "UNAVAILABLE"
)

// OperationKind identifies a long-running operation.
type OperationKind string

const (
	OperationKindUnspecified  OperationKind = "UNSPECIFIED"
	OperationKindTest         OperationKind = "TEST"
	OperationKindRefresh      OperationKind = "REFRESH"
	OperationKindConnect      OperationKind = "CONNECT"
	OperationKindDisconnect   OperationKind = "DISCONNECT"
	OperationKindReconnect    OperationKind = "RECONNECT"
	OperationKindSelect       OperationKind = "SELECT"
	OperationKindRestartCore  OperationKind = "RESTART_CORE"
	OperationKindConfigReload OperationKind = "CONFIG_RELOAD"
)

// ConfigApplyState is the result of a config reload/apply.
type ConfigApplyState string

const (
	ConfigApplyUnspecified ConfigApplyState = "UNSPECIFIED"
	ConfigApplyApplied     ConfigApplyState = "APPLIED"
	ConfigApplyNotApplied  ConfigApplyState = "NOT_APPLIED"
	ConfigApplyRestart     ConfigApplyState = "RESTART_REQUIRED"
	ConfigApplyValidation  ConfigApplyState = "VALIDATION_FAILED"
	ConfigApplyUnknown     ConfigApplyState = "UNKNOWN"
)

// Reason is a typed reason plus display-only text.
type Reason struct {
	Code    ReasonCode
	Message string
}

// CapabilityStatusView separates support from runtime availability.
type CapabilityStatusView struct {
	Name         string
	Support      CapabilitySupport
	Availability Availability
	Reason       Reason
}

// PoolView is one consistent pool summary. Categories overlap as documented in
// docs/redesign/DESIGN.md: healthy/degraded/failed apply to tested eligible
// nodes; incompatible/disabled are not failures.
type PoolView struct {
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

// SOCKS5View distinguishes configured, listening and verified.
type SOCKS5View struct {
	ConfiguredAddress string
	State             ListenerState
	VerifiedAt        *time.Time
	LastResult        CheckOutcome
	Reason            Reason
}

// SelectionView is the current production selection.
type SelectionView struct {
	NodeID     string
	Generation uint64
	SelectedAt *time.Time
}

// RoutingView is the neutral routing-policy projection. It separates the
// configured logical intent from the verified effective route and never treats
// a round-robin membership as one globally active node.
//
// Present is false when the daemon did not report routing status. Legacy and
// absent status is projected as the sticky default, but Supported stays false
// so the UI never claims a live-control capability the server did not report.
type RoutingView struct {
	Present             bool
	Legacy              bool
	ConfiguredMode      RouteMode
	EffectiveMode       RouteMode
	Generation          uint64
	EffectiveGeneration uint64
	State               RouteApplyState
	Reason              Reason
	PinnedID            string
	ActiveID            string
	Members             []string
	SupportedModes      []RouteMode
	LiveMembership      bool
	Supported           bool
	CapabilityReason    string
}

// Balanced reports whether either the configured or effective mode is
// round-robin. The Overview must not present a single active node in balance.
func (r RoutingView) Balanced() bool {
	return r.Present && (r.ConfiguredMode == RouteModeRoundRobin || r.EffectiveMode == RouteModeRoundRobin)
}

// LiveControl reports whether the daemon reports a supported live routing API.
func (r RoutingView) LiveControl() bool { return r.Present && r.Supported }

// ListenerView is one core listener status.
type ListenerView struct {
	Name       string
	Network    string
	Address    string
	Listening  bool
	VerifiedAt *time.Time
}

// CoreStatusView is the core process status.
type CoreStatusView struct {
	ID        string
	Version   string
	State     CoreState
	Since     *time.Time
	LastError string
	Listeners []ListenerView
}

// LogHistoryView is bounded log retention metadata.
type LogHistoryView struct {
	Capacity      uint32
	Retained      uint32
	FirstSequence uint64
	LastSequence  uint64
	Dropped       uint64
}

// LogSourceView is one log source and its own capability status.
type LogSourceView struct {
	Source string
	Status CapabilityStatusView
}

// OperationView is a tracked long-running operation.
type OperationView struct {
	ID          string
	Kind        OperationKind
	State       OperationState
	EntityIDs   []string
	Completed   uint32
	Total       uint32
	AcceptedAt  *time.Time
	StartedAt   *time.Time
	CompletedAt *time.Time
	Error       Reason
}

// Running reports whether the operation is accepted or running.
func (o OperationView) Running() bool {
	return o.State == OperationAccepted || o.State == OperationRunning
}

// Terminal reports whether the operation reached a terminal state.
func (o OperationView) Terminal() bool {
	switch o.State {
	case OperationSucceeded, OperationFailed, OperationCanceled:
		return true
	default:
		return false
	}
}

// DaemonView is the daemon status projection.
type DaemonView struct {
	State         State
	Desired       Desired
	Core          CoreStatusView
	Selection     SelectionView
	Routing       RoutingView
	SOCKS5Address string
	SOCKS5        SOCKS5View
	Uptime        time.Duration
	EventSequence uint64
	AppVersion    string
	ConfigPath    string
	LastError     string
	Revision      uint64
	RetryPhase    string
	RetryAt       *time.Time
	RetryAttempt  int32
	Pool          PoolView
	Operations    []OperationView
	TrafficStream CapabilityStatusView
	LogStream     CapabilityStatusView
	LogHistory    LogHistoryView
	LogSources    []LogSourceView
}

// NodeView is the immutable node row/detail projection. It never contains
// credentials or a raw URI.
type NodeView struct {
	ID           string
	Name         string
	Enabled      bool
	Protocol     Protocol
	Transport    Transport
	Security     Security
	Server       string
	Port         uint32
	Health       Health
	LatencyMS    *float64
	LastChecked  *time.Time
	SourceIDs    []string
	Active       bool
	HealthReason string
	Warnings     []string

	// BalancedMember and Pinned are routing roles. They are deliberately
	// independent of Active (the production cursor/selection) and health.
	BalancedMember bool
	Pinned         bool

	Eligibility          Eligibility
	EligibilityReason    Reason
	LoadState            LoadState
	CompatibilitySupport CapabilitySupport
	CompatibilityReason  Reason
	Tested               bool
	Loaded               bool
	InPool               bool
	CooldownUntil        *time.Time
}

// HeaderView is a redacted transport header.
type HeaderView struct {
	Name  string
	Value string
}

// KeyValueView is a redacted protocol option.
type KeyValueView struct {
	Key   string
	Value string
}

// ConnectionView is redacted connection metadata.
type ConnectionView struct {
	Protocol             Protocol
	Server               string
	Port                 uint32
	Transport            Transport
	Security             Security
	ServerName           string
	ALPN                 []string
	Fingerprint          string
	AllowInsecure        bool
	TransportHost        string
	TransportPath        string
	TransportMode        string
	TransportServiceName string
	Flow                 string
	UDP                  bool
	Warnings             []string
	RealityPublicKey     string
	RealityShortID       string
	Headers              []HeaderView
	ProtocolOptions      []KeyValueView
}

// CheckView is one typed check result. Outcome is authoritative; InProgress is
// independent of the last completed result.
type CheckView struct {
	NodeID         string
	Kind           CheckKind
	Outcome        CheckOutcome
	At             *time.Time
	Duration       time.Duration
	LatencyMS      *float64
	StatusCode     int32
	ExpectedStatus int32
	Stale          bool
	Failure        Reason
	ErrorCategory  string
	Target         string
	SamplesTotal   uint32
	SamplesFailed  uint32
	InProgress     bool
	// FailureReason is the redacted display text for a failed check; Failure
	// carries the stable code.
	FailureReason string
}

// ProbeSampleView is one ping/connect sample.
type ProbeSampleView struct {
	LatencyMS  *float64
	StatusCode int32
	OK         bool
	Failure    string
}

// ChecksView is the three logical checks for the active node.
type ChecksView struct {
	NodeID    string
	Present   bool
	Primary   CheckView
	Fallback  CheckView
	Ping      CheckView
	CheckedAt *time.Time
}

// NodeDetailView is the redacted node detail plus checks.
type NodeDetailView struct {
	Summary    NodeView
	Connection ConnectionView
	Checks     []CheckView
	FetchedAt  time.Time
}

// SubscriptionView is one subscription projection.
type SubscriptionView struct {
	ID              string
	Name            string
	RedactedURL     string
	Enabled         bool
	NodeCount       uint32
	SharedNodeCount uint32
	Revision        uint64
	LastAttempt     *time.Time
	LastSuccess     *time.Time
	NextRefresh     *time.Time
	RefreshInterval time.Duration
	FetchMode       string
	LastError       string
	LastErrorDetail Reason
	// LastRefresh is the legacy last-successful refresh timestamp. Kept so
	// older consumers and the daemon's own field remain projected.
	LastRefresh *time.Time
}

// ExclusiveNodeCount is node_count - shared_node_count, derived for display.
func (s SubscriptionView) ExclusiveNodeCount() uint32 {
	if s.SharedNodeCount >= s.NodeCount {
		return 0
	}
	return s.NodeCount - s.SharedNodeCount
}

// TrafficSampleView is one real sample. Missing marks a gap; it is never a zero
// sample.
type TrafficSampleView struct {
	At          time.Time
	Up          uint64
	Down        uint64
	Interval    time.Duration
	Missing     bool
	SessionUp   uint64
	SessionDown uint64
	ActiveConns uint32
	// HasTotals reports source-native monotonic counters. UpTotal/DownTotal are
	// the source cumulative values, never used as a delta.
	HasTotals    bool
	UpTotal      uint64
	DownTotal    uint64
	CounterReset bool
	CounterEpoch uint64
}

// RateAvailable reports whether this sample carries a real positive interval so
// a rate can be derived. A priming sample (Interval == 0) has no rate.
func (s TrafficSampleView) RateAvailable() bool { return s.Interval > 0 }

// TrafficView is the bounded traffic projection. Samples is a fixed 60s ring at
// ~1 Hz owned by root; missing samples are gaps, not zeros.
type TrafficView struct {
	Support      CapabilitySupport
	Availability Availability
	Reason       Reason
	UpRate       float64 // bytes per second
	DownRate     float64 // bytes per second
	SessionUp    uint64
	SessionDown  uint64
	ActiveConns  uint32
	Samples      []TrafficSampleView
	Stale        bool
	Reset        bool
	// RateValid is false until a sample with a real positive interval arrives.
	// The UI must show "measuring…" rather than a fabricated 0 or first-point
	// rate during priming.
	RateValid    bool
	RateEpoch    uint64
	LastSampleAt *time.Time
}

// LogFieldView is one structured, redacted log field.
type LogFieldView struct {
	Key   string
	Value string
}

// LogEntryView is one sanitized log entry. Fields carries the structured
// metadata used for search and detail display; it never contains credentials.
type LogEntryView struct {
	At            time.Time
	Level         LogLevel
	Source        string
	Message       string
	Sequence      uint64
	Truncated     bool
	DroppedBefore uint64
	Fields        []LogFieldView
}

// LogsView is the bounded log projection owned by root.
type LogsView struct {
	Stream  CapabilityStatusView
	History LogHistoryView
	Sources []LogSourceView
	Entries []LogEntryView
	Stale   bool
	LastAt  *time.Time
}

// ActivityView is one meaningful state transition for the Overview activity
// panel. Successful probes are not recorded here.
type ActivityView struct {
	At      time.Time
	Level   LogLevel
	Source  string
	Message string
}

// ConfigFieldView is one read-only config field.
type ConfigFieldView struct {
	Key      string
	Label    string
	Value    string
	ReadOnly bool
	Secret   bool
	// Kind is an editor hint: bool, int, duration, string, url, path, enum,
	// listen. Options lists accepted values for enum fields.
	Kind    string
	Options []string
}

// ConfigCategoryView is one structured config category.
type ConfigCategoryView struct {
	Name   string
	Label  string
	Fields []ConfigFieldView
}

// ConfigView is the read-only configuration projection.
type ConfigView struct {
	Revision        uint64
	ReadOnly        bool
	Path            string
	YAML            string
	Warnings        []string
	Categories      []ConfigCategoryView
	Status          ConfigApplyState
	RestartRequired []string
	Loaded          bool
}

// DiagnosticsView is the core diagnostics projection.
type DiagnosticsView struct {
	CoreID                string
	BinaryPath            string
	InstalledVersion      string
	VersionDetectionError string
	RequiredVersion       string
	ProcessState          CoreState
	VersionCheck          CapabilityStatusView
	LastValidationError   string
	LastStartError        string
	Capabilities          []CapabilityStatusView
	Loaded                bool
}

// Snapshot is the one authoritative immutable projection shared by all pages.
// Root replaces it wholesale; pages must treat it as read-only.
type Snapshot struct {
	Revision    uint64
	Status      DaemonView
	Pool        PoolView
	Nodes       []NodeView
	Subs        []SubscriptionView
	Checks      ChecksView
	Traffic     TrafficView
	Logs        LogsView
	Activity    []ActivityView
	Config      ConfigView
	Diagnostics DiagnosticsView
	// CoreCapabilities is the protocol/capability projection from the snapshot.
	CoreCapabilities []CapabilityStatusView
	Operations       []OperationView

	// Details is populated by root on demand (GetNode) and keyed by node ID.
	Details map[string]NodeDetailView

	Stale       bool
	RPCOffline  bool
	LastEventAt *time.Time
	CapturedAt  time.Time
}

// Node returns a node by stable ID.
func (s Snapshot) Node(id string) (NodeView, bool) {
	for i := range s.Nodes {
		if s.Nodes[i].ID == id {
			return s.Nodes[i], true
		}
	}
	return NodeView{}, false
}

// Subscription returns a subscription by stable ID.
func (s Snapshot) Subscription(id string) (SubscriptionView, bool) {
	for i := range s.Subs {
		if s.Subs[i].ID == id {
			return s.Subs[i], true
		}
	}
	return SubscriptionView{}, false
}

// Detail returns a cached node detail by stable ID.
func (s Snapshot) Detail(id string) (NodeDetailView, bool) {
	if s.Details == nil {
		return NodeDetailView{}, false
	}
	d, ok := s.Details[id]
	return d, ok
}

// ActiveNodeID returns the production selection, empty when none.
func (s Snapshot) ActiveNodeID() string { return s.Status.Selection.NodeID }

// ActiveNode returns the active production node when present.
func (s Snapshot) ActiveNode() (NodeView, bool) {
	id := s.ActiveNodeID()
	if id == "" {
		return NodeView{}, false
	}
	return s.Node(id)
}

// Operation returns a tracked operation by ID.
func (s Snapshot) Operation(id string) (OperationView, bool) {
	for i := range s.Operations {
		if s.Operations[i].ID == id {
			return s.Operations[i], true
		}
	}
	return OperationView{}, false
}

// RunningOperations returns accepted/running operations in snapshot order.
func (s Snapshot) RunningOperations() []OperationView {
	out := make([]OperationView, 0, len(s.Operations))
	for _, op := range s.Operations {
		if op.Running() {
			out = append(out, op)
		}
	}
	return out
}
