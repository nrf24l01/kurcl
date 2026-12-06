package core

import "context"

// SupportState is the static capability axis. It answers "can this backend do
// this at all?" independent of whether the process is currently running.
type SupportState string

const (
	SupportSupported   SupportState = "SUPPORTED"
	SupportUnsupported SupportState = "UNSUPPORTED"
	SupportUnknown     SupportState = "UNKNOWN"
)

// AvailabilityState is the runtime axis. It answers "can the backend do this
// right now?" independent of whether the capability is statically supported.
type AvailabilityState string

const (
	AvailabilityReady   AvailabilityState = "READY"
	AvailabilityStopped AvailabilityState = "STOPPED"
	AvailabilityBlocked AvailabilityState = "BLOCKED"
	AvailabilityError   AvailabilityState = "ERROR"
	AvailabilityUnknown AvailabilityState = "UNKNOWN"
)

// ReasonCode is a stable machine-readable explanation. Clients must switch on
// it, never on human-readable messages.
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
	ReasonNoAvailableNodes       ReasonCode = "NO_AVAILABLE_NODES"
	ReasonPrimarySucceeded       ReasonCode = "PRIMARY_SUCCEEDED"
	ReasonCheckStale             ReasonCode = "CHECK_STALE"
	ReasonCheckNotRun            ReasonCode = "CHECK_NOT_RUN"
)

// Reason is a typed explanation with an optional display message. Message is
// sanitized by the RPC layer; it is never used for control flow.
type Reason struct {
	Code    ReasonCode
	Message string
}

// CapabilityStatus separates static support from current availability.
type CapabilityStatus struct {
	Name         string
	Support      SupportState
	Availability AvailabilityState
	Reason       Reason
}

// CheckOutcome is the per-check result. It is deliberately distinct from the
// node-level aggregate health state.
type CheckOutcome string

const (
	CheckNotRun      CheckOutcome = "NOT_RUN"
	CheckChecking    CheckOutcome = "CHECKING"
	CheckPass        CheckOutcome = "PASS"
	CheckFail        CheckOutcome = "FAIL"
	CheckSkipped     CheckOutcome = "SKIPPED"
	CheckStale       CheckOutcome = "STALE"
	CheckUnsupported CheckOutcome = "UNSUPPORTED"
	CheckUnavailable CheckOutcome = "UNAVAILABLE"
	CheckNotNeeded   CheckOutcome = "NOT_NEEDED"
)

// ListenerState is the observed production listener state.
type ListenerState string

const (
	ListenerStateConfigured ListenerState = "CONFIGURED"
	ListenerStateListening  ListenerState = "LISTENING"
	ListenerStateVerified   ListenerState = "VERIFIED"
	ListenerStateStopped    ListenerState = "STOPPED"
	ListenerStateError      ListenerState = "ERROR"
	ListenerStateUnknown    ListenerState = "UNKNOWN"
)

// Diagnostics is the truthful, adapter-reported runtime diagnostic projection.
// An adapter that cannot answer must return an error or not implement
// DiagnosticsProvider; the daemon then reports UNKNOWN and never guesses.
type Diagnostics struct {
	CoreID                string
	BinaryPath            string
	InstalledVersion      string
	VersionDetectionError string
	RequiredVersion       string
	ProcessState          State
	VersionCheck          CapabilityStatus
	LastValidationError   string
	LastStartError        string
	Capabilities          []CapabilityStatus
}

// DiagnosticsProvider is the optional adapter diagnostics hook. It is not part
// of Core so existing adapters remain source-compatible; composition and the
// daemon type-assert it. Implementations must not start, stop or mutate the
// core and must return actual observed values.
type DiagnosticsProvider interface {
	Diagnostics(ctx context.Context) (Diagnostics, error)
}
