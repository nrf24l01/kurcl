package healthcheck

import (
	"context"
	"errors"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/selector"
)

// Fault implements the selector's optional probe-fault marker so a real
// *Fault aborts a selection round as a backend fault without cooling the node.
var _ selector.NodeFailureClassifier = (*Fault)(nil)

// FaultKind classifies a check-infrastructure failure that must not be charged
// to a remote node. Faults are local/control-plane conditions: the daemon should
// fail closed and reconcile the core or selection instead of cooling down the
// node as if both remote targets had failed.
type FaultKind string

const (
	// FaultProductionPath means the confirmed production route was rejected,
	// pointed at a different node, or the production listener/path was otherwise
	// unusable. The remote node may be healthy.
	FaultProductionPath FaultKind = "production_path"
	// FaultSelection means the core reported no selection or an unknown/stale
	// node. Reconcile the selector/core state.
	FaultSelection FaultKind = "selection"
	// FaultCore means the neutral core transport failed (not ready, unavailable,
	// timeout, unsupported production-path probing, unexpected cancellation).
	FaultCore FaultKind = "core"
)

// Fault is a typed, additive local/control-plane failure. ConnectivityOutcome
// and CycleResult carry it without changing the shared core contract.
//
// It implements error so callers may use errors.Is/As, but a fault in a
// completed check is exposed as data (outcome.Fault / result.Fault), not as a
// node failure.
type Fault struct {
	Kind FaultKind
	Op   string
	Err  error
}

// NewFault constructs a typed fault.
func NewFault(kind FaultKind, op string, err error) *Fault {
	return &Fault{Kind: kind, Op: op, Err: err}
}

// Error implements error.
func (f *Fault) Error() string {
	if f == nil {
		return ""
	}
	message := "healthcheck fault " + string(f.Kind)
	if f.Op != "" {
		message = f.Op + ": " + message
	}
	if f.Err != nil {
		message += ": " + f.Err.Error()
	}
	return message
}

// Unwrap exposes the underlying typed core/context error to errors.Is/As.
func (f *Fault) Unwrap() error {
	if f == nil {
		return nil
	}
	return f.Err
}

// NodeFailure implements the selector's optional NodeFailureClassifier marker
// (see docs/reports/selector-fault-contract.md). A Fault is a local/control-plane
// condition, never a remote node failure, so the selector must abort the round
// without cooling the node down.
func (f *Fault) NodeFailure() bool { return false }

// AsFault extracts a typed fault from an error chain.
func AsFault(err error) (*Fault, bool) {
	var fault *Fault
	if errors.As(err, &fault) {
		return fault, true
	}
	return nil, false
}

// classifyProbeError maps a Go error from core.Probe to a local fault. Target
// measurement failures are reported in ProbeResult, not as Go errors.
//
// Cancellation/deadline is not a fault: the caller returns it as a canceled
// cycle so it is neither node health nor a core fault to reconcile.
func classifyProbeError(op string, err error) *Fault {
	if err == nil {
		return nil
	}
	// Cancellation is not a fault (handled as a canceled cycle). A timeout is a
	// backend/core fault: target timeouts are reported in ProbeResult, so a Go
	// timeout error means the core/control plane failed.
	if errors.Is(err, context.Canceled) || errors.Is(err, core.ErrCanceled) {
		return nil
	}
	switch {
	case errors.Is(err, core.ErrRejected):
		return NewFault(FaultProductionPath, op, err)
	case errors.Is(err, core.ErrNoSelection), errors.Is(err, core.ErrNotFound):
		return NewFault(FaultSelection, op, err)
	default:
		return NewFault(FaultCore, op, err)
	}
}

// classifyProbeResult maps rejected/core terminal result categories to a fault.
// Remote target failures (timeout/network/DNS/TLS/HTTP status) return nil and are
// handled as node health failures. Canceled results return nil and are handled as
// a canceled cycle, not a core fault.
func classifyProbeResult(op string, result core.ProbeResult) *Fault {
	switch result.Failure {
	case core.ProbeFailureRejected:
		return NewFault(FaultProductionPath, op, core.ErrRejected)
	case core.ProbeFailureCore:
		return NewFault(FaultCore, op, core.ErrInternal)
	default:
		return nil
	}
}

// isCanceledResult reports whether a probe result was canceled rather than a
// target-level remote failure.
func isCanceledResult(result core.ProbeResult) bool {
	return result.Failure == core.ProbeFailureCanceled
}

func canceledError(op string, result core.ProbeResult) error {
	detail := "probe canceled"
	if result.Failure != core.ProbeFailureNone {
		detail = "probe " + string(result.Failure)
	}
	return core.NewError(core.ErrorKindCanceled, op, context.Canceled, detail)
}
