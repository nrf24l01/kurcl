package selector

import (
	"context"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// HealthStatus is the selector's view of a node's health.
type HealthStatus string

const (
	HealthUnknown      HealthStatus = "UNKNOWN"
	HealthHealthy      HealthStatus = "HEALTHY"
	HealthDegraded     HealthStatus = "DEGRADED"
	HealthUnhealthy    HealthStatus = "UNHEALTHY"
	HealthIncompatible HealthStatus = "INCOMPATIBLE"
	HealthDisabled     HealthStatus = "DISABLED"
)

// PingSample is one comparable latency observation.
type PingSample struct {
	Valid      bool
	Latency    time.Duration
	MeasuredAt time.Time
	Target     string
}

// CandidateProbe is fresh selection-time input for one node.
type CandidateProbe struct {
	Connectivity HealthStatus
	Ping         PingSample
	Failure      string
}

// ConnectivityResult is a completed health-check cycle for the active node.
// Status is authoritative. At and Generation let the selector discard stale or
// obsolete observations. InProgress results are ignored and must never overwrite
// the last completed health state.
type ConnectivityResult struct {
	Status     HealthStatus
	PrimaryOK  bool
	FallbackOK bool
	At         time.Time
	Generation uint64
	InProgress bool
}

// FailureDecision reports the result of observing the active node.
type FailureDecision struct {
	NodeID              node.ID
	ConsecutiveFailures int
	Failover            bool
	FailClosed          bool
	Ignored             bool
	IgnoreReason        string
}

// OutcomeState is the result of a selection round.
type OutcomeState string

const (
	OutcomeConnected        OutcomeState = "connected"
	OutcomeNoAvailableNodes OutcomeState = "no_available_nodes"
	// OutcomeBackendFault means probing hit a local/control-plane fault (core
	// not ready/unavailable/unsupported, production path rejected, internal or
	// typed timeout). No candidate was selected or cooled down. The returned
	// error preserves the typed chain so the daemon can handle a core fault
	// explicitly instead of reporting ordinary NO_AVAILABLE_NODES.
	//
	// Canceled/deadline probe faults are reported differently: the state stays
	// OutcomeNoAvailableNodes, Outcome.Incomplete is true, DeadlineExceeded is
	// set when the cause is a deadline, and the returned error is canceled or
	// timeout with the original cause wrapped.
	OutcomeBackendFault OutcomeState = "backend_fault"
)

// AttemptStage identifies where a candidate failed or succeeded.
type AttemptStage string

const (
	AttemptProbe   AttemptStage = "probe"
	AttemptSelect  AttemptStage = "select"
	AttemptConfirm AttemptStage = "confirm"
	AttemptVerify  AttemptStage = "verify"
	AttemptSuccess AttemptStage = "success"
	// AttemptSkipped means the candidate was not probed or did not complete
	// before the selection round deadline. It is not a node failure.
	AttemptSkipped AttemptStage = "skipped"
	// AttemptAborted means the round was aborted by a backend/canceled probe
	// fault before this candidate was applied. It is not a node failure.
	AttemptAborted AttemptStage = "aborted"
)

// ProbeFailureClass classifies a Prober error. Remote node health is reported as
// CandidateProbe data; the Go error is reserved for local/control-plane faults.
type ProbeFailureClass string

const (
	// ProbeFailureNone means no error.
	ProbeFailureNone ProbeFailureClass = ""
	// ProbeFailureNode means a real remote node failure; the node may be cooled
	// down and the round may continue with other candidates.
	ProbeFailureNode ProbeFailureClass = "node"
	// ProbeFailureBackend means a core/control-plane fault; the round is aborted
	// and no candidate is cooled down.
	ProbeFailureBackend ProbeFailureClass = "backend"
	// ProbeFailureCanceled means cancellation or deadline; the round is aborted
	// without cooling down a candidate.
	ProbeFailureCanceled ProbeFailureClass = "canceled"
)

// NodeFailureClassifier is an optional interface a Prober error may implement to
// declare whether it is a real remote node failure. It is authoritative when
// present: true cools down the node; false aborts the round as a backend fault.
type NodeFailureClassifier interface {
	error
	NodeFailure() bool
}

// Attempt records a candidate's selection-round outcome.
type Attempt struct {
	NodeID     node.ID
	Stage      AttemptStage
	Reason     string
	FailClosed bool
	Incomplete bool
}

// Outcome is a completed sticky selection round.
type Outcome struct {
	State            OutcomeState
	NodeID           node.ID
	Attempts         []Attempt
	FailClosed       bool
	Incomplete       bool
	DeadlineExceeded bool
	// Generation identifies this selection round. Health observations may carry
	// it to prove they belong to the active selection.
	Generation uint64
}

// Clock supplies monotonic-enough wall time for deterministic tests.
type Clock interface {
	Now() time.Time
}

// RealClock uses the system clock.
type RealClock struct{}

// Now implements Clock.
func (RealClock) Now() time.Time { return time.Now() }

// Prober obtains fresh connectivity and comparable latency for a candidate.
// Implementations must honor ctx and never change production selection.
type Prober interface {
	ProbeCandidate(ctx context.Context, n node.Node) (CandidateProbe, error)
}

// ProbeFunc adapts a function to Prober.
type ProbeFunc func(ctx context.Context, n node.Node) (CandidateProbe, error)

// ProbeCandidate implements Prober.
func (f ProbeFunc) ProbeCandidate(ctx context.Context, n node.Node) (CandidateProbe, error) {
	return f(ctx, n)
}

// PathVerifier proves application traffic reaches the selected node through the
// production SOCKS listener. It must not switch production selection.
type PathVerifier interface {
	Verify(ctx context.Context, selection core.Selection) error
}

// VerifyFunc adapts a function to PathVerifier.
type VerifyFunc func(ctx context.Context, selection core.Selection) error

// Verify implements PathVerifier.
func (f VerifyFunc) Verify(ctx context.Context, selection core.Selection) error {
	return f(ctx, selection)
}

// Deps are the selector's collaborators.
type Deps struct {
	Core     core.Core
	Prober   Prober
	Verifier PathVerifier
	Clock    Clock
}
