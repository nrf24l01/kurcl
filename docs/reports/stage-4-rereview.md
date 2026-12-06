# Stage 4 re-review — final verdict (`internal/daemon`, `internal/events`)

Date: 2026-12-06
Reviewed commits: `4209a73` (R-1..R-5), `4d7a463` (I-1), `802832b` (R-3b),
`ca83c07` (R-6/R-7) and **`4cc3367` (R-7b shared fail-closed primitive)**.
Current HEAD is `4cc3367`; `internal/daemon` and `internal/events` match it.
Scope: R-7b closure only, preserving R-6/R-7/R-3b and all earlier closure.
No implementation changes; only this document was updated.
Method: read the committed diff and regression tests, ran the committed Stage 4
evidence on a clean `git archive HEAD` export, and used targeted repros for the
R-7b counterexamples (temporary files removed).

## Verdict

**All prior IDs are closed or explicitly accepted/documented. No remaining
blocker for Stage 4 daemon/events at `4cc3367`.**

- **R-7b — CLOSED.** `failClosedEmpty` no longer infers “stopped” from
  `State.Ready()`/not-ready. One shared primitive is used by every fail-closed
  path:
  - `coreDefinitivelyStopped(ctx)` returns true only for a nil `Status` error
    with `core.StateStopped`.
  - `closeProduction(ctx, cause)` clears the reported selection; returns if
    definitively stopped; otherwise rejects on a detached bounded context; if
    rejection cannot be confirmed it stops the core, sets `CORE_ERROR` with the
    joined error chain and returns the failure.

  Callers audited: `failClosedEmpty`, `failClosedReconcile`, `Disconnect`,
  `handleFault`, the active-node-removal branch, and the selection-round
  empty/no-eligible paths. Empty pool reports `NO_AVAILABLE_NODES` only after
  closure is confirmed (or the core is definitively stopped); otherwise
  `CORE_ERROR`. The prior `Status`-error and `StateError` counterexamples were
  **red at `ca83c07`** (core still routed to the disabled node while status
  cleared) and are **green at `4cc3367`**.
- **R-7 — CLOSED.** Pipeline failures (`Pool`/`List`/`Get`, `Capabilities`,
  `Supports`/eligibility, `Validate` via adapter `Reload`/`Start`, `Reload`,
  `Start`, selection-result errors) fail closed through the same primitive; the
  failed-fetch positive control keeps a healthy active node sticky.
- **R-6 — CLOSED (preserved).** Generation-tagged managed-stop credits: no-op
  `StateStopped` records none, failed stop discards, successful `Start`/`Reload`
  clears, older-generation stops are ignored, current unexpected
  `LifecycleStopped` and `LifecycleExited` crashes are still surfaced.
- **R-3b — PRESERVED.** `Disconnect` uses the same predicate: only a
  definitively stopped core skips reject; every other state/`Status` error
  attempts detached reject and stops on failure with `CORE_ERROR` and the error
  chain. The prior `StateError` + live-selection repro still passes.
- All other P0/P1/P2, R-1..R-5 and I-1 closures remain as previously verified.

## R-7b verification — requested checks

### Shared helper / only `StateStopped` bypasses

Code: `internal/daemon/reconcile.go:342-380`.

- `coreDefinitivelyStopped` uses `context.WithTimeout(ctx, CoreOpTimeout)`.
  Verified bounded independently: a `Status` that blocks until its context is
  canceled returns `false` after ~`CoreOpTimeout` (50 ms test) and cleanup then
  proceeds.
- `closeProduction` clears the reported selection before any decision, so status
  cannot name a route that is being closed.
- Reject uses a detached `context.Background`-derived `CoreOpTimeout` context, so
  caller cancellation cannot skip cleanup.
- `StateStopped` (nil error) is the only bypass; `Ready`, `Degraded`, `Starting`,
  `Stopping`, `Error` and `Status` errors all attempt reject.
- On reject failure, `stopCoreFailClosed(errors.Join(cause, rejectErr))` stops the
  core and keeps `CORE_ERROR`; the caller returns the failure. No path reports
  `NO_AVAILABLE_NODES`/`IDLE` while closure is unconfirmed.

### Counterexample red → green

Empty pool (last node disabled), a live production selection, and an unconfirmed
core status:

```text
# ca83c07 (old failClosedEmpty: Ready()-gated reject)
Status error  -> state=NO_AVAILABLE_NODES, core still routes to disabled node  FAIL
StateError    -> state=NO_AVAILABLE_NODES, core still routes to disabled node  FAIL

# 4cc3367 (shared primitive)
Status error  -> reject attempted, core no longer routes, NO_AVAILABLE         PASS
StateError    -> reject attempted, core no longer routes, NO_AVAILABLE         PASS
```

Additional independent checks at `4cc3367`:

| Case | Result |
|---|---|
| Empty pool + `Status` error, reject succeeds | **PASS** — reject attempted, no live route, `NO_AVAILABLE_NODES` |
| Empty pool + `StateError`, reject succeeds | **PASS** — reject attempted, no live route |
| Empty pool + definitively `StateStopped` | **PASS** — no reject, `NO_AVAILABLE_NODES` |
| Empty pool + `Status` error + reject fails + stop fails | **PASS** — `CORE_ERROR`, selection cleared, stop attempted, no `NO_AVAILABLE` |
| Retry after unconfirmed closure | **PASS** — state remains `CORE_ERROR` while closure is unconfirmed; a later retry only reports `NO_AVAILABLE_NODES` once the core is definitively stopped (closure achieved) |
| `Disconnect` + `Status` error + reject fails | **PASS** — `CORE_ERROR`, core stopped, selection cleared, error returned |
| `Disconnect` caller cancels after acceptance + `Status` error + reject fails | **PASS** — detached cleanup still stops the core, `CORE_ERROR`, desired persisted `disconnected` |
| `handleFault` with `Status` error | **PASS** — reject attempted via the shared primitive |
| Failed subscription fetch (positive control) | **PASS** — active node sticky, state `CONNECTED` |
| Selection backend fault on reconnect | **PASS** — no live route after the round |

### Caller-loop overwrite audit

`failClosedEmpty` returns without setting `NO_AVAILABLE_NODES` when
`closeProduction` fails; `handleMembershipChanged` returns immediately after the
empty-pool call. In `applyRound`, the empty branch runs `failClosedEmpty` and no
later statement overwrites its state (`CORE_ERROR` stays unless a subsequent
round independently confirms closure and then reports `NO_AVAILABLE_NODES`).
Failure causes are wrapped: `closeProduction` joins cause + reject error into
`stopCoreFailClosed`, which keeps `CORE_ERROR` with the chain; `Disconnect`
returns the error to the RPC layer.

### `Ready()`-as-stopped audit

`grep` of non-test daemon code shows the remaining `State.Ready()`/`!= StateStopped`
uses are not stopped inferences: `ensureCore` uses `Ready()` to decide whether to
`Reload` and `!= StateStopped` to decide whether to call `Stop`; `Status`'s default
`StateError` is a display default. All production-closure decisions use
`coreDefinitivelyStopped`/`closeProduction`.

## R-6 — preserved closure

Code: `internal/daemon/managed.go:18-95`, consumption in
`reconcile.go:566-610`.

| Requirement | Result |
|---|---|
| Credit tagged by generation; no-op `StateStopped` records none | **PASS** |
| Failed/canceled stop discards credit | **PASS** |
| Successful `Start`/`Reload` clears outstanding credits | **PASS** |
| Older-generation stop ignored without masking current unexpected stop/crash | **PASS** — independent repro: stale gen ignored, current-gen unexpected stop → `CORE_ERROR`, then `LifecycleExited` → `CORE_ERROR` |
| Prior no-op masking repro | **PASS** |
| Edge: no-op stop while `Status` errors sets a credit | **Non-blocking** — cleared by the next successful `Start`; while outstanding the core is stopped, so it cannot mask a live-core stop |

## R-3b — preserved closure

`Disconnect` uses `closeProduction`; the prior matrix (every `core.State` plus
`Status` error, live selection, reject/stop success/failure) passes, and an
independent `StateError` + live-selection repro still reports `CORE_ERROR`/no
route rather than `IDLE`.

## Prior-ID close-out (at `4cc3367`)

| ID | Final status |
|---|---|
| P0-1 retry livelock | **Closed** |
| P0-2 deadline as core fault | **Closed** |
| P0-3 unsynchronized desired | **Closed** |
| P1-1 invalid reconnect wedge | **Closed** |
| P1-2 snapshot cursor/selection coherence | **Closed** |
| P1-3 replay overflow | **Closed** |
| P1-4 reload failure traffic leak | **Closed** (`ca83c07` non-empty, `4cc3367` empty pool) |
| P1-5 disconnect cancellation / `IDLE` masking | **Closed** (R-3, R-3b, shared primitive) |
| P1-6 logs/follow/buffer | **Closed** |
| P2-1 `CONNECTED` with no selection | **Closed** |
| P2-2 `SnapshotID` unenforced | **Closed** |
| P2-3 DEGRADED reconstruction order | **Closed** |
| P2-4 per-check health fields | **Accepted, documented** |
| P2-5 config reload API | **Closed (MVP semantics)** |
| P2-6 refresh blocks loop | **Closed** |
| P2-7 dropped signals | **Closed (daemon)** |
| P2-8 stale publication | **Closed** |
| P2-9 N+1 status calls | **Accepted, documented** |
| P2-10 generation/`At` guard | **Accepted, documented** |
| P2-11 lifecycle API safety | **Closed** |
| P2-12 partial defaults | **Closed** |
| R-1 reload failure selection | **Closed** |
| R-2 selection vs actual during reconnect | **Closed** |
| R-3 `Status` error cannot skip fail-closed | **Closed** (`802832b`) |
| R-3b only `StateStopped` definitive | **Closed, preserved** |
| R-4 finite log `Sequence` | **Closed** |
| R-5 on-loop `Reload` bounded | **Closed** |
| R-6 stale managed-stop credit | **Closed (`ca83c07`)** |
| R-7 pre-`Reload` failure | **Closed (`ca83c07`)** |
| R-7b empty-pool fail-open | **Closed (`4cc3367`)** |
| I-1 managed stops / no-restore | **Verified** |

## Evidence on HEAD `4cc3367`

Clean `git archive 4cc3367` export:

```text
$ go build ./...
exit 0
$ go vet ./...
exit 0 (no output)
$ go test -count=1 -timeout 300s ./...
ok  api, cmd/kurctctl, internal/app, internal/archtest, internal/boundarytest,
    internal/cli, internal/config, internal/core, internal/core/fake,
    internal/core/mihomo, internal/daemon, internal/events,
    internal/healthcheck, internal/node, internal/rpc,
    internal/rpc/contract, internal/selector, internal/storage/sqlite,
    internal/subscription, internal/subscription/parser,
    internal/supervisor, internal/tui, pkg/client, tests/integration
$ TMPDIR=/tmp go test -race -p 1 -count=1 -timeout 1200s ./...
ok  (same package set; -p 1 only because parallel race linking exceeded the
     host's /tmp tmpfs)
```

Targeted Stage 4 regressions re-run green:
`TestFailClosedEmptyAcrossCoreStates` (all states + `Status` error, reject/stop
success/failure),
`TestMembershipReconcileFailureFailsClosed` (Capabilities/Reload-unavailable/
Reload-invalid-config/Pool),
`TestMembershipReconcileFailureWithRejectFailureStopsCore` (now genuinely fails
`Reject` and asserts `Stop`),
`TestFailedSubscriptionFetchKeepsHealthyActive`,
`TestNoOpManagedStopDoesNotMaskUnexpectedStop`,
`TestRepeatedNoOpStopDoesNotAccumulateCredits`,
`TestFailedManagedStopDoesNotMaskUnexpectedStop`,
`TestDisconnectFailClosedAcrossCoreStates`, `TestDisconnectFailClosedErrorChain`,
`TestRestartNoRestoreLeavesIdleAndSuppressesReselection`,
`TestRestartNoRestoreWithDisconnectedDesiredIsIdle`,
`TestRestartRestoreReconnectsWithoutCoreError`, `TestUnexpectedStopIsCoreError`,
`TestCrashRecoversAfterRestartRestore`, `TestReloadRollbackDoesNotStorm`,
`TestRetryDoesNotCancelActiveSlowRound`, `TestSelectionDeadlineIsNotCoreFault`,
`TestInvalidManualReconnectKeepsCoherentState`,
`TestSnapshotCursorDoesNotSkipConcurrentChange`,
`TestSnapshotSelectionAndActiveMarkerAgree`,
`TestReloadFailureClearsStatusSelection`,
`TestReconnectStartClearsStatusSelection`,
`TestFiniteLogReplayPreservesSequence`, `TestUnresponsiveReloadIsBounded`,
`TestPersistedDegradedHealthIsDeterministic`,
`TestWatchEventsEnforcesSnapshotID`.

Independent repro matrix (isolated export, temporary):

| Repro | `ca83c07` | `4cc3367` |
|---|---|---|
| Empty pool + `Status` error, live route | **fail** (route live, `NO_AVAILABLE`) | **pass** (rejected, no route) |
| Empty pool + `StateError`, live route | **fail** (route live, `NO_AVAILABLE`) | **pass** (rejected, no route) |
| Empty pool + definitively `StateStopped` | pass (no reject) | **pass** (no reject) |
| Empty pool + `Status` error + reject/stop fail | fail (`NO_AVAILABLE`) | **pass** (`CORE_ERROR`, stop attempted) |
| `Disconnect` unconfirmed + canceled caller | pass | **pass** (detached stop, `CORE_ERROR`) |
| Predicate bounded (`Status` honors ctx, 50 ms budget) | n/a | **pass** (~50 ms, false) |
| R-6 stale/current unexpected stop + crash | pass | **pass** |
| R-3b `StateError` + live selection | pass | **pass** |
| Failed-fetch positive control | pass | **pass** (sticky) |

Non-blocking residual (pre-existing, documented): `Status`/`publishStatus`
still performs a live adapter `Status` call under the service context; the
shared predicate itself is bounded by `CoreOpTimeout`, but a `Status`
implementation that ignores its context entirely can still block the caller.
The real Mihomo `Status` is in-memory, and the contract already documents this
adapter-bounded limitation.

## Concise blockers

None for Stage 4 daemon/events at `4cc3367`. R-7b is closed (empty pool now
routes through the shared `closeProduction` primitive; `NO_AVAILABLE_NODES` only
after confirmed closure, `CORE_ERROR` otherwise), R-6 and R-7 remain closed, and
R-3b is preserved. All prior P0/P1/P2, R-1..R-5 and I-1 closures stand.