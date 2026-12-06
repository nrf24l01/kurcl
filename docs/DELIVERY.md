# Kurcl — Delivery

Date: 2026-12-06
Final code snapshot: `4cc3367645d25e793caa43251f5730cc22dd184b`
(`fix(stage4): R-7b shared fail-closed primitive; empty pool never NO_AVAILABLE
while routing`).
Deliverables: `kurcld` (daemon) and `kurctctl` (CLI + Bubble Tea TUI), a
systemd user unit, install target and documentation.

This is a working, locally tested Linux-first SOCKS5 proxy client. It is **not**
a claim that every remote protocol interoperability criterion is verified; see
[Limitations](#limitations).

## Implemented features

- **Two Go executables.** `kurcld` is a single long-lived user daemon (control
  plane, not a traffic forwarder). `kurctctl` is the Cobra CLI and the Bubble
  Tea/Bubbles/Lip Gloss TUI, both talking gRPC over a private Unix socket.
- **Backend-neutral core abstraction.** `internal/core` defines the neutral
  `Core` contract, typed errors, capabilities and a generic backend registry.
  `internal/core/mihomo` is the first adapter (external Mihomo subprocess);
  `internal/core/fake` is a test-only implementation. The composition root
  (`internal/app`, `cmd/kurcld`) is the only non-adapter place that imports the
  concrete adapter; `internal/archtest`/`internal/boundarytest` enforce this.
- **Neutral daemon.** `internal/daemon` owns desired connectivity, the sticky
  lowest-latency selector, exactly three health checks (`vpn_connect`,
  `fallback_connect`, `ping`), fail-closed reconciliation, subscription-refresh
  scheduling and a sequenced, bounded event hub. `internal/app` adapts it to the
  frozen RPC contract without duplicating policy.
- **Sticky lowest-latency selection.** Fastest healthy candidate is chosen at
  connect/failover; a faster standby never preempts a healthy active node; two
  dual-target failures fail over; no automatic fail-back.
- **Subscriptions.** Multiple HTTP(S) sources, URI lists, base64 and allowlisted
  Clash/Mihomo YAML; transactional refresh with last-known-good retention;
  deterministic stable node IDs; deduplication; 6 h default refresh.
- **Persistence.** Pure-Go SQLite with versioned migrations, private `0700`
  directories and `0600` DB/WAL files; desired connectivity persists across
  restarts.
- **RPC + CLI + TUI.** All six `kurcl.v1` services over a private Unix socket
  (`$XDG_RUNTIME_DIR/kurcl/daemon.sock`, `0600`); shared typed client; full CLI
  command set; multi-client; TUI uses real Bubbles components (`table`,
  `textinput`, `viewport`, `spinner`, `progress`, `help`, `key`).
- **Fail-closed production routing.** One `select` group with `REJECT` first and
  as default; no `DIRECT`; only a definitively stopped core (`core.StateStopped`)
  skips reject; unverifiable cleanup stops the core and reports `CORE_ERROR`.
- **Safe configuration handling.** Strict YAML, XDG paths, atomic private writes,
  `config reload` validates (including registry backend ID) and reports
  `restart required` without writing or half-applying.
- **Deployment.** Rootless systemd user unit (`ProtectSystem=full`, no
  `ProtectHome=read-only`, `UMask=0077`, `KillMode=control-group`,
  `TimeoutStopSec=15s`); `make install` installs both binaries and a unit whose
  `ExecStart` matches the install path (PREFIX/DESTDIR/XDG_CONFIG_HOME aware).

## Verification (code snapshot `4cc3367`)

Full evidence and logs: `docs/reports/final-verification.md` (§0) and
`docs/reports/final-architecture-review.md` (final closure section).

| Command | Result |
|---|---|
| `go build ./cmd/kurcld ./cmd/kurctctl` | exit 0 |
| `go test -count=1 -timeout 240s ./...` | exit 0 (9 opt-in skips, 0 failures) |
| `go vet ./...` | exit 0 (no output) |
| `go test -race -count=1 -timeout 300s ./...` | exit 0 |
| `go mod verify` | `all modules verified` |
| `make build-binaries` | exit 0, `kurcld` + `kurctctl` produced |
| `make install DESTDIR=<fresh> PREFIX=/opt/kurcl` | exit 0; 2×`0755` binaries, `0644` unit, `ExecStart=/opt/kurcl/bin/kurcld` |
| `make generate` (isolated) | exit 0; 13 generated files byte-identical |
| Pinned Mihomo **v1.19.34** adapter package (normal `count=3`, `-race` `count=3`) | exit 0, stable |
| Pinned startup/negative-control race (`count=10`) | exit 0, no flakes |

Additional evidence:

- Real-PTY paired CLI+TUI smoke against the actual daemon: **65/65 checks**
  (`docs/reports/pty-smoke.md`, at `ca83c07`; daemon-only fail-closed changes
  since then, so it is dated representative evidence, idle/no real traffic).
- Prior Stage 7 real `systemd-run --user` fresh-home start: dated PASS for an
  earlier commit (`docs/reports/stage-7-rereview.md`); opt-in test
  `TestSystemdFreshHomeStartup` is skipped in the default suite.
- Local real-Mihomo integration: production SOCKS5 routing, exact HTTP 204,
  reject/no direct leak, listener-changing reload and restart — opt-in via
  `MIHOMO_BINARY` with the pinned v1.19.34 binary (local Shadowsocks fixture).

Environment: Go 1.27.4 (`go1.27.4-X:nodwarf5 linux/amd64`), module directive
`go 1.26.0`, Linux amd64. A short `TMPDIR` (e.g. under `/tmp/opencode`) is used
to stay under the 108-byte Unix-socket path limit.

## Reviews / acceptance sources

- `docs/reports/final-verification.md` — exact final gates, acceptance ACCEPT.
- `docs/reports/final-architecture-review.md` — architecture ACCEPT; all blocking
  IDs closed (final section).
- `docs/reports/stage-4-rereview.md` — daemon/events R-7b CLOSED; no remaining
  blocker.
- `docs/reports/stage-7-rereview.md` — Stage 7 composition/deploy/docs PASS.
- Per-stage reports/reviews: `stage-1..7*.md`, `daemon-contract.md`,
  `rpc-contract.md`, `tui-contract.md`, `parser-adapter-contract.md`,
  `healthcheck*.md`, `pty-smoke.md`, `node-redaction.md`,
  `selector-fault-*.md`, `backend-research.md`.

## Limitations

- **No hot config apply.** `config reload` validates and reports `restart
  required`; it never rewrites a divergent file or hot-applies. Apply changes by
  editing `config.yaml` and restarting `kurcld`.
- **Remote interoperability unverified.** VLESS XHTTP/REALITY/Vision, Hysteria2,
  VMess, Trojan and TUIC are parser/`mihomo -t` covered but **not** runtime-tested
  against real remote endpoints (no remote credentials in this environment).
  Only local Shadowsocks was exercised end-to-end with the pinned Mihomo binary.
- **UDP ASSOCIATE unsupported.** The production listener is TCP CONNECT only and
  does not advertise `udp_associate`; per-node UDP flags are preserved/rendered
  for the core but the local client does not proxy UDP today.
- **Node capacity.** One private probe listener per node → default runtime pool
  **128** nodes (`core.max_nodes`), hard adapter cap **512**. Excess nodes are
  kept and shown with an actionable exclusion warning.
- **Per-node incompatibilities.** REALITY `spx` and any `dialer-proxy` value mark
  that node incompatible with the pinned adapter and are rejected with an
  actionable reason (the rest of the pool stays usable).
- **Reload may disrupt sessions.** Core reload can reset existing application
  connections; rollback is best-effort, falling back to `CORE_ERROR` + fail-closed.
- **Platform scope.** Linux/systemd only; no Windows/macOS service integration.
- **Real PTY smoke is idle.** It proves CLI/TUI coexistence, shared multi-client,
  terminal restoration and clean shutdown without a live proxy stream; it is not
  a real-traffic or remote-protocol claim.
- **Fresh-home systemd check is opt-in.** The deterministic fresh-FS/install
  tests run by default; the `systemd-run --user` variant is skipped unless
  explicitly enabled.
