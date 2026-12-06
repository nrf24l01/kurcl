# Stage 5 Review — gRPC server, shared client, Cobra CLI

Reviewed commits: `720b283` (`feat(stage5): gRPC server, shared client and Cobra CLI`)
and `9b2dd47` (`test(stage5): freeze RPC contract with implementability template`).
Review date: 2026-12-06.
Reviewer scope: Stage 5 only (`internal/rpc/**`, `pkg/client/**`,
`internal/cli/**`, `cmd/curclctl/**`, `internal/rpc/contract/**`). TASK §9, §11
and §14. No implementation file was modified by this review; no subagents were
used.

The working tree has moved on since the reviewed commits (other stages are
editing `internal/app`, `internal/tui`, `internal/config`, `internal/core`).
Findings below are against the Stage 5 code as committed, unless explicitly
marked as "observed working-tree state".

## Verdict

- **Spec compliance: PASS with two must-fix defects.** The command surface,
  proto surface, typed-error envelope, redaction boundary, progress streaming,
  event replay/resync, multi-client isolation and stream cancellation are all
  implemented for real and are covered by tests. Two behaviors required by
  TASK §11/§14 are not actually guaranteed:
  1. **Socket ownership is not race-safe.** The stale-socket probe → unlink →
     listen sequence has no lock and no re-validation, so two concurrent daemons
     can both start and one can delete the other's *live* socket. Reproduced.
  2. **`net.Listen` unlink-on-close defeats the `os.SameFile` guard**, so
     `Stop` can delete a replacement/foreign socket at the path even though the
     Stage 5 report claims it cannot. Reproduced.
  Additionally, the message sanitizer leaks scheme-prefixed credentials
  (`Authorization: Bearer <token>`), which contradicts the "no secrets in
  logs/errors" claim.
- **Code quality: PASS with defects.** Small focused files, no backend/SQLite
  imports, truthful capability mapping, real counters, guarded final `Done`,
  bounded client deadlines and a clean typed client. The defects are
  correctness/security edges, not structural problems.

Neither defect makes the Stage 5 contract *impossible* to satisfy, so the
missing real daemon composition (`internal/app` methods still being finished by
the Stage 4/7 owner) is **not** counted as a Stage 5 defect here.

## Evidence reviewed

- `TASK.md` §9 (CLI), §11 (IPC/event API), §14 (security/reliability).
- `docs/reports/stage-5.md`, `docs/reports/rpc-contract.md`.
- `git show 720b283`, `git show 9b2dd47`, and all files under `internal/rpc`,
  `pkg/client`, `internal/cli`, `cmd/curclctl`, `api/proto/kurcl/v1`.
- Cross-checks: `internal/app/monitor.go` (daemon-side resync mapping),
  `internal/events/hub.go` (replay window), `internal/config/paths.go` (XDG
  socket default), `internal/core/errors.go` (sentinel mapping).

Verification run by the reviewer (Stage 5 packages only):

```text
$ go build ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
exit 0

$ go vet ./internal/rpc/... ./pkg/client/... ./internal/cli/... ./cmd/curclctl
exit 0

$ go test -count=1 ./internal/rpc/... ./pkg/client/... ./internal/cli/...
ok  internal/rpc           0.061s
ok  internal/rpc/contract  0.006s
ok  pkg/client             0.394s
ok  internal/cli           0.018s

$ go test -race -count=1 ./internal/rpc/... ./pkg/client/... ./internal/cli/...
ok  internal/rpc           1.062s
ok  internal/rpc/contract  1.010s
ok  pkg/client             1.413s
ok  internal/cli           1.028s
```

Dependency boundary confirmed with `go list -deps`: `internal/rpc` and
`internal/cli` do **not** pull `internal/core/mihomo`, `internal/storage/sqlite`,
`internal/supervisor`, `internal/app` or `internal/daemon`.

`go build ./cmd/kurcld` currently fails in `internal/config`, `internal/core/mihomo`
and `internal/storage/sqlite`. Those packages are outside Stage 5 and are being
edited by other workers; not treated as Stage 5 findings.

Targeted reproductions (temporary harnesses under `/tmp/opencode`, no repo
changes) were used for P1-1, P1-2 and P1-3; the rest is code reading.

## Compliance matrix

| Requirement area | Result | Notes |
|---|---|---|
| Six v1 services, all methods real | **PASS** | `DaemonService`, `NodeService`, `SubscriptionService`, `CoreService`, `ConfigService`, `MonitorService` registered in `server.go:75-80`; handlers call the backend (`service_test.go:231-240`). |
| Complete `.proto` + committed bindings | **PASS** | `api/proto/kurcl/v1/*.proto` and `api/gen/kurcl/v1/*.pb.go`; package `kurcl.v1`. |
| Typed RPC errors + trace + retryability | **PASS** | `errors.go:66-100`; `ErrorDetail` with code/operation/trace/retryable/field errors; per-call trace ID from interceptors. |
| No secret `rejected_value` | **PASS (conservative)** | `FieldError.RejectedValue` is never populated (`errors.go:88-94`). `Redacted` is always `true`, including for non-sensitive fields (minor inaccuracy, safe). |
| Error/log redaction | **PARTIAL** | URLs and `key=value` secrets are scrubbed; scheme-prefixed credentials leak (P1-3). Node headers/protocol options redacted by key (`convert.go:623-671`). |
| Socket parent `0700`, socket `0600`, owner checks | **PASS** | `socket.go:61-146`; tested `server_test.go:63-79`, `socket_test.go:13-30`. |
| Live-socket collision refused | **PASS (single-process)** | `clearStaleSocket` dials before unlink; `server_test.go:81-90`. Not race-safe across processes (P1-1). |
| Never unlink a live/foreign socket | **FAIL** | P1-1 (TOCTOU) and P1-2 (Go unlink-on-close bypasses `os.SameFile`). |
| Reject symlink/regular-file/runtime-dir symlink | **PASS** | `socket.go:72-109`, `server_test.go:135-198`. |
| Snapshot + event sequence/cursor, replay | **PASS** | `convert.go:290-306`, `monitor_service.go:17-99`, `service_test.go:345-439`. |
| Gap → `ResyncRequired` with latest cursor | **PASS** | `monitor_service.go:61-87`; `service_test.go:405-439`. |
| Multiple clients, independent streams | **PASS** | `service_test.go:345-403` (two clients, one cancels). |
| Slow subscriber cannot block daemon | **PASS (delegated)** | Server forwards from a daemon-owned channel; bounding is the daemon hub's job (`events/hub.go:209-222`). Server adds no unbounded buffer. |
| Stream cancellation propagates | **PASS** | `service_test.go:312-343` (backend observes cancel); CLI maps to exit 130 (`cli.go:140-143`). |
| Real progress counters + guaranteed final `Done` | **PASS** | `node_service.go:105-122`, `subscription_service.go:92-109`; tests `service_test.go:243-310`. |
| Unsupported traffic/logs truthful | **PASS** | `monitor_service.go:101-141` + `capabilities`; `service_test.go:470-499`. |
| All TASK §9 commands present | **PASS** | `cli_test.go:19-36`; `sub`/`nodes`/`core`/`config` subtrees plus `completion`/`help`. |
| `--json` on read commands | **PASS** | Persistent `--json`; `writeJSON` uses protojson with `EmitUnpopulated` (`cli.go:228-235`). |
| No independent core launch / systemd hint | **PASS** | No `os/exec` in `internal/cli` or `pkg/client`; `daemonUnavailableHint` (`cli.go:216-222`); `cli_test.go:71-90`. |
| Exit codes | **PARTIAL** | 0/1/2/3/4/130 mapping exists (`cli.go:131-158`), but missing-positional Cobra arg errors exit `1`, not `2` (P2-2). |
| Bounded client deadlines | **PASS** | Dial/call timeouts (`client.go:42-60,130-138`); caller deadline wins (`client_test.go:93-125`). |
| Daemon-unavailable vs operation error distinction | **PARTIAL** | `codes.Unavailable` collision misclassifies core-down as daemon-down (P1-4). |
| Progress for long refresh/test | **PARTIAL** | Streams report progress, but the CLI caps the whole operation at 10 min (P2-1). |

## Prioritized findings

### P1-1 — Stale-socket probe/unlink/listen is a TOCTOU race; a live socket can be deleted

**Evidence:** `internal/rpc/socket.go:96-126` does `Lstat` → `DialTimeout` →
`os.Remove` with no lock and no re-validation, and `prepareSocket` then calls
`net.Listen` at `socket.go:43`. There is no `flock`/lockfile anywhere in
`internal/app`, `internal/storage` or `internal/rpc`.

Interleaving that both processes accept:

```text
A: lstat(stale) ; dial -> ECONNREFUSED
B: lstat(stale) ; dial -> ECONNREFUSED ; remove(stale) ; listen(path)   // B is now live
A: remove(path)                                                        // deletes B's LIVE socket
A: listen(path)                                                        // succeeds
```

Result: both daemons believe they own the socket; B is serving on an unlinked
inode and new clients silently reach A. This is exactly the "do not blindly
unlink a live socket" prohibition in TASK §11.

**Reproduction:** harness that mirrors the exact sequence with two goroutines
racing on a pre-created stale socket: `both-start-succeeded=667/2000` (roughly
1 in 3 attempts). The in-repo `TestServerSocketPrivacyLiveCollisionAndCleanup`
only covers the non-racing case, so it does not detect this.

**Impact:** split-brain daemons, dropped control plane, possible two cores. Low
probability per start, non-zero, and unrecoverable without manual cleanup.

**Fix direction:** hold an exclusive `flock` on a sibling lock file (e.g.
`daemon.lock`, `0600`) for the whole `prepareSocket` sequence; or bind a
`O_EXCL`-guarded lock, then `lstat`→dial→`os.SameFile`-check→unlink→listen while
holding it. Re-check `SameFile` immediately before `os.Remove`.

### P1-2 — Go's `UnixListener` unlink-on-close deletes a replacement socket; the `os.SameFile` guard never runs in time

**Evidence:** `prepareSocket` creates the listener with `net.Listen("unix", path)`
(`socket.go:43`), which sets `unlink=true` (Go `net/unixsock_posix.go:236`,
`listenUnix`). `Server.Stop` calls `grpc.GracefulStop()` (`server.go:157`),
which closes the listener (`grpc server.go:1759-1762`), and Go then executes
`syscall.Unlink(ln.path)` unconditionally (`net/unixsock_posix.go:190-195`, with
the source comment explicitly acknowledging the replacement race).
`removeOwnedSocket`'s `os.SameFile` check (`socket.go:160-175`) runs afterwards,
so it cannot prevent the deletion — it is effectively dead code on the normal
shutdown path. The same applies to the `Serve` goroutine cleanup at
`server.go:119`.

**Reproduction:** create a listener via `net.Listen("unix", p)`, remove `p`,
bind a *second* listener at `p`, close the first: the second listener's path is
deleted (`after first.Close, path exists: false`). The `os.SameFile` guard in
`removeOwnedSocket` would not have run yet.

**Impact:** `docs/reports/stage-5.md` claims "Removal after shutdown checks
`os.SameFile` so a replacement socket is never deleted." That claim is false for
the real `Stop` path, and it is the same guarantee TASK §11 requires.

**Fix direction:** in `prepareSocket`, assert
`listener.(*net.UnixListener).SetUnlinkOnClose(false)` and let
`removeOwnedSocket` (with the `SameFile` check) be the only unlinker. Add a test
that replaces the path before `Stop` and asserts the replacement survives.

### P1-3 — `sanitizeMessage` leaks scheme-prefixed credentials (`Authorization: Bearer …`)

**Evidence:** `errors.go:50` matches `(password|…|authorization|cookie|…)(\s*[=:]\s*)([^\s,;]+)`.
The third group stops at the first space, so for `Authorization: Bearer <token>`
it redacts the literal `Bearer` and leaves the token. Reproduced:

```text
Authorization: Bearer super-secret-token   -> Authorization: <redacted> super-secret-token
Proxy-Authorization: Bearer abc.def        -> Proxy-Authorization: <redacted> abc.def
Cookie: session=abc; other=def             -> Cookie: <redacted>; other=def
```

**Impact:** `sanitizeMessage` is applied to `Status.LastError`,
`CoreStatus.LastError`, `HealthResult.FailureReason`, `LogRecord.Message`,
`TestEvent.Error`, `RefreshEvent.Error`, `ConfigView.Warnings`, `ReloadResult`
warnings, panic messages and every RPC log line (`interceptors.go:66`). Any
backend error or core log line that echoes an auth header leaks the credential.
`LogRecord.Fields` and `NodeConnection.Headers` are safe because they are
redacted by key; the free-form message path is not. This contradicts the Stage 5
report's "Error and log text is scrubbed of URLs and `key=value` secrets" only
partially — URLs and `key=value` are fine, auth schemes are not.

**Fix direction:** make the value pattern also consume an optional auth scheme
(`(?i)(bearer|basic|digest|token)\s+[^\s,;]+`) or redact the rest of the line
after an auth key; add cases for `Authorization`, `Proxy-Authorization`,
`Cookie` and `Set-Cookie` to `TestSanitizeMessage`.

### P1-4 — `codes.Unavailable` is overloaded: a down core is reported as "daemon unreachable"

**Evidence:** `errors.go:128-129` maps `core.ErrUnavailable` →
`codes.Unavailable`. `pkg/client/errors.go:83-85` maps any `codes.Unavailable`
to `ErrDaemonUnavailable`. `cli/cli.go:198-200` then returns exit `3` with the
"start the daemon with systemctl" hint.

The mihomo adapter returns `core.ErrUnavailable` for a missing controller socket
(`internal/core/mihomo/api.go`, asserted by `api_test.go:104-105`), and the fake
core returns it from `Select` (`fake_test.go:144-145`). So
`curclctl core version` / `core status` / `nodes select` while the core is down
tells the user the *daemon* is not running and prints the wrong remediation.

**Impact:** wrong diagnosis and wrong exit code for a normal core-down state; a
user following the hint will restart the daemon instead of fixing the core.

**Fix direction:** distinguish transport failure from application unavailability.
Either stop mapping `core.ErrUnavailable` to `codes.Unavailable` (use
`FailedPrecondition`/`Unavailable` only for transport and add a dedicated
`ERROR_CODE_CORE_UNAVAILABLE` path), or make the client only treat
`codes.Unavailable` as `ErrDaemonUnavailable` when no `ErrorDetail` is attached.
`ErrorDetail.Code` already exists and is populated, so the client can prefer it.

### P2-1 — CLI imposes a hard 10-minute deadline on batch test/refresh

**Evidence:** `cli/cli.go:224-226` `longContext` = `context.WithTimeout(…, 10*time.Minute)`;
used by `nodes test` (`nodes.go:157`), `sub refresh` (`subscription.go:197`),
`sub add`, `connect`, `disconnect`, `reconnect`, `core restart`, `config reload`.

`internal/app/nodes.go:136-141` probes sequentially, one probe at a time, with
up to `timeout` (default 5 s) per check. A 128-node pool × 3 checks can take up
to ~32 minutes, so `curclctl nodes test --all` is cancelled mid-run at 10
minutes and reports a timeout even though it was making progress.

**Impact:** a legitimate long operation is truncated; TASK §9 requires
long-running test/refresh to report progress and errors, not to be cut off.

**Fix direction:** use the caller context (signal-driven) for streaming
operations and rely on per-RPC deadlines only for unary calls; or scale the
deadline with the reported `total` / make it configurable.

### P2-2 — Missing positional arguments exit `1` instead of `2`

**Evidence:** `cobra.ExactArgs(1)` failures (e.g. `curclctl nodes show`) are
returned from `ExecuteContext` and fall through `cli.go:157-158` to `return 1`.
`SetFlagErrorFunc` (`cli.go:108-110`) only covers flag parsing. `requireArg`
(`cli.go:251-256`) would produce code `2`, but Cobra's `Args` validator fires
first for the no-argument case.

**Impact:** scripts cannot distinguish usage errors from runtime failures, which
TASK §9 asks for via "useful exit codes".

**Fix direction:** map `cobra` argument/unknown-command errors to `ExitError{Code: 2}`
(e.g. wrap `Args` validators or detect `cobra.ShellCompRequestCmd`/arg errors in
`Execute`).

### P3-1 — `Stream.Close` is `CloseSend`, not a cancel

`pkg/client/client.go:427-429` calls `inner.CloseSend()`. For server-streaming
RPCs this does not cancel the server-side handler; cancellation depends entirely
on the context. CLI commands that return early (`logs` on write error, `tui`
exit) rely on the root signal context, so the server stream can linger until the
process exits. Documented in `api.go:12-17`, so acceptable, but a
`context.CancelFunc` per stream would be more robust.

### P3-2 — `FieldError.Redacted` is always `true`

`errors.go:88-94` sets `Redacted: true` unconditionally. The proto comment
(`common.proto:118-121`) intends it only when the rejected value was withheld.
Harmless (no value is ever sent), but the flag is semantically wrong for
non-sensitive fields.

### P3-3 — WS/XHTTP path is not redacted in node detail

`convert.go:355-357` copies `Transport.Path` verbatim into `NodeConnection`.
Some providers embed tokens in the WS/XHTTP path. `GetNode` is an explicit
detail call and path is connectivity-relevant, so this is a judgement call, but
it is the one remaining credential-shaped field not redacted. Consider a
warning or a `<redacted-path>` mode.

> Follow-up: `cf2a19f` added a centralized `node.Redacted()` /
> `node.RedactTransportPath()` policy, but the RPC serializer still uses weaker
> private copies. See `docs/reports/stage-5-rereview.md`.

### P3-4 — `Stop` blocks indefinitely without a caller deadline

`server.go:155-165` waits on `GracefulStop` or `ctx.Done()`; with
`context.Background()` it blocks until every long-lived `WatchEvents` client
disconnects. The composition root passes a 5 s timeout
(`internal/app/app.go:421-422`), so production is fine; document the requirement
or default to an internal timeout.

### P3-5 — Log field ordering is nondeterministic in CLI output

`internal/cli/monitor.go:59-65` iterates `entry.GetFields()` (a map) directly,
so `key=value` pairs print in random order. Cosmetic; sort keys for stable
output/tests.

## Observed working-tree state (not a Stage 5 defect)

- `cmd/curclctl/main.go` now imports `internal/tui` and wires
  `TUI: tui.Run`. That is the separately-owned TUI wiring; commit `720b283`
  only had the commented hook. `go build ./cmd/curclctl` succeeds in the current
  tree, so the TUI package compiles now. Not re-reviewed here.
- `internal/app` implements the `contract.*` methods and maps
  `events.ErrResyncRequired` to a resync channel (`internal/app/monitor.go:31-84`).
  Completing that composition is the Stage 4/7 owner's work; the contract is
  implementable (`contract_test.go:14-155`), so nothing in Stage 5 blocks it.
- `go build ./cmd/kurcld` fails in `internal/config`, `internal/core/mihomo`
  and `internal/storage/sqlite` (other stages' WIP). Not Stage 5.

## Summary

Stage 5 delivers a genuinely working control plane: real handlers for all six
services, a shared typed client with bounded deadlines, the full TASK §9 command
tree with `--json`, real streamed progress with guaranteed terminal `Done`,
server-side gap detection and resync, and honest `Unimplemented` for unsupported
traffic/logs. Redaction at the node boundary is solid.

Before Stage 5 is called complete, fix **P1-1** and **P1-2** (socket ownership
must be race-safe and must never delete a foreign socket), **P1-3** (auth-header
redaction) and **P1-4** (do not report a down core as an unreachable daemon).
P2-1/P2-2 are user-visible correctness issues worth fixing in the same pass.
The remaining P3 items are quality polish.
