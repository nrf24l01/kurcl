# Stage 4 review — `internal/daemon` and `internal/events`

Date: 2026-12-06
Commit reviewed: `42c68da` (`feat(stage4): neutral daemon reconciliation and sequenced event hub`)
Scope: `internal/daemon/**`, `internal/events/**`, `docs/reports/stage-4.md`,
`docs/reports/daemon-contract.md`, and the Stage 4 contract consumed by the
composition root.
Method: full read of `TASK.md`, the two Stage 4 reports, and the commit; targeted
reproduction tests for suspected defects (temporary files, removed afterwards);
baseline package tests. No implementation changes were made.

The working tree contains unrelated Stage 5/7 changes; `internal/daemon` and
`internal/events` are identical to `42c68da`.

## Verdict

Stage 4 is a substantial, mostly well-structured implementation. The neutral
boundary is respected, the selector/healthcheck integration is real, and the
sticky/auto-connect/fail-closed intent is visible throughout. It is **not ready
to be accepted as complete**:

- Four P0/P1 correctness blockers: the retry loop cancels its own selection
  round; selection deadlines are reported as core faults; user command desired
  state is not serialized; and an invalid manual reconnect wedges `CONNECTING`.
- Three P1 contract gaps: snapshots are not internally consistent (cursor and
  node data, selection vs active marker); the event hub can immediately
  disconnect a replaying subscriber; and core logs are never forwarded while
  `logs -f`/buffer semantics are ignored.
- Two P1 fail-closed gaps: reload failure can restore traffic to a
  removed/disabled active node, and `Disconnect` fail-closed cleanup depends on
  the caller context and can be skipped.
- Several P2 quality defects: degraded health reconstructs nondeterministically,
  snapshot IDs are not enforced, status/event updates can be incoherent,
  lifecycle signals can be silently dropped, and scheduled subscription refresh
  blocks the control loop.

## Compliance matrix

| Requirement | Status | Evidence |
|---|---|---|
| Serialized reconciliation; one control loop applies transitions | **PARTIAL** | Core/selector mutations run on the loop, but `Connect`/`Disconnect`/`Reconnect` persist and mutate `desired`/state off-loop (`internal/daemon/ops.go:17-82`). A gated-store repro produced in-memory `connected` with persisted `disconnected`. |
| No global lock across network/core/storage I/O | **PASS** | `mu` is only held for in-memory reads/writes; all I/O is outside it (`service.go:47-49`, `status.go:14-57`). |
| Command revision tokens discard obsolete rounds; stale result cannot publish | **PASS at selector layer, PARTIAL at daemon layer** | Selector `roundGen`/`roundCurrent` + `publish` reject obsolete rounds (`internal/selector/selector.go:296-570`). Daemon revision works, but its retry timer cancels the current round, so the round never finishes (P0-1). |
| Desired connectivity persisted; `auto_connect` first-init only; explicit disconnect wins | **PARTIAL** | First-init and explicit-disconnect-survives-restart tests pass; concurrent `Connect`/`Disconnect` can diverge memory from SQLite and reconnect after disconnect (P0-3). |
| First usable subscription auto-connects; adding another preserves active | **PASS** | `autoconnect_test.go`, `service_test.go:44-74`; membership reload preserves a still-eligible selector active node (`reconcile.go:373-383`). |
| Removal/disable/settings change invalidates exactly the active node | **PARTIAL** | `reconcile.go:384-392` invalidates only when the active node is absent from `eligible`; however state remains `CONNECTED` with a nil selection during the replacement round (P2-1), and reload failure can restore the removed node (P1-4). |
| Fail closed on Reject/Invalidate failure | **PARTIAL** | Explicit Invalidate failure stops the core (`reconcile.go:384-388,595-610`), but `RestartCore` ignores the error (`ops.go:98`), `Disconnect` can skip Invalidate when the caller context is cancelled (`ops.go:41-49`), and `ensureCore` does not invalidate/stop on Reload failure (`reconcile.go:256-259`). |
| Core crash/restart, desired recovery, bounded retry/backoff, wake early, cooldown | **PARTIAL** | Lifecycle handling exists; retry backoff formula is bounded. Retry self-cancel makes recovery livelock (P0-1); lifecycle signals can be dropped (P2-4); cooldown is delegated correctly to the selector. |
| Fault classification: core vs node; correct `At`/generation mapping | **FAIL** | A selection round deadline (`ErrorKindTimeout` wrapping `context.DeadlineExceeded`) is classified as a backend fault, producing `CORE_ERROR` and a core stop/restart (P0-2). `CycleResult.Generation` is discarded in favour of the current active generation (`reconcile.go:440-447`). |
| Active vs standby scheduling, real clock, cancellation | **PARTIAL** | Scheduler receives nodes/active and is driven by the injected clock; `Update` is called on every round, cancelling in-flight health work, and `Update.Priority` is never used (`reconcile.go:326-336`). |
| Status: desired vs actual vs selected coherent | **PARTIAL** | `Status.Selection` is daemon-owned while `NodeView.Active` comes from the selector (`status.go:89-95`), and `CoreStatus` drops `core.Status.Selected` (`status.go:23-39`). Repros show both disagreements (P1-2). |
| Event sequence, replay, gap, slow clients | **PARTIAL** | Monotonic sequences/replay/resync-on-gap work. Snapshot cursor can skip a concurrent membership event (P1-2); replay can disconnect a healthy subscriber (P1-3); `SnapshotID` is never enforced (P2-2). |
| Health persistence: exactly three logical checks, in-progress separate | **PARTIAL** | Three checks are persisted (`persist.go:25-69`); persisted DEGRADED reconstruction is order-dependent (P2-3); no in-progress state is exposed although the checker provides it; target/duration/status/error category are dropped for connectivity checks. |
| Config reload safe rollback; backend immutable capacity | **PARTIAL** | The daemon fixes one core and the composition root warns that core/selector/health/socks changes need restart (`internal/app/config.go:76-99`); daemon-owned policy is immutable, and `ReloadResult.Applied` reflects file write, not core apply, so the current API cannot implement rollback (P2-5). |
| Tests substantiate the report | **PARTIAL** | Baseline suites pass, but key claims are not covered (retry duration > delay, concurrent disconnect, selection deadline, snapshot consistency, replay backlog, reload failure, logs). See “Test assessment”. |

## Prioritized findings

### P0-1 — Retry timer cancels the selection round it is retrying (livelock)

**Where:** `internal/daemon/service.go:351-365` (`retryC` fires, then the loop
immediately arms another timer while `shouldRetry` is true);
`internal/daemon/service.go:430-441` (`shouldRetry` does not check
`roundActive`/`pendingRound`); `internal/daemon/reconcile.go:41-50`
(`startRound` cancels the active round and marks the request pending).

**Repro:** start with an all-failing pool so the daemon reaches
`NO_AVAILABLE_NODES`; set `RetryInitial=20ms`, `RetryMax=100ms`,
`Selector.CooldownInitial=50ms`; make subsequent probes sleep 300ms and then
succeed. Result: after 4s the daemon is still `NO_AVAILABLE_NODES`, 69 probe
calls, never `CONNECTED`. With defaults this happens whenever a round takes
longer than the current retry delay (probe timeout is 5s; first retry delay is
2s), and canceled rounds do not advance `retryAttempt`, so the delay never grows
past the round duration.

**Impact:** recovery from `NO_AVAILABLE_NODES`, `FAILOVER` and `CORE_ERROR` can
never complete for slow-but-healthy nodes; a permanent outage is reported while
a usable node exists. This contradicts `stage-4.md:57-59` and TASK §7.

**Fix direction:** do not arm/fire retry while a round is active or pending;
either set a distinct `CONNECTING`-like state for retry rounds or gate
`startRound` so the retry timer cannot cancel the round it just started.

### P0-2 — Selection deadline is classified as a core fault (`CORE_ERROR` + core stop)

**Where:** `internal/daemon/reconcile.go:130-153` calls
`selector.ClassifyProbeError(err)`; `internal/selector/probe_fault.go` maps
`core.ErrorKindTimeout` to `ProbeFailureBackend` before checking
`errors.Is(err, context.DeadlineExceeded)`; `internal/selector/selector.go:876-882`
wraps a round deadline as `core.ErrorKindTimeout`.

**Repro:** `Selector.SelectionTimeout=50ms`, probe sleeps 400ms. At 50ms the
daemon reports `CORE_ERROR` with `lastError="core stopped"` instead of
`FAILOVER`/`NO_AVAILABLE_NODES`; `applyRound` also calls `stopCoreQuietly`
(`reconcile.go:204-209`), so slow probes stop and restart the core.

**Impact:** a slow selection round (many nodes, 5s probe timeouts, slow network)
is treated as a backend failure, stops the core, and causes core churn. This
directly violates the required core-vs-node fault classification and the
selector's documented “deadline stays NO_AVAILABLE_NODES” contract.

**Fix direction:** in `runRound`, inspect `outcome.DeadlineExceeded` /
`errors.Is(err, context.DeadlineExceeded)` before classifying backend; or fix
`ClassifyProbeError` ordering so a deadline is `ProbeFailureCanceled`, not
`ProbeFailureBackend`.

### P0-3 — Desired-state mutations are not serialized through the control loop

**Where:** `internal/daemon/ops.go:17-27` (`Connect`), `32-57` (`Disconnect`),
`62-82` (`Reconnect`) persist desired and mutate `s.desired`/state on the caller
goroutine. Only `Disconnect`’s cleanup is submitted to the loop.

**Repro:** with a store whose first `SetDesiredConnectivity` returns after a
concurrent `Disconnect` has persisted and applied its state, `Connect` then sets
in-memory desired to `connected` after `Disconnect` set it to `disconnected`.
Observed: `Status.Desired="connected"`, persisted `"disconnected"`, state
`CONNECTING`; `Connect` then starts a round after the explicit disconnect.
The reverse ordering can leave the daemon connected while SQLite says
disconnected, so a restart does not honour the explicit disconnect.

**Impact:** violates “explicit disconnect persists until connect”, “one
serialized control loop applies every state transition” (`stage-4.md:35`,
`daemon-contract.md:155`), and desired/actual coherence. RPC clients commonly
issue these commands concurrently.

**Fix direction:** enqueue all desired persistence, validation and state
transitions as control-loop commands (or hold a command mutex across
persist+apply) and re-check `desired`/`closing` inside the loop.

### P1-1 — Invalid manual `Reconnect`/`SelectNode` wedges the daemon in `CONNECTING`

**Where:** `internal/daemon/ops.go:62-80` sets `StateConnecting` before
validating the requested node; on `GetNode` error or disabled node it returns
without starting a round. `shouldRetry` excludes `CONNECTING`
(`service.go:436-440`), so no retry is armed.

**Repro:** connected daemon, `Reconnect(ctx, "does-not-exist")` returns an
error; after 500ms status is `CONNECTING`, desired `connected`, previous
selection still present, no error, no retry.

**Impact:** a typo or a disabled node leaves the daemon permanently stuck from
the user’s perspective; `curclctl nodes select` can wedge the control plane
until another membership/fault signal arrives.

**Fix direction:** validate before setting `CONNECTING`; on error restore the
previous state or enter `FAILOVER` and start a round; include `CONNECTING` in
retry eligibility only when a round is not active.

### P1-2 — Snapshot is not internally consistent; cursor can skip concurrent changes

**Where:** `internal/daemon/status.go:60-86` reads status, nodes, subscriptions
and only then `hub.Latest()`. `buildNode` uses `sel.Active()` while
`Status.Selection` uses `s.selection` (`status.go:89-95`).

**Repros:**
1. Block `ListNodes` after reading records, add a node and publish
   `nodes_changed`, then release. Snapshot cursor is 6 (includes
   `nodes_changed` 6) but the snapshot still has only the pre-change node. A
   client resuming from the cursor never learns about the new node.
2. During a slow `Reconnect`, `Snapshot.Status.Selection` reports node A while
   `Snapshot.Nodes[A].Active` is false (selector cleared active at round start).

**Impact:** violates “consistent state snapshot” and “snapshot plus event
sequence/cursor with replay” (TASK §8/§11; `daemon-contract.md:148-151`).
Clients can miss membership changes or render contradictory selection markers.

**Fix direction:** serialize snapshot construction on the control loop (or
capture the cursor first and replay events into the snapshot); use one source of
truth for selection in `Status.Selection` and `NodeView.Active`.

### P1-3 — Replay backlog can immediately disconnect a subscriber

**Where:** `internal/events/hub.go:195-208`. The comment says the queue holds
“replayed events plus a live burst”, but `queueCap` is
`max(queueSize, len(pending))`, and all `pending` records are written into the
channel before it is registered. When `len(pending) >= queueSize` the channel is
full at subscription time.

**Repro:** hub capacity 100, queue size 2, 10 retained events, `Subscribe(0)`,
then one `Publish` before draining. The subscriber is disconnected; it never
receives the live event.

**Impact:** with defaults (capacity 1024, queue 256), a client resuming with a
cursor ≥256 events behind is disconnected on the first live event, forcing
resync; this is a spurious disconnect, not a slow client.

**Fix direction:** size the queue `len(pending)+queueSize` (or register before
filling and drain into a separate replay buffer).

### P1-4 — Reload failure can leave production routed to a removed/disabled node

**Where:** `internal/daemon/reconcile.go:254-259` returns the `Reload` error
without `Reject`/`Invalidate` or stopping the core;
`internal/daemon/reconcile.go:362-367` only records `CORE_ERROR`.
`internal/core/mihomo/lifecycle.go:397-430` rolls back to the previous config and
restores `prevSelected`.

**Impact:** if a membership change removes/disables the active node and the
reload fails (e.g., transient controller/version/listener error), the adapter
rolls back to the old config containing that node and restores its selection.
The daemon reports `CORE_ERROR` with no selection, but application traffic can
continue to the removed/disabled node until a later retry succeeds. This
contradicts TASK §7 (“removed/disabled … invalidates”) and §14 (fail closed).

**Fix direction:** on any `ensureCore`/Reload error, call `sel.Invalidate`
(bounded detached context) and/or stop the core before recording the error;
only preserve production if the active node is still valid and the old config is
the intended last-good state.

### P1-5 — `Disconnect` fail-closed cleanup depends on caller cancellation and can mask errors

**Where:** `internal/daemon/ops.go:40-52`. `opCtx` derives from the caller
context via `submit`/`AfterFunc` (`service.go:335-340`). A cancelled RPC can
make `core.Status(opCtx)` fail, skip `sel.Invalidate`, and only clear the
daemon-side selection; the core may still route traffic. The deferred
`setState(StateIdle)` then overwrites `StateCoreError` set by
`stopCoreFailClosed` when rejection failed.

**Impact:** an RPC timeout/cancel during `disconnect` can persist
`disconnected` and report `IDLE` while the core still has a production
selection — a direct fail-closed violation. The failure is hidden from clients.

**Fix direction:** perform fail-closed cleanup with a detached bounded context
(as `Stop` does), and do not overwrite a `CORE_ERROR` result with `IDLE`.

### P1-6 — Core logs are never ingested; `follow`/`buffer` are ignored

**Where:** `internal/daemon/lifecycle.go:10-38` subscribes only to
`WatchLifecycle`. No code consumes `core.WatchLogs`.
`MonitorCapabilities` advertises `caps.Streams.Logs` (`test.go:183-193`) and
`WatchLogs` streams only hub `EventLog` records (`test.go:230-266`);
`appendLog` is called for a handful of daemon events only. `follow` and
`buffer` parameters are unused.

**Impact:** `curclctl logs -f` and the TUI Logs view do not show the real core
log stream required by TASK §10/§11; without `-f`, the CLI still streams forever
because `follow=false` is ignored, and `--buffer` does not bound replay.

**Fix direction:** start a core-log pump in the daemon (sanitize redaction,
bounded channel, lifecycle resubscribe), publish `EventLog` records, implement
non-follow finite replay with `buffer`, and stop advertising Logs if the pump is
not wired.

## Non-blocking quality findings

### P2-1 — `CONNECTED` with no selection after active invalidation

`reconcile.go:384-392` invalidates and clears the active node but does not set
`FAILOVER`/`CONNECTING`; the status remains `CONNECTED` with `Selection=nil`
until the round finishes. Repro: disable the active node with a second eligible
node and slow probes; status reports `CONNECTED` and no selection. Event
consumers see the same incoherence. Set `FAILOVER` before starting the round.

### P2-2 — `SnapshotID` is recorded but never enforced

`WatchEvents` passes only `after.Sequence` (`test.go:198-202`), ignoring
`after.SnapshotID`; `hub.SubscribeLimit` has no snapshot parameter. After a
daemon restart, an old cursor whose sequence overlaps the new stream can replay
new events without resync, silently missing state. Compare
`after.SnapshotID` with `hub.SnapshotID()` and return `ErrResyncRequired` on
mismatch.

### P2-3 — Persisted DEGRADED health is order-dependent

`status.go:155-167` reconstructs health from persisted records by iterating a
map. With `vpn_connect=UNHEALTHY` and `fallback_connect=HEALTHY`, the result
alternates between `DEGRADED` and `UNHEALTHY` (repro: 5/50 reads `UNHEALTHY`).
This affects status after restart, when the in-memory `lastHealth` is absent.
Reconstruct from explicit precedence and timestamps, not map order. Related:
`Health.Latency` is only populated from the in-memory snapshot (lost after
restart), and ping records use the cycle `At` rather than `result.Ping.At`
(`persist.go:58-69`).

### P2-4 — Health persistence loses required fields and in-progress state

`persistHealth` records no `Duration`, `StatusCode`, `ErrorCategory`, and no
`Target` for `vpn_connect`/`fallback_connect` (`persist.go:25-49`), despite the
`HealthResult` contract and TASK §6 requiring them. The checker exposes
`Snapshot`/`InProgress` (`internal/healthcheck/checker.go:508-536`), but the
daemon never consumes it; `Health` has no in-progress field and
`HealthResult.InProgress` is never set from live checks. The UI cannot show a
check in progress independently of the last completed health.

### P2-5 — Config reload cannot report apply failure or roll back

`internal/daemon/config_ops.go:42-56` forwards to `ConfigController.Reload` and
signals membership. The daemon’s `cfg`, checker, selector, scheduler and
`socks5` address are fixed at `New`; `ReloadResult.Applied` is based on the
controller’s file write (`internal/app/config.go:42-74`), not on the subsequent
asynchronous core reconcile. A valid file that cannot be applied (e.g., a
listener conflict) is written and reported as applied; if core reconciliation
fails, there is no rollback hook. Backend immutability is enforced only by
restart-required warnings (`app/config.go:76-99`), not by a daemon guard.
This is primarily a Stage 7 composition concern, but the Stage 4 API is
insufficient for a safe “config reload with rollback” contract.

### P2-6 — Scheduled subscription refresh blocks the control loop

`handleSubscriptionTick` runs synchronously on the loop (`service.go:347-350`)
and performs `subs.Refresh` with a timeout of
`SubscriptionFetchTimeout*3` per source (`reconcile.go:521-523`). With several
due sources the loop can be blocked for minutes; commands, health observations,
round results and retry timers queue or drop. Run refresh work off-loop and
apply results through a revision-checked command.

### P2-7 — Lifecycle/fault signals can be silently dropped

`signal` drops on a full 16-entry channel (`service.go:185,419-424`), including
`LifecycleExited` and faults. If an exit event is dropped while no retry is
armed, the daemon can remain `CONNECTED` while the core is dead. Critical
lifecycle transitions need a reliable path (or periodic core-state polling /
status reconciliation), not best-effort coalescing.

### P2-8 — Status/event publication misses changes

`setState` publishes only when `state` changes (`publish.go:12-26`), so a new
`lastError` in the same state is invisible to event clients. `Disconnect`
publishes a transient `STOPPING` (`ops.go:40`), which is the daemon-shutdown
state, not a disconnect state; if `submit` fails, the state remains `STOPPING`.
`handleCoreLifecycle` `LifecycleError`/`LifecycleStopped` leave the previous
selection in status. These make event consumers see stale or misleading state.

### P2-9 — N+1 storage/core calls in status paths

`Snapshot` and `ListNodes` call `healthFor` per node (`status.go:70-72,127`),
which calls `store.ListHealth` per node; `nodeWarnings` calls
`core.Supports` per node; `Status` performs a live `core.Status` on every call
(`status.go:24`). With `MaxNodes` up to 100k and a polling TUI this is
unbounded per-request work. Batch health reads or use the in-memory snapshot;
cache core status with a short TTL if needed.

### P2-10 — Generation/`At` guard is weakened

`handleHealthObservation` passes the current `sel.ActiveGeneration()` rather
than `result.Generation` (`reconcile.go:440-447`). The selector’s
`activeSince` check mitigates this, but a cycle started before a reselection of
the same node and completed after it is accepted as current. Prefer carrying the
cycle generation through the observation (or document why `At` is sufficient).

### P2-11 — API robustness around lifecycle

`Connect`/`Reconnect` before `Start` call `startRound`, which does
`context.WithCancel(s.runCtx)` with a nil `runCtx` (`reconcile.go:54`) and
panics. `Connect`/`Disconnect`/`Reconnect` after `Stop` mutate state and return
status instead of `ErrStopped` (`ErrStopped` is only used by `submit`). Guard
these entry points.

### P2-12 — Defaults discard partial policy configuration

`Config.withDefaults` replaces the whole health config when
`ActiveInterval<=0` (`config.go:76-78,118-125`) and the whole selector config
when `Strategy==""` (`config.go:79-81,127-132`). A caller that supplies only
custom target URLs loses them, contrary to `daemon-contract.md:44-45` (“zero
fields fall back to TASK defaults”). Fill fields individually.

### Minor

- `internal/daemon/status.go:109-116` computes `activeID` and discards it.
- `internal/events/hub.go:24-25` defines `ErrClosed` but never returns it;
  `Subscribe` after `Close` returns `ErrResyncRequired` (`hub.go:168-170`).
- `internal/events/hub_test.go:112-118` has a duplicated `t.Fatalf` statement.
- `WatchTraffic` ignores its `interval` parameter (`test.go:270-272`).
- `TestNodes` treats an empty node list as “all nodes” and probes disabled
  nodes; document or require an explicit `All` (`test.go:26-31`).
- `handleCoreLifecycle` matches adapter message strings
  (`"core restarted; production fail-closed"`, `"restarting"`)
  (`reconcile.go:475-482`), coupling the neutral daemon to Mihomo wording;
  the `"reload rolled back"` degraded event is ignored.
- `ensureCore` reloads on every round even when membership is unchanged
  (`reconcile.go:254-261`), disrupting sessions and cancelling scheduler work.
- `filterSupported` truncates by node ID, not latency; deterministic but may
  exclude a faster node when capacity is reached (`reconcile.go:299-310`).

## Test assessment

Baseline tests pass (`go test ./internal/daemon ./internal/events`), but the
reported coverage is stronger than the tests actually prove:

- `TestNoAvailableRetriesWithBoundedBackoff` uses instant failing probes, so it
  cannot expose the retry-vs-round cancellation; it only asserts cooldown.
- `TestAllNodesDownThenRecovery` advances the fake clock in 2s steps with 5ms
  sleeps and relies on rounds completing faster than the retry timer.
- `TestConcurrentCommandsAreSerialized` omits `Disconnect` and does not compare
  in-memory desired with SQLite; it cannot catch P0-3.
- `TestCoreCrashRecoveryRestoresDesiredState` manually emits lifecycle events
  rather than exercising a supervised crash.
- `TestMultipleEventClientsAreIndependent` never fills the slow client’s queue,
  so it does not test slow-subscriber disconnect in the daemon layer.
- `TestRealClockRunStopsPromptly` explicitly notes a busy-spin would still pass;
  it only proves shutdown latency.
- `TestEventSequenceIsMonotonicAndSnapshotCursorConsistent` asserts
  `cursor == status.EventSequence`, not that the snapshot data matches the
  cursor or that selection/active markers agree.
- No tests cover: selection deadline classification, invalid manual reconnect,
  concurrent connect/disconnect persistence, snapshot ID mismatch, replay
  backlog ≥ queue size, reload failure fail-closed, core log forwarding,
  `logs` follow/buffer, in-progress health, or degraded health reconstruction.

The Stage 4 report’s “Tests added” list (`stage-4.md:153-168`) and claims about
stale-result safety, retry bounds, fault classification and snapshot consistency
should be corrected or backed by the missing cases.

## Composition / Stage 7 notes

`internal/app` is now a composition root and no longer duplicates
reconciliation; it constructs `daemon.Service` and adapts types. That is the
right shape. Remaining API/composition gaps:

- `ConfigController.Reload` has no “apply outcome/rollback” result; the daemon
  signals membership asynchronously and reports the controller’s file-write
  result as `Applied`.
- The daemon has no way to rebuild its checker/selector/scheduler or update
  `SOCKS5Address` after reload; the app correctly warns that these need restart,
  but `ReloadResult.Applied=true` can still mislead clients.
- The daemon has no API to feed core logs/traffic into the event hub; traffic is
  delegated directly, logs are not.
- `SnapshotID` is exposed but not enforced anywhere end-to-end (daemon or RPC).

These are not “Stage 7 duplicate app” defects; they are Stage 4 API
insufficiencies that Stage 7 cannot fix without changing the daemon contract.

## Verification performed

- Read `TASK.md`, `docs/reports/stage-4.md`,
  `docs/reports/daemon-contract.md`, and the full `42c68da` diff.
- Targeted repros (temporary files, removed; no source changes):
  - retry starvation: `NO_AVAILABLE_NODES`, 300ms probes, 20ms retry → 4s,
    69 probe calls, never connected;
  - selection deadline: 50ms timeout, 400ms probe → `CORE_ERROR`
    (`lastError="core stopped"`);
  - gated store connect/disconnect → memory `connected`, SQLite
    `disconnected`;
  - invalid reconnect → `CONNECTING` for 500ms with stale selection;
  - blocked `ListNodes` + concurrent membership event → cursor 6 includes
    `nodes_changed` 6 while snapshot has one node;
  - reconnect snapshot → status selection set, `NodeView.Active=false`;
  - hub capacity 100/queue 2, 10 retained, one live publish → subscriber
    disconnected;
  - persisted vpn-unhealthy + fallback-healthy → `UNHEALTHY` in 5/50 reads.
- Baseline after removing repro files:
  `go test -count=1 -timeout 120s ./internal/daemon ./internal/events` → both
  `ok`.

## Concise blockers

1. **Retry livelock (P0):** the retry timer cancels the in-flight selection
   round; slow-but-healthy nodes never reconnect.
2. **Deadline misclassification (P0):** selection timeout becomes
   `CORE_ERROR` and stops/restarts the core.
3. **Unsynchronized desired state (P0):** concurrent Connect/Disconnect can
   diverge memory from SQLite and reconnect after an explicit disconnect.
4. **Invalid manual reconnect (P1):** leaves the daemon stuck in `CONNECTING`.
5. **Snapshot/cursor inconsistency (P1):** snapshots can omit a membership
   change already covered by their cursor; selection and active markers
   disagree.
6. **Replay overflow (P1):** a subscriber replaying ≥ queue size events is
   disconnected on the first live event.
7. **No core logs / ignored `follow`/`buffer` (P1):** the Logs feature is not
   actually wired.
8. **Reload failure fail-closed gap (P1):** traffic can return to a
   removed/disabled node after rollback.
9. **Disconnect cancellation gap (P1):** fail-closed cleanup can be skipped and
   the error masked as `IDLE`.
