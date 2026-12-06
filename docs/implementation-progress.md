# Kurcl Implementation Progress

Updated: 2026-12-06 18:47 UTC
Current repository HEAD: `7062dd2`; latest source change: `6152e03`.
All seven baseline stages are implemented and review-approved. The post-STAGE-1
TUI redesign is implemented at code level and its scoped reviews are closed, but
**final visual acceptance is not complete**. The authoritative current status is
[`STATUS.md`](../STATUS.md); earlier acceptance at `4cc3367` is retained below as
historical baseline evidence, not as the current redesign sign-off. Executables:
`kurcld` (daemon) and `kurctctl` (CLI/TUI). Sections below the status table are
historical per-stage chronology and are labelled as such; they are not the
current status.

## Final status (current)

| Item | Result |
|---|---|
| Repository HEAD | `7062dd2` |
| Latest source commit | `6152e03` |
| `go build ./cmd/kurcld ./cmd/kurctctl` | PASS (re-run 2026-12-06 18:47 UTC) |
| `go test -count=1 -timeout 240s ./...` | PASS (all packages) |
| `go vet ./...` | PASS |
| `go test -race -count=1 -timeout 300s ./...` | PASS (all packages) |
| Pinned Mihomo v1.19.34 integration | PASS, stable (earlier evidence) |
| Baseline architecture / Stage 4 / Stage 7 reviews | ACCEPT / CLOSED / PASS |
| TUI redesign functional/API reviews | CLOSED at code level |
| Final TUI visual matrix | **506/507 captures; not accepted** |
| Acceptance | **BASELINE IMPLEMENTED; TUI REDESIGN VISUAL SIGN-OFF PENDING** |

| Stage | Scope (TASK §17) | Status | Evidence / notes |
|---|---|---|---|
| 1 | Domain, protobuf, core contracts, fake core, neutral selector | IMPLEMENTED / REVIEW APPROVED | `docs/reports/stage-1.md`, `stage-1-final-review.md`; PASS at `aea988a`; neutral layer stable at final `4cc3367` |
| 2 | Mihomo adapter, generic supervisor, private endpoints | IMPLEMENTED / REVIEW APPROVED | `docs/reports/stage-2.md`, `stage-2-final-review.md`; pinned v1.19.34 + local Shadowsocks + parser-fixture `-t`; stable at final `4cc3367` |
| 3 | Storage, parsers, transactional subscriptions | IMPLEMENTED / REVIEW APPROVED | `docs/reports/stage-3.md`, `stage-3-final-review.md`; migrations, parsers, transactional refresh, config/XDG paths |
| 4 | Health-check scheduling, daemon reconciliation | IMPLEMENTED / REVIEW APPROVED | `docs/reports/stage-4.md`, `stage-4-rereview.md`; R-7b CLOSED at `4cc3367`, no remaining blocker; neutral API in `daemon-contract.md` |
| 5 | gRPC server/client, CLI | IMPLEMENTED / REVIEW APPROVED | `docs/reports/stage-5.md`, `stage-5-final-review.md`; all v1 services, shared typed client, `kurctctl` CLI |
| 6 | Bubble Tea/Bubbles TUI | IMPLEMENTED / REVIEW APPROVED | `docs/reports/stage-6.md`, `stage-6-rereview.md`; real Bubbles components; real-PTY idle smoke `pty-smoke.md` 65/65 (dated) |
| 7 | systemd/install, integration tests, README | IMPLEMENTED / REVIEW APPROVED | `docs/reports/stage-7.md`, `stage-7-rereview.md`; composition adapters, user unit, `make install`, README, fake-backend end-to-end tests |

## Decisions log (Stage 1 — historical chronology)

- Module path: `github.com/Technik12345/kurcl` (repository was empty; no prior identity found).
- Pinned Go version: `go 1.26.0` (supported; minimum declared by the concurrent
  backend research for Charm v2.2.x). Environment verification used Go 1.27.4.
- Node identity: SHA-256 over canonical effective connection settings, excluding display
  name and source/subscription metadata (`Node.Metadata`). Opaque `Extensions` is
  restricted to effective connection options and included in identity because it may
  carry connectivity-affecting options that must not be silently dropped.
- Node redaction (`docs/reports/node-redaction.md`, Stage 3 review P1-10):
  `Node.Redacted()` is display-only. It clears credentials, omits opaque
  extensions entirely, fully replaces credential-like header values (including
  `Authorization`/`Proxy-Authorization`/`Cookie`, case-insensitive), redacts
  token-bearing transport paths and sensitive protocol options, and preserves
  non-secret protocol/transport/security metadata. The original node and its
  stable ID are never mutated; the redacted copy intentionally fails `Validate`.
- ALPN order is identity-bearing; protocol option keys preserve case; trimmed-key
  collisions are rejected. Extension payloads are bounded to 64 KiB.
- Selector ranking: valid fresh comparable ping first, then healthy before degraded, then
  latency ascending, then node ID for deterministic ties. Missing/stale/mismatched-target
  ping is ranked after valid fresh ping. Active node is sticky; standby speed never
  preempts it.
- Selector `Connect` rounds are single-flight. `Connect`, `Invalidate` and the
  `ObserveConnectivity` failover path serialize all production-core mutations and
  publish/clear state via a core-operation lock. Publication re-checks the round
  generation under the state lock, so cancellation/invalidation cannot publish a
  stale active node. Health observations also require a non-zero timestamp and are
  guarded by generation, in-progress state and freshness.
- Fail-closed rule: selection attempts confirm `Core.Select` with `Core.Selected` and an
  injected production-path verifier. Any failure calls `Core.Reject` on a bounded
  detached context and places the candidate in cooldown. Incomplete round-deadline
  candidates, caller cancellation and the overall selection deadline do not cool down
  candidates. `Config.SelectionTimeout` bounds probe + apply + verify end-to-end.
- Cooldowns: exponential from initial (30s default) to maximum (5m default); successful
  verified selection clears that node's cooldown.
- Probe-fault classification (`docs/reports/selector-fault-contract.md`): remote node
  failure is `CandidateProbe` data; Go `Prober` errors are local/control-plane faults
  unless they implement `NodeFailure() bool == true`. Backend/canceled probe faults
  abort the round fail-closed without cooldowns (`OutcomeBackendFault`), while remote
  dual failure and node-marked errors still cool down. `healthcheck.Fault` must return
  `NodeFailure() == false`; bounded retry stays a daemon responsibility.
  Canceled/deadline probe faults keep `OutcomeNoAvailableNodes`, set
  `Incomplete`, preserve the actual cause (a probe deadline sets
  `DeadlineExceeded`), and never mark a completed remote-unhealthy attempt
  `Incomplete` merely because another candidate's backend fault aborted the round.
- Proto wire package: `kurcl.v1`; generated bindings committed under `api/gen/kurcl/v1`.
- Backend research (`docs/reports/backend-research.md`) is preserved. It was read to
  shape future Stage 2 constraints only; Stage 1 added no Mihomo code or adapter
  dependencies and remains core-neutral. Charm v2 pins are deferred to Stage 6.
- Independent review (`docs/reports/stage-1-review.md`) P2-1..7 and tractable P3 items
  were fixed in Stage 1-owned packages. Re-review (`docs/reports/stage-1-rereview.md`)
  R1–R9 were then fixed: serialized observe/failover vs publication, atomic
  generation+publish, cancellation/deadline no-cooldown, end-to-end selection timeout,
  nested adapter import scan, cross-source dedup test, zero-timestamp rejection, fake
  stop-before-start watcher closure, and doc corrections. P3-5 and a possible
  `Status.Generation` field remain deferred because they change the shared
  `internal/core` contract.

## Final review acceptance (Stage 1 — historical chronology)

- `docs/reports/stage-1-final-review.md` reviewed commit `aea988a`:
  Stage 1 spec compliance **PASS**, code quality **PASS with non-blocking residuals**,
  R1–R9 **resolved**, no Stage 2 foundation blocker.
- No Stage 1 implementation changes were made after this acceptance until the
  scoped Stage 3 P1-10 redaction follow-up in `internal/node` (see
  `docs/reports/node-redaction.md`); that change is additive and does not touch
  RPC, adapters, health or selector behavior.
- The Stage 1 package set remains verified. Stage 2 packages
  (`internal/supervisor`, `internal/core/mihomo`, `internal/boundarytest`) are
  now complete and independently verified.

## Decisions log (Stage 2 — historical chronology)

- `internal/supervisor` is backend-neutral: no Mihomo YAML, controller or proxy
  group knowledge. It owns process-group termination, readiness, bounded
  exponential backoff, bounded/redacted output and lifecycle events.
- `internal/core/mihomo` renders a strict typed YAML subset. Public controller
  listeners, TLS controller, pipe, external UI and DoH are disabled; only a
  private Unix controller is used.
- Runtime directory is `0700`; Mihomo's `0666` controller socket is tightened to
  `0600`. A lock file prevents two cores from sharing a runtime directory.
- Production routing is one `select` group (`KURCL`) with `REJECT` first and as
  `default-selected`; rules are exactly `MATCH,KURCL`; `DIRECT` is never a
  member.
- Stable proxy names are `k_<node-id>`; display names never enter runtime YAML.
  Backend proxy types are mapped explicitly (`shadowsocks -> ss`).
- The configured Mihomo binary must report the pinned/verified `1.19.34`; the
  version is checked with `mihomo -v` before render/start/reload and
  capabilities are version-gated. Old/unknown binaries fail closed.
- Strict validation rejects inapplicable credentials, bandwidth/flow/encryption,
  non-boolean `udp`, control characters and oversized header/path/host/extra
  values rather than dropping them.
- Reload is serialized and validated with `mihomo -t`; node-only changes use
  `PUT /configs?force=false`, listener changes use `force=true`. After apply,
  version, production/probe listeners and the selected proxy are verified; the
  previous `runtime.yaml` is reloaded and the selection restored or rejected on
  failure. Rollback is best-effort because `ApplyConfig` is not transactional.
- Probes use pre-provisioned node-bound loopback SOCKS listeners with per-node
  random credentials. Each sample is a cold SOCKS5 + TLS + exact-status HTTPS
  request; the Mihomo delay API is not used because v1.19.34 returns HTTP 200 on
  expected-status mismatch. Standby probes never change production selection.
- Crash recovery restarts under the supervisor and rejects production during
  readiness, so a cached Mihomo selection cannot silently resume. Readiness
  resolves the current applied listener, re-tightens the `0600` socket and
  verifies the pinned version on every spawn.
- Reload rebuilds the redactor for the union of active and candidate credentials
  before validation/apply, keeps it through rollback and narrows it on commit.
- A fail-closed rejection that cannot be confirmed stops the core and returns a
  joined typed error; the runtime lock is retained until child termination is
  confirmed.
- Logs/traffic streams are asynchronous and bounded; lifecycle events are
  bounded. Optional streams close visibly on failure; callers resnapshot.
- Import boundary is enforced by `internal/boundarytest`: only the adapter,
  its tests and the future composition root (`cmd/kurcld`, `internal/app`,
  `internal/wiring`) may import `internal/core/mihomo`.
- YAML dependency added: `gopkg.in/yaml.v3 v3.0.1`.
- Independent review (`docs/reports/stage-2-review.md`) P0/P1/P2/P3 owned findings
  were fixed; a real deterministic local Shadowsocks AEAD + controlled HTTPS
  integration now verifies successful production routing, exact status, standby
  isolation, no direct leak, listener-changing reload and restart after reload.
- Stage 3 review (`docs/reports/stage-3-review.md`) cross-stage P0 handoff fixed
  against `docs/reports/parser-adapter-contract.md`: common flags, `packetEncoding`,
  `alterId`, Hysteria2 advanced options, TUIC options and XHTTP
  `reuse/download-settings` map exactly; `pinSHA256`, `spx` and `dialer-proxy`
  are rejected; TUIC/Hysteria2 accept the parser's `tcp` transport;
  `Supports`/`Validate` run the same renderer as `Start`; SS `udp=true` renders.
  Adapter tests import the neutral parser and parse the real fixtures, then
  assert Supports→Validate→render agreement and run pinned `mihomo -t`.
- Stage 2 re-review (`docs/reports/stage-2-rereview.md`) N1–N11 fixed: every
  provider `dialer-proxy` is rejected per-node (Supports false without
  invalidating the pool); XHTTP JSON is decoded from one object and recursively
  validated for controls/hosts/headers; `download-settings.skip-cert-verify`
  warns; VMess cipher maps `none`/`zero`/`aes-128-*`/`chacha20-poly1305` and
  defaults to `auto`; `spx` is rejected; `packetEncoding`/`bbr-profile`
  enum-validated; fingerprint keys are source-verified per protocol; production
  probe timeout is capped; `failStart` retains the lock/socket when child exit is
  unconfirmed.
- Stage 2 final review (`docs/reports/stage-2-final-review.md`) F1 fixed:
  `planNode` rejects XHTTP `download-settings` cross-field combinations before
  `Supports` is true — `stream-one` + download, REALITY with effective download
  TLS false, and HTTP/3 (`alpn: ["h3"]`) with TLS false or REALITY. Effective
  TLS/ALPN/security inherit from the node exactly as the pinned transport does.
  A rejected node is excluded per-node and never rendered; the table test covers
  mode × download × TLS/REALITY × h3/h2 and the pinned regression proves the
  rejected combos never reach a runtime config. `Stop` now releases a retained
  failed-start lock once child exit is confirmed; explicit VMess `auto` is
  accepted; `maxProbeSamples`/`maxStreams`/`maxLifecycleWatchers` have
  deterministic tests.
- Final architecture review (`docs/reports/final-architecture-review.md`) I2
  fixed: `profile.store-selected` is now `false`, so pinned v1.19.34 never
  restores or persists a core selection; a stale `cache.db` is removed before
  spawn. The group starts on `REJECT` and the daemon owns desired selection.
  Opt-in pinned tests poll production SOCKS during startup and crash restart and
  prove the local SS upstream receives zero connections until an explicit
  `Select`; a negative control proves the pinned binary does restore when the
  flag is enabled.
- `core.FactoryConfig` gained an additive `MaxNodes` field so the composition
  root can pass `core.max_nodes`; the adapter rejects values above the hard cap
  (512) explicitly and reports the effective value in `Capabilities.MaxNodes`.
  This is the only neutral-contract change and is required by the authoritative
  contract doc.

## Open concerns / limitations (Stage 2 — historical chronology)

- Real remote VLESS XHTTP/Hysteria2 interoperability is unverified (no
  credentials); parser support and local integration are not proof of working
  remote protocols.
- Shadowsocks is runtime-tested locally (`aes-256-gcm` AEAD, real pinned Mihomo).
  VMess/Trojan/TUIC mappings are not runtime-tested end-to-end; their rendered
  schema is validated by the pinned `mihomo -t` parser-fixture test.
- The contract document does not yet list the parser-emitted
  `ws.max-early-data`, `ws.early-data-header-name` and `name-cert-verify`; the
  adapter maps all three. Reported to the Stage 3 owner to either document or
  reject them.
- `ProbeFailureRejected` on scheduled production checks is still a normal
  `ProbeResult`; whether scheduled checks should treat that as node-unhealthy or
  a local-path error is a healthcheck-owned decision. Routed to the health agent.
- Advanced XHTTP `download-settings`/`reuse-settings` are supported with strict
  validation; Hysteria2 `ports`/hop/realm and other unmodeled options are
  rejected. UDP ASSOCIATE is not advertised at the listener level, though a
  node-level `udp: true` is rendered for protocols whose pinned adapter supports
  UDP.
- `dialer-proxy` and `spx` are rejected; a provider requiring them marks those
  nodes incompatible without breaking the pool.
- Trojan/TUIC fingerprint keys are source-verified (`fingerprint`) but not
  runtime-verified; `mihomo -t` does not prove runtime application.
- `core.max_nodes` is validated 1..512 by config and rejected explicitly above
  512 by the adapter; configured and effective values agree.
- XHTTP `download-settings` cross-field limits mirror the pinned transport:
  HTTP/3 is selected only for exactly `alpn: ["h3"]`, which `mihomo -t` does not
  validate against TLS/REALITY.
- Probe semantics use cold `GET` with exact status, not the delay API's `HEAD`
  measurement.
- Reload may disrupt sessions and rollback can fail; `CORE_ERROR` plus
  fail-closed rejection is the fallback.
- The composition root does not exist yet; the adapter is not wired into a
  daemon.
- One probe listener per node limits the default pool to 128.
- Repository-wide `go test ./...`, `go vet ./...` and `go test -race ./...`
  pass on a clean extraction of the Stage 2 commit, including concurrently
  committed Stage 3/4/5 packages. Untracked WIP is not part of the Stage 2
  commit; rerun the full suite after it lands.
- `golangci-lint` is unusable in this environment (binary built with Go 1.26
  panics on a file requiring Go 1.27); `go vet` was used.

## Decisions log (Stage 3 — historical chronology)

- Storage contract lives in `internal/storage`; SQLite details are isolated in
  `internal/storage/sqlite`. The driver is pure-Go `modernc.org/sqlite v1.49.1`
  (pinned; compatible with the repository Go 1.26.0 directive). `go mod tidy`
  was intentionally not run while Stage 2/4 work was still settling; `go.sum` was
  updated with `go get` and `go mod verify` passes.
- Migrations are embedded numbered SQL files under `migrations/`, applied in one
  transaction per file and recorded in `schema_migrations`. Current schema is
  version 3 (state/subscriptions/nodes, completed health results, separate
  in-progress health markers). `migrations.Latest` is derived from the embedded
  file set.
- Database parent directory is enforced `0700`; DB, WAL and SHM files are
  enforced `0600` before migrations and again afterwards. Paths must be absolute,
  symlinked DB/config files are rejected, and SQLite uses WAL, `foreign_keys=ON`,
  `busy_timeout`, immediate transactions and `secure_delete`.
- Desired connectivity is initialized once from `daemon.auto_connect`; later
  explicit connect/disconnect values always win and survive restarts. Last
  selected node is persisted and cleared when its node leaves the effective pool.
- Canonical node IDs remain the deduplication key across all sources. Source
  associations are many-to-many; a node stays in the pool while it is manual or
  at least one enabled subscription references it. Disabling a source or node
  removes it from the effective pool without destroying unrelated membership.
- Refresh parses and validates the full payload before opening the commit
  transaction. Empty, invalid, unsupported or partially invalid payloads retain
  the last known good membership and record a sanitized error while preserving
  the last successful refresh timestamp. All membership and node changes plus
  orphan collection and last-selection invalidation commit atomically.
- Parser accepts plain URI lists, base64 (standard/URL-safe, padded/raw) lists
  and allowlisted Clash/Mihomo `proxies:` YAML. Unknown, transport-inapplicable
  or security-affecting keys are rejected with sanitized reasons; YAML decoder
  text and raw URIs never appear in errors.
- VLESS/XHTTP/REALITY and Hysteria2 preserve SNI, ALPN order, fingerprints,
  REALITY keys/short IDs/`spx`, XHTTP mode/path/host/extras, Hysteria2 obfs,
  bandwidth and mapped advanced options. TUIC is represented as TCP and its
  mapped options are preserved. Hysteria2 `pinSHA256`/`user:pass` and other
  unrepresentable options are rejected rather than dropped. The exact handoff is
  `docs/reports/parser-adapter-contract.md`.
- `internal/config` provides strict YAML parsing, XDG overrides, documented
  defaults, loopback-only SOCKS validation with strict bracket handling, duration
  strings, atomic `0600` writes, enforced private existing files and a redacted
  view. `core.max_nodes` (default 128, valid 1–512 under the current
  one-probe-listener resource contract) is distinct from
  `subscriptions.max_nodes` (default 5000); the daemon must partition a larger
  stored pool instead of failing it. Existing config/DB parents are validated
  private, never chmodded; missing parents are created `0700`.
  `configs/config.sample.yaml` matches defaults.
- Subscription fetching is context-aware, bounded by timeout, response size,
  attempts, node count, line size and bounded concurrency. HTTPS→HTTP redirects
  and invalid configured proxies fail closed; errors and logs use subscription IDs
  and redacted hosts only.

## Open concerns / limitations (Stage 3 — historical chronology)

- No daemon scheduler is implemented here; refresh scheduling belongs to Stage 4.
  `Manager` exposes per-source and refresh-all operations for the daemon/RPC.
- Shadowsocks plugins, Hysteria2 port hopping/ECH/realm/`pinSHA256`/`user:pass`,
  inline certificates, unknown XHTTP keys and other unrepresentable options are
  rejected rather than preserved; no runtime interoperability claim is made.
- `RemoveSubscription` always preserves manual nodes (TASK pool rule); the
  `keep_manual_nodes` RPC flag is accepted but does not delete manual nodes.
- Intentional empty subscriptions and partially invalid payloads are treated as
  failed refreshes and retain the last known good membership; disable/remove the
  source instead.
- SQLite migrations currently have no downgrade path; forward-only is intentional.
- Stage 3 review remediation (P0-1/P0-2/P0-4/P1-1..P1-9 + tractable P2) and
  re-review F1/F2/F3/F4/F5/F8/F10/F12/F13/F14/F16 are recorded in
  `docs/reports/stage-3.md`. Adapter-side allowlist/render agreement (P0-1/P0-3)
  and `core.max_nodes` factory wiring (P0-5) remain cross-stage residuals;
  `Node.Redacted` P1-10 was fixed in `cf2a19f` (Stage 1-owned).
- Full repository `go test ./...` remains dependent on concurrently owned
  Stage 4/5 work; Stage 3 packages were verified explicitly.

### Stage 4 handoff residuals (non-blocking — historical chronology)

These are accepted residuals, not open Stage 1 findings. Stage 4 must handle them:

- **Invalidate/fail-closed error means stop the core.** `Invalidate` can return an
  error if acquiring the core-operation lock or doing the final `Reject` times out.
  State is already cleared, but the backend selection may still be active until the
  in-flight core operation finishes. Treat any Invalidate/fail-closed error as
  “fail-closed unverified” and stop/restart the core; do not report a clean
  disconnect.
- **Cleanup timeout is separate from round timeout.** `Config.SelectionTimeout`
  bounds probe + select/confirm + verify + publish for the overall round.
  `Config.RejectTimeout` separately bounds detached fail-closed cleanup and core-op
  lock acquisition. Do not conflate them or let cleanup extend the selection round.
- **The production-path verifier must obey cancellation/deadline.** Publication does
  not re-check `roundCtx` after a verifier returns nil. A verifier that ignores its
  context and returns success after the deadline could publish a late selection.
  Verifiers used by Stage 4 must return promptly on `ctx.Done()`.
- **Health observations need a real completion timestamp.** `ObserveConnectivity`
  rejects zero `At`; Stage 4 must stamp the completed cycle with monotonic-enough
  time and pass the active generation when available.
- **Neutral helper layout.** The import scanner treats every first-level
  `internal/core/<name>` as an adapter. A future neutral helper under `internal/core`
  must be placed elsewhere or explicitly exempted with review.
- P3-5 (`ProbeRequest` samples/median optional for connectivity checks) and a
  possible `Status.Generation` field remain deferred because they change the shared
  `internal/core` contract.

## Open concerns / limitations (Stage 1 — historical chronology)

- Only the neutral layer and fake core exist; Mihomo, storage, RPC transport server, CLI and TUI
  are not implemented yet. No MVP claim.
- Real remote protocol interoperability is unverified.
- Selector internally serializes `Connect`/`Invalidate` and guards stale observations; the
  Stage 4 daemon still owns the single reconciliation loop and event ordering.
- P3-5 (`ProbeRequest` samples/median optional for connectivity checks) and a possible
  `Status.Generation` field require coordination on the shared `internal/core` contract.
- `docs/reports/stage-1-review.md`, `.diff`, `stage-1-rereview.md` and
  `stage-1-final-review.md` are review artifacts, not implementation claims.
- Repository-wide `go test ./...`/`go build ./...`/`make check` remains temporarily
  blocked by concurrently owned Stage 3/4 WIP (`internal/healthcheck`,
  `internal/subscription/parser`, `internal/storage/sqlite`), not by Stage 1 or
  Stage 2. Stage 1 and Stage 2 packages were verified explicitly; rerun the full
  suite after Stage 3/4 land.

## Decisions log (Stage 5 — historical chronology)

- The RPC boundary lives in `internal/rpc/contract`. The server imports only
  neutral `internal/core`, `internal/node`, Stage 3 subscription views and
  storage error sentinels; it never imports `internal/core/mihomo`, SQLite or
  the daemon. The exact required daemon methods are published in
  `docs/reports/rpc-contract.md` for the Stage 4 owner.
- Real handlers exist for every `kurcl.v1` service. `NodeService.Test` and
  `SubscriptionService.Refresh` stream backend-emitted real completed/total
  counters; the server guarantees a final `Done` event and propagates stream
  cancellation to the backend. No dummy success returns are used.
- Redaction is enforced in the transport conversion: credentials are omitted,
  and headers/protocol options whose keys look sensitive become `<redacted>`.
  Error/log text is scrubbed of URLs and `key=value` secrets; typed
  `kurcl.v1.ErrorDetail` carries a stable code, operation, trace ID,
  retryability and trace ID.
- Socket lifecycle is collision-safe: private `0700` parent (symlinks and
  foreign ownership rejected), stale-socket-only unlink, live-socket detection
  (`ErrSocketInUse`), `0600` socket, and shutdown removes only the file the
  server created (`os.SameFile`).
- Events use server-side gap detection: forward sequence jumps emit
  `ResyncRequired` with the current cursor; replay starts after the client
  cursor; each client has an independent watcher.
- Traffic/logs are truthful: if `Monitor.Capabilities` reports them unsupported,
  the watch calls return `codes.Unimplemented` + `ERROR_CODE_UNSUPPORTED`
  instead of fabricated samples.
- `pkg/client` resolves the default socket through `internal/config`
  (`XDG_RUNTIME_DIR`), bounds dial and unary calls, maps missing daemons to
  `ErrDaemonUnavailable` and decodes typed RPC errors.
- `internal/cli` is Cobra-only, uses the shared client for every command,
  supports `--json` on read commands, prints a systemd start hint when the
  daemon is unavailable, and exposes an optional `TUI` callback so it has no
  compile-time dependency on Stage 6.
- Cobra (`github.com/spf13/cobra v1.10.2`) was added with `go get`; `go mod tidy`
  was deliberately not run so Stage 6 Charm requirements and other concurrent
  dependency updates are preserved.

## Open concerns / limitations (Stage 5 — historical chronology)

- No `cmd/kurcld` composition root exists yet; daemon integration must implement
  `contract.Dependencies` and call `rpc.New`. Until then the CLI/TUI can only
  talk to a daemon that provides those interfaces.
- The RPC server trusts the daemon snapshot cursor and event stream. If the
  daemon returns a cursor inconsistent with its snapshot, clients may resync
  unnecessarily; it cannot repair a broken daemon.
- `keep_manual_nodes` is forwarded but does not delete manual nodes (Stage 3
  pool semantics).
- No client-side automatic stream reconnect loop yet; Stage 6 owns TUI
  reconnection. CLI streams end on server close/cancellation.
- Repository-wide `go test ./...` remains blocked by concurrently owned Stage 4
  (`internal/core/mihomo` test WIP) and Stage 6 (`internal/tui` test WIP)
  changes. Stage 5 packages are verified explicitly in `docs/reports/stage-5.md`.
