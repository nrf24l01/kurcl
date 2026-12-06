# RPC integration contract (Stage 5 -> Stage 4)

Status: published early for the concurrently owned daemon/events work.
Owner: Stage 5 (`internal/rpc`, `pkg/client`, `internal/cli`, `cmd/kurctctl`).
Stage 4 owner: `internal/daemon`, `internal/events` (do not edit from Stage 5).

The gRPC server never imports `internal/core/mihomo`, the SQLite driver or the
daemon implementation. It depends only on the neutral interfaces and DTOs in
`internal/rpc/contract`. The composition root wires the daemon into these
interfaces.

## Required shape

```go
import "github.com/Technik12345/kurcl/internal/rpc/contract"

deps := contract.Dependencies{
    Daemon:        daemonAPI,        // contract.Daemon
    Nodes:         nodeAPI,          // contract.Nodes
    Subscriptions: subscriptionAPI,  // contract.Subscriptions
    Core:          coreAPI,          // contract.Core
    Config:        configAPI,        // contract.Config
    Monitor:       monitorAPI,       // contract.Monitor
}
srv, err := rpc.New(rpc.Config{SocketPath: paths.DaemonSocket, Dependencies: deps})
```

One object may implement several interfaces. The daemon may also expose its own
richer types; the composition root adapts them to these interfaces. No adapter
may leak raw credentials, source URLs or Mihomo-specific types into RPC DTOs.

## Interfaces

### `contract.Daemon`

```go
Status(ctx context.Context) (contract.Status, error)
Snapshot(ctx context.Context) (contract.Snapshot, error)
Connect(ctx context.Context) (contract.Status, error)
Disconnect(ctx context.Context) (contract.Status, error)
Reconnect(ctx context.Context, nodeID string) (contract.Status, error)
```

- `Connect` enables desired connectivity and returns the resulting status. It
  must not require an immediate successful selection; `CONNECTING`/`FAILOVER`/
  `NO_AVAILABLE_NODES` are valid results.
- `Disconnect` disables desired connectivity, persists it and fails closed. It
  must not stop the daemon.
- `Reconnect("")` starts automatic fresh selection; `Reconnect(id)` validates a
  manual preference.
- `Snapshot` is internally consistent: status, node summaries, subscriptions,
  core capabilities and the event cursor all describe one revision. `Cursor`
  must be the sequence a client can pass to `WatchEvents` without replaying
  events already reflected in the snapshot.
- `Status.EventSequence` is the latest committed event sequence.

### `contract.Nodes`

```go
ListNodes(ctx, contract.ListNodesOptions) ([]contract.Node, error)
GetNode(ctx, id string) (contract.Node, error)
AddNode(ctx, uri string) (contract.Node, bool, error)
SelectNode(ctx, id string) (contract.Status, error)
EnableNode(ctx, id string) (contract.Node, error)
DisableNode(ctx, id string) (contract.Node, error)
TestNodes(ctx, contract.TestRequest, func(contract.TestEvent) error) error
```

- `List` applies search/subscription filters. `include_disabled=false` applies
  pool semantics.
- `Node.Node` may contain credentials internally, but the RPC layer redacts
  them. Backends must still never log or put raw URIs in errors.
- `Add` parses a manual URI and returns the redacted node view plus `created`.
- `Test` emits real progress and results through the callback. It must emit a
  final event with `Done=true` (and the last real completed/total counters)
  before returning nil. Callback errors mean the client canceled and must stop
  work promptly. Checks default to all three logical checks when empty.
  In-progress events must not overwrite last completed health.

### `contract.Subscriptions`

```go
ListSubscriptions(ctx) ([]subscription.SubscriptionView, error)
AddSubscription(ctx, contract.AddSubscriptionRequest) (subscription.SubscriptionView, uint32, error)
RemoveSubscription(ctx, id string, keepManual bool) (contract.RemoveSubscriptionResult, error)
EnableSubscription(ctx, id string) (subscription.SubscriptionView, error)
DisableSubscription(ctx, id string) (subscription.SubscriptionView, error)
RefreshSubscriptions(ctx, contract.RefreshRequest, func(contract.RefreshEvent) error) error
```

- `Add` may refresh immediately (daemon policy) and reports the real imported
  node count. It never returns the raw URL.
- `Remove` follows TASK pool semantics: manual nodes remain.
- `Refresh` emits real completed/total counters and a final `Done=true` event
  with the committed subscription view or a sanitized error. It must honor
  callback cancellation.
- Views are `subscription.SubscriptionView` (already redacted by Stage 3).

### `contract.Core`

```go
GetCoreStatus(ctx) (core.Status, core.Capabilities, error)
GetCoreVersion(ctx) (coreID string, version string, err error)
GetCoreCapabilities(ctx) (coreID string, version string, caps core.Capabilities, err error)
RestartCore(ctx, restoreConnectivity bool) (core.Status, contract.Status, error)
```

- Capabilities are truthful. Unsupported optional features must be `false` with
  a reason, never simulated.
- `Restart` stops/starts the core. With `restoreConnectivity=true` the daemon
  restores desired connectivity afterwards; with `false` the core stays stopped
  and desired connectivity is unchanged.

### `contract.Config`

```go
GetConfig(ctx) (contract.ConfigView, error)
ReloadConfig(ctx, yaml string) (contract.ReloadResult, error)
```

- `Get` returns the effective redacted YAML, path and warnings. It must not
  return subscription proxy URLs or credentials.
- `Reload("")` reloads the on-disk file. A non-empty YAML replacement is
  validated and applied safely. Invalid input leaves the working runtime intact.
  `applied=false` with warnings is allowed; a hard failure is an error.

### `contract.Monitor`

```go
MonitorCapabilities(ctx) (contract.MonitorCapabilities, error)
WatchEvents(ctx, after contract.EventCursor, maxReplay uint32) (<-chan contract.Event, error)
WatchTraffic(ctx, interval time.Duration) (<-chan core.TrafficSample, error)
WatchLogs(ctx, after contract.EventCursor, min core.LogLevel, source string, follow bool, buffer uint32) (<-chan contract.LogRecord, error)
```

- `WatchEvents` must replay events after `after` when possible. If replay is
  impossible it must emit a `contract.EventResyncRequired` event. The server
  also detects sequence gaps and emits `ResyncRequired` with the current cursor;
  the client then calls `Snapshot` and resumes.
- Each watcher is independent. Multiple clients must not block each other.
  Slow consumers must be disconnected/bounded, never block the daemon.
- Channels close on context cancellation, daemon stop or stream failure.
- If traffic/logs are unsupported, `Capabilities` must report `false` and the
  watch methods may return `contract.ErrUnsupported`. The RPC layer maps this to
  `codes.Unimplemented` with `ERROR_CODE_UNSUPPORTED`, which the CLI/TUI show
  explicitly. Do not return fabricated samples.
- Logs carry monotonic `LogRecord.Sequence`; `WatchLogs` uses it as the cursor.

## Error expectations

Return existing neutral errors where possible:

- `storage.ErrNotFound` / `core.ErrNotFound` -> `NotFound`
- `storage.ErrInvalid` / `core.ErrInvalidConfig` -> `InvalidArgument`
- `storage.ErrConflict` -> `AlreadyExists`
- `core.ErrUnsupported` / `contract.ErrUnsupported` -> `Unimplemented`
- `core.ErrNotReady` -> `FailedPrecondition`
- `core.ErrUnavailable` -> `Unavailable`
- `core.ErrRejected` -> `FailedPrecondition` (fail-closed)
- `context.Canceled` / `context.DeadlineExceeded` -> canceled/deadline codes

The server attaches `kurcl.v1.ErrorDetail` with a stable `ErrorCode`, operation,
retryability and a trace ID. It sanitizes messages: URLs, credentials and
tokens are replaced before they reach the client or logs. Backends should still
return already-sanitized errors.

## Lifecycle and socket

`rpc.Server` owns the Unix socket:

- Parent directory must be a real directory owned by the current user and is
  forced to `0700`; symlinks are rejected.
- Before unlinking an existing socket it probes it. A live daemon causes a
  clear error; only a stale, owned Unix socket is removed. Regular files and
  symlinks are never removed.
- The socket is `0600`, owned by the current user.
- `Start`/`Serve` must fail rather than unlink a live socket.
- `Stop` closes the gRPC server and removes only the socket it created.

## Client-facing defaults

`pkg/client` dials `$XDG_RUNTIME_DIR/kurcl/daemon.sock` by default (with XDG
fallbacks already implemented by `internal/config`). Unary calls are bounded by
the caller context or the configured call timeout. Streams are bounded only by
their context. CLI/TUI cancellation propagates to the server and backend.
