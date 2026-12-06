# Stage 5 Report — gRPC server, shared client, CLI

Date: 2026-12-06
Status: **Stage 5 implemented and scoped verification green.** Repository-wide
gates still depend on concurrently owned Stage 4/6 WIP. The Kurcl MVP is **not**
complete.

> **Rename note (2026-12-06):** the user corrected the client executable name to
> `kurctctl` (exact spelling). The Stage 5 client directory is now
> `cmd/kurctctl` and every CLI/help/completion/version reference uses
> `kurctctl`. Earlier review artifacts (`docs/reports/stage-5-review.md`,
> `stage-5-rereview.md`, `stage-5-final-review.md`) and historic commit
> messages still say `curclctl`; that spelling is obsolete. The daemon stays
> `kurcld`, and the Go module/domain packages are unchanged.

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
- `cmd/kurctctl`: real entrypoint with signal-driven context cancellation,
  version/commit/date injection and **the production TUI callback**
  (`newRoot`/`newTUICallback`) that adapts `internal/tui.Run` to the shared
  `pkg/client.API`. `kurctctl tui` launches the real Bubble Tea UI; there is no
  unsupported placeholder in the shipped binary.

Stage 4-owned paths (`internal/daemon`, `internal/events`) were **not edited**.
The RPC layer only consumes the published contract. Stage 6 owns
`internal/tui`; Stage 5 only adapts its exported `Run(ctx, Client)` signature in
`cmd/kurctctl`.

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
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0

$ go vet ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0 (no output)

$ go test -count=1 -timeout 90s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   github.com/Technik12345/kurcl/internal/rpc           0.020s
ok   github.com/Technik12345/kurcl/internal/rpc/contract  0.003s
?    github.com/Technik12345/kurcl/internal/rpc/rpctest   [no test files]
ok   github.com/Technik12345/kurcl/pkg/client             0.387s
ok   github.com/Technik12345/kurcl/internal/cli           0.007s
ok   github.com/Technik12345/kurcl/cmd/kurctctl           0.004s

$ go test -race -count=1 -timeout 120s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   github.com/Technik12345/kurcl/internal/rpc           1.067s
ok   github.com/Technik12345/kurcl/internal/rpc/contract  1.012s
ok   github.com/Technik12345/kurcl/pkg/client             1.401s
ok   github.com/Technik12345/kurcl/internal/cli           1.027s
ok   github.com/Technik12345/kurcl/cmd/kurctctl           1.017s

$ go mod verify
all modules verified
```

Repository-wide `go test ./...` is currently affected by concurrently owned WIP
that this stage does not own: at the time of writing, `internal/config` test
files referenced a not-yet-added `Core.MaxNodes`, and the Stage 7
`tests/integration` composition test saw `Disconnect` return `STOPPING` instead
of `IDLE`. Stage 5 packages pass explicitly and are re-verified on the final
commit (see below).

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
5. **TUI.** Wired. `internal/tui` exports
   `Run(ctx, Client)` and asserts `var _ Client = (*client.Client)(nil)`, so the
   shared client is the integration point. `cmd/kurctctl` installs
   `newTUICallback()` (`tui.Run(ctx, api)`) into `cli.Options.TUI`, so the
   shipped binary launches the real Bubble Tea UI. The TUI stays a pure RPC
   client and never disconnects/stops the daemon on quit. `internal/cli` still
   exposes the `TUI` hook for embedders and keeps a clear error only when no
   callback is installed.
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
  stream end. The TUI performs its own reconnect/resync (Stage 6).
- `logs`/`traffic` depend on daemon support; they return `Unimplemented` when
  unsupported rather than synthesizing data.
- The socket probe uses `net.DialTimeout` plus `ECONNREFUSED`/`ENOENT`
  classification. Other dial errors leave the path in place and return
  `ErrSocketProbeFailed`; this is intentional to avoid deleting an unknown
  path.
- Full-repository build/race/vet gates remain pending on Stage 4/7 WIP; the one
  failing test (`tests/integration` `TestCompositionAutoConnectMergeStickyDisconnectRestart`,
  `Disconnect` returning `STOPPING` instead of `IDLE`) is Stage 7
  `internal/app` state, outside Stage 5.

## TUI integration (shipped)

`cmd/kurctctl` installs the production callback via `newRoot` →
`newTUICallback`, which adapts `internal/tui.Run(ctx, Client)` to the shared
`pkg/client.API`. Verified end-to-end with a live gRPC daemon under a PTY:

- `kurctctl tui` rendered `RPC CONNECTED`, Dashboard / Nodes / Subscriptions /
  Logs / Settings views, daemon state, `mihomo v1.19.34 (READY)`,
  `socks5: 127.0.0.1:1080` and the active `Tokyo` node with `VLESS/XHTTP/TLS`
  and `24 ms`.
- `q` exited the program with code 0; the daemon stayed running.
- With no daemon, `kurctctl tui` prints the systemd hint and exits 3; it never
  prints the old "not available in this build" placeholder.
- `cmd/kurctctl/main_test.go` proves `newRoot` installs the callback, the
  `tui` command invokes it with the injected `pkg/client.API`, callback errors
  propagate, and the placeholder only appears when no callback is configured.

## Commit

Stage 5 commits contain only Stage 5-owned paths (`internal/rpc/**`,
`pkg/client/**`, `internal/cli/**`, `cmd/kurctctl/**`, `docs/reports/rpc-contract.md`,
`docs/reports/stage-5.md`, the progress ledger) plus the `go.mod`/`go.sum`
Cobra addition. Stage 4 `internal/daemon`/`internal/events`, Stage 6
`internal/tui` and Stage 2 adapter changes are not included. The TUI wiring
commit touches only `cmd/kurctctl/` (production callback + tests) and this
report.

## Independent review remediation (2026-12-06)

Independent review: `docs/reports/stage-5-review.md`. All must-fix (P1) and the
required P2/P3 items were fixed in Stage 5-owned paths only. `internal/app`,
`internal/daemon`, `internal/events` and `internal/tui` were not edited; `go.mod`
was not changed (no `go mod tidy`).

| ID | Finding | Fix | Regression |
|---|---|---|---|
| P1-1 | Socket probe/unlink/listen TOCTOU: two daemons could both start (667/2000) | `prepareSocket` acquires an exclusive `flock` on `daemon.sock.lock` (`0600`) held for the whole server lifetime; the lock serializes probe→unlink→listen. Stale unlink re-validates `os.SameFile` immediately before removal. | `TestConcurrentStartsOnlyOneOwnsSocket` (12 concurrent starts, exactly one winner; 50× run stable) |
| P1-2 | `net.Listen` unlink-on-close deleted a replacement socket, bypassing `os.SameFile` | `SetUnlinkOnClose(false)` is set immediately after listen; `release()` is the only unlinker and removes only under the lock when `os.SameFile` matches the created socket. | `TestStopDoesNotDeleteReplacementSocket` |
| P1-3 | `sanitizeMessage` leaked `Authorization: Bearer <token>`, `Cookie`, `Proxy-Authorization` (only first token scrubbed) | Dedicated `authHeaderPattern` redacts the whole header value to end-of-line for `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie`; `secretPattern` covers `key=value` secrets; `(?m)` keeps it line-bounded. | Table tests `TestSanitizeMessage` (authorization/proxy/cookie/set-cookie/multiline/api_key) + `TestSanitizeMessageKeepsBenignText` |
| P1-4 | `codes.Unavailable` overloaded: a down core was reported as "daemon unreachable" with a systemctl hint | Client prefers the structured `ErrorDetail` (returns `*RPCError` with `CORE_UNAVAILABLE`); `codes.Unavailable` maps to `ErrDaemonUnavailable` only when no detail is attached (transport). Added `client.IsCoreUnavailable`. CLI prints a core-specific hint (not systemctl) and exits 4. | `TestCoreUnavailableIsNotDaemonUnavailable`, CLI `TestCoreUnavailableShowsCoreHintNotSystemctl` |
| P2-1 | CLI hard-capped all long operations at 10 minutes, truncating `nodes test --all` | Streaming ops (`nodes test`, `sub refresh`) use `streamingContext` (caller-cancelable, no fixed deadline); unary mutations use `unaryContext` (3 min default, honors a caller deadline). | `TestStreamingContextHasNoArtificialDeadline`, `TestUnaryContextIsBounded`, `TestUnaryContextRespectsCallerDeadline` |
| P2-2 | Missing positional args exited 1 instead of 2 | `positional(...)` wraps every Cobra `Args` validator; failures become `ExitError{Code:2}`. | `TestMissingPositionalArgumentExitsTwo` (nodes show/select, sub add/remove) |
| P3-1 | `Stream.Close` was only `CloseSend`, not a cancel | Each streaming client method derives a cancelable child context; `recvStream.Close` cancels it (then `CloseSend`), so the server handler stops even with a live parent context. | `TestStreamCloseCancelsBackend` (backend observes cancel; parent ctx untouched) |
| P3-3 | WS/XHTTP path not redacted in node detail | `redactTransportPath` replaces token-like paths (`token=`/`key=`/secret markers or a 24+ char opaque segment) with `<redacted-path>` and adds a warning; short paths like `/x` are preserved. | `TestNodeDetailRedactsTransportPath` |
| P3-4 | `Stop` blocked indefinitely without a caller deadline | `Stop` uses `Config.StopTimeout` (default 5s) when the caller context has no deadline; a stuck stream can never hang shutdown. | `TestStopContextIsBoundedWithoutCallerDeadline`, `TestStopContextRespectsCallerDeadline`, `TestStopBoundedWithOpenStream` |
| P3-5 | CLI log `key=value` order was nondeterministic | Field keys are sorted before printing. | Covered by existing logs test; deterministic output. |

### Socket ownership semantics (P1-1/P1-2)

- The lock file is `daemon.sock.lock` in the same private `0700` runtime dir,
  mode `0600`, owned by the current uid. It is **not** unlinked on stop (that
  would reintroduce an flock/unlink race); it is safely reused.
- A second daemon fails at `flock(LOCK_EX|LOCK_NB)` with `ErrSocketInUse` before
  any probe or unlink, so it can never delete the first daemon's live socket.
- `SetUnlinkOnClose(false)` means closing the listener never touches the path;
  removal happens only in `socketOwnership.release()` while holding the lock and
  only when `os.SameFile` confirms identity, so a foreign/replacement socket is
  preserved.

### Verification (exact, final)

```text
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0

$ go vet ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0

$ go test -count=1 -timeout 90s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   github.com/Technik12345/kurcl/internal/rpc           0.331s
ok   github.com/Technik12345/kurcl/internal/rpc/contract  0.006s
?    github.com/Technik12345/kurcl/internal/rpc/rpctest   [no test files]
ok   github.com/Technik12345/kurcl/pkg/client             0.394s
ok   github.com/Technik12345/kurcl/internal/cli           0.008s
ok   github.com/Technik12345/kurcl/cmd/kurctctl           0.003s

$ go test -race -count=1 -timeout 150s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   github.com/Technik12345/kurcl/internal/rpc           1.432s
ok   github.com/Technik12345/kurcl/internal/rpc/contract  1.012s
?    github.com/Technik12345/kurcl/internal/rpc/rpctest   [no test files]
ok   github.com/Technik12345/kurcl/pkg/client             1.411s
ok   github.com/Technik12345/kurcl/internal/cli           1.032s
ok   github.com/Technik12345/kurcl/cmd/kurctctl           1.010s

$ go test -count=50 -run TestConcurrentStartsOnlyOneOwnsSocket ./internal/rpc
ok   github.com/Technik12345/kurcl/internal/rpc           0.181s

$ go test ./internal/archtest ./internal/boundarytest
ok   github.com/Technik12345/kurcl/internal/archtest      0.004s
ok   github.com/Technik12345/kurcl/internal/boundarytest  0.003s

$ go list -deps ./internal/rpc ./internal/cli | grep -E 'core/mihomo|storage/sqlite|internal/app|internal/daemon|internal/supervisor'
(no matches; boundary intact)
```

Manual exit-code checks:

```text
$ kurctctl nodes show            -> exit 2 (usage)
$ kurctctl sub add               -> exit 2 (usage)
$ kurctctl status  (no daemon)   -> exit 3 (daemon unavailable + systemctl hint)
```

### TUI callback (re-verified after fixes)

`kurctctl tui` still launches the real Bubble Tea UI through
`newTUICallback`→`tui.Run` over `pkg/client.API`. Verified under a PTY against a
live gRPC daemon (which now also creates `daemon.sock.lock`): it rendered
`RPC CONNECTED`, Dashboard/Nodes/Subscriptions/Logs/Settings, `mihomo v1.19.34`,
`socks5: 127.0.0.1:1080`, active `Tokyo` node `VLESS/XHTTP` `24 ms`, and exited 0
on `q`. The old "not available in this build" placeholder is never reached by
the shipped binary.

### Residual (not Stage 5)

- `codes.Unavailable` from a live daemon that returns no `ErrorDetail` would be
  treated as daemon-down; all Stage 5 handlers attach a detail, so this only
  affects a non-conforming daemon.
- The lock file is a new runtime-directory entry. Stage 7 deployment/tests do
  not enumerate runtime-dir contents; `RuntimeDirectory=kurcl` cleans it on
  stop.

## Node redaction centralization (stage-5-rereview)

Scoped re-review: `docs/reports/stage-5-rereview.md`. The default RPC serializer
had private, divergent redaction copies (`redactTransportPath`, `sensitiveKey`,
`safeHeaders`, `safeProtocolOptions`) that were weaker than the centralized
`internal/node` policy (`node.Node.Redacted`, `cf2a19f`). `GetNode` therefore
returned `/sub?id=…`, `/p/session=…`, `#fragment` paths, custom
`X-Custom: Bearer …` headers and `session`/`private-key` options verbatim.

Fix (Stage 5-owned `internal/rpc/convert.go`):

- `nodeDetailToProto` now serializes `value.Node.Redacted()`; the RPC layer keeps
  no redaction policy of its own.
- Deleted `redactTransportPath`, `tokenLikePathSegment`, `sensitiveKey`,
  `safeHeaders` and `safeProtocolOptions`. `mapHeaders` / `mapProtocolOptions`
  are pure DTO copies of the already-redacted node; `boolExtra` reads the
  already-redacted options.
- Path redaction is detected by comparing the redacted path to the raw path (to
  attach the `transport path redacted` warning); the value itself always comes
  from `Redacted()`.
- Log-field redaction (`sensitiveLogKey`) remains, but only for free-form daemon
  log fields; it mirrors the node token list (`session`, `bearer`, `auth`,
  `privatekey`, …) and is not the node-connection policy.
- `sanitizeMessage` gained `session` in its key/value pattern as free-form
  defense-in-depth; it is no longer the primary node policy.

Regression (`internal/rpc/service_test.go`,
`TestNodeDetailRedactionParityWithNodeRedacted`): seeds query/session/fragment
paths, `X-Custom: Bearer …`, `Authorization: Bearer …`, `session` and
`private-key` options plus a UUID/password credential. For each case it asserts
`protojson.Marshal(GetNode)` contains none of the seeded values and no `Bearer`,
that the path equals `node.Redacted().Transport.Path` (`<redacted-path>` for
secret paths, `/api/v1` preserved), and that headers/options equal
`node.Redacted()` exactly while `X-Trace: keep-this-value`, `udp=true` and
`xhttp.mode=auto` are preserved. `TestNodeDetailRedactsTransportPath` and
`TestDaemonNodeSubscriptionCoreConfigHandlers` continue to pass.

### Verification (exact)

```text
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0
$ go vet ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0
$ go test -count=1 -timeout 90s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   github.com/Technik12345/kurcl/internal/rpc           0.469s
ok   github.com/Technik12345/kurcl/internal/rpc/contract  0.045s
?    github.com/Technik12345/kurcl/internal/rpc/rpctest   [no test files]
ok   github.com/Technik12345/kurcl/pkg/client             0.441s
ok   github.com/Technik12345/kurcl/internal/cli           0.093s
ok   github.com/Technik12345/kurcl/cmd/kurctctl           0.047s
$ go test -race -count=1 -timeout 150s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   (all packages, race clean)
$ go test ./internal/archtest ./internal/boundarytest
ok   (import boundaries intact)
```

`grep` confirms no `redactTransportPath`, `tokenLikePathSegment`, `sensitiveKey`,
`safeHeaders` or `safeProtocolOptions` remain under `internal/rpc`; the only
`.Redacted()` call on the node-connection path is in `nodeDetailToProto`.

## Final review remediation (2026-12-06)

Final review: `docs/reports/stage-5-final-review.md` — **PASS** on all major
items. A narrow fix wave addressed the tracked minors R-2/R-3/R-4/R-5/P3-2 in
Stage 5-owned paths only (`internal/rpc/socket.go`, `internal/rpc/errors.go`,
`internal/rpc/socket_test.go`). No other files changed; no refactor.

| ID | Finding | Fix |
|---|---|---|
| R-2 | Lock file opened without symlink/non-regular rejection | `acquireSocketLock` now `Lstat`s first and rejects a symlink or non-regular lock with `ErrUnsafeSocketPath`, then opens with `O_CREATE\|O_RDWR\|O_NOFOLLOW` (closing the Lstat→open race), re-validates the opened fd is a regular current-uid file, and tightens a pre-existing wider mode to `0600` (never widens). Parent `0700` ownership is still enforced before the lock. |
| R-3 | `removeIfOwned` error-path cleanup was owner-only | `prepareSocket` records the just-created socket `FileInfo` and passes it to `removeIfOwned`, which now unlinks only when `os.SameFile(original, current)` plus same-owner Unix-socket checks hold — symmetric with `removeOwnedSocket`. A same-uid replacement in the error window is preserved. |
| R-4 | No lock-file mode/ownership regression | `TestPrepareSocketCreatesPrivateDirAndSocket` asserts `daemon.sock.lock` is a regular current-uid file with mode `0600`; `TestAcquireSocketLockRejectsSymlinkAndNonRegular` and `TestAcquireSocketLockTightensMode` cover symlink/dir rejection and mode tightening. |
| R-5 | Free-form sanitizer missed space-separated auth | Added `authSchemePattern` for `Authorization Bearer <token>` / `Proxy-Authorization Basic <b64>` (space, no `:`/`=`), and tightened `authHeaderPattern` to `[ \t]*[:=][^\r\n]*` so the name→separator match cannot cross a line and the value stays line-bounded. Cookie/Set-Cookie remain whole-value. |
| P3-2 | `FieldError.Redacted` always `true` | Documented as accurate semantics: `RejectedValue` is never populated (it would echo user input/credentials), so `Redacted=true` truthfully means "the rejected value was withheld/omitted", not a sensitivity claim. Set explicitly with `RejectedValue: ""`. |

Regression tests added: `TestAcquireSocketLockRejectsSymlinkAndNonRegular`,
`TestAcquireSocketLockTightensMode`, `TestRemoveIfOwnedRequiresSameFile`
(error-path SameFile guard preserves a replacement socket), and new
`TestSanitizeMessage` cases (`authorization bearer no separator`,
`proxy authorization basic no separator`, `cookie boundary keeps suffix text`).
`TestSanitizeMessageKeepsBenignText` still passes (no over-redaction of prose).

### Verification (exact, scoped)

```text
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0
$ go vet ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
exit 0
$ go test -count=1 -timeout 90s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   github.com/Technik12345/kurcl/internal/rpc           0.367s
ok   github.com/Technik12345/kurcl/internal/rpc/contract  0.003s
?    github.com/Technik12345/kurcl/internal/rpc/rpctest   [no test files]
ok   github.com/Technik12345/kurcl/pkg/client             0.394s
ok   github.com/Technik12345/kurcl/internal/cli           0.009s
ok   github.com/Technik12345/kurcl/cmd/kurctctl           0.003s
$ go test -race -count=1 -timeout 150s ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/kurctctl
ok   (all packages, race clean)
$ go test -count=20 -run 'TestConcurrentStartsOnlyOneOwnsSocket|TestStopDoesNotDeleteReplacementSocket' ./internal/rpc
ok   github.com/Technik12345/kurcl/internal/rpc           0.040s
$ go test ./internal/archtest ./internal/boundarytest
ok   (import boundaries intact)
```

Accepted behavior is unchanged: lifetime flock ownership, `SetUnlinkOnClose(false)`,
centralized `node.Redacted()` serialization, typed core-unavailable, cancelable
streams, exit-2 usage errors, uncapped streaming and bounded `Stop` all remain.
The TUI callback (`cli.Options.TUI → tui.Run(ctx, api)`) is unchanged and still
compiles against `pkg/client.API`.

## B-1 closure — CLI terminal-injection sanitization (2026-12-06)

Final architecture review `docs/reports/final-architecture-review.md` B-1
(Blocking): raw untrusted display fields (node name/server/SNI, subscription
metadata, log lines, health reasons, errors, redacted config) were written to
the terminal without control-character filtering, so a malicious subscription
could inject CSI/OSC/DCS sequences. `--json` and the TUI were already safe.

### Fix (Stage 5-owned `internal/cli` only)

- New neutral helper `internal/cli/sanitize.go` (stdlib only, no TUI/domain/
  styling imports): `sanitizeLine`, `sanitizeMultiline`, `sanitizeText`,
  `sanitizeLines`. Policy mirrors the TUI: drop C0 controls (incl. ESC 0x1b,
  BEL 0x07, NUL), C1 controls (single-byte CSI/OSC/DCS forms U+0080–U+009F), DEL,
  invalid UTF-8 and bidi/format overrides (`U+202A–202E`, `U+2066–2069`,
  `U+200B–200F`, `U+2060`, `U+061C`, `U+FEFF`); keep printable Unicode. ESC is a
  C0 control, so dropping it neutralizes CSI/OSC/DCS introducers and the payload
  becomes inert text.
- `sanitizeLine` collapses newline/CR/tab to spaces (table/label safety);
  `sanitizeMultiline` preserves line structure for the redacted config YAML.
- Applied centrally at every human-output sink:
  - `output.go`: `printSnapshot`, `printStatusShort`, and `shortID` (rune-safe).
  - `nodes.go`: list table, add, enable, `printNodeDetail` (name, server, health
    reason, sources, warnings, SNI, ALPN, fingerprint, transport host/path/mode,
    REALITY key/short id, protocol options, check target/failure reason), and
    `printTestEvent` (failure reason, error).
  - `subscription.go`: list table, add (+warning), enable/disable, refresh error.
  - `core.go`: status (id, version, last error, listener name/network/address,
    probe reason), version, restart.
  - `config.go`: redacted YAML (`sanitizeMultiline`), path, warnings.
  - `monitor.go`: log source/message and sorted field keys/values.
  - `cli.go`: `Execute` error text and `ExitError.Hint` (multiline), and the
    daemon-unavailable hint's socket path.
- Values sent to the daemon (URLs, URIs, search terms, ids, log source/level) are
  never stripped before RPC. `--json` output still uses `protojson` (natively
  escapes controls) and is not passed through the human sanitizer, so effective
  values are unchanged.

### Regression tests (`internal/cli/terminal_injection_test.go`)

Seed 15 payloads (CSI color/cursor, OSC-8 hyperlink, OSC-52 clipboard, DCS, BEL,
DEL, C1 CSI, C1 OSC, NUL, CRLF, invalid UTF-8, bidi override, bidi isolate,
zero-width) through `fakeRPC` into `nodes list`, `nodes show`, `status`,
`sub list`, `logs`, `config show`, `core status`, and an error path. For each:
captured stdout/stderr contain **no** raw ESC/C0/C1/DEL/invalid-UTF-8/bidi (only
`\n`/`\t` layout), and printable text is preserved (e.g. `RED` survives the CSI
payload as inert text). A separate `--json` test asserts the output is valid
JSON, contains no raw ESC byte, and decodes to the **unmutated** actual values
(`name-<payload>`, `server-<payload>.example`).

### Verification (exact, scoped)

```text
$ go build ./internal/cli ./cmd/kurctctl ./pkg/client ./internal/rpc/...
exit 0
$ go vet ./internal/cli ./cmd/kurctctl ./pkg/client ./internal/rpc/...
exit 0
$ go test -count=1 -timeout 120s ./internal/cli/... ./cmd/kurctctl/... ./pkg/client/... ./internal/rpc/...
ok  internal/cli 0.012s, cmd/kurctctl 0.003s, pkg/client 0.391s, internal/rpc 0.367s, contract 0.002s
$ go test -race -count=1 -timeout 150s ./internal/cli/... ./cmd/kurctctl/... ./pkg/client/... ./internal/rpc/...
ok  (all packages, race clean)
$ go test -count=5 -timeout 150s ./internal/cli/... ./cmd/kurctctl/...
ok  internal/cli 0.043s, cmd/kurctctl 0.005s
```

No `go.mod`/`go.sum` change; `internal/tui`, `internal/node`, parser, daemon and
the `internal/rpc` transport were not modified. TUI keeps its own sanitizer; no
cross-component coupling was introduced.
