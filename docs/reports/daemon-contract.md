# Daemon service contract (Stage 4 → Stage 7 composition)

Status: published for the concurrently owned composition/deploy work.
Owner: Stage 4 (`internal/daemon`, `internal/events`).
Consumer: Stage 7 composition root (`internal/app`, `cmd/kurcld`).

`internal/daemon` is the authoritative reconciliation state machine. `internal/app`
must stop owning domain decisions and instead construct a `daemon.Service`, adapt
its neutral types to `internal/rpc/contract`, and wire real adapters. The daemon
never imports `internal/rpc`, `internal/rpc/contract`, SQLite or `internal/core/mihomo`.

## Construction

```go
import "github.com/Technik12345/kurcl/internal/daemon"

svc, err := daemon.New(daemon.Config{
    Health:   healthCfg,   // healthcheck.Config (Stage 3/4 config mapping)
    Selector: selectorCfg, // selector.Config
    SubscriptionRefresh:      6 * time.Hour,
    SubscriptionFetchTimeout: 30 * time.Second,
    SubscriptionTick:         30 * time.Second,
    SOCKS5Address:            cfg.SOCKS5.Address(),
    MaxNodes:                 cfg.Core.MaxNodes, // optional
    RetryInitial:             time.Second,
    RetryMax:                 30 * time.Second,
    CoreStartTimeout:         30 * time.Second,
    CoreStopTimeout:          15 * time.Second,
    CoreReloadTimeout:        30 * time.Second, // bounds a membership Reload on the loop
    CoreOpTimeout:            5 * time.Second,  // bounds Reject/cleanup and fail-closed
    EventCapacity:            1024,
    EventQueue:               256,
    AppVersion:               version,
    ConfigPath:               paths.ConfigFile,
}, daemon.Deps{
    Core:          coreImpl,   // core.Core (real adapter or fake)
    Store:         store,      // storage.Store
    Subscriptions: subManager, // *subscription.Manager (see SubscriptionManager)
    Clock:         daemon.RealClock{}, // optional; fake in tests
    Logger:        logger,
    AutoConnect:   cfg.Daemon.AutoConnect,
})
```

`daemon.Config` has `DefaultConfig()`; zero fields fall back to TASK defaults.
`daemon.New` validates the config, builds the neutral `healthcheck.Checker`,
`selector.Selector` and `healthcheck.Scheduler` internally. The composition root
must NOT construct those separately.

Lifecycle:

```go
err := svc.Start(ctx)   // InitDesiredConnectivity once, start loops, auto-connect
err := svc.Run(ctx)     // Start + block until ctx done + Stop
err := svc.Stop(ctx)    // idempotent: cancel work, fail closed, stop core
```

`Stop` waits for background goroutines and terminates the core within bounded
timeouts. On daemon shutdown the core child is stopped.

## Neutral types

The daemon exposes its own neutral DTOs; the composition root converts them to
`contract.*` (they are intentionally not identical to keep the daemon neutral):

- `daemon.State` — `STARTING|IDLE|CONNECTING|CONNECTED|FAILOVER|NO_AVAILABLE_NODES|CORE_ERROR|STOPPING`
- `daemon.Status{State, Desired, Core, Selection, SOCKS5Address, Uptime, EventSequence, AppVersion, ConfigPath, LastError}`
- `daemon.CoreStatus{ID, Version, State, PID, Listeners, Since, LastError}`
- `daemon.Selection{NodeID, Generation, SelectedAt}`
- `daemon.Snapshot{Status, Nodes []NodeView, Subscriptions, CoreCapabilities, Cursor}`
- `daemon.NodeView{Node, Manual, SourceIDs, Active, Health, Warnings}`
- `daemon.Health{State, Reason, Latency *time.Duration, LastChecked, Checks []HealthResult}`
- `daemon.HealthResult{NodeID, Check, State, At, Duration, Latency *time.Duration, StatusCode, ErrorCategory, Target, InProgress, SamplesTotal, SamplesFailed, FailureReason}`
- `daemon.Event{Sequence, At, SnapshotID, Kind, Status, Selection, NodesChanged, SubscriptionsChanged, CoreLifecycle, Log, Traffic, Resync}`
- `daemon.LogRecord{At, Level, Source, Message, Fields, Sequence}`
- `daemon.EventCursor{Sequence, SnapshotID}`
- `daemon.TestRequest{NodeIDs, All, Checks}`, `daemon.TestEvent{NodeID, Check, Progress, Result, Error, Done}`
- `daemon.ConfigView`, `daemon.ReloadResult`, `daemon.MonitorCapabilities`

`Status.Core.State` uses `core.State`; `Node.Node` uses `node.Node` (credentials are
present internally — the RPC layer redacts; the daemon never logs them).

## Operations (map to `contract`)

Daemon:

| contract.Daemon | daemon.Service |
|---|---|
| `Status(ctx)` | `Status(ctx) (Status, error)` |
| `Snapshot(ctx)` | `Snapshot(ctx) (Snapshot, error)` |
| `Connect(ctx)` | `Connect(ctx) (Status, error)` |
| `Disconnect(ctx)` | `Disconnect(ctx) (Status, error)` |
| `Reconnect(ctx, id)` | `Reconnect(ctx, id string) (Status, error)` |

`Connect`/`Reconnect` are asynchronous: they persist desired state, start a
selection round and return the current status. `CONNECTING`/`FAILOVER`/
`NO_AVAILABLE_NODES` are valid immediate results; clients observe completion via
`WatchEvents`/`Status`.

Nodes:

| contract.Nodes | daemon.Service |
|---|---|
| `ListNodes(ctx, opts)` | `ListNodes(ctx, ListNodesOptions)` |
| `GetNode(ctx, id)` | `GetNode(ctx, id)` |
| `AddNode(ctx, uri)` | `AddNode(ctx, uri) (NodeView, bool, error)` |
| `SelectNode(ctx, id)` | `SelectNode(ctx, id) (Status, error)` |
| `EnableNode(ctx, id)` | `EnableNode(ctx, id) (NodeView, error)` |
| `DisableNode(ctx, id)` | `DisableNode(ctx, id) (NodeView, error)` |
| `TestNodes(ctx, req, emit)` | `TestNodes(ctx, TestRequest, func(TestEvent) error) error` |

### TestNodes / `TestResult` wire semantics (aggregate vs per-check)

`TestNodes` emits one `TestEvent` per requested check (`vpn_connect`,
`fallback_connect`, `ping`), each with a `*TestResult`. The convention is frozen
for this review and is intentionally **not** changed here; it is documented
exactly so consumers (RPC adapter, CLI, TUI) interpret it correctly:

- `TestResult.Status` (`selector.HealthStatus`) is the **aggregate connectivity
  outcome of the cycle** — `HEALTHY`, `DEGRADED` or `UNHEALTHY` — not the outcome
  of the single check. In a fallback-only cycle (primary fails, same-node fallback
  succeeds) **both** the `vpn_connect` and `fallback_connect` events carry
  `Status = DEGRADED`. It is never `HEALTHY` for that cycle.
- `TestResult.Target`, `StatusCode`, `SamplesTotal`, `SamplesFailed` and
  `Failure` are the **actual per-check probe** for the event's `Kind`:
  - `vpn_connect` uses the primary probe (VPN target and its status code);
  - `fallback_connect` uses the fallback probe (fallback target and its status
    code);
  - `ping` uses the ping probe (target, latency, sample counts).
- Therefore `Status == HEALTHY` must not be read as "this individual check
  passed". Per-check success is `StatusCode == the expected status for that
  check's target` (and `SamplesFailed`/`Failure` for failures). In a
  fallback-only cycle the `vpn_connect` event targets the VPN URL with a status
  code other than the expected status, while the `fallback_connect` event targets
  the fallback URL with the expected status. This makes the stream truthful: it
  never reports a failed check with a successful status code (no "mock success").

RPC mapping (`internal/app`): `TestResult.Status` → `contract.HealthResult.State`;
`TestResult.Failure` → both `contract.HealthResult.ErrorCategory` and
`FailureReason`; `Target`, `StatusCode`, samples and `At` pass through. So the
wire `State` is the aggregate cycle state on both events; the per-check
distinction is carried by `Target` + `StatusCode`.

Known gap (for a future additive contract change, not this review): `TestResult`
has no explicit per-check `OK`/`State` field, and for `DEGRADED` the aggregate
`Failure` string is empty, so the failed primary is identifiable only by
`Target`/`StatusCode`/`SamplesFailed`. Adding per-check `State`/`OK` fields would
let consumers render each check independently without changing the aggregate.

Regression: `internal/daemon.TestTestNodesFallbackOnlyIsNotSuccessMock`.

Core:

| contract.Core | daemon.Service |
|---|---|
| `GetCoreStatus(ctx)` | `GetCoreStatus(ctx) (core.Status, core.Capabilities, error)` |
| `GetCoreVersion(ctx)` | `GetCoreVersion(ctx) (string, string, error)` |
| `GetCoreCapabilities(ctx)` | `GetCoreCapabilities(ctx) (string, string, core.Capabilities, error)` |
| `RestartCore(ctx, restore)` | `RestartCore(ctx, restore bool) (core.Status, Status, error)` |

### `RestartCore` semantics (restore vs no-restore)

`RestartCore` always fails production closed first (`sel.Invalidate`), clears the
selection and clears the health scheduler's active target. The core is stopped
with a managed-stop credit so its `LifecycleStopped` event is consumed as an
expected transition, never mistaken for a crash (`CORE_ERROR`). A real crash uses
`LifecycleExited` and is never filtered.

- `restore=true`: desired connectivity is unchanged; if it is connected the
  daemon starts a fresh selection round and reaches `CONNECTED` (no transient
  `CORE_ERROR`). A scheduled retry is reset on success.
- `restore=false` (CLI `core restart --no-restore`): the core is left stopped and
  the daemon reports `IDLE` (not `CORE_ERROR`), with no selected route.
  Desired connectivity is **unchanged** (persisted value is not rewritten). To
  avoid surprising implicit reconnection, the daemon **suppresses implicit
  reselection** (retry loop, membership changes, health faults, degraded
  lifecycle) until an explicit `Connect` or `Reconnect`. The suppression is
  in-memory only: a daemon process restart re-honors the persisted desired
  connectivity (auto-connect) as usual.

This is a deliberate operator hold for inspection, not an error: status shows
`Desired` (possibly connected) with `State=IDLE` and a stopped core until the
operator reconnects. No public RPC/daemon type changes are required; the frozen
`RestartCore(restoreConnectivity bool)` flag keeps its documented meaning
("restore desired connectivity afterwards"), and no-restore additionally holds
implicit reselection.

Monitor:

| contract.Monitor | daemon.Service |
|---|---|
| `MonitorCapabilities(ctx)` | `MonitorCapabilities(ctx) (MonitorCapabilities, error)` |
| `WatchEvents(ctx, after, maxReplay)` | `WatchEvents(ctx, EventCursor, uint32) (<-chan Event, error)` |
| `WatchTraffic(ctx, interval)` | `WatchTraffic(ctx, time.Duration) (<-chan core.TrafficSample, error)` |
| `WatchLogs(ctx, after, min, source, follow, buffer)` | `WatchLogs(ctx, EventCursor, core.LogLevel, string, bool, uint32) (<-chan LogRecord, error)` |

Config (composition supplies a controller because config file I/O and adapter
reconstruction are composition concerns):

```go
svc.SetConfigController(controller) // controller implements daemon.ConfigController
type ConfigController interface {
    View(ctx context.Context) (daemon.ConfigView, error)
    Reload(ctx context.Context, yaml string) (daemon.ReloadResult, error)
}
svc.GetConfig(ctx)            // (ConfigView, error)
svc.ReloadConfig(ctx, yaml)   // (ReloadResult, error)
```

`daemon.ReloadResult` is:

```go
type ReloadResult struct {
    Applied           bool     // true only when runtime settings were actually applied
    RestartRequired   []string // settings that cannot be applied live
    MembershipChanged bool     // controller asserts the node pool changed
    Warnings          []string
    Status            Status
}
```

Rules for the controller (composition root):

- Never set `Applied=true` for a reload that only wrote the file or only changed
  `cfgNow`. If runtime policy/core/listener changes cannot be applied safely live,
  set `Applied=false`, populate `RestartRequired`, and preserve the working
  runtime/config. An MVP controller may reject such changes outright with a clear
  restart-required result.
- Set `MembershipChanged=true` only when the effective node pool actually changed.
  `ReloadConfig` reconciles membership only for `Applied && MembershipChanged`; a
  no-op or logging-only reload never triggers a spurious pool reconciliation.
- An invalid replacement must leave the working runtime intact and return an
  error or `Applied=false` with warnings.

Subscriptions: the daemon does NOT implement `contract.Subscriptions`. The
composition root keeps `subscription.Manager` and implements those methods,
calling `svc.NotifyPoolChanged()` after any add/remove/enable/disable/refresh so
the daemon reconciles membership. `NotifyPoolChanged` never triggers a
latency-only reselection; a healthy active node stays sticky.

Event replay/resync: `WatchEvents` replays from the cursor. A stale or
out-of-window cursor, or a cursor whose `SnapshotID` differs from the running
daemon's snapshot (for example before a restart), returns
`events.ErrResyncRequired`; the RPC layer should map that to a `ResyncRequired`
event and the client calls `Snapshot` again. `Status.EventSequence` equals the
cursor sequence at snapshot time, and `Snapshot` captures the cursor before
reading data so a concurrent change is always replayed to a resuming client.

Logs: the daemon runs a real core-log pump into a dedicated log hub with its own
monotonic sequence and replay window. `WatchLogs(follow=false, buffer=N)` performs
a finite replay of the most recent N records after the cursor and closes;
`follow=true` replays then streams live. `MonitorCapabilities.Logs` is truthful:
it reflects the core's log-stream capability, and `WatchLogs` returns
`core.ErrUnsupported` when the backend has no log stream.

## Threading and guarantees

- One serialized control loop applies all state transitions. Selection rounds run
  in a cancellable worker; newer commands bump a revision token and cancel the
  obsolete round, which can never publish a selection.
- Deliberate core stops register a **generation-tagged** expected-stop credit that
  consumes only the matching `LifecycleStopped`. A no-op stop (core already
  `StateStopped`) records no credit, a failed stop discards its credit, and a
  successful (re)start clears outstanding credits — so a stale credit can never
  mask a later unexpected stop. An unmatched `LifecycleStopped` is an unexpected
  stop (`CORE_ERROR`); a delayed stop from an older generation is ignored; crashes
  (`LifecycleExited`) are always surfaced.
- The global state mutex is never held during network, core or storage I/O.
- `Status.Selection` is the **confirmed** selection only. It is cleared in memory
  as soon as a new selection round starts and whenever the active node is
  invalidated, so it never names a node the selector/core no longer has active.
- **One shared fail-closed primitive.** `coreDefinitivelyStopped(ctx)` is the
  single predicate for "nothing can be routing": it returns true only for a nil
  `Status` error with `core.StateStopped`. Every fail-closed path (disconnect,
  pipeline-error recovery, empty/no-available pool, local fault, active-node
  removal) calls the shared `closeProduction(ctx, cause)` helper, which clears
  the reported selection and either (a) returns when the core is definitively
  stopped, (b) rejects production on a detached bounded context, or (c) stops the
  core and reports `CORE_ERROR` when rejection cannot be confirmed. No path uses
  `State.Ready()` or "not ready" as a proxy for "stopped".
- **Fail-closed on any reconciliation pipeline failure.** A failure after the
  effective pool may have changed — `Pool`/`List`/`Get`, `Capabilities`,
  `Supports`, `Validate`, `Reload`, or `Start` — fails closed via
  `closeProduction`: it never reports `CORE_ERROR` (or `NO_AVAILABLE_NODES`)
  while leaving traffic on a just-disabled/removed node. A failed *subscription
  fetch* is not a pipeline failure: it retains the last-known-good pool and keeps
  a healthy active node sticky.
- **Empty / all-incompatible pool** fails closed via `closeProduction` too: a
  definitively stopped core reports `NO_AVAILABLE_NODES`, but any live/unknown
  core state rejects production (and stops the core on rejection failure) before
  `NO_AVAILABLE_NODES` is reported — otherwise `CORE_ERROR` is reported instead.
- `Reject`/`Invalidate` failure always stops the core (fail-closed) and leaves
  desired connectivity unchanged; the retry loop restarts the core later.
  `Disconnect` always attempts fail-closed cleanup on a detached bounded context.
  Only `core.StateStopped` (with a nil `Status` error) is treated as proof that
  nothing is routing. Every other state — `Ready`, `Degraded`, `Starting`,
  `Stopping`, `Error`, or an unknown state because `Status` failed — attempts
  `sel.Invalidate`/`Reject`. `StateError` means child termination was *not*
  confirmed and is therefore never treated as stopped. If fail-closed cannot be
  verified, the daemon clears its reported selection, stops the core and reports
  `CORE_ERROR` (with the error chain), never `IDLE`.
- A membership `Reload` on the control loop is bounded by `CoreReloadTimeout` and
  the `Capabilities` query is bounded by `CoreOpTimeout`; any reload failure fails
  closed via the recovery path above. An unresponsive core therefore cannot freeze
  the control loop indefinitely.
- Backend/core faults are `CORE_ERROR` + bounded restart, never
  `NO_AVAILABLE_NODES`, and never cool down a healthy remote node.
- Periodic subscription refresh (default 6h per source, 30s tick) and health
  scheduling (active 10s / standby 120s) run on the daemon's injected clock.
- Finite log replay (`WatchLogs(follow=false)`) stamps each record's monotonic
  `Sequence` so the returned cursor is usable.

## Test helpers (Stage 7 may mirror)

`internal/daemon` tests use a deterministic fake clock, fake store, fake
subscription manager and the neutral `internal/core/fake` core. Production
composition must supply the real `storage/sqlite`, `subscription.Manager` and the
registered `core.Core`.
