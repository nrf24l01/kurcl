# Stage 7 Review — Composition, Deployment, Integration, Docs

Date: 2026-12-06
Commit reviewed: `a410c0e` (`feat(stage7): composition root, deployment and integration tests`)
Scope: `internal/app/**`, `cmd/kurcld/**`, `deployments/**`, `Makefile`,
`README.md`, `tests/integration/**`, `docs/reports/stage-7.md`, and the Stage 7
ledger row.
Method: full read of `TASK.md`, `docs/reports/stage-7.md`, `docs/reports/daemon-contract.md`,
`docs/reports/stage-4-review.md`, the commit diff, and every Stage 7-owned file.
Targeted reproductions were run against an isolated `git archive` of `a410c0e`
(no implementation files were modified). The live working tree is mid-WIP for
other stages and does not currently build; that is not counted against Stage 7.

## Verdict

- **Spec compliance: FAIL.** The composition root is genuinely thin and the
  backend-neutral path is real, but the shipped systemd unit cannot start on a
  fresh install, and `config reload` reports `applied=true` for changes it never
  applies (including persisting an unknown backend that prevents the next daemon
  start). Both are release blockers for TASK §4.3, §12, §13 and §16.
- **Code quality: PASS with defects.** `internal/app` owns wiring, DTO
  conversion and lifecycle only; it does not import Mihomo, render core config or
  select nodes. Boundaries are enforced by `internal/archtest` and
  `internal/boundarytest`. The defects are lifecycle/deployment edges, a
  misleading reload contract, and shallow deployment tests.
- **Stage 7 status: not accepted.** Fix P0-1 and P1-1/P1-2, add regression tests,
  and re-run the global gates.

## Compliance matrix

| Area | Result | Evidence |
|---|---|---|
| App is thin wiring; no domain policy or Mihomo import | **PASS** | `internal/app` imports only neutral packages; only `cmd/kurcld/main.go:27` imports `internal/core/mihomo`; boundary tests enforce it. |
| Fake backend replaceable through the real daemon/RPC | **PASS** | `tests/integration/composition_test.go` registers `internal/core/fake` and drives the real `app.Runtime`, gRPC server and `pkg/client`. |
| Real subscriptions/autoconnect/sticky/persisted disconnect | **PASS** | Composition tests cover first-sub auto-connect, merge without preemption, sticky active node, persisted disconnect and reconnect after restart. |
| `config reload` validates/applies or rolls back | **FAIL** | `internal/app/config.go:42-74` writes and reports applied but never applies runtime policy; unknown core IDs are persisted (P1-1). |
| `core.max_nodes` consistency and visible exclusions | **PASS** | `internal/app/convert.go:18-37`, `internal/daemon/reconcile.go:280-311`; capacity test checks retained nodes and warning. |
| Incompatible nodes visible, not silently forgotten | **PASS** | `internal/daemon/status.go:213-230` exposes `Supports` reasons; nodes remain stored. |
| Latency fairness/overflow policy | **PASS at composition** | No policy duplicated in `internal/app`; delegated to `internal/selector`/`healthcheck` (their own reviews own the details). |
| Traffic bytes vs rates / proto/TUI contract | **PASS at composition** | `core.TrafficSample` counters pass through `internal/app/convert.go` and `internal/rpc/convert.go:565`; TUI derives rates. Daemon ignores the requested interval (cross-stage P2). |
| Core log pump integration | **FAIL (Stage 4-owned)** | `internal/daemon` pumps `WatchLifecycle` but not `core.WatchLogs`; `WatchLogs` only streams daemon-generated events while `MonitorCapabilities` advertises core log support. Not re-counted as a Stage 7 defect. |
| Signal shutdown, core stop, RPC close, DB close, socket cleanup | **PARTIAL** | Integration verifies core stopped/socket removed/idempotent Stop; `Run` uses an unbounded `context.Background()` and internal timeouts can exceed the unit's `TimeoutStopSec` (P2-2). |
| Install PREFIX/DESTDIR/ExecStart/perms, rootless | **PASS for files** | `make install` produced 0755 binaries, 0644 unit, correct `ExecStart` for default and `/opt/kurcl`; no downloads. |
| Unit security/KillMode/XDG paths | **FAIL** | `ProtectHome=read-only` + missing `ReadWritePaths` targets make a fresh start fail (P0-1). |
| Tests have no fake data in production | **PASS** | No `fake`, `mock`, demo URIs or random traffic in `internal/app`/`cmd/kurcld`; fake is test-only. |
| Docs are truthful | **FAIL** | README claims listener changes are applied by reload; implementation only warns. Stage-7 report also overstates the global-gate blocker (P2-7). |

## Blockers

### P0-1 — The shipped unit cannot start on a fresh install: XDG dirs are read-only and are never created

**Where**

- `deployments/systemd/kurcld.service:24-27`
  (`ProtectHome=read-only`; `ReadWritePaths=-%h/.config/kurcl -%h/.local/share/kurcl -%h/.local/state/kurcl %t/kurcl`)
- `internal/app/app.go:106-110` (creates `DataDir`, `StateDir`, `RuntimeDir`)
- `cmd/kurcld/main.go:104-110` (creates the config directory, then `LoadOrCreate`)
- `Makefile:75-84` (install creates only `$(BINDIR)` and `$(UNIT_DIR)`; none of
  the three XDG `kurcl` directories)

**What happens**

`ReadWritePaths` entries prefixed with `-` are *ignored when the path does not
exist*; systemd does not create them. On a fresh account
`~/.config/kurcl`, `~/.local/share/kurcl` and `~/.local/state/kurcl` do not
exist. `ProtectHome=read-only` makes the parents read-only. The daemon then
fails on its first filesystem write:

```text
$ systemd-run --user --wait --collect --pipe \
    -p ProtectHome=read-only -p ProtectSystem=strict \
    -p 'ReadWritePaths=-/home/<user>/.config/kurcl-review-probe' \
    -p 'ReadWritePaths=-/home/<user>/.local/share/kurcl-review-probe' \
    -p 'ReadWritePaths=-/home/<user>/.local/state/kurcl-review-probe' \
    /tmp/.../kurcld --config /home/<user>/.config/kurcl-review-probe/config.yaml \
                    --socket /tmp/.../kurcl-review.sock
error: create config directory: mkdir /home/<user>/.config/kurcl-review-probe: read-only file system
Main processes terminated with: code=exited, status=1/FAILURE
```

This reproduces the real binary under the same sandbox directives as the unit.
The `RuntimeDirectory=kurcl` path (`%t/kurcl`) is created, so only the home XDG
paths fail.

**Impact**

The documented workflow `make install` → `systemctl --user enable --now
kurcld.service` fails on a clean install and enters a restart loop. Config,
database and runtime state are never created. This contradicts TASK §13
("installable", rootless user unit) and §12 (XDG paths), and makes the README
first-run instructions wrong.

**Fix direction**

Create the XDG directories inside the sandbox lifecycle, not only after it:

- add `ConfigurationDirectory=kurcl` and `StateDirectory=kurcl` so systemd
  creates and makes `~/.config/kurcl` and `~/.local/state/kurcl` writable before
  `ProtectHome` applies; and
- make the data parent writable (`ReadWritePaths=%h/.local/share`) or create
  `~/.local/share/kurcl` with `ExecStartPre=+mkdir -p ...` / install-time
  creation before the main process runs.

Add a regression test that runs the actual unit/binary under a fresh temporary
home and asserts the daemon creates its config/DB and answers RPC. The current
`tests/integration/deploy_test.go:23-46` only greps strings and cannot catch
this.

### P1-1 — `config reload` reports `applied=true` for changes it does not apply, and can persist an unknown backend that bricks restart

**Where**

- `internal/app/config.go:42-74` (parse/write, update `cfgNow`, return
  `Applied: true` at `:73`)
- `internal/app/config.go:76-99` (warnings only; no apply/rollback)
- `internal/daemon/config_ops.go:42-56` (signals membership when `Applied`)
- `internal/daemon/reconcile.go:389-442` (`handleMembershipChanged` →
  `ensureCore` → `core.Reload`)

**What happens**

`Reload` validates and atomically writes the file, then unconditionally updates
`cfgNow` and returns `Applied: true`. It never reconstructs the core, selector,
health checker, subscription manager, listener or logger. Consequently:

- `config show` reports the new file values while status/core/selection keep
  using the old ones;
- `Applied: true` is printed by `curclctl config reload` even though every
  live-behavior change is only a warning;
- `config.Validate` accepts any non-empty `core.type`, so an unknown backend is
  written and reported as applied; the next `app.New` fails with `unknown
  backend` and the unit cannot start;
- `daemon.ReloadConfig` signals membership for any applied reload, so even a
  no-op or logging-only reload triggers `ensureCore` and a real `core.Reload`
  with the old policy.

**Reproduction (temporary test in the isolated archive)**

```text
applied=true warnings="core.type/core.binary/core.max_nodes changes require a daemon restart;
socks5 listener changes require a daemon restart; healthcheck changes require a daemon restart"
status.socks="127.0.0.1:1080"       # runtime still old
GetConfig YAML contains "port: 2080" # view shows new
```

Unknown backend:

```text
applied=true warnings="core.type/core.binary/core.max_nodes changes require a daemon restart"
restart err=app: open core "does-not-exist": Registry.Open: unsupported: unknown backend does-not-exist
```

**Impact**

Violates TASK §4.3 ("validate configs before applying … preserve the last working
config and roll back on failure") and §12 ("validate and preserve working
runtime"). The operator is told the change applied; an unknown backend can make
the service permanently unable to start until the file is edited manually; and a
file-only reload can disrupt a healthy proxy through an unnecessary core reload.

**Fix direction**

- Validate the backend ID against the registry (and any other composition-owned
  applicability) before writing.
- Either apply the changes that are safe to apply and report the rest as not
  applied, or return `Applied: false`/a typed `restart_required` result for
  changes that cannot be applied; do not report `applied=true` while the
  runtime is unchanged.
- Do not signal membership when no membership changed; avoid the spurious core
  reload.
- Add tests for: valid listener/health/selector reload, unknown backend, no-op
  reload, and rollback/unchanged runtime on failure.

### P1-2 — README describes reload behavior that does not exist, and overstates shutdown ordering

**Where**

- `README.md:220-229` ("Listener changes are applied through a serialized core
  reload", "applies safe changes")
- `README.md:298-301` (claims the unit "then closes RPC and the database")
- `internal/app/config.go:42-74`, `internal/app/app.go:251-281`
- `docs/reports/stage-7.md:161-163` (correctly admits the policy config is fixed
  at construction, contradicting README)

**What happens**

The code never applies listener/health/selector/core changes on reload; it only
writes the file and warns. Conversely, a reload *does* trigger a membership
reconcile and `core.Reload` with the old policy. The shutdown order is RPC
first, then core/service, then DB (`app.go:259-278`), not the README order.

**Impact**

Operators may believe a port/listener change is live when it is not, and may be
surprised by session disruption on an unrelated reload. TASK §13/§16 require
truthful installation and behavior documentation.

**Fix direction**

After fixing P1-1, make README match the implemented semantics. If full apply is
out of scope, state plainly that reload is file-only and every runtime policy
change requires a daemon restart; remove the "applied through a serialized core
reload" claim. Align the shutdown-order sentence with the actual order.

## P2 / quality findings

1. **Core runtime directory/socket is not wired from `config.Paths`.**
   `internal/app/app.go:128-132` passes only binary/logger/max-nodes to the
   factory; `internal/core/mihomo/config.go:143-148` uses
   `DefaultRuntimeDir()` from the environment, and `config.Paths.CoreSocket`
   (`internal/config/paths.go:17,67`) is dead. Actual core files are
   `$XDG_RUNTIME_DIR/kurcl/core/...`, not the documented
   `$XDG_RUNTIME_DIR/kurcl/core.sock`; custom runtime paths cannot be honored.
   Pass a neutral runtime directory through `core.FactoryConfig` or have the
   composition root construct the adapter with `Paths.RuntimeDir`.
2. **Shutdown is not bounded end-to-end.** `Runtime.Run` calls
   `Stop(context.Background())` (`internal/app/app.go:240-246`), so
   `service.Stop`'s wait has no deadline; RPC stop is 5s plus core stop up to
   15s (`app.go:259-270`), while the unit sets `TimeoutStopSec=15s`
   (`kurcld.service:21`). A stuck core or round can be SIGKILLed before DB
   close. Use one deadline below `TimeoutStopSec`, or raise the unit timeout and
   make `Runtime.Stop` honor the caller deadline.
3. **Core starts before RPC socket ownership.** `Runtime.Start` starts the
   service/core first (`app.go:220-223`) and only then acquires the daemon
   socket (`:224`). If another live daemon owns the socket, a second core may
   briefly start (and fail to bind 1080) before being stopped. Acquire the RPC
   socket/ownership first, or make the RPC bind failure path cheaper.
4. **`ensurePrivateDir` is weaker than the config/RPC equivalents.**
   `internal/app/app.go:290-301` does `MkdirAll` + `Chmod` without ownership or
   symlink checks, unlike `internal/config/load.go:205+` and
   `internal/rpc/socket.go:162+`. It can chmod a symlink target. Reuse the
   stricter helper or add `Lstat`/owner checks.
5. **XDG/package install gaps.** `Makefile:12` hardcodes
   `$(HOME)/.config/systemd/user` and ignores `XDG_CONFIG_HOME`; the unit
   hardcodes default XDG paths, so custom `XDG_CONFIG_HOME`/`XDG_DATA_HOME`/
   `XDG_STATE_HOME` under `$HOME` are not writable under the sandbox.
   `make install DESTDIR=...` places the unit under
   `$DESTDIR$(HOME)/.config/systemd/user`, not under `PREFIX`/`/usr/lib/systemd/user`,
   which is awkward for packaging. Document or parameterize these paths.
6. **Deployment tests are contract-string tests only.**
   `tests/integration/deploy_test.go:23-46` does not check `ProtectHome`,
   `ReadWritePaths`, `ConfigurationDirectory`/`StateDirectory`,
   `TimeoutStopSec`, `PrivateTmp`, `ProtectSystem` or `RestrictSUIDSGID`; it does
   not run `make install`, verify permissions, or start the unit. That is why
   P0-1 passed. Add at least a fresh-home systemd-run test and an actual
   `make install` assertion.
7. **Stage-7 report's global-gate status is stale/inaccurate at the commit.**
   `docs/reports/stage-7.md:155-156` says global `go test ./...` remains gated on
   two untracked repro tests. In an isolated checkout of `a410c0e`, both global
   suites pass (see evidence). The current live tree is mid-WIP for other
   workers, so this is a report-accuracy issue, not a Stage 7 code failure.
8. **Reload warning for subscription settings is false.**
   `internal/app/config.go:90-92` says subscription fetch/refresh changes "take
   effect for new operations", but the `subscription.Manager` is constructed once
   with fixed options (`app.go:148-158`); new operations still use the old
   fetcher/timeouts. Reword or reconstruct the manager.
9. **Idempotency/concurrency edges.** `Runtime.Start` (`app.go:217-236`) and
   `Runtime.Stop` (`:251-281`) return a fresh local error on a second call, so a
   second `Start` after a failed first start returns nil; `Stop` can race a
   concurrent `Start` and leave a started RPC server unstopped. Production calls
   them sequentially, but the exported API is unsafe.
10. **Small dead/unused surface.** `Runtime.cfg`, `Runtime.ver` and
    `Runtime.stopped` (`internal/app/app.go:56,59,74`) are never read;
    `WriteSampleConfig` (`internal/app/config.go:102-110`) is unused;
    `config.Paths.CoreSocket` is dead. Remove or use them.
11. **Config directory is not ensured by `app.New`.** `internal/app/app.go:106-110`
    ensures data/state/runtime but not the config parent; only `cmd/kurcld` does
    (`main.go:104-106`). Library/test callers can get a reload failure. Minor.
12. **RPC-failure path does not close the store.** `Runtime.Start` (`app.go:224-229`)
    stops the service but leaves an owned SQLite store open; the process exits
    shortly after, but a caller reusing `Runtime` would leak it. Minor.
13. **RPC-then-DB shutdown race.** `Runtime.Stop` force-stops gRPC with a 5s
    deadline and then closes the store (`app.go:259-278`); a handler that has not
    returned after `grpc.Stop` could still touch the store. Ensure handlers are
    drained or close the store after a short grace period. Minor.

## Cross-stage blockers (not re-counted here)

These are owned by the Stage 4 daemon/events worker and are already documented in
`docs/reports/stage-4-review.md`; Stage 7 should not be accepted while they
remain, but they are not duplicated as Stage 7 findings:

- retry timer cancels its own round (P0-1);
- selection deadline classified as `CORE_ERROR`/core stop (P0-2);
- `Connect`/`Disconnect`/`Reconnect` desired-state mutation not serialized
  (P0-3);
- invalid manual reconnect wedges `CONNECTING` (P1-1);
- snapshot/cursor inconsistency, replay disconnect, reload fail-closed gap
  (P1-2..P1-4);
- core logs are never pumped into the daemon event hub; `WatchLogs` only shows
  daemon-generated logs while `MonitorCapabilities` advertises core log support;
- `WatchTraffic` ignores the requested interval.

The live tree is currently being edited for some of these
(`setDesired`, `coreLogLoop` symbols are in flux), so re-run the global gates
after that work lands.

## Test assessment

Good coverage:

- `tests/integration/composition_test.go` drives the real daemon, gRPC server
  and shared client with the neutral fake: first-sub auto-connect, second-source
  merge without preemption, sticky selection, persisted disconnect across
  restart, capacity overflow, missing core, all-unhealthy fail-closed, config
  redaction, invalid reload, bounded shutdown/socket cleanup.
- `internal/app/app_test.go` covers config mapping, ping-target dedup, DTO copy
  semantics, restart warnings and redaction.
- `internal/archtest`/`internal/boundarytest` enforce the adapter boundary.

Gaps that matter for this stage:

- no test that a *valid* reload applies or is rejected with a clear
  `restart_required` result; no unknown-backend reload test;
- no composition-level test that the daemon auto-reconnects after restart when
  desired state is connected (only explicit connect after a persisted
  disconnect); Stage 4 may cover this at the service layer;
- no composition-level multi-client test (two clients, one stream canceled);
- no test that the unit actually starts from a fresh XDG home (P0-1);
- no test of actual `make install` permissions/`ExecStart`/`DESTDIR` behavior;
- no test of core-log pump integration or traffic interval;
- `TestCompositionAutoConnectMergeStickyDisconnectRestart` uses a fixed
  `time.Sleep(300ms)` after the second add; it can pass before reconciliation
  has processed the merge (the snapshot reads the store, not the reconciled
  runtime). Prefer waiting for the `nodes_changed`/status event or a bounded
  condition.
- `deploy_test.go` checks README strings, not README truth; it does not detect
  the reload contradiction.

## Verification evidence

Reviewed commit in an isolated archive (`git archive a410c0e`), with a short
`TMPDIR`:

```text
$ go build ./...                                      exit 0
$ go vet ./internal/app ./cmd/kurcld ./tests/integration/...  exit 0
$ go test -count=1 ./internal/app ./tests/integration/        ok
$ go test -race -count=1 ./internal/app ./tests/integration/  ok
$ go test -count=1 ./...                                     all packages ok
$ go test -race -count=1 ./...                               all packages ok
```

Install:

```text
$ make install DESTDIR=/tmp/.../inst PREFIX=/opt/kurcl
  binaries 0755, unit 0644
  ExecStart=/opt/kurcl/bin/kurcld

$ make install DESTDIR=/tmp/.../inst2
  ExecStart=/home/<user>/.local/bin/kurcld
```

Systemd first-run reproduction (real binary, missing XDG dirs):

```text
error: create config directory: mkdir /home/<user>/.config/kurcl-review-probe: read-only file system
Main processes terminated with: code=exited, status=1/FAILURE
```

Reload reproduction (temporary test in the isolated archive):

```text
applied=true warnings="... socks5 listener changes require a daemon restart ..."
status.socks="127.0.0.1:1080"
GetConfig YAML contains "port: 2080"

applied=true warnings="... core ... restart"
restart err=app: open core "does-not-exist": ... unknown backend does-not-exist
```

Live working-tree caveat: the current checkout is mid-WIP for other stages and
`go build ./...` currently fails in `internal/daemon`/`internal/subscription`
(`s.setDesired`, `s.coreLogLoop`, parser edits). That is not a Stage 7-owned
change; the Stage 7 paths are unchanged from `a410c0e`.

## Recommendation

1. Fix P0-1 and add a fresh-home systemd startup test.
2. Fix P1-1/P1-2: make reload apply-or-reject, validate the backend ID before
   writing, avoid spurious membership signals, and correct the README.
3. Address the P2 lifecycle/path/test gaps, especially actual install and
   shutdown-bound tests.
4. Re-run `go build ./...`, `go vet ./...`, `go test ./...` and
   `go test -race ./...` after the concurrent daemon/parser work lands, then
   re-review Stage 7 against that tree.
