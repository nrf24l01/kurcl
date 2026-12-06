# Stage 7 Report — Composition, Deployment, Integration, Docs

Date: 2026-12-06
Status: **REVIEW APPROVED — Stage 7 accepted at its scope.** Final code snapshot
`4cc3367645d25e793caa43251f5730cc22dd184b`.
Independent re-review (`docs/reports/stage-7-rereview.md`) records PASS for the
composition/deployment/integration/docs scope: prior P0-1 (fresh-install systemd),
P1-1 (truthful reload) and P1-2 (docs) blockers are fixed and verified; remaining
items are documented non-blocking P2/P3 residuals. The whole-project acceptance
and exact fresh gates are recorded in `docs/reports/final-verification.md` and
`docs/reports/final-architecture-review.md`; final delivery summary is
`docs/DELIVERY.md`. MVP is not claimed to satisfy every remote-interoperability
criterion (see Known limitations).

> **Executable names.** The client is **`kurctctl`** (`cmd/kurctctl`, binary
> `kurctctl`) and the daemon is **`kurcld`**. No client alias is shipped.
> Historical review artifacts may show the earlier working name; current
> `TASK.md` and the docs use `kurctctl`.

## Scope delivered (owned paths)

- `internal/app/` — composition root and thin RPC adapters. Constructs the
  neutral `internal/daemon.Service`, real SQLite storage, the subscription
  manager, the selected core adapter (via the generic `core.Registry`) and the
  frozen gRPC server. No reconciliation or selection policy lives here.
- `cmd/kurcld/` — daemon entrypoint: XDG `LoadOrCreate`, private directories,
  Mihomo factory registration by ID, signal-driven graceful shutdown.
- `deployments/systemd/kurcld.service` — rootless user unit.
- `Makefile` — `build-binaries`, `install` (PREFIX/DESTDIR/XDG_CONFIG_HOME
  aware), `uninstall`, `integration`, `test-integration`, `clean`; preserves
  `generate`/`tools`.
- `README.md` — quick start, pinned Mihomo install, config, commands, TUI,
  persistence, restart-to-apply reload, exactly-three checks, node capacity,
  traffic delta semantics, truthful limitations.
- `tests/integration/` — real daemon + gRPC + client end-to-end tests with the
  neutral fake backend, reload/lifecycle/deployment regressions, traffic deltas.
- `api/proto/kurcl/v1/common.proto` + generated `common.pb.go` — comment-only
  clarification that `TrafficSample` bytes are deltas (no wire change).

## Architecture (post-ruling)

Per the recovery ruling and `docs/reports/daemon-contract.md`, domain
reconciliation lives in `internal/daemon`. `internal/app`:

- constructs `daemon.New(...)` with the real core/store/subscription manager;
- installs itself as `daemon.ConfigController` (YAML I/O and applicability);
- implements `contract.Daemon/Nodes/Core/Monitor` by delegating + DTO conversion;
- implements `contract.Subscriptions` with the manager and calls
  `service.NotifyPoolChanged()` after membership changes;
- owns RPC socket, storage and core lifecycle, not policy.

`cmd/kurcld` is the only place outside `internal/core/mihomo` that imports the
concrete adapter. Tests register a fake factory under another ID.

## RPC contract coverage (frozen at `9b2dd47`)

All six surfaces are implemented via the daemon service, including all
`contract.Config` and `contract.Monitor` methods. Compile-time assertions guard
each interface, including `daemon.ConfigController`.

## Node capacity (default 128)

`core.max_nodes` (default 128, adapter-capped) flows to
`core.FactoryConfig.MaxNodes` and `daemon.Config.MaxNodes`. The daemon excludes
incompatible and over-capacity nodes deterministically by node ID with an
actionable `excluded: …` warning. Excess nodes remain stored and visible; the
pool never fails on capacity and excluded nodes become eligible again when the
pool shrinks.

## Configuration reload (P1-1 fixed)

The running daemon's policy is fixed at construction. `config reload` is a safe
validation step and never reports a change as applied when it was not:

- Parses/validates the candidate (on-disk when empty) and checks `core.type`
  against the registry **before** any write.
- Rejects an unknown backend with `applied=false` and a warning; nothing is
  written (cannot brick the next start).
- An unchanged candidate returns `applied=false` + "unchanged" and triggers no
  membership signal or core reload.
- A changed candidate returns `applied=false`, `RestartRequired=[…]` and
  `MembershipChanged=false`; the on-disk file is left untouched and the runtime is
  unchanged.
- `GetConfig` returns the **active** configuration plus a warning when the
  on-disk file differs.

The RPC adapter folds `RestartRequired` into the frozen `contract.ReloadResult`
warnings (`restart required: …`) so the CLI displays it without a contract
change. To apply a change: edit the file and restart the unit.

## systemd / install (P0-1 fixed)

`deployments/systemd/kurcld.service`: rootless, `ExecStart=%h/.local/bin/kurcld`,
`Restart=on-failure`, `RuntimeDirectory=kurcl` `0700`, `UMask=0077`,
`KillMode=control-group`, `TimeoutStopSec=15s`, `NoNewPrivileges`,
`PrivateTmp`, `RestrictSUIDSGID`, and **`ProtectSystem=full`** (not `strict`).
`ProtectHome` is not enabled. This leaves the user's home and writable mounts
usable so the daemon creates its XDG config/data/state directories on a fresh
install. Custom XDG locations on writable mounts work; read-only external
locations need a drop-in `ReadWritePaths`, documented in the unit/README.

`make install` builds both binaries, installs to `$(BINDIR)`, and generates the
unit with `ExecStart=$(BINDIR)/kurcld`. `DESTDIR` is honored;
`UNIT_DIR` defaults to `$(XDG_CONFIG_HOME)/systemd/user`. No download or
execution of unverified binaries occurs.

## Lifecycle (P2 fixed)

- `Start` acquires the RPC Unix socket **before** starting the daemon service,
  so a duplicate daemon fails at socket ownership and never briefly starts a
  second core.
- `Stop` uses one bounded deadline (13s default, below the unit's 15s
  `TimeoutStopSec`): drain RPC (4s), stop the daemon service (core stop budget
  6s), then close storage. The database is never closed before the daemon
  service has stopped/reaped children.
- `ensurePrivateDir` rejects symlinks and foreign-owned directories and
  enforces `0700`.
- Reload/status never run without a started service in production paths.

## Traffic semantics

`core.TrafficSample.UpBytes/DownBytes` are byte **deltas since the previous
sample**, not cumulative totals. The daemon and app adapters pass them through
unchanged; the TUI derives a rate from the delta over elapsed time.
`api/proto/kurcl/v1/common.proto` now documents this on `TrafficSample`, and
`tests/integration/traffic_test.go` proves two deltas (100/200 then 50/120)
arrive unchanged through the real daemon + gRPC + client.

## Tests added/updated

- `tests/integration/composition_test.go` — auto-connect, merge without
  preemption, sticky selection, persisted disconnect/restart, capacity
  exclusion (polled), missing core control-plane, all-unhealthy fail-closed,
  bounded shutdown.
- `tests/integration/reload_test.go` — no-op reload (no core reload), unknown
  backend (not persisted), restart-required socks5 (runtime unchanged, file not
  written), on-disk drift (active config + warning, file preserved),
  logging-only (no core reload), missing file rejection.
- `tests/integration/lifecycle_test.go` — fresh-install directory/DB/socket
  permissions; duplicate startup does not start a second core.
- `tests/integration/traffic_test.go` — end-to-end delta preservation.
- `tests/integration/deploy_test.go` — unit sandbox directives (no
  `ProtectHome=read-only`, no `ProtectSystem=strict`, fresh-home-safe
  `ProtectSystem=full`, no ignored `ReadWritePaths`), actual `make install` for
  explicit and default PREFIX with permissions/ExecStart, README truth checks,
  and an opt-in `systemd-run --user` fresh-home startup test
  (`KURCL_SYSTEMD_TEST=1`, `KURCLD_BINARY=…`).
- `internal/app/app_test.go` — config mapping, DTO conversion/copy semantics,
  restart-required reasons, reload-result folding, redaction, on-disk drift
  warning, private-directory creation and symlink rejection.

## Verification (scoped at remediation, final gates referenced)

Environment: Go 1.27.4; module `go 1.26.0`. A short `TMPDIR` under
`/tmp/opencode` avoids the Unix-socket path limit. `GOTMPDIR` is not set because
it leaks into test temp paths.

Scoped gates at the Stage 7 remediation commit (`7ce5f5c`/`d2f0e8a`/`9affc31`):

```text
$ go build ./...                                             exit 0
$ go vet ./...                                               exit 0
$ go build ./cmd/kurcld ./cmd/kurctctl                       exit 0
$ go test -count=1 ./internal/app ./tests/integration         ok
$ go test -race -count=1 ./internal/app ./tests/integration   ok
$ make install DESTDIR=… PREFIX=/opt/kurcl                   binaries 0755, unit 0644,
                                                              ExecStart=/opt/kurcl/bin/kurcld,
                                                              binaries kurcld + kurctctl
$ make install DESTDIR=…                                     ExecStart=~/.local/bin/kurcld
```

Final whole-project gates on code snapshot `4cc3367` are recorded in
`docs/reports/final-verification.md` §0 and `docs/DELIVERY.md`: build, full test,
vet, race, `go mod verify`, proto regeneration (13 files byte-identical),
`make build-binaries`, `make install`, pinned Mihomo v1.19.34 integration and the
real-PTY CLI+TUI smoke (`docs/reports/pty-smoke.md`, 65/65, dated evidence).

Manual fresh-home smoke (real binary, empty HOME, missing Mihomo):

```text
created: ~/.config/kurcl/config.yaml (0600), ~/.local/share/kurcl/state.db (0600),
         ~/.local/state/kurcl, $XDG_RUNTIME_DIR/kurcl/daemon.sock (0600)
status: DAEMON_STATE_NO_AVAILABLE_NODES (RPC available without a core)
kurctctl version: prints the injected version/commit/date
config reload (unchanged): applied=false, "configuration is unchanged"
on-disk port change: applied=false, "restart required: socks5 listener", file preserved,
                     config show reports active port 1080 + drift warning
SIGTERM: exited cleanly, socket removed, core (if started) reaped
```

## Known limitations

- Real remote VLESS XHTTP / Hysteria2 interoperability remains unverified (no
  credentials). Local Mihomo VLESS + Shadowsocks integration is opt-in via
  `MIHOMO_BINARY`.
- UDP ASSOCIATE unsupported; runtime pool default 128 (`core.max_nodes`).
- Configuration changes require a daemon restart; live reload is intentionally
  rejected (`applied=false`, restart-required) rather than half-applied.
- Core controller files live under `$XDG_RUNTIME_DIR/kurcl/core/` (controller
  socket `core/core.sock`), owned by the Mihomo adapter; `config.Paths.CoreSocket`
  is not used to relocate them.

## Commit

Stage 7 commit contains only owned paths: `internal/app/**`, `cmd/kurcld/**`,
`deployments/**`, `Makefile`, `README.md`, `tests/integration/**`,
`docs/reports/stage-7.md`, and the comment-only `api/proto/kurcl/v1/common.proto`
plus regenerated `api/gen/kurcl/v1/common.pb.go`. Other workers' files are not
included.