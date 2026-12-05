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
  concerns), so the daemon stays free of YAML and adapter imports.
- `internal/app` currently contains a duplicate reconciliation implementation; it
  must be reduced to composition by Stage 7. This report does not edit it.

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
