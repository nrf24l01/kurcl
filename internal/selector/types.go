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
)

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
