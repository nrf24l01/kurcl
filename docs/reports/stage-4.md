# Stage 4 Report — Health scheduling and daemon reconciliation

Date: 2026-12-06
Status: **Stage 4 daemon/events half implemented and verified in isolation.** The
Kurcl MVP is **not** complete. Health checking was delivered earlier (see
`docs/reports/healthcheck.md` and `docs/reports/healthcheck-review.md`).

## Scope delivered

This change owns only:

- `internal/daemon/` — serialized reconciliation state machine and neutral service.
- `internal/events/` — bounded, sequenced event hub.
- `docs/reports/stage-4.md`, `docs/reports/daemon-contract.md`.

It does not edit `internal/app`, `cmd/kurcld`, `internal/core/mihomo`,
`internal/healthcheck`, `internal/selector`, `internal/storage`, migrations,
`go.mod` or the shared ledger. The composition root (Stage 7) wires this service
and adapts its neutral types to `internal/rpc/contract`.

## Architecture ruling

Reconciliation lives in `internal/daemon` and depends only on neutral contracts:
`core.Core`, `selector.Selector`, `healthcheck.Checker`/`Scheduler`,
`storage.Store`, `subscription.Manager` (through the narrow
`daemon.SubscriptionManager` interface) and `node`. It never imports
`internal/core/mihomo`, SQLite, `internal/rpc` or `internal/app`. The composition
root may import concrete adapters solely for factory construction; it must not own
domain decisions. `docs/reports/daemon-contract.md` is the handoff.

## What is implemented

### Serialized reconciliation

- One control-loop goroutine applies every state transition in arrival order.
- Selection rounds run in a cancellable worker, never under the state mutex. A
  newer command bumps a revision token and cancels the obsolete round; a stale
  result can never publish a selection or overwrite core selection.
- The global mutex is held only for short in-memory reads/writes. Network, core,
  selector and storage I/O always happen without it.
- Commands, signals, observations and round results use bounded channels; the
  daemon never spawns an unbounded number of goroutines or queues.

### Desired state and lifecycle

- `InitDesiredConnectivity` runs once at `Start`: `auto_connect` applies on first
  initialization only; explicit connect/disconnect always wins and survives
  restarts.
- `Connect` persists connected and starts a round; `Disconnect` persists
  disconnected, fails production closed and leaves the daemon available;
  `Reconnect(id)` validates a manual preference and starts a fresh round.
- A healthy active node is sticky: membership additions reload the core with the
  new set but never preempt it; only removal/disable/incompatibility invalidates
  the active node and triggers reselection.
- Manual selection is validated (enabled, loadable) and becomes sticky only after
  the selector confirms select + verify.
- The retry loop uses bounded exponential backoff (`RetryInitial`→`RetryMax`) for
  `NO_AVAILABLE_NODES`, `CORE_ERROR` and `FAILOVER`, and wakes early on relevant
  membership/fault signals.

### Core readiness, crash and fail-closed

- The core is started with the eligible node set after filtering unsupported and
  over-capacity nodes (with visible reasons).
- Crash/restart lifecycle events fail production closed and trigger recovery of
  desired state.
- Any `Reject`/`Invalidate` failure stops the core (fail-closed unverified) and
  leaves desired connectivity unchanged; the retry loop restarts it later.
- Backend/control-plane faults are classified `CORE_ERROR` with a bounded core
  restart, never `NO_AVAILABLE_NODES`, and never cool down a healthy remote node.

### Health integration (exact current API)

- `healthcheck.CycleResult.Completed`/`Fault` are consumed: a `Fault != nil` result
  is never fed to `selector.ObserveConnectivity` and never cools down a node; the
  daemon fails closed and reconciles the core/production path.
- Completed cycles are persisted per logical check (`vpn_connect`,
  `fallback_connect`, `ping`) with failures kept latency-absent.
- The scheduler revision is not copied into the selector generation: the daemon
  passes `selector.ActiveGeneration()` and the cycle's non-zero `At` into
  `ObserveConnectivity`.
- Selection probe faults use `selector.ClassifyProbeError` and
  `OutcomeBackendFault`: backend faults abort the round, fail closed and reconcile
  the core; cancellation of obsolete rounds is ignored.

### Scheduling

- Periodic subscription refresh: a control-loop ticker (default 30s) refreshes
  enabled sources whose per-source interval (default 6h) is due, then reconciles
  membership without latency-only reselection.
- Health scheduling uses the neutral `healthcheck.Scheduler` with TASK defaults
  (active 10s, standby 120s, concurrency 8, threshold 2, max result age 120s).

### Events

- `internal/events.Hub` assigns strictly monotonic sequences, retains a bounded
  replay window and fans out to independent bounded subscribers.
- A slow subscriber is disconnected (channel closed) rather than blocking the
  daemon; a cursor outside the window or ahead of the producer returns
  `ErrResyncRequired` so the client fetches a new snapshot.
- `Snapshot.Cursor` equals `Status.EventSequence`; `WatchEvents` replays after a
  cursor and stamps sequence/snapshot onto delivered events.

### Shutdown

- `Stop` cancels background work, waits for goroutines, rejects production,
  terminates and reaps the core within bounded timeouts, then closes the hub.

## Public API

### `internal/daemon`

Types: `State` (8 states, `Valid`), `Config`/`DefaultConfig`/`Validate`, `Deps`,
`Service`, `Clock`/`RealClock`, `Snapshot`, `Status`, `CoreStatus`, `Selection`,
`NodeView`, `Health`, `HealthResult`, `ProbeSample`, `ListNodesOptions`,
`TestRequest`, `TestEvent`, `TestResult`, `Progress`, `ConfigView`, `ReloadResult`,
`MonitorCapabilities`, `Event`, `EventKind`, `NodesChanged`,
`SubscriptionsChanged`, `CoreLifecycleEvent`, `ResyncRequired`, `LogRecord`,
`EventCursor`, `ConfigController`, `SubscriptionManager`; errors `ErrStopped`,
`ErrNotRunning`.

`New(cfg, deps)`, `Start`, `Run`, `Stop`, `Status`, `Snapshot`, `Connect`,
`Disconnect`, `Reconnect`, `SelectNode`, `RestartCore`, `ListNodes`, `GetNode`,
`AddNode`, `EnableNode`, `DisableNode`, `NotifyPoolChanged`, `TestNodes`,
`GetCoreStatus`, `GetCoreVersion`, `GetCoreCapabilities`, `MonitorCapabilities`,
`WatchEvents`, `WatchTraffic`, `WatchLogs`, `SetConfigController`, `GetConfig`,
`ReloadConfig`.

`*subscription.Manager` satisfies `daemon.SubscriptionManager` (compile-time
assertion in `interfaces.go`).

### `internal/events`

`Hub[T]`, `NewHub`, `NewHubWithQueue`, `Publish`, `Latest`, `Subscribe`,
`SubscribeLimit`, `SetSnapshotID`, `SnapshotID`, `SubscriberCount`, `Close`,
`Record[T]`, `Subscription[T]`, `ErrResyncRequired`, `ErrClosed`,
`DefaultQueueSize`.

## TDD evidence

Tests were authored first and observed failing:

- `internal/events`: `undefined: NewHub`, `ErrResyncRequired` before `hub.go`
  existed. One slow-subscriber test then exposed that the default queue (128)
  exceeded the test's event count; a `NewHubWithQueue` constructor was added and
  the overflow test made deterministic.
- `internal/daemon`: `internal/daemon` had only `types.go`, so the first test run
  failed on undefined `New`, `Service`, `Config`, etc. Subsequent runs surfaced
  real defects that were fixed: selection was published to the event hub but not
  recorded in status; `WatchEvents` delivered a zero sequence; membership changes
  did not reload the core with new nodes.

## Tests added

Events: monotonic sequence + replay, gap/future-cursor resync, `maxReplay` limit,
slow-subscriber disconnect without blocking the publisher or other subscribers,
close semantics, concurrent publish/subscribe.

Daemon: auto-connect selects the fastest healthy node; adding a faster node does
not preempt the active; disconnect persists and fails closed; explicit disconnect
survives restart; production-path fault fails closed without cooling a healthy
node; core backend fault is `CORE_ERROR` not `NO_AVAILABLE_NODES`; no-available
retry with cooldown; event cursor consistency; event replay after cursor; gap →
resync; multiple independent clients with a stalled slow client; manual selection
is sticky; real-clock `Run` stops promptly (busy-spin guard); core crash recovery;
obsolete round canceled by disconnect; all-nodes-down then recovery; degraded
initial selection end-to-end; concurrent commands; disconnect wins over a slow
round.

## Verification (exact output)

Environment: Go `go1.27.4-X:nodwarf5 linux/amd64`; module directive `go 1.26.0`.
The committed tree was exported with `git archive HEAD` to an isolated directory
and verified there so concurrent uncommitted WIP could not mask a failure.

```text
$ go test -count=1 -timeout 90s ./internal/daemon ./internal/events
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events

$ go test -race -count=1 -timeout 150s ./internal/daemon ./internal/events
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events

$ go vet ./internal/daemon ./internal/events
exit 0 (no output)

$ go build ./internal/daemon ./internal/events ./internal/healthcheck ./internal/selector ./internal/core ./internal/storage ./internal/subscription
exit 0

$ go build ./...          # committed tree
exit 0

$ go test -count=1 -timeout 150s ./...   # committed tree
ok   github.com/Technik12345/kurcl/api
ok   github.com/Technik12345/kurcl/cmd/curclctl
ok   github.com/Technik12345/kurcl/internal/archtest
ok   github.com/Technik12345/kurcl/internal/boundarytest
ok   github.com/Technik12345/kurcl/internal/cli
ok   github.com/Technik12345/kurcl/internal/config
ok   github.com/Technik12345/kurcl/internal/core
ok   github.com/Technik12345/kurcl/internal/core/fake
ok   github.com/Technik12345/kurcl/internal/core/mihomo
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events
ok   github.com/Technik12345/kurcl/internal/healthcheck
ok   github.com/Technik12345/kurcl/internal/node
ok   github.com/Technik12345/kurcl/internal/rpc
ok   github.com/Technik12345/kurcl/internal/rpc/contract
ok   github.com/Technik12345/kurcl/internal/selector
ok   github.com/Technik12345/kurcl/internal/storage/sqlite
ok   github.com/Technik12345/kurcl/internal/subscription
ok   github.com/Technik12345/kurcl/internal/subscription/parser
ok   github.com/Technik12345/kurcl/internal/supervisor
ok   github.com/Technik12345/kurcl/internal/tui
ok   github.com/Technik12345/kurcl/pkg/client

$ go test -race -count=1 -timeout 200s ./internal/daemon ./internal/events ./internal/healthcheck ./internal/selector
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events
ok   github.com/Technik12345/kurcl/internal/healthcheck
ok   github.com/Technik12345/kurcl/internal/selector
```

`internal/app` is not part of this commit (Stage 7 composition WIP).

## Integration assumptions / handoff

- Stage 7 composition must construct `daemon.New`, inject real `storage.Store`,
  `subscription.Manager` and the registered `core.Core`, and adapt neutral types
  to `internal/rpc/contract` (see `docs/reports/daemon-contract.md`).
- `contract.Subscriptions` stays on the subscription manager; the composition root
  calls `svc.NotifyPoolChanged()` after any subscription/node mutation.
- Config reload/view is delegated to a `daemon.ConfigController` supplied by the
  composition root (config file I/O and adapter reconstruction are composition
  concerns), so the daemon stays free of YAML and adapter imports. The controller
  must set `ReloadResult.Applied` truthfully and `MembershipChanged` only for a
  real pool change; `RestartRequired` lists settings that cannot be applied live.
- `internal/app` is a thin composition root that constructs `daemon.Service` and
  adapts types; it does not own reconciliation. The daemon contract documents the
  reload semantics the app adapter must honor.

## Review remediation (docs/reports/stage-4-review.md)

The blocking P0/P1 findings were fixed, and the residual re-review findings
(`docs/reports/stage-4-rereview.md`) were then also fixed; see
"Re-review remediation" below for the current, verified status. Regression tests
were authored to fail before each fix where practical.

| ID | Fix | Regression test |
|---|---|---|
| P0-1 retry livelock | `shouldRetry` returns false while a round is active/pending; retry never cancels the round it is retrying. | `TestRetryDoesNotCancelActiveSlowRound` |
| P0-2 deadline misclassification | `runRound` checks `outcome.DeadlineExceeded` before fault classification; a deadline is `NO_AVAILABLE_NODES`, never `CORE_ERROR`, and never stops the core. | `TestSelectionDeadlineIsNotCoreFault` |
| P0-3 unsynchronized desired state | `Connect`/`Disconnect`/`Reconnect` persist, set desired and transition state inside the serialized control-loop command; commands are durable (run to completion even if the caller cancels). | `TestConnectThenDisconnectLinearizes`, `TestConcurrentConnectDisconnectStayConsistent` |
| P1-1 invalid manual reconnect | Node is validated before any state change; unknown/disabled leaves the previous coherent state and returns an error. | `TestInvalidManualReconnectKeepsCoherentState` |
| P1-2 snapshot inconsistency | Snapshot captures the cursor before reading data; `Status.Selection` and `NodeView.Active` share one selection snapshot. | `TestSnapshotCursorDoesNotSkipConcurrentChange`, `TestSnapshotSelectionAndActiveMarkerAgree`, `TestSnapshotDuringSlowReconnectIsCoherent` |
| P1-3 replay overflow | Replay queue is sized `len(pending)+queueSize` so a replaying subscriber keeps live slots. | `TestHubReplayBacklogAtOrAboveQueueSizeStillReceivesLive` |
| P1-4 reload failure fail-closed | `ensureCore` fails closed (detached `Invalidate`, stop on failure) on any reload error; membership reload is skipped when the eligible set is unchanged. | `TestReloadFailureFailsClosed` |
| P1-5 disconnect cancellation | Fail-closed cleanup runs on a detached bounded context; `CORE_ERROR` is never overwritten by `IDLE`. | `TestDisconnectCleanupSurvivesCallerCancellation` |
| P1-6 logs not wired | Dedicated core-log pump into a log hub; finite `follow=false` replay honoring `buffer`; `follow=true` live; truthful `MonitorCapabilities.Logs` and `ErrUnsupported`. | `TestCoreLogsArePumpedAndFiniteReplayHonorsBuffer` |
| P2-1 CONNECTED without selection | Active-node removal publishes `FAILOVER` before the replacement round. | `TestSnapshotDuringSlowReconnectIsCoherent` |
| P2-2 SnapshotID unenforced | `WatchEvents`/`WatchLogs` reject a mismatched `SnapshotID` with `ErrResyncRequired`. | `TestWatchEventsEnforcesSnapshotID` |
| P2-3 order-dependent DEGRADED | Persisted health reconstructed by explicit precedence, not map order; deterministic. | `TestPersistedDegradedHealthIsDeterministic` |
| P2-6 refresh blocks loop | Scheduled refresh runs off-loop with a single-flight guard; results apply via a membership signal. | `TestScheduledRefreshDoesNotBlockControlLoop` |
| P2-7 dropped signals | Lifecycle events use a reliable channel; faults/membership coalesce into pending slots drained via `wakeCh`. | covered by crash/recovery and concurrency tests |
| P2-8 stale publication | `setState` publishes on state or `lastError` change. | covered by lifecycle/fault tests |
| P2-11 API robustness | `startRound` guards a nil run context; entry points return `ErrNotRunning`/`ErrStopped`. | `TestOperationsBeforeStartAndAfterStopAreSafe` |
| P2-12 partial defaults | `withDefaults` fills health/selector fields individually, preserving partial overrides. | `TestConfigPreservesPartialOverrides` |
| P2-5 reload API | `ReloadResult` gains `RestartRequired` and `MembershipChanged`; reload never signals a spurious pool change. | documented in `daemon-contract.md` |

Additional re-review fixes (post-review, in `internal/daemon`):

- **Reload storm / degraded backoff.** A failed reload that rolls back emits a
  neutral `LifecycleDegraded` event. The daemon previously started a round
  synchronously on every degraded event, which reloaded again, failed again and
  re-emitted degraded — a reload storm that bypassed retry backoff (observed
  ~2400 reloads in 2s). The degraded handler now fails closed, clears selection
  and bumps retry; recovery happens through the bounded retry timer, not an
  immediate reselect. Regression:
  `TestReloadRollbackDoesNotStorm` (fixture adapted with attribution from the
  independent re-review's temporary repro).
- **TestNodes wire convention clarified (no wire change).** `TestResult.Status`
  is the aggregate cycle outcome on every per-check event, while `Target` /
  `StatusCode` / samples carry the actual per-check probe. This is documented
  explicitly in `daemon-contract.md`; a fallback-only stream reports
  `DEGRADED/DEGRADED`, never `HEALTHY`. Regression:
  `TestTestNodesFallbackOnlyIsNotSuccessMock`.

Additional hardening: `Status` avoids a per-node `ListHealth`/`core.Supports`
call after the first cycle by caching checks and warnings; health exposes an
independent `InProgress` flag. `TestNodes` rejects an empty request instead of
probing every node. `WatchTraffic` documents that its interval is advisory.

## Re-review remediation (docs/reports/stage-4-rereview.md)

The independent re-review found one remaining blocking P1 (R-3) and four P2
residuals (R-1, R-2, R-4, R-5). All are fixed in this round; the earlier report
claim that "all blocking P0/P1 findings were fixed" was too strong until R-3 was
resolved and is corrected here.

| ID | Fix | Regression test |
|---|---|---|
| R-3 (P1, blocking) | `Disconnect` always attempts `sel.Invalidate` on a detached bounded context, even when `core.Status` errors. A definitive "not ready" status (nil error, not ready) is the only case that skips reject. If fail-closed cannot be verified it stops the core and reports `CORE_ERROR` with the error chain, never `IDLE`; desired disconnect is still persisted first. | `TestDisconnectStatusErrorStillFailsClosed`, `TestDisconnectRejectFailureStopsCoreAndKeepsCoreError` |
| R-1 (P2) | Membership reload failure now clears the daemon selection (and `NodeView.Active`) in addition to the existing fail-closed reject, so status never names a removed/disabled node while production is rejected. | `TestReloadFailureClearsStatusSelection` |
| R-2 (P2) | A new selection round clears the in-memory confirmed selection immediately (`clearSelectionInMemory`), so `Status.Selection` matches `sel.Active()`/`core.Selected()` during a reconnect; it is re-published only on a successful round. | `TestReconnectStartClearsStatusSelection` |
| R-4 (P2) | Finite log replay (`follow=false`) stamps each record's monotonic `Sequence` (same as the live path), so the returned cursor is usable. | `TestFiniteLogReplayPreservesSequence` |
| R-5 (P2) | Membership `Reload` on the control loop is bounded by a new `CoreReloadTimeout` (default 30s); an unresponsive core can no longer freeze commands/observations/retries indefinitely. `Stop`/`Reject` remain bounded by `CoreStopTimeout`/`CoreOpTimeout`. | `TestUnresponsiveReloadIsBounded` |

`CoreReloadTimeout` is additive to `daemon.Config` (zero ⇒ default 30s); the
composition root need not set it. `daemon-contract.md` documents the bounded
reload, the "confirmed selection only" rule, and the finite-log-sequence rule.

Re-review verification (committed tree via `git archive HEAD`):

```text
$ go test -count=1 -timeout 120s -run \
    'TestDisconnectStatusErrorStillFailsClosed|TestDisconnectRejectFailureStopsCoreAndKeepsCoreError|TestReloadFailureClearsStatusSelection|TestReconnectStartClearsStatusSelection|TestFiniteLogReplayPreservesSequence|TestUnresponsiveReloadIsBounded' \
    ./internal/daemon
ok   github.com/Technik12345/kurcl/internal/daemon

$ go test -race -count=1 -timeout 180s ./internal/daemon ./internal/events
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events

$ go test -count=3 -timeout 150s ./internal/daemon ./internal/events
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events

$ go vet ./internal/daemon ./internal/events
exit 0 (no output)
```

### Re-verification after the fixes

The fixes were re-verified against the committed tree exported with
`git archive HEAD` (so concurrent uncommitted WIP could not mask failures), Go
`go1.27.4-X:nodwarf5 linux/amd64`:

```text
$ go test -count=3 -timeout 150s ./internal/daemon ./internal/events
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events

$ go test -race -count=1 -timeout 180s ./internal/daemon ./internal/events
ok   github.com/Technik12345/kurcl/internal/daemon
ok   github.com/Technik12345/kurcl/internal/events

$ go vet ./internal/daemon ./internal/events
exit 0 (no output)

$ go build ./...
exit 0

$ go test -count=1 -timeout 150s ./...
# all packages ok, including tests/integration
```

The reviewer's `docs/reports/stage-4-review.md` is preserved (untracked, owned
by the reviewer). No temporary repro files were present in the tree.

## Final architecture audit remediation (I-1)

The final architecture audit (`docs/reports/final-architecture-review.md`) found
I-1: `core restart --no-restore` was not honored — the daemon treated its own
deliberate core stop as an unexpected `CORE_ERROR` and then reconnected via the
retry loop, and with persisted disconnect it still reported `CORE_ERROR` instead
of `IDLE`.

Fix:

- Deliberate `core.Stop()` calls register an **expected-stop credit**
  (`Service.managedStops`, `internal/daemon/managed.go`). The matching
  `LifecycleStopped` consumes the credit and is ignored (the caller's state is
  kept); an unmatched `LifecycleStopped` is still an unexpected stop and becomes
  `CORE_ERROR` + retry. Crashes use `LifecycleExited` and are never filtered, so
  a real crash is never dropped.
- `RestartCore(restore=false)` leaves the core stopped, clears the selection and
  the scheduler active target, reports `IDLE` (not `CORE_ERROR`), keeps desired
  connectivity unchanged, and sets an in-memory `restartSuppressed` hold that
  blocks implicit reselection (retry loop, membership changes, health faults,
  degraded lifecycle) until an explicit `Connect`/`Reconnect`. The hold is not
  persisted; a daemon process restart re-honors persisted desired connectivity.
- `RestartCore(restore=true)` consumes the managed stop and reaches `CONNECTED`
  without a transient `CORE_ERROR`; the retry counter is reset on success.

No public RPC/daemon type changed (the frozen `RestartCore(restoreConnectivity
bool)` flag keeps its meaning); `daemon-contract.md` documents the exact
semantics. Regression tests (each confirmed to fail on the pre-fix code):
`TestRestartNoRestoreLeavesIdleAndSuppressesReselection`,
`TestRestartNoRestoreWithDisconnectedDesiredIsIdle`,
`TestRestartRestoreReconnectsWithoutCoreError`, `TestUnexpectedStopIsCoreError`,
`TestCrashRecoversAfterRestartRestore`.

## Final audit R-3b remediation (fail-closed disconnect across core states)

The final architecture audit (`docs/reports/final-architecture-review.md`)
reopened R-3 as **R-3b**: `Disconnect` treated any non-ready core state as
"definitively stopped" (`statusErr == nil && !status.State.Ready()`). The adapter
sets `core.StateError` precisely when child termination was *not* confirmed, so a
`StateError` core with a live production selection caused `Disconnect` to skip
`Reject`, report `IDLE`, and leave the child routing.

Fix (`internal/daemon/ops.go`): only `statusErr == nil && status.State ==
core.StateStopped` is treated as definitive. `Ready`, `Degraded`, `Starting`,
`Stopping`, `Error`, and an unknown state (because `Status` failed) all attempt
`sel.Invalidate`/`Reject` on a detached bounded context. If fail-closed cannot be
verified, the daemon clears its reported selection, stops the core and reports
`CORE_ERROR` with the error chain — never `IDLE`. Desired disconnect is still
persisted first.

Regression: `TestDisconnectFailClosedAcrossCoreStates` is table-driven over every
defined `core.State` (`Stopped`, `Starting`, `Ready`, `Degraded`, `Error`,
`Stopping`) plus a `Status` error, each with a live selection and with
reject/stop success and failure. It asserts: only `StateStopped` skips `Reject`;
every other case attempts it; a failed reject stops the core; and — the R-3b
counterexample — `Disconnect` never reports `IDLE` while `core.Selected` is still
live. `TestDisconnectFailClosedErrorChain` proves the error wraps the typed core
failure. The `StateError` + live-selection row was confirmed **red** on the old
`!Ready` condition and is now **green** on `== StateStopped`.

## Final re-review R-6 / R-7 remediation

The stage-4 re-review (`docs/reports/stage-4-rereview.md`) found two more daemon
defects at `802832b`, both reproduced red there and now fixed:

- **R-7 (P1) — pre-`Reload` membership failure left traffic routed.** A reconcile
  failure *before* `Reload` (e.g. `core.Capabilities` error) reached
  `handleMembershipChanged`'s error branch, which cleared status and reported
  `CORE_ERROR` but did not reject production — so the core kept routing to the
  just-disabled/removed node while status said nothing was selected.
  **Fix:** a single `failClosedReconcile(ctx, cause)` recovery path is invoked on
  *any* reconciliation pipeline error (`Pool`/`List`/`Get`, `Capabilities`,
  `Supports`, `Validate`, `Reload`, `Start`), from both the membership handler and
  the selection-round result application. It clears the reported selection,
  rejects production on a detached bounded context, and stops the core if
  rejection cannot be confirmed (`CORE_ERROR` with the joined error chain, never a
  status-only clear with traffic still live). The `Capabilities` query is bounded
  by `CoreOpTimeout`. A failed subscription *fetch* is not a pipeline failure: it
  retains the last-known-good pool and keeps a healthy active node sticky.
- **R-6 (P2) — stale managed-stop credit masked an unexpected stop.** Credits were
  a bare counter, so a no-op `Stop()` (already stopped) or a failed `Stop()` left
  a credit that absorbed the next unexpected `LifecycleStopped`, leaving status
  `CONNECTED` with a dead core. **Fix:** credits are generation-tagged, a no-op
  stop records none, a failed stop discards its credit, a successful
  `Start`/`Reload` clears outstanding credits, and a delayed stop from an older
  generation is ignored. A genuine unexpected stop and a true crash are still
  surfaced.

Regression tests (each confirmed **red** on `802832b`, green now):
`TestMembershipReconcileFailureFailsClosed` (table over `Capabilities`,
`Reload` unavailable, `Reload` invalid-config, `Pool` error — asserts the core has
no live route after the failure), `TestMembershipReconcileFailureWithRejectFailureStopsCore`,
`TestFailedSubscriptionFetchKeepsHealthyActive` (positive control: sticky A),
`TestNoOpManagedStopDoesNotMaskUnexpectedStop`,
`TestRepeatedNoOpStopDoesNotAccumulateCredits`,
`TestFailedManagedStopDoesNotMaskUnexpectedStop`.

## Final re-review R-7b remediation (fail-closed empty pool)

The re-review (`docs/reports/stage-4-rereview.md`) found R-7b: the same
"not-ready ⇒ stopped" inference remained in `failClosedEmpty`. It only attempted
`Invalidate` when `status.State.Ready()`, so an empty pool (last node disabled /
removed / source disabled / all incompatible) with a `Status` error or a
`StateError`/`Starting`/`Stopping` core skipped `Reject` and reported
`NO_AVAILABLE_NODES` while the core still routed the last node.

Fix — one shared fail-closed primitive used by every fail-closed path:

- `coreDefinitivelyStopped(ctx)` returns true only for a nil `Status` error with
  `core.StateStopped`. It replaces every `Ready()`-as-stopped inference.
- `closeProduction(ctx, cause)` centralizes the handling: clear the reported
  selection; return if definitively stopped; otherwise reject on a detached
  bounded context; if rejection cannot be confirmed, stop the core and set
  `CORE_ERROR` with the joined error chain and return the failure.
- `failClosedEmpty`, `failClosedReconcile`, `Disconnect`, `handleFault`, the
  active-node-removal branch, and the selection-round empty/no-eligible paths all
  route through `closeProduction`. Empty pool reports `NO_AVAILABLE_NODES` only
  after closure is confirmed (or the core is definitively stopped); otherwise
  `CORE_ERROR`.

Ready-check audit (all `State.Ready()` / `!= StateStopped` uses):
`ensureCore` uses `!= StateStopped` only to decide whether to call `Stop`, and
`State.Ready()` only to decide whether to `Reload` (both correct, not stopped
inferences). `Status`'s default `StateError` is a display default. No other path
treats non-ready as stopped.

Regression: `TestFailClosedEmptyAcrossCoreStates` — table over every defined core
state plus a `Status` error, each with a live selection and with reject/stop
success and failure. It asserts only a definitively stopped core skips `Reject`;
all others attempt it; a failed reject stops the core; `NO_AVAILABLE_NODES` is
never reported while a live route remains; unverifiable closure is `CORE_ERROR`.
Confirmed **red** at `ca83c07` (`error_rejects`/`starting_rejects`/
`stopping_rejects`/`status_error_rejects` skipped reject; the reject-failure
rows never reached `CORE_ERROR`). Also corrected
`TestMembershipReconcileFailureWithRejectFailureStopsCore` to genuinely fail
`Reject` (previously it did not) and assert `Stop` is attempted.

### Residual (non-blocking) limitations after review

- `Status`/`publishStatus` still performs a live `core.Status` call, which for a
  real adapter is a bounded controller request; it is not under the state lock,
  but it does run on the control loop. A future improvement is to cache core
  status from lifecycle events. (The membership `Reload` path is now bounded by
  `CoreReloadTimeout`, so an unresponsive core no longer freezes the loop
  indefinitely; the live `Status` call remains bounded by the adapter's own
  timeout.)
- `contract.Health` has no in-progress field, so although the daemon exposes
  `Health.InProgress`, the RPC adapter cannot surface it without a contract
  change. This is a Stage 5/7 contract concern.
- Config reload of core type / selector policy / listener address cannot be
  applied live; the daemon reports it via `ReloadResult.RestartRequired` and the
  composition controller must set `Applied=false` in that case.
- Membership reconciliation still performs `store.Pool`/`core.Supports` on the
  control loop; storage is local and fast, and `Reload` is bounded, but a future
  improvement is to move the whole membership reconcile off-loop with a revision
  token (as scheduled refresh now is).

## Known limitations

- No real-network integration test here; node-specific TLS/cold-probe behavior is
  owned by the adapter and health-check packages.
- Subscription refresh scheduling is a 30s ticker that refreshes sources when due;
  it is not a per-source precise timer.
- `Status` performs a live `core.Status` call; if the core is briefly unavailable
  the status reflects `CORE_ERROR`/last error rather than a cached snapshot.
- Health persistence records the three logical checks; a fault cycle persists no
  node failure by design.
- The daemon service is verified in isolation; end-to-end wiring through the RPC
  server and CLI/TUI is Stage 5/7 work.
