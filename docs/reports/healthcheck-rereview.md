# Health-check re-review — commits `6df6486`, `bf53c09`

Date: 2026-12-06
Reviewed commits:

- `6df6486` `fix(healthcheck): real-clock loop, fallback verify, suspend and fault marker`
- `bf53c09` `fix(healthcheck): cap blocked scheduler wait`

Baseline findings: `docs/reports/healthcheck-review.md` (P1-1 … P1-4, P2-1 … P2-4).

Scope: `internal/healthcheck/` only, plus the existing `internal/selector`
fault-classification contract it now implements. No implementation files were
edited by this review. Daemon reconciliation (`3c4f0e8`) and Stage 5/6 work are
out of scope and were not inspected. The `internal/healthcheck` tree is
byte-identical to `bf53c09` in the current worktree
(`git diff --stat bf53c09 -- internal/healthcheck` is empty).

## Verdict

| Area | Verdict |
|---|---|
| Spec compliance (§6 three checks, same-node fallback, comparable latency, suspend handling, cancellation/revision, bounds, production-path verification) | **PASS** |
| Code quality | **PASS with non-blocking residuals** |
| Unresolved prior IDs (P1-1 … P1-4) | **None — all resolved** |
| Non-blocking P2 items | **All addressed; one minor documentation nuance noted** |

All four prior P1 defects are fixed at the code level, covered by deterministic
regressions, and independently reproduced as fixed in a throwaway harness against
a pinned worktree at `bf53c09` (no repository edits). The fixes do not regress
priority, bounds, cancellation or the existing check semantics.

## P1-1 (was Critical) — real-clock `Run` busy-spin / ignored cancellation

**Resolved.** `internal/healthcheck/scheduler.go:246-293`.

The `recheck < wait` spin pattern is gone. `Run` now computes one `wait`, records
`deadline = now + wait` as `expectedWake`, creates the timer, and blocks in a
single `select` on `runCtx.Done()`, `wakeCh`, and `timer.C()`
(`:278-293`). A clock that jumped past the deadline is handled by a bounded
post-timer check that stops the timer, re-checks cancellation, and `continue`s
(`:268-276`). `nextWaitLocked` now always returns a positive wait for existing
nodes (`:580-614`), so the post-timer branch cannot spin.

Independent reproduction at `bf53c09` (real clock, active node, 20 ms-class
interval):

```text
[1] Run returned on cancel; timers/200ms=3
```

versus the pre-fix `~21,000,000` timers/200 ms with cancellation ignored.

Coverage: `TestSchedulerRealClockRunDoesNotBusySpinAndCancels`
(`review_regression_test.go:40-77`) uses a `countingClock` wrapping `RealClock`,
asserts `< 100` timers over 150 ms, and asserts cancellation returns within 1 s.
Targeted `-race` run passes. This is a genuine real-clock test, closing P2-2.

## P1-2 (was High) — `Verify` rejected `DEGRADED` nodes

**Resolved.** `internal/healthcheck/checker.go:457-502`.

`Verify` now applies primary-then-same-node-fallback through the production path:
probe `vpn_connect` (`:465`), and on failure probe `fallback_connect` (`:482`);
either exact-status success returns `nil` (`:475`, `:492`). Canceled results
return a canceled error (`:472`, `:489`); otherwise `unavailable`/`rejected`
(`:496-501`). A global primary-target outage no longer fails verification.

Independent reproduction (primary down, fallback + ping healthy through the node):

```text
[P1-2] ProbeCandidate connectivity=DEGRADED pingValid=true
[P1-2] Verify err=<nil> (want nil)
[P1-2] selector.Connect state=connected node="9c5e…" err=<nil> cooldown=false
```

Coverage: `TestCheckerVerifyAcceptsFallbackSuccessOnProductionPath`
(`review_regression_test.go:122-159`) asserts both probes are
`VerifyProductionPath=true` on the same node and that `Verify` returns nil; and
`TestSelectorConnectsDegradedNodeWhenPrimaryTargetDown` (`:161-208`) asserts the
selector connects the degraded node with no cooldown. Both pass under `-race`.

## P1-3 (was High) — suspend false-positive on standby-only pools

**Resolved.** `internal/healthcheck/scheduler.go:514-526`, `:544-546`.

Suspend is no longer detected from an absolute inter-dispatch gap. It compares
`now` against `expectedWake`, the instant `Run` expected its timer to fire
(`:522-525`); deviation beyond `max(ActiveInterval, 1s)` in either direction is
suspend-like. Early wakes rebase `expectedWake` to `now` (`:287-289`), and
`invalidateLocked` resets the baseline (`:544-546`). A normal standby wake occurs
at the expected instant (`extra ≈ 0`) and is not misclassified.

Independent reproduction (standby-only, advance exactly one `StandbyInterval`,
no suspend):

```text
[2] standby interval: gen 1->1 stale=0 (want gen unchanged, stale 0)
```

versus the pre-fix `gen 1->2, stale 0->1`.

Coverage: `TestSchedulerStandbyIntervalIsNotSuspend`
(`review_regression_test.go:211-245`, asserts generation unchanged and no stale
marking), `TestSchedulerSuspendDetectionUsesExpectedWakeNotAbsoluteGap`
(`:247-276`, overdue wake invalidates, `expectedWake == now` does not), and
`TestSchedulerRealClockOverdueExpectedWakeInvalidates` (`:279-297`). All pass.

## P1-4 (was Medium-High) — faults became selector node failures / cooldowns

**Resolved.** `internal/healthcheck/fault.go:11-14`, `:74-78`;
`internal/selector/probe_fault.go`; `internal/selector/selector.go:395-429`.

`*Fault` now implements `selector.NodeFailureClassifier` with
`NodeFailure() bool { return false }`, asserted at compile time
(`var _ selector.NodeFailureClassifier = (*Fault)(nil)`). The selector classifies
the marker as `ProbeFailureBackend`, aborts the round as
`OutcomeBackendFault`, and applies **no** cooldown. This is the neutral marker
the prior review required; healthcheck does not import the adapter and the
selector does not import healthcheck.

Independent reproduction (not-ready core → control-plane fault):

```text
[P1-4] core-fault Connect state=backend_fault err=… healthcheck fault core: Probe: not_ready … cooldown=false
```

Coverage: `TestFaultImplementsSelectorMarker`, `TestFaultClassifiesAsBackendForSelector`,
`TestFaultNodeFailureFalseOverridesTypedKind` (`fault_test.go`), and
`TestCheckerFaultAbortsSelectorRoundWithoutCooldown`
(`selector_integration_test.go:120-153`, asserts `OutcomeBackendFault`, no
cooldown, wrapped `core.ErrNotReady`). All pass.

## Timeout / cancellation semantics (no false healthy)

**Correct.** `internal/healthcheck/fault.go:94-127`, `checker.go:179-252`,
`:295-345`, `:351-410`.

- Canceled Go errors (`context.Canceled` / `core.ErrCanceled`) classify as
  `nil` fault; `checkConnectivity`/`CheckPing`/`Verify` return a canceled error
  (`canceledError`, `fault.go:135`) and the scheduler drops the cycle without
  observing node health (`scheduler.go:396-406`).
- A canceled `ProbeResult` (`ProbeFailureCanceled`) is detected by
  `isCanceledResult` before status evaluation, so it cannot become `HEALTHY`.
- Target-level timeouts/network/DNS/TLS/HTTP failures remain `ProbeResult` data →
  completed node health, never a fault.
- A core-level Go timeout is a `FaultCore` (backend), not a node failure.
- `pingOK`/`probeOK` require `Failure == none`, so a timeout is never a valid
  latency.

Independent reproduction:

```text
[cancel] CheckConnectivity status=UNKNOWN completed=false fault= errIsCanceled=true
```

Coverage: `TestCheckerCancellationIsNotCoreFault`,
`TestCheckerCanceledProbeResultIsNotCoreFault`,
`TestCheckerCancellationDoesNotOverwriteLastKnownHealth`,
`TestCheckerActualDualRemoteFailureUnderProductionIsUnhealthy` — all pass.

## Scheduler bounds, priority and finish-wake (no starvation)

**Unchanged and correct.** `scheduler.go:304-378`, `:488-502`.

- Dispatch sorts due work priority-first, then `nextDue`, then node ID
  (`:326-340`); the start loop re-sorts the queue by priority (`:352-358`).
  Active/priority nodes are scheduled at `now` on `Update` (`:210-213`).
- `finishJob` removes the running entry, decrements `runningCount`, advances
  `nextDue`, then calls `wakeLocked()` and `idle.Broadcast()` (`:488-501`), so a
  finishing check wakes the loop to dispatch queued/priority work. `bf53c09`
  additionally caps a capacity-blocked sleep to `ActiveInterval`
  (`scheduler.go:250-257`) so a missed wake cannot stall for a standby interval.
- Global concurrency, per-node no-overlap, and bounded queue
  (`2 × concurrency`) are unchanged.

Targeted `-race -count=5` run of the priority/bounds/cancellation/suspend/clock
tests passes (`ok internal/healthcheck 1.75s`), and a full `-race -count=3`
package run passes (`ok … 1.78s`).

## P2 items

- **P2-1 (test-only `waitIdle` in production code)** — resolved. `waitIdle` moved
  to `scheduler_testhelper_test.go:11-17`; production retains only the
  `idle.Broadcast()` in `finishJob`.
- **P2-2 (no real-clock `Run` test)** — resolved (see P1-1).
- **P2-3 (partial-sample success)** — resolved/documented. Connectivity checks now
  always issue exactly one request per target (`checker.go:206-207`, `:242-243`),
  so `hasExpectedSample` reduces to exact single-sample status for connectivity;
  `Samples`/`Aggregate` are documented as ping-only (`config.go:21-27`).
- **P2-4 (non-context cancellation as `FaultCore`)** — resolved (see timeout /
  cancellation above).

## Residuals (non-blocking)

- **Documentation nuance in `scheduler.go:396-406`.** The comment says
  "Cancellation/deadline: not a node failure … Drop the cycle", but only
  cancellation yields `classifyProbeError == nil`; a *deadline* error classifies
  as `FaultCore` and is delivered as a fault (unless the job context itself is
  done, in which case it is dropped earlier). Behavior is defensible (a core
  timeout is a backend fault); the comment conflates the two. Documentation-only.
- **Suspend tolerance floor.** `detectSuspendLocked` uses
  `max(ActiveInterval, 1s)`, so a suspend shorter than that is not invalidated.
  Since such a gap leaves results within `MaxResultAge`, this is acceptable and
  not a stale-result risk.
- **`bf53c09` cap is belt-and-suspenders.** `nextWaitLocked` already returns
  `ActiveInterval` when blocked, so the `blocked && wait > ActiveInterval` cap
  is defensive; no behavioral harm.

## Unresolved prior IDs

None. P1-1, P1-2, P1-3, P1-4 and P2-1 … P2-4 are resolved. The residuals above
are documentation/defensive notes, not defects.

## Evidence summary

- Inspected `git show` for both commits and the resulting
  `internal/healthcheck/{scheduler,checker,fault,config}.go` and new tests.
- Targeted `-race` runs: real-clock busy-spin/cancel, standby-not-suspend,
  suspend detection, fallback verify, degraded connect, fault classification,
  cancellation semantics, priority/bounds/cancellation/suspend/clock, and full
  package `-count=3` — all pass.
- `go build`/`go vet ./internal/healthcheck` clean; `internal/archtest`,
  `internal/boundarytest`, `internal/selector` pass (no boundary/import cycle).
- Independent real-clock and controlled-clock harnesses under `/tmp/opencode`
  against a pinned worktree at `bf53c09` reproduced the fixes; no repository
  files were modified.
