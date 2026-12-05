# Stage 7 Report — Composition, Deployment, Integration, Docs

Date: 2026-12-06
Status: **Stage 7 composition/deploy implemented; scoped gates green.** The
repository now builds, vets and tests cleanly except for two committed-repro
tests owned by the Stage 4 daemon/events worker (`zz_repro_test.go`). The Kurcl
MVP is **not** accepted until those and the final global gates pass.

## Scope delivered (owned paths)

- `internal/app/` — composition root and thin RPC adapters. It constructs the
  neutral `internal/daemon.Service`, real SQLite storage, the subscription
  manager, the selected core adapter (via the generic `core.Registry`) and the
  frozen gRPC server. It owns no reconciliation or selection policy.
- `cmd/kurcld/` — real daemon entrypoint: XDG `LoadOrCreate`, private
  directories, Mihomo factory registration by ID, signal-driven graceful
  shutdown.
- `deployments/systemd/kurcld.service` — rootless user unit.
- `Makefile` — `build-binaries`, `install` (PREFIX/DESTDIR aware), `uninstall`,
  `integration`, `test-integration`, `clean`; preserves `generate`/`tools`.
- `README.md` — quick start, pinned Mihomo install, config, commands, TUI,
  persistence semantics, fail-closed reload, exactly-three checks, node
  capacity, truthful limitations.
- `tests/integration/` — end-to-end composition tests over the real daemon +
  gRPC + shared client with the neutral fake backend, plus deployment/README
  contract tests.

## Architecture (post-ruling)

Per the recovery ruling and `docs/reports/daemon-contract.md`, domain
reconciliation lives in `internal/daemon`. `internal/app` was refactored to:

- construct `daemon.New(daemon.Config, daemon.Deps)` with the real core, store,
  subscription manager and logger;
- install itself as the `daemon.ConfigController` (config file I/O is a
  composition concern);
- implement `contract.Daemon/Nodes/Core/Monitor` by delegating to the service
  and converting neutral DTOs;
- implement `contract.Subscriptions` with the `subscription.Manager` and call
  `service.NotifyPoolChanged()` after any membership change;
- own RPC socket, storage and core lifecycle (start/stop/close), not policy.

`cmd/kurcld` is the only place outside `internal/core/mihomo` that imports the
concrete adapter. It registers `mihomo.Factory{}` in a fresh `core.Registry`;
tests register a fake factory under another ID, proving backend replaceability.

## RPC contract coverage (frozen at `9b2dd47`)

All six surfaces are implemented with real behavior via the daemon service:

- `contract.Daemon`: Status, Snapshot, Connect, Disconnect, Reconnect.
- `contract.Nodes`: List, Get, Add, Select, Enable, Disable, Test (real progress,
  final Done).
- `contract.Subscriptions`: List, Add (persist + immediate refresh), Remove,
  Enable, Disable, Refresh (real counters, sanitized errors).
- `contract.Core`: GetCoreStatus, GetCoreVersion, GetCoreCapabilities,
  RestartCore (with/without restore).
- `contract.Config`: GetConfig (redacted), ReloadConfig (validate + atomic
  write; restart-required warnings).
- `contract.Monitor`: MonitorCapabilities, WatchEvents (replay/resync),
  WatchLogs (bounded, filtered), WatchTraffic (real core samples).

Compile-time assertions guard every interface, including `daemon.ConfigController`.

## Node capacity (default 128)

`core.max_nodes` (default 128, adapter-capped) is passed to
`core.FactoryConfig.MaxNodes` and to `daemon.Config.MaxNodes`. The daemon's
`filterSupported` partitions the pool: incompatible nodes and nodes beyond
`min(config, capabilities.MaxNodes)` are excluded deterministically by node ID
with an actionable `excluded: core node capacity reached (N nodes)` warning.
Excess nodes remain stored and visible (`nodes list --all`); the whole pool
never fails on capacity, and excluded nodes become eligible again when the pool
shrinks.

## systemd / install

Rootless user unit: `ExecStart=%h/.local/bin/kurcld`, `Restart=on-failure`,
`RuntimeDirectory=kurcl` `0700`, `UMask=0077`, `KillMode=control-group`,
`TimeoutStopSec=15s`, `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=strict`,
`ProtectHome=read-only`, `RestrictSUIDSGID`, `ReadWritePaths` limited to XDG dirs
+ runtime. `make install` builds both binaries, installs to `$(BINDIR)`
(default `$(HOME)/.local/bin`) and generates the unit with
`ExecStart=$(BINDIR)/kurcld`. `DESTDIR` is honored. No download or execution of
unverified binaries occurs.

## Tests

- `tests/integration/composition_test.go` (real daemon + gRPC + client, fake core):
  - Auto-connect on the first subscription; second merges without preempting the
    healthy active node; disconnect fails closed and persists across restart;
    connect works after restart.
  - Capacity overflow still connects; excess node retained and warned.
  - Missing core keeps the control plane answering (`CORE_ERROR`).
  - All-unhealthy pool → `NO_AVAILABLE_NODES`, no selection, fail-closed reject.
  - Config redaction and invalid-reload rejection.
  - Bounded shutdown: core stopped, socket removed, dial fails, idempotent Stop.
- `tests/integration/deploy_test.go`: systemd hardening/rootless contract,
  Makefile install/DESTDIR/ExecStart consistency, README truthful limitations.
- `internal/app/app_test.go`: config mapping, ping-target dedup, DTO conversion
  (incl. copy semantics), restart warnings, config redaction.

## Verification (scoped, exact)

Environment: Go 1.27.4; module directive `go 1.26.0`. `TMPDIR` was set to a
short path because the default `/tmp` tmpfs was full and long temp paths exceed
the Unix socket limit. `GOTMPDIR` was **not** used (it leaks into test temp
paths).

```text
$ go build ./...
exit 0

$ go vet ./...
exit 0 (no output)

$ go build ./cmd/kurcld ./cmd/curclctl
exit 0

$ TMPDIR=/tmp/kt go test -count=1 -timeout 60s ./internal/app/
ok  github.com/Technik12345/kurcl/internal/app

$ TMPDIR=/tmp/kt go test -count=1 -timeout 240s ./tests/integration/
ok  github.com/Technik12345/kurcl/tests/integration

$ TMPDIR=/tmp/kt go test -race -count=1 -timeout 300s ./internal/app/ ./tests/integration/
ok  github.com/Technik12345/kurcl/internal/app
ok  github.com/Technik12345/kurcl/tests/integration

$ make build-binaries        # produced kurcld and curclctl
$ make install DESTDIR=/tmp/kt/inst PREFIX=/opt/kurcl
# installed both binaries; generated unit ExecStart=/opt/kurcl/bin/kurcld
$ make install DESTDIR=/tmp/kt/inst2
# default prefix: ExecStart=/home/<user>/.local/bin/kurcld
```

Runtime smoke test with the real binary and a missing Mihomo path:

```text
$ XDG_*=<tmp> ./kurcld &
$ ./curclctl status --json        # DAEMON_STATE_NO_AVAILABLE_NODES, RPC OK
$ ./curclctl nodes add 'vless://…'
$ ./curclctl status --json        # DAEMON_STATE_CORE_ERROR, RPC still OK
$ kill -TERM <pid>                # exited in ~200ms, socket removed
```

Full `go test ./...` now passes all packages except two untracked repro tests
owned by the Stage 4 daemon/events worker:
`internal/daemon/zz_repro_test.go` and `internal/events/zz_repro_test.go`.
These are that worker's WIP regression repros, not Stage 7 files; they are
reported here and not modified.

## Known limitations / pending

- Global `go test ./...` / `go test -race ./...` remain gated on the Stage 4
  repro tests above. This stage's packages and the two binaries are green.
- Real remote VLESS XHTTP / Hysteria2 interoperability remains unverified (no
  credentials). Local Mihomo VLESS + Shadowsocks integration is opt-in via
  `MIHOMO_BINARY`.
- UDP ASSOCIATE unsupported; runtime pool default 128 (`core.max_nodes`).
- `config reload` applies file changes but the daemon policy config is fixed at
  construction, so core/selector/health/listener/logging changes are reported as
  restart-required warnings rather than half-applied.

## Commit

Stage 7 commit contains only owned paths: `internal/app/**`, `cmd/kurcld/**`,
`deployments/**`, `Makefile`, `README.md`, `tests/integration/**`,
`docs/reports/stage-7.md`, and the Stage 7 ledger row. Other workers' files are
not included.
