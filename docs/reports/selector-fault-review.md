# Selector fault-classification review — commits `39e94f5`, `5c96bc6`

Date: 2026-12-06
Reviewed commits:

- `39e94f5` `fix(selector): classify probe faults without cooling healthy nodes`
- `5c96bc6` `docs(selector): clarify fault classification edge cases`
- Contract under review: `docs/reports/selector-fault-contract.md`

Scope: the selector fault-classification change and the health-review P1-4 fix.
No implementation files were edited, no subagents were used, and no broad suite was
run. The concurrent healthcheck/daemon WIP was inspected only where this contract
depends on it.

## Verdict

| Area | Verdict |
|---|---|
| Spec compliance (health-review P1-4, TASK §6/§7 fault semantics) | **PASS with one delivery gap** |
| Code quality | **PASS with minor issues** |
| Prior unresolved IDs (Stage 1 R1–R9) | **None; no regression** |
| Health-review P1-4 | **Resolved in behavior**; the documented healthcheck marker is not part of these commits (F1) |

The neutral classification is correct, the backend/canceled abort is fail-closed
with no candidate cooldown, remote `HealthUnhealthy` still cools down, and the
typed chain survives the wrap. The only material gap is that the contract's
"`*healthcheck.Fault` implements `NodeFailure()`" statement is true only in the
uncommitted working tree, not in either reviewed commit. Behavior is still correct
without the marker because rule 5 defaults unknown errors to backend.

## Verification matrix

| Requirement | Result | Evidence |
|---|---|---|
| Neutral optional `NodeFailure()` marker, authoritative when present | PASS | `probe_fault.go:21-27`; marker checked after cancellation and before typed kinds. Throwaway test: marker `true` over `ErrNotReady` → node; marker `false` over `ErrRejected` → backend. |
| Backend fault aborts the round, fail-closed | PASS | `selector.go:426-461`; initial reject plus abort reject; `Selected()` returns `ErrNoSelection`; `SelectCalls()` empty. Tests `TestProbeBackendFaultAbortsRoundWithoutCooldown`, `TestProbeBackendFaultDoesNotCooldownAlreadyFailedNode`. |
| No candidate cooled down on backend fault | PASS | `selector.go:429-461` returns before the `nodeFailures` cooldown loop at `:474-476`. Verified with a mixed round (node-marked error + remote unhealthy + backend fault): zero cooldowns, state `backend_fault`. |
| Canceled probe fault: abort, no cooldown, no publish | PASS | `selector.go:400-404`, `:458-460`; `TestProbeCanceledErrorDoesNotCooldownOrPublish`. |
| Remote `HealthUnhealthy` still cools down | PASS | `selector.go:416-422`, `:474-476`; `TestRemoteDualFailureStillCoolsDown`. |
| `NodeFailure()==true` error still cools down and continues | PASS | `TestProbeNodeFailureErrorCoolsDownAndContinues`. |
| Typed chain preserved for backend fault | PASS | `selector.go:456` wraps with `%w`; throwaway test: `errors.Is(err, core.ErrNotReady)` true through a fault-like wrapper. |
| Daemon `OutcomeBackendFault` handling | PASS (WIP, untracked) | `internal/daemon/reconcile.go:130-140`, `:159-165`; error-first `ClassifyProbeError` maps the wrapped fault to `StateCoreError` + retry. Not part of the reviewed commits. |
| Existing apply/verify behavior unchanged | PASS | No diff in that block; cancellation/deadline still rejects without cooldown. |
| Additive API / no core or go.mod change | PASS | `git show --stat` shows selector + docs only; no `internal/core`, `go.mod`, `go.sum`. |

## Findings

### F1 (P2, delivery/compliance) — the committed contract documents a healthcheck marker that the commits do not contain
- Files: `docs/reports/selector-fault-contract.md` (health-check integration section; `5c96bc6` changed "must implement" to "implements"), `internal/healthcheck/fault.go`.
- Finding: `git show 39e94f5:internal/healthcheck/fault.go` has no `NodeFailure()` method; the method exists only as an uncommitted working-tree change. The contract therefore asserts an integration state that the reviewed commits do not deliver.
- Impact: behavior is still correct today because `ClassifyProbeError` defaults any non-marker error to backend (`probe_fault.go:41-43`), and every `*healthcheck.Fault` carries a sentinel/typed core error or falls through to that default. The marker is defensive, not required for current behavior. But the contract is inaccurate as committed, and a later rule change could silently regress the intended intent.
- Fix: commit the marker with the selector change (or reword the contract to "should implement"), and add the compile-time assertion in F2.

### F2 (P2, cross-layer test/contract) — no assertion or test that the real `*healthcheck.Fault` satisfies the marker
- Files: `internal/selector/probe_fault_test.go:43-60` (local `controlPlaneFault` mirror), `internal/healthcheck` (no `var _ selector.NodeFailureClassifier`).
- Finding: the selector tests validate the marker with a local look-alike, not the real type. `healthcheck` already imports `selector`, so a compile-time assertion is cheap and would have caught F1.
- Fix: add `var _ selector.NodeFailureClassifier = (*Fault)(nil)` in `internal/healthcheck/fault.go` and a small test that `selector.ClassifyProbeError(healthcheck.NewFault(...))` is `ProbeFailureBackend` for `FaultCore`, `FaultProductionPath` and `FaultSelection`.

### F3 (P3, diagnostics) — canceled branch loses the underlying cause and always reports cancellation
- File: `internal/selector/selector.go:458-460`.
- Finding: when the probe error is a raw `context.DeadlineExceeded` while the round context is still alive, `ClassifyProbeError` returns `ProbeFailureCanceled`, and the abort returns `contextError(..., context.Canceled)` without wrapping `canceledFault`. `Outcome.DeadlineExceeded` stays false. The contract permits "canceled/timeout", but timeout detail is lost.
- Impact: the daemon currently treats both as canceled, so no behavioral break; diagnostics and future callers cannot distinguish a per-probe deadline from explicit cancellation.
- Fix: if `errors.Is(canceledFault, context.DeadlineExceeded)` return a timeout error (and set `DeadlineExceeded`), or wrap `canceledFault` with `%w` and document the daemon mapping.

### F4 (P3, compatibility) — generic non-marker errors now abort the whole round instead of cooling down one node
- File: `internal/selector/probe_fault.go:41-43`; behavior at `selector.go:395-411`.
- Finding: rule 5 is deliberate and documented, but it is a behavior change for any existing `Prober` that returned a generic error for a node failure (for example the test helper's `errors.New("no test probe result")`). Those rounds now abort as backend faults instead of cooling down and continuing.
- Impact: the only production `Prober` (`healthcheck.Checker`) reports node failures as data, so this is correct for the shipped path. Third-party/test probers must adopt the marker.
- Fix: add a migration note to the contract; no code change required.

### F5 (P3, metadata) — aborted attempts mark node failures/backend faults as `Incomplete`
- File: `internal/selector/selector.go:441-445`.
- Finding: in the abort branch every `faultReasons` entry (including a real `HealthUnhealthy` node and the backend-faulted node) is emitted as `AttemptProbe` with `Incomplete: true`, while `AttemptSkipped` already means "deadline". This conflates "fault" with "round deadline" and can confuse UI/diagnostics.
- Fix: reserve `Incomplete` for `AttemptSkipped`/deadline entries; use `AttemptAborted` or `AttemptProbe` without `Incomplete` for fault entries.

### F6 (P3, doc accuracy) — `OutcomeBackendFault` comment includes cancellation/deadline, but the code does not use it for canceled faults
- File: `internal/selector/types.go:67-72`.
- Finding: the constant comment says cancellation or deadline also yield `OutcomeBackendFault`; the canceled branch keeps `OutcomeNoAvailableNodes` (`selector.go:458-460`). The contract doc is correct; the Go doc comment is not.
- Fix: narrow the comment to backend/control-plane faults and state that canceled faults keep `OutcomeNoAvailableNodes` plus a canceled/timeout error.

## Cross-layer observations (outside these commits)

The daemon is untracked Stage 4 WIP, so these are coordination notes, not findings
against `39e94f5`/`5c96bc6`:

- `internal/daemon/reconcile.go:159-165` handles `OutcomeBackendFault`, but
  `Connect` always returns a non-nil error for that state, so the error branch at
  `:130-140` is the path actually taken; the switch case is currently redundant.
- The daemon reuses `selector.ClassifyProbeError` on the `Connect` error. A selector
  round-deadline error is `core.ErrorKindTimeout`, which classifies as backend, so a
  slow selection round would be handled as `StateCoreError` and stop the core. That
  follows the contract's rule 4 but may be heavier than intended; decide in Stage 4
  whether round timeouts should be `NO_AVAILABLE_NODES` with retry instead.

## Regressions checked

- `probeRound` now marks a probe error incomplete only when the round context is also done (`selector.go:738`, `:756`). Round-deadline behavior is preserved: `TestRoundDeadlineDoesNotCoolDownUnprobedCandidates` passes.
- Node cooldowns moved after the abort check. Normal-path cooldowns still apply to probe errors classified node and to `HealthUnhealthy` data (`selector.go:474-476`); the full selector suite passes.
- `Attempt`/`Outcome` additions are additive; no existing switch outside `internal/selector` references them in the reviewed commits (the daemon switch is untracked WIP).
- No import-boundary change: `probe_fault.go` imports only `context`, `errors`, `internal/core`; `internal/archtest` passes.

## Evidence

Run in a clean `git archive 39e94f5` checkout (no working-tree WIP):

```text
$ go test -count=1 ./internal/selector
ok  	github.com/Technik12345/kurcl/internal/selector	0.332s

$ go test -race -count=1 ./internal/selector
ok  	github.com/Technik12345/kurcl/internal/selector	1.392s

$ go vet ./internal/selector ./internal/archtest
exit 0

$ go test -count=1 ./internal/archtest
ok  	github.com/Technik12345/kurcl/internal/archtest	0.006s
```

Throwaway probes (outside the repository) additionally confirmed: marker precedence,
mixed-round abort with zero cooldowns, raw `DeadlineExceeded` classification, and
typed-chain preservation through a fault-like wrapper. The working tree builds
`internal/healthcheck` and `internal/daemon` with the uncommitted marker/daemon WIP.

## Unresolved prior IDs

- Stage 1 `R1`–`R9` (`docs/reports/stage-1-final-review.md`): **none**; this change
  does not touch the operation lock, publication or deadline logic, and the selector
  suite including the R1–R4 regressions passes.
- Health-review `P1-4`: **resolved in behavior** by this change. Remaining caveat is
  the delivery/doc gap F1 and the missing real-type assertion F2, not the cooldown
  bug itself.
- New IDs: F1–F6 above; F1/F2 should be closed before the contract is treated as
  implemented cross-layer.
