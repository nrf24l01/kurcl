# Selector probe-fault contract

Status: agreed API for `internal/selector` ↔ health-check `Prober` implementations.
Owner: Stage 1 selector. Consumer: `internal/healthcheck` and the Stage 4 daemon.
Date: 2026-12-06

This contract is additive. It does not change `internal/core`, `internal/healthcheck`
or the existing `selector.Prober` method signature.

## Problem

`selector.Prober.ProbeCandidate` returns `(CandidateProbe, error)`. Remote node
health is supposed to be reported as **data** (`CandidateProbe.Connectivity`), while
the Go `error` is reserved for local/control-plane faults (core not ready,
unavailable, unsupported, rejected, canceled). The selector previously treated any
probe error as a node failure and applied a recovery cooldown. A `*healthcheck.Fault`
for a core-unavailable/not-ready condition therefore cooled down healthy nodes.

## Classification API

`internal/selector` exports:

```go
// ProbeFailureClass classifies a Prober error.
type ProbeFailureClass string

const (
    ProbeFailureNone     ProbeFailureClass = ""
    ProbeFailureNode     ProbeFailureClass = "node"     // real remote node failure
    ProbeFailureBackend  ProbeFailureClass = "backend"  // core/control-plane fault
    ProbeFailureCanceled ProbeFailureClass = "canceled" // cancellation/deadline
)

// ClassifyProbeError classifies a Prober error. It is exported so adapters and
// tests can assert the same rules the selector applies.
func ClassifyProbeError(err error) ProbeFailureClass

// NodeFailureClassifier is an optional interface a Prober error may implement.
// When present it is authoritative:
//   NodeFailure() == true  -> ProbeFailureNode (cooldown the node)
//   NodeFailure() == false -> ProbeFailureBackend (abort the round, no cooldown)
type NodeFailureClassifier interface {
    error
    NodeFailure() bool
}
```

### Rules (in order)

1. `nil` → `ProbeFailureNone`.
2. `context.Canceled` / `core.ErrCanceled` → `ProbeFailureCanceled`.
3. Error implements `NodeFailureClassifier` → its `NodeFailure()` result.
4. Typed neutral core error of kind `not_ready`, `unavailable`, `unsupported`,
   `rejected`, `no_selection`, `not_found`, `invalid_config`, `internal` or
   `timeout` → `ProbeFailureBackend`. A raw `context.DeadlineExceeded` that is not
   wrapped in a typed core timeout → `ProbeFailureCanceled`.
5. Any other error → `ProbeFailureBackend`.

Rule 5 is deliberate: the `Prober` contract reserves Go errors for infrastructure
faults. A remote node failure must be reported as
`CandidateProbe{Connectivity: HealthUnhealthy}` (or `HealthDegraded` when the
fallback target succeeded), not as a generic error. Implementations that genuinely
need error-based node failures opt in with `NodeFailure() bool == true`.

## Health-check integration

`*healthcheck.Fault` represents local/control-plane faults and implements:

```go
// NodeFailure reports that this error is not a remote node failure.
func (f *Fault) NodeFailure() bool { return false }
```

That single method is the only health-check change required by this contract.
`Fault` already unwraps to the typed core error, so both the marker and
`errors.Is` remain available.

## Selector behavior

Probe phase, per candidate:

| Class | Cooldown | Round result |
|---|---|---|
| `node` | yes (exponential recovery cooldown) | continue with other candidates |
| `backend` | no | abort the whole round, fail closed, return `OutcomeBackendFault` + typed error |
| `canceled` | no | abort, fail closed, keep `OutcomeNoAvailableNodes`, return canceled/timeout error |

Backend fault abort semantics:

- No candidate is selected and no candidate is cooled down.
- Production is rejected on a bounded detached cleanup context (`RejectTimeout`).
- `Outcome.State == selector.OutcomeBackendFault`.
- `Outcome.Incomplete` and `Outcome.DeadlineExceeded` are false: a backend abort is
  a control-plane fault, not a deadline. Completed probe results in the same round
  (including a remote `HealthUnhealthy` node) are recorded as `AttemptProbe` without
  `Incomplete`; `AttemptSkipped`/`Incomplete` remain reserved for deadline-skipped
  candidates.
- The returned error preserves the original typed chain (`errors.Is(err,
  core.ErrNotReady)` etc.) so the daemon can distinguish a core fault from
  “all nodes are down”.
- `OutcomeNoAvailableNodes` remains the ordinary result for real node failures,
  cooling-down candidates and empty eligible sets — not for backend faults.
- Bounded retry/backoff after `NO_AVAILABLE_NODES` remains the daemon’s
  responsibility; the selector does not retry internally.

Canceled/deadline probe fault semantics (different from `OutcomeBackendFault`):

- The round aborts and fails closed with no cooldowns.
- `Outcome.State` stays `OutcomeNoAvailableNodes`, `Outcome.Incomplete` is true.
- `Outcome.DeadlineExceeded` is true when the probe error (or the round context)
  wraps `context.DeadlineExceeded`; otherwise it is false.
- The returned error wraps the actual cause, so `errors.Is(err,
  context.DeadlineExceeded)` or `errors.Is(err, context.Canceled)` distinguishes a
  per-probe deadline from explicit cancellation.

Verification/selection stages are unchanged: a verification failure still rejects
and cools down the candidate; cancellation/deadline during apply/verify still
rejects without cooldown.

## Compatibility

- `ProbeFailureClass` and `ClassifyProbeError` are additive exports.
- `NodeFailureClassifier` is optional; existing Probers compile unchanged.
- `OutcomeBackendFault` and `AttemptAborted` are additive constants.
- No changes to `internal/core`, `internal/healthcheck` interfaces or `go.mod`.
