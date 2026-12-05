# Stage 5 Report — gRPC server, shared client, CLI

Date: 2026-12-06
Status: **Stage 5 implemented and scoped verification green.** Repository-wide
gates still depend on concurrently owned Stage 4/6 WIP. The Kurcl MVP is **not**
complete.

## Scope delivered

- `internal/rpc/contract`: the neutral boundary between the daemon and the
  transport. Contains no gRPC, SQLite, Mihomo or daemon imports. Published early
  for Stage 4 in `docs/reports/rpc-contract.md`.
- `internal/rpc`: real gRPC handlers for **all six v1 services** over a private
  Unix socket.
  - Typed errors with `kurcl.v1.ErrorDetail`, stable `ErrorCode`, operation,
    trace ID, retryability and field errors.
  - Panic recovery, unary/stream interceptors, redacted structured RPC logging.
  - Socket lifecycle: private `0700` parent, `0600` socket, ownership and
    symlink checks, live-daemon collision detection, stale-socket-only removal,
    removability tied to the socket the server created.
- `internal/rpc/rpctest`: a controllable fake backend used by the integration
  tests. It is test infrastructure, not a production daemon.
- `internal/rpc/contract/contract_test.go`: an implementability template that
  compiles a neutral daemon against every required method and proves
  `Dependencies.Validate` rejects a missing surface. This freezes the boundary
  for the Stage 4 worker.
- `pkg/client`: shared typed client + `API` interface, Unix-socket defaults from
  `internal/config` (`XDG_RUNTIME_DIR`), bounded dial and call deadlines,
  `ErrDaemonUnavailable`, typed `RPCError` decoding and generic stream wrapper.
- `internal/cli`: Cobra command tree for every TASK §9 command, machine-readable
  `--json` on read commands, progress rendering for real stream counters, safe
  diagnostics and exit codes, systemd hint when the daemon is unreachable, and
  an optional `TUI` callback so `internal/cli` has no compile-time TUI
  dependency.
- `cmd/curclctl`: real entrypoint with signal-driven context cancellation,
  version/commit/date injection and TUI wiring through the callback.

Stage 4-owned paths (`internal/daemon`, `internal/events`) were **not edited**.
The RPC layer only consumes the published contract.

## Public APIs

### `internal/rpc/contract`

Types: `Dependencies`, `Daemon`, `Nodes`, `Subscriptions`, `Core`, `Config`,
`Monitor`; `Status`, `CoreStatus`, `Selection`, `EventCursor`, `Snapshot`,
`Node`, `Health`, `HealthResult`, `ProbeSample`, `ListNodesOptions`, `Progress`,
`TestRequest`, `TestEvent`, `AddSubscriptionRequest`, `RemoveSubscriptionResult`,
`RefreshRequest`, `RefreshEvent`, `ConfigView`, `ReloadResult`, `Event`,
`EventKind`, `NodesChanged`, `SubscriptionsChanged`, `CoreLifecycleEvent`,
`ResyncRequired`, `LogRecord`, `MonitorCapabilities`, `DaemonState`.
Sentinel: `ErrUnsupported`. `Dependencies.Validate`.

The exact daemon method set required by the server is recorded in
`docs/reports/rpc-contract.md`. The composition root may adapt a richer daemon
to these interfaces.

### `internal/rpc`

`Config{SocketPath, Dependencies, Logger, MaxRecvMsgSize, ProbeTimeout}`,
`New`, `Server.Start`, `Server.Serve`, `Server.Stop`, `Server.SocketPath`.
Socket sentinels: `ErrSocketInUse`, `ErrUnsafeSocketPath`,
`ErrSocketProbeFailed`.

Handlers (all real, no dummy returns):

- `DaemonService`: GetStatus, GetSnapshot, Connect, Disconnect, Reconnect.
- `NodeService`: List, Get, Add, Select, Enable, Disable, Test (streaming with
  real progress and a guaranteed final `Done` event).
- `SubscriptionService`: List, Add, Remove, Enable, Disable, Refresh (streaming
  with real counters and final `Done`).
- `CoreService`: Status, Version, Capabilities, Restart.
- `ConfigService`: GetConfig, Reload.
- `MonitorService`: WatchEvents (replay, gap detection -> `ResyncRequired`,
  per-client isolation), WatchTraffic, WatchLogs.

### `pkg/client`

`Config{SocketPath, DialTimeout, CallTimeout, MaxRecvMsgSize}`,
`DefaultConfig`, `New`, `Client` (all RPC methods), `API` interface,
`Stream[T]`, `RPCError`, `ErrDaemonUnavailable`, `IsDaemonUnavailable`.

### `internal/cli`

`Options{Out, Err, In, Client, Dial, SocketPath, TUI, Version, Commit, Date}`,
`New`, `Execute`, `TUI`, `DialFunc`, `ExitError`.

Commands: `status`, `connect`, `disconnect`, `reconnect`, `tui`, `sub
add|list|remove|enable|disable|refresh`, `nodes
list|show|add|test|select|enable|disable`, `core status|version|restart`, `logs`,
`traffic`, `config show|reload`, `version`. Cobra also provides `completion`
and `help`.

Exit codes: `0` success, `1` generic failure, `2` usage error, `3` daemon
unreachable, `4` typed RPC/operation failure, `130` cancellation.

## Design decisions

- **The server never imports `internal/core/mihomo`.** It depends only on
  `internal/rpc/contract`, `internal/core` types, `internal/node`,
  `internal/storage` error sentinels and Stage 3 subscription views.
- **Redaction is enforced at the boundary.** Node summaries never carry
  credentials. `NodeConnection` headers and protocol options whose keys look
  sensitive (`authorization`, `cookie`, `password`, `token`, `uuid`,
  `obfs-password`, …) are replaced with `<redacted>`. Error and log text is
  scrubbed of URLs and `key=value` secrets.
- **Stream operations stream real backend progress.** `NodeService.Test` and
  `SubscriptionService.Refresh` pass an `emit` callback to the backend. If a
  backend returns success without emitting `Done`, the server still sends a
  final event so a client loop cannot hang. Cancellation propagates through the
  stream context and is observable by the backend (regression-tested).
- **Event gap handling is server-side.** The handler tracks the last forwarded
  sequence. A forward jump emits `ResyncRequired` with `latest` set to the
  current sequence; the client resnapshots. Duplicate/backward events are
  ignored.
- **Traffic/logs are never fabricated.** If `Monitor.Capabilities` reports
  false, the watch methods return `codes.Unimplemented` +
  `ERROR_CODE_UNSUPPORTED`, which the CLI shows as an explicit unsupported
  feature.
- **Socket safety.** `prepareSocket` rejects relative paths, symlinked runtime
  directories, non-socket collisions, foreign-owned paths and live sockets. It
  removes only a stale Unix socket it owns. Removal after shutdown checks
  `os.SameFile` so a replacement socket is never deleted.
- **`--json` uses protojson with unpopulated fields** for stable machine output.
  Human output never prints raw URLs.
- **Config and state commands are RPC-only.** `config show/reload` never read
  the YAML file or database directly; they call the daemon, which owns safe
  reload semantics.

## Testing

New tests:

- `internal/rpc/server_test.go`: socket privacy, `0700` dir and `0600` socket,
  live collision (`ErrSocketInUse`) while the first server keeps serving,
  stale-socket replacement, symlink/regular-file refusal, symlinked runtime
  directory refusal, cleanup of only the owned socket.
- `internal/rpc/socket_test.go`: helper-level socket creation, relative-path
  rejection, live-collision detection, message sanitization, error
  classification.
- `internal/rpc/service_test.go`: real Unix-socket gRPC calls for every handler;
  node/connection redaction (UUID, password, obfs password, Authorization
  header); typed error mapping and redaction; test/refresh real progress and
  final `Done`; event replay; two independent clients; client cancellation
  observed by the backend; gap -> `ResyncRequired`; unsupported traffic/logs
  mapping; log/traffic streaming.
- `pkg/client/client_test.go`: XDG default socket, missing daemon ->
  `ErrDaemonUnavailable`, canceled context, `CallTimeout` bounds a hung call,
  caller deadline wins.
- `internal/cli/cli_test.go`: complete command tree, every command reaches the
  correct RPC method, status human/JSON, daemon-unavailable systemd hint,
  `sub add` argument/interval mapping without URL leakage, node test progress,
  refresh failure exit code, connect/disconnect/config commands use RPC,
  version needs no daemon, logs output, shell completion.

TDD evidence: tests were written before the handlers/clients and first failed
on undefined symbols (`contract`, `rpc.New`, `client.New`, `cli.New`) and on the
live-socket and cancellation semantics. They were then implemented until green.

## Verification (scoped, exact)

```text
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
exit 0

$ go vet ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
exit 0 (no output)

$ go test -count=1 -timeout 120s ./internal/rpc/... ./pkg/client/... ./internal/cli/...
ok   github.com/Technik12345/kurcl/internal/rpc          0.020s
?    github.com/Technik12345/kurcl/internal/rpc/contract [no test files]
?    github.com/Technik12345/kurcl/internal/rpc/rpctest  [no test files]
ok   github.com/Technik12345/kurcl/pkg/client            0.388s
ok   github.com/Technik12345/kurcl/internal/cli          0.007s

$ go test -race -count=1 -timeout 120s ./internal/rpc/... ./pkg/client/... ./internal/cli/...
ok   github.com/Technik12345/kurcl/internal/rpc          1.056s
ok   github.com/Technik12345/kurcl/pkg/client            1.403s
ok   github.com/Technik12345/kurcl/internal/cli          1.015s

$ go mod verify
all modules verified
```

Repository-wide `go test ./...` is currently blocked by concurrently owned WIP
(`internal/healthcheck` scheduler tests and `internal/tui` fake test compile
errors) that this stage does not own. Stage 5 packages pass explicitly.

## Integration state observed during Stage 5

The concurrently owned Stage 4 work already imports this contract:

- `internal/app` constructs the server with
  `rpc.New(rpc.Config{SocketPath: opts.Paths.DaemonSocket, Dependencies: rt.dependencies(), Logger: logger})`.
- `internal/daemon/types.go` and `internal/events` are consumed indirectly by
  `internal/app`; Stage 5 did not edit those files.
- `internal/app` currently declares compile-time assertions
  `_ contract.Nodes = (*Runtime)(nil)` etc. At the moment of this commit it
  implements `Daemon`, `Status`/`Snapshot`, `Connect`/`Disconnect`/`Reconnect`
  and event publication, but the node/subscription/core/config/monitor RPC
  methods are still being added by that worker; `go build ./internal/app`
  therefore reports missing methods (`AddNode`, `AddSubscription`,
  `GetCoreCapabilities`, `GetConfig`, `MonitorCapabilities`, …). This is
  expected for concurrent WIP and is the exact list the Stage 4 owner must
  finish; the interface is frozen and documented here.

## Integration gaps / handoff

1. **Composition root.** `internal/app` is now the composition root and calls
   `rpc.New`. Stage 4 must finish the remaining contract methods listed above
   (or return `contract.ErrUnsupported` where a surface is deliberately absent,
   which the transport maps to `Unimplemented`). `docs/reports/rpc-contract.md`
   is the authoritative method list.
2. **Daemon snapshot revision.** `contract.Snapshot.Cursor` must describe the
   same revision as the returned status/nodes/subscriptions. The server trusts
   the daemon; it cannot reconstruct missed events.
3. **Daemon event hub.** Stage 4's `internal/events` hub already provides
   bounded replay and resync semantics; the daemon's `Monitor` adapter should
   map `events.ErrResyncRequired` into a `contract.EventResyncRequired` or
   return a cursor the server can turn into one.
4. **Daemon progress emission.** Stage 4 must emit `contract.TestEvent` /
   `contract.RefreshEvent` with true completed/total counters and a final
   `Done`. Stub-less requirement: if the backend cannot implement a check, it
   must report an error, not a synthetic healthy result.
5. **TUI.** `internal/tui` (Stage 6 WIP) declares
   `var _ Client = (*client.Client)(nil)` against `pkg/client.API`, so the
   shared client is the integration point. `cmd/curclctl` intentionally does
   **not** import `internal/tui` yet: the binary must build before Stage 6 is
   complete. Wiring one line
   `TUI: func(ctx context.Context, api client.API) error { return tui.Run(ctx, api) }`
   enables `curclctl tui` once the TUI package builds cleanly.
6. **Dependency file.** `go get github.com/spf13/cobra@v1.10.2` added Cobra and
   its transitive modules. The concurrent Stage 6 work also added Charm modules
   to `go.mod`; `go mod tidy` was deliberately **not** run to avoid deleting
   another worker's requirements.
7. **`keep_manual_nodes`.** Per Stage 3 semantics the daemon preserves manual
   nodes regardless of the flag; the RPC field is forwarded but does not delete
   manual nodes.

## Known limitations

- Only Unix-domain transport. That is intentional per TASK (no TCP management
  listener).
- No client-side reconnect/backoff loop yet for `WatchEvents`; the CLI prints
  the server's `ResyncRequired` semantics via the daemon contract and exits on
  stream end. TUI reconnect belongs to Stage 6.
- `logs`/`traffic` depend on daemon support; they return `Unimplemented` when
  unsupported rather than synthesizing data.
- The socket probe uses `net.DialTimeout` plus `ECONNREFUSED`/`ENOENT`
  classification. Other dial errors leave the path in place and return
  `ErrSocketProbeFailed`; this is intentional to avoid deleting an unknown
  path.
- Full-repository build/race/vet gates remain pending on Stage 4/6 WIP.

## Commit

Stage 5 commit contains only Stage 5-owned paths (`internal/rpc/**`,
`pkg/client/**`, `internal/cli/**`, `cmd/curclctl/**`, `docs/reports/rpc-contract.md`,
`docs/reports/stage-5.md`, the progress ledger) plus the `go.mod`/`go.sum`
Cobra addition. Stage 4 `internal/daemon`/`internal/events`, Stage 6
`internal/tui` and Stage 2 adapter changes are not included.
