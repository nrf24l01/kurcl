# TUI RPC contract (Stage 6 -> Stage 5)

Status: published early for the concurrently owned `pkg/client`/CLI work.
Owner: Stage 6 (`internal/tui`).
Consumer of the contract: Stage 5 (`pkg/client`, `internal/cli`, `cmd/kurctctl`).

The TUI is a pure RPC client. It must never read SQLite, start/stop the core,
render core configuration, or import `internal/core/mihomo`. It uses the
generated `kurcl.v1` protobuf types and the shared `pkg/client.Stream` shape.

## Integration

Expose the TUI as:

```go
import "github.com/Technik12345/kurcl/internal/tui"

// ctx is canceled when the TUI should close (for example SIGINT).
// cl is the daemon RPC client. Run never calls Disconnect or Close.
err := tui.Run(ctx, cl)
```

`internal/tui.Client` is a narrow subset of `pkg/client.API`. The current
`*pkg/client.Client` satisfies it directly; no adapter is needed. A
compile-time assertion in `internal/tui/client.go` enforces this. Tests use a
fake implementation of the same interface.

## Exact `tui.Client` methods

```go
import (
    "context"
    kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
    "github.com/Technik12345/kurcl/pkg/client"
)

type Client interface {
    Snapshot(context.Context) (*kurclv1.GetSnapshotResponse, error)
    Connect(context.Context) (*kurclv1.ConnectResponse, error)
    Disconnect(context.Context) (*kurclv1.DisconnectResponse, error)
    Reconnect(context.Context, string) (*kurclv1.ReconnectResponse, error)

    GetNode(context.Context, string) (*kurclv1.GetNodeResponse, error)
    AddNode(context.Context, string) (*kurclv1.AddNodeResponse, error)
    SelectNode(context.Context, string) (*kurclv1.SelectNodeResponse, error)
    EnableNode(context.Context, string) (*kurclv1.EnableNodeResponse, error)
    DisableNode(context.Context, string) (*kurclv1.DisableNodeResponse, error)
    TestNodes(context.Context, *kurclv1.TestNodesRequest) (client.Stream[*kurclv1.TestEvent], error)

    AddSubscription(context.Context, *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error)
    RemoveSubscription(context.Context, *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error)
    EnableSubscription(context.Context, string) (*kurclv1.EnableSubscriptionResponse, error)
    DisableSubscription(context.Context, string) (*kurclv1.DisableSubscriptionResponse, error)
    RefreshSubscriptions(context.Context, *kurclv1.RefreshSubscriptionsRequest) (client.Stream[*kurclv1.RefreshEvent], error)

    CoreStatus(context.Context) (*kurclv1.GetCoreStatusResponse, error)
    RestartCore(context.Context, bool) (*kurclv1.RestartCoreResponse, error)

    GetConfig(context.Context) (*kurclv1.GetConfigResponse, error)
    ReloadConfig(context.Context, string) (*kurclv1.ReloadConfigResponse, error)

    WatchEvents(context.Context, *kurclv1.WatchEventsRequest) (client.Stream[*kurclv1.Event], error)
    WatchLogs(context.Context, *kurclv1.WatchLogsRequest) (client.Stream[*kurclv1.LogEntry], error)
    WatchTraffic(context.Context, *kurclv1.WatchTrafficRequest) (client.Stream[*kurclv1.TrafficSample], error)
}
```

`client.Stream[T]` is:

```go
type Stream[T any] interface {
    Recv() (T, error) // io.EOF after a clean close
    Close() error
}
```

## Semantics the TUI relies on

- `Snapshot` is internally consistent and its `cursor` is usable as
  `WatchEventsRequest.After`. It contains status, nodes, subscriptions and core
  capabilities. The TUI takes a snapshot on startup and after any lost event
  stream.
- Every event has a monotonically increasing `sequence` and usually a
  `snapshot_id`. A changed `snapshot_id` or `ResyncRequired` is evaluated before
  sequence dedupe, so a restarted daemon that reuses lower sequence numbers
  still forces a resync. A same-generation sequence gap also forces resync. The
  TUI closes the event stream, takes a fresh `Snapshot`, and resumes from the new
  cursor. This is visible as `RPC RECONNECTING` in the status line.
- A snapshot response is applied only if it is not older than live state. For
  the same `snapshot_id`, a `cursor.sequence` lower than the last applied event
  sequence is ignored (state and cursor are not rolled back); a changed
  `snapshot_id` is a new generation and is always applied.
- The TUI performs a bounded 15-second background snapshot/detail refresh so
  node health does not stay stale when the daemon emits no health event. A
  failed `GetNode` is rendered as `unavailable: …`, not an endless loading
  message.
- `WatchEvents` replay/delivery must not block other clients. Streams are
  canceled by the context passed to the watch call; `Close` releases resources.
- `TestNodes` and `RefreshSubscriptions` emit real `Progress.completed/total`
  counters. The TUI renders these numbers, never a timer or synthetic bar. A
  final `done=true` event is expected. `io.EOF` is a clean end.
- `TestEvent.result` updates node detail and the node table. `ping` updates
  latency only and must never overwrite aggregate connectivity health.
  In-progress results never overwrite the last completed health state.
- **Connectivity event aggregate-vs-per-check ambiguity:** `node.proto` describes
  connectivity results as per-check, but the current daemon emits the aggregate
  connectivity outcome on **both** `vpn_connect` and `fallback_connect` events.
  A fallback-only node therefore arrives as `vpn=DEGRADED, fallback=DEGRADED`,
  not `vpn=UNHEALTHY, fallback=HEALTHY`. The TUI accepts both shapes with this
  precedence: primary HEALTHY -> HEALTHY; any DEGRADED or fallback HEALTHY ->
  DEGRADED; primary UNHEALTHY -> UNHEALTHY; both UNKNOWN -> keep the snapshot
  value. DEGRADED outranks UNHEALTHY so a fallback result that arrives before a
  primary failure cannot be erased. If the daemon later moves to true per-check
  events, this remains compatible; Stage 7 should keep progress/fixtures honest
  about which shape the wire uses.
- `WatchLogs` uses `LogEntry.sequence` as its cursor. The TUI bounds its local
  buffer to 2000 entries and applies level/source/search filters locally. It
  passes `min_level=UNSPECIFIED`, `source=""`, `follow=true`.
- **Log resync recovery:** the daemon rejects a log cursor outside its retained
  replay window with `events.ErrResyncRequired`. `pkg/client` has no exported
  `ErrResyncRequired` sentinel; the RPC layer currently surfaces it as a typed
  `client.RPCError`/gRPC status whose message contains `resync`. On that error
  the TUI resets its log cursor to `0`, appends one bounded `source=tui` WARN gap
  marker, and resubscribes once to the real stream from the retained window. It
  does not touch the event cursor, pause/follow state or the bounded buffer.
  Replay dedupe is scoped to the current snapshot generation: a bounded
  seen-sequence set (`maxLogEntries + 64`, FIFO-pruned) suppresses sequences
  already buffered, while still advancing `lastLogSeq` to consume the backlog so
  genuinely new entries are accepted. A new daemon `snapshot_id` clears the set,
  so reused numeric sequences are treated as new. Locally generated gap markers
  use sequence `0` and are never tracked. Reconnects remain exponentially
  bounded; a persistent resync at cursor 0 stops after three attempts and
  leaves a visible "logs unavailable until the next snapshot refresh" reason.
  `Unimplemented` still permanently marks logs unsupported. Stage 7 should
  consider exporting a typed resync sentinel from `pkg/client`; the TUI will
  prefer it when present.
- If `CoreCapabilities.streams.logs` or `.traffic` is false, the TUI shows
  `unsupported` and does not start that stream or fabricate samples. If traffic
  capability is true, `WatchTrafficRequest.interval` is one second.
- `TrafficSample.up_bytes/down_bytes` are **deltas since the previous sample**,
  matching `internal/core.TrafficSample` and the current daemon/app adapter.
  The TUI sums deltas into monotonic totals for display and computes throughput
  as `delta / (sample.At - previous.At)`; it does not difference the fields
  again. The contract intentionally does not require cumulative wire values, so
  the daemon adapter must not double-convert. Stage 7 must keep this semantics
  when wiring live traffic and add an integration test against the real monitor
  adapter.
- `GetConfig` returns already-redacted YAML and path. `ReloadConfig(ctx, "")`
  reloads the on-disk config; the TUI asks for confirmation first.
- Errors may carry `kurcl.v1.ErrorDetail` in gRPC status details. The TUI shows
  the gRPC code/message and trace id; it never parses messages for behavior.
- All untrusted daemon strings (node/subscription names, source ids, servers,
  warnings, health/error text, log messages/fields, redacted config and RPC
  errors) are sanitized before display: C0/C1 controls, ESC/CSI/OSC introducers,
  DEL, invalid UTF-8 and bidi/zero-width overrides are removed. Newline/tab are
  preserved only for multi-line log/detail/config panels. Sanitization happens
  before trusted Lip Gloss styling, so only the TUI's own ANSI sequences remain.
  Focused `textinput` values are displayed through Bubbles' sanitizer, while the
  submitted URL/URI value is not modified, preserving encoded credentials.

## Lifecycle guarantees

- `Run` uses a child RPC context. Quitting the TUI (`q`, `ctrl+c`, or caller
  context cancellation) cancels only this client's RPCs and streams. It never
  sends `Disconnect`, `Restart`, or `Close` on the shared client.
- All RPC work happens in `tea.Cmd`; `Update` and `View` never block.
- The TUI tolerates terminal resize and narrow widths. Component heights and
  table columns are recalculated from `tea.WindowSizeMsg`.
- Text-entry focus routes all printable keys to `textinput`; `q`, `j`, `k`,
  `Tab` and other navigation hotkeys do not consume typed text.
- Bubble Tea owns terminal setup/restoration. Alternate-screen mode is set on
  the returned `tea.View`.