# Stage 2 Report — Mihomo adapter and generic supervisor

Date: 2026-12-06 (initial 2026-12-05; review remediation 2026-12-06)
Status: **Stage 2 complete** (TASK §17 item 2). The Kurcl MVP is **not** complete.

## Scope delivered

- `internal/supervisor`: generic, backend-neutral subprocess supervisor.
  - Start/stop with process-group termination (`SIGTERM`, then `SIGKILL` after a
    configurable timeout), readiness callback, bounded exponential restart
    backoff, backoff reset after sustained uptime, bounded/redacted stdout/stderr
    handling, lifecycle events and non-blocking delivery.
  - No Mihomo YAML, controller URLs, proxy groups or protocol knowledge.
- `internal/core/mihomo`: production Mihomo adapter behind `core.Core`.
  - Strict typed YAML rendering from normalized nodes; no provider rules,
    scripts, external listeners, proxy providers, includes or controller
    settings from subscriptions.
  - Private runtime directory (`0700`), Unix controller socket, public
    controller/TLS/pipe/UI/DoH listeners disabled, random controller secret,
    lock-file singleton, stale-socket handling.
  - Fail-closed production selector: `REJECT` first and `default-selected`,
    `MATCH,KURCL` only, no `DIRECT`.
  - Stable internal proxy names (`k_<node-id>`), stable select group `KURCL`.
  - Strict option allowlist and actionable rejection for unsupported or
    security-affecting fields; no silent dropping.
  - Config validation with `mihomo -t`, atomic candidate file replacement,
    serialized mutations, apply/verify/rollback on reload.
  - Pre-provisioned node-bound loopback SOCKS listeners with per-node random
    credentials for exact-status, TLS-verified cold probes; standby probes never
    change production selection.
  - Readiness includes controller `/version`, fail-closed rejection, production
    SOCKS handshake and probe-listener handshakes.
  - Crash recovery: supervisor restarts. `profile.store-selected: false` prevents
    any cached selection from being restored, so the group starts on `REJECT`
    before the listener can serve; readiness then re-confirms `REJECT`.
  - Optional logs/traffic streams and bounded lifecycle events; unsupported or
    failed streams close visibly.
- `internal/boundarytest`: import-boundary scan proving that no non-test package
  outside the adapter/composition paths imports `internal/core/mihomo`.
- `go.mod`/`go.sum`: added `gopkg.in/yaml.v3 v3.0.1` as a direct dependency.
- No neutral `internal/core` contract, selector, fake-core, node or protobuf
  change was made in Stage 2.

Explicitly **not** implemented in Stage 2: storage, subscription parsers/refresh,
health-check scheduler, daemon reconciliation, gRPC server/client, CLI, TUI,
systemd/install assets and the composition root. No MVP claim is made.

## Public APIs

### `internal/supervisor`

`Config` (name, path, args, env, dir, backoff bounds/factor/reset, stop/readiness
timeouts, `Ready`, `Output`, `Redact`, line/queue bounds, logger), `New`,
`Supervisor.Start`, `Stop`, `Done`, `Events`, `PID`, `Running`,
`DroppedOutput`; `Event`/`EventType` (`starting`, `ready`, `exited`,
`restarting`, `stopped`, `error`), `OutputLine`, `Stream` (`stdout`, `stderr`).

Semantics: events/output are bounded and may drop; consumers resnapshot after
gaps. `Start` blocks until the first readiness success or context end. `Stop` is
idempotent and safe after a failed `Start`.

### `internal/core/mihomo`

Constants: `BackendID = "mihomo"`, `SelectGroup = "KURCL"`,
`RejectProxy = "REJECT"`.

`Config` (binary path, private runtime dir, logger, log level, controller
secret, max nodes, required pinned version (`1.19.34` by default), start/stop/
API/probe timeouts, backoff settings, optional test-only target root CAs), `New`,
`Factory` (implements `core.Factory`), `DefaultRuntimeDir`.

`Core` implements every `core.Core` method: `ID`, `Version`, `Capabilities`,
`Supports`, `Validate`, `Start`, `Stop`, `Reload`, `Status`, `Select`, `Selected`,
`Reject`, `Probe`, `WatchTraffic`, `WatchLogs`, `WatchLifecycle`.

Capability inventory is truthful and version-gated. The configured binary is
checked with `mihomo -v` before any runtime config is rendered or started. A
version other than the pinned/verified `1.19.34` is rejected as unsupported;
`Capabilities` then reports all protocols/capabilities unsupported with the
reason, and `Supports` returns false. Before verification `Supports` also
returns false with an explicit reason. For the pinned version, VLESS, VMess,
Trojan, Hysteria2, Shadowsocks and TUIC are advertised; reload is supported but
**not atomic** and may disrupt sessions; logs/traffic/lifecycle streams and
exact-status/latency probes are supported; select/reject are supported; UDP
ASSOCIATE is **not** advertised; max nodes 128 by default.

## Implementation decisions and semantics

### Private runtime and controller

- Runtime directory is created/verified as a real directory with mode `0700`;
  symlinks are rejected.
- Mihomo chmods its Unix controller socket to `0666`; Kurcl tightens it to
  `0600` after readiness and verifies the parent is `0700`. This was verified
  against the pinned executable.
- `external-controller`, `external-controller-tls`,
  `external-controller-pipe`, `external-ui` and `external-doh-server` are
  explicitly empty. Only `external-controller-unix` is set.
- A per-user lock file prevents two cores from owning the same runtime
  directory. An existing live controller socket causes `Start` to fail; a stale
  socket is removed.
- `profile.store-selected: false`: persistent core selection is disabled.
  Kurcl owns the desired selection in its database and always re-selects
  explicitly, so a cached selection from a prior run must never be restored.
  Pinned v1.19.34 gates `SelectedMap`, `SetSelected` and `patchSelectGroup` on
  this flag, so neither restore nor persistence happens.
- A stale `cache.db` from a prior run is removed before the core spawns as
  defense in depth. Mihomo still creates `cache.db` (mode `0666`); Kurcl
  re-tightens it to `0600` on readiness, and the `0700` parent remains the
  boundary.

### Fail-closed production route

- `proxy-groups` contains exactly one `select` group, `KURCL`.
- `proxies[0]` and `default-selected` are `REJECT`; `DIRECT` is never a member.
- `rules` is exactly `MATCH,KURCL`.
- Startup readiness performs `PUT /proxies/KURCL {"name":"REJECT"}` and confirms
  `now == REJECT` **before** probing the production listener. After a crash the
  same readiness path prevents a cached selection from being reported ready.

### Strict option handling

- Supported transports: `tcp`, `ws`, `grpc`, `xhttp` (VLESS/VMess/Trojan as
  applicable). HTTP/H2/QUIC/KCP are rejected for VLESS/VMess/Trojan. TUIC is
  QUIC-based but the pinned Mihomo TUIC proxy has no `network` field, so the
  adapter accepts the parser's neutral `tcp` (and the legacy `quic` marker) and
  renders no `network`.
- `ProtocolOptions.Extra` is mapped strictly per `docs/reports/parser-adapter-contract.md`:
  common `udp`/`tfo`/`mptcp`/`ip-version`/`interface-name`/`routing-mark`;
  VLESS `packetEncoding`; VMess `alterId`/`packetEncoding`; Hysteria2 advanced
  integers and `bbr-profile`; TUIC booleans/integers/enums; XHTTP `xhttp.*`
  including `reuse-settings`/`download-settings` JSON objects; plus the
  parser-emitted `ws.max-early-data`, `ws.early-data-header-name` and
  `name-cert-verify` (the contract document does not yet list the latter three).
- `dialer-proxy` is rejected for every value. Kurcl never renders provider proxy
  names (only `k_<node-id>` and `REJECT`), so a provider reference would make the
  pinned backend reject the whole runtime config; `Supports` returns false for
  that node only, leaving the rest of the pool usable.
- `spx` (REALITY spider-x) is rejected: the pinned backend has no spider-x
  support, so preserving it as a warning would drop a connectivity/security
  option while reporting the node supported. The `vless_xhttp_reality` fixture
  node is therefore truthfully reported unsupported; the remaining XHTTP/REALITY
  fields map exactly when `spx` is absent.
- VMess `cipher` is rendered faithfully from `ProtocolOptions.Encryption`
  (`none`, `zero`, `aes-128-cfb`, `aes-128-gcm`, `chacha20-poly1305`); an absent
  value renders `auto`. Unknown ciphers are rejected. The allowlist mirrors the
  pinned sing-vmess security-type set.
- Values are type-checked (bool/enum/non-negative int/object) and mapped to the
  exact pinned key. JSON `reuse-settings`/`download-settings` are decoded from a
  single object (trailing JSON rejected) and every decoded scalar is re-validated
  for C0/C1/DEL controls and Unicode line separators, host/header token rules and
  size bounds. Unknown, inapplicable or malformed options are rejected with the
  option name and protocol; nothing connectivity- or security-affecting is
  silently dropped.
- `download-settings.skip-cert-verify: true` is preserved only as an explicit
  provider choice and surfaced as a warning; it is never enabled by default.
- `Supports`/`Validate` run the same plan and the same renderer as `Start`/
  `Reload`, so `Supports == true` implies `buildProxy`/`Validate` success.
- Security constraints are enforced: REALITY only for VLESS with a public key;
  REALITY cannot disable certificate verification; TLS/REALITY settings cannot
  be attached to `security: none`; h3 ALPN only with XHTTP and not with REALITY;
  `skip-cert-verify` is preserved only as an explicit node setting and surfaced
  as a warning.
- `pinSHA256` is rejected at parse time and flagged by the adapter if it reaches
  the neutral model; the pinned backend cannot enforce a certificate pin.
- Transport headers reject control characters, invalid token names, duplicates
  and oversized values. Node display names never appear in rendered YAML.

### Runtime capacity (`core.max_nodes`)

- `Config.MaxNodes` is bounded by a hard cap of 512 (one loopback probe listener
  and its file descriptors per node) and advertised through
  `Capabilities.MaxNodes`.
- A configured value above 512 is rejected explicitly by `New`/`Factory.New` with
  an actionable `core.max_nodes` error instead of being silently clamped, so the
  configured and effective values agree.
- `core.FactoryConfig` gained an additive `MaxNodes` field so the composition
  root can pass `core.max_nodes` into the adapter; `mihomo.Factory.New` forwards
  it. Zero means the adapter default (128).
- `Validate` reports the actual pool size, the configured cap and the hard cap
  with an actionable `core.max_nodes` message instead of a generic node-count
  error. The daemon partitions a larger stored pool; the adapter never claims
  more capacity than it advertises.

### Reload, rollback and verification

- `Reload` is serialized with `Start`/`Stop`/`Select`/`Reject`.
- Candidate YAML is written to `runtime.next.yaml` (`0600`) and validated with
  `mihomo -t -d <dir> -f runtime.next.yaml` before any controller mutation.
- If the active node is removed/changed, production is rejected before apply.
- Node-only changes use `PUT /configs?force=false`; a changed SOCKS address uses
  `force=true` (documented listener gap).
- After apply, Kurcl verifies `/version`, the production SOCKS handshake, every
  probe listener handshake and `GET /proxies/KURCL`. It restores the intended
  selection or rejects an unknown selection.
- On any post-apply failure, Kurcl reloads the last successful
  `runtime.yaml` with `force=true`, verifies it, restores the prior selection or
  rejects, and reports a typed error. Rollback is best-effort because Mihomo's
  `ApplyConfig` is not transactional; if rollback fails, state becomes
  `CORE_ERROR` and production is rejected.
- `runtime.next.yaml` is atomically renamed over `runtime.yaml` only after all
  verification succeeds.

### Probes

- One private loopback SOCKS listener per node is rendered at Start/Reload with
  a random per-node username/password and `proxy: <node proxy>`; it bypasses
  rules and the production selector.
- `Probe` never changes production selection. Standby probes use the node-bound
  listener; `VerifyProductionPath` additionally checks that the requested node
  is the confirmed production selection and uses the production SOCKS endpoint.
- Each sample is a **cold** SOCKS5 connect + TLS handshake + HTTPS response
  header request (redirects disabled, system roots, exact expected status). The
  Mihomo delay API is not used, because v1.19.34 returns HTTP 200 even when the
  expected status does not match.
- Ping takes `Samples` cold measurements and returns the median of successful
  values; failures remain in `ProbeResult.Samples` and are never recorded as
  zero latency. Connectivity probes use the same measurement and exact-status
  semantics.
- Target TLS verification is independent of a node's `skip-cert-verify`.

### Supervisor

- Child processes are started without a shell in their own process group.
- Stop sends `SIGTERM`, waits `StopTimeout`, then `SIGKILL`; `Stop` waits for
  process exit. Readiness failures kill that spawn and retry with bounded
  exponential backoff; sustained uptime resets the backoff.
- Output lines are length-bounded and redacted before delivery; queues are
  bounded and never block the child.
- The supervisor is generic and knows nothing about Mihomo.

## TDD evidence

Tests were authored before production code:

- `internal/supervisor/supervisor_test.go` first failed with
  `no non-test Go files in .../internal/supervisor` before `supervisor.go`
  existed. It then failed on missing helper behavior until the supervisor was
  implemented; the final suite covers start/stop, idempotent stop, unexpected
  exit/restart, readiness retry/backoff, TERM→KILL escalation, redaction/line
  bounds, canceled start and invalid config.
- `internal/core/mihomo/nodes_test.go` and `probe_test.go` were written before
  the adapter implementation and initially failed to compile on undefined
  symbols. The probe tests use a deterministic local SOCKS5 server and a local
  TLS server (`httptest.NewTLSServer`) to prove exact-status, TLS verification,
  timeout categorization, auth and median behavior without external endpoints.
- `internal/core/mihomo/api_test.go` uses a local Unix-socket HTTP controller to
  prove version/group/select/reload error mapping and stream-unsupported errors.
- `internal/core/mihomo/integration_test.go` is opt-in via `MIHOMO_BINARY` and
  skips explicitly when the pinned binary is absent. `integration_ss_test.go`
  adds a real Shadowsocks end-to-end path against a deterministic local AEAD
  server. `version_test.go` proves old/unknown binaries are rejected before
  rendering. `ss_test.go` includes an independent AEAD round-trip test.

## Review remediation (2026-12-06)

`docs/reports/stage-2-review.md` found Stage 2 non-compliant. The owned adapter
and supervisor findings were fixed:

| Finding | Fix |
|---|---|
| P0-1 Shadowsocks type | `backendProxyType` maps `shadowsocks -> ss`; real pinned-binary SS integration added. |
| P0-2 restart listener | Supervisor readiness resolves `c.current.Listener.Socks5Address` under the core lock, so a listener-changing reload followed by a crash restarts on the new listener. |
| P0-3 version gate | `mihomo -v` is checked against the pinned `1.19.34` before `Start` renders; `Reload` re-checks the running controller version after apply and stops on mismatch; `Capabilities`/`Supports` are version-gated and fail closed for unknown/old binaries. |
| P1-1 stale redactor | Redactor is rebuilt for the union of active and candidate nodes before reload validation/apply, kept through rollback, and narrowed on commit; log streams resolve the current redactor per line. |
| P1-2 probe status | Successful probe results take `StatusCode` from a successful sample, not a later failed sample. |
| P1-3 healthcheck semantics | Adapter `ProbeFailureRejected` behavior is unchanged; scheduled-check classification belongs to the healthcheck owner and is recorded as a handoff, not modified here. |
| P1-4 reject failure | Select/Reject/Reload/restart paths stop the core and return a joined typed error when a fail-closed reject cannot be confirmed. |
| P2-1/P2-2 option drops | Boolean-like SS `udp` is parsed strictly; inapplicable credentials/bandwidth/flow/encryption are rejected instead of ignored. |
| P2-3 port collision | Probe allocation reserves the production SOCKS port; render also rejects a collision. |
| P2-4 bounds/control | Headers, path, host/SNI, service name, credentials, extras and ALPN are bounded and control-character checked; header count/total size capped. |
| P2-5 probe race | Production-path probe serializes check/measure/re-confirm with mutations and re-checks the selection after measurement. |
| P2-6 stale generation | `Reload` rejects a generation older than the active one. |
| P3-1 socket mode | Readiness re-applies `0700` dir / `0600` socket and cache modes on every spawn. |
| P3-2 stale socket | A live/unknown/timeout controller socket is never unlinked; only a refused/dead socket is removed. |
| P3-3 supervisor wait | Pipe scanners are joined before `cmd.Wait`. |
| P3-4 resource bounds | Lifecycle watchers, concurrent streams, probe samples and probe response headers are capped. |
| P3-5 stream body | Non-200 stream responses are drained and closed. |
| P3-6 stop ownership | `Stop` retains the runtime lock/socket and reports an error unless child termination is confirmed. |

The existing integration test was expanded with a real, deterministic local
Shadowsocks AEAD upstream and controlled HTTPS endpoints. It now verifies a
**successful** production SOCKS path with exact status, standby isolation, no
direct leak while rejected, a listener-changing reload, and restart after that
reload on the new listener. Remote XHTTP/Hysteria2 endpoints remain optional and
unverified without credentials.

## Cross-stage parser → adapter contract (Stage 3 review P0)

`docs/reports/stage-3-review.md` found the parser→adapter handoff broken. The
adapter side was fixed against the now-authoritative
`docs/reports/parser-adapter-contract.md`:

| Stage 3 review finding | Adapter fix |
|---|---|
| P0-1 common options rejected (`udp`, `tfo`, `mptcp`, `ip-version`, `interface-name`, `routing-mark`, `dialer-proxy`) | `udp`/`tfo`/`mptcp`/`ip-version`/`interface-name`/`routing-mark` map exactly; `interface-name`/`routing-mark` render with privilege warnings. `dialer-proxy` is rejected (see re-review N1). |
| P0-1 `spx`, `packetEncoding`, `alterId` | `spx` is rejected with an actionable reason (see re-review N5); `packetEncoding` and `alterId` render exactly. |
| P0-1 XHTTP extras (`xhttp.*`, reuse/download settings) | `xhttp-opts` is merged from the typed transport fields and validated `xhttp.*` extras, including bounded/recursively validated JSON `reuse-settings`/`download-settings`. |
| P0-1 Hysteria2 advanced options and `pinSHA256` | Advanced integer options and `bbr-profile` render exactly; `pinSHA256` is rejected by the parser and flagged by the adapter (the pinned backend cannot enforce a pin). |
| P0-2 TUIC transport | Parser now emits `tcp`; the adapter accepts `tcp` (and the legacy `quic` marker) and renders no `network` for `tuic`, `hysteria2` or `ss`. |
| P0-3 `Supports` vs render | `Supports`/`Validate` now run the same renderer as `Start`/`Reload`; `Supports == true` implies `buildProxy` success (tested for every fixture node). SS `udp=true` is now genuinely supported and rendered. |
| P0-5 node limit | `core.FactoryConfig` gained an additive `MaxNodes` field; `mihomo.Factory.New` forwards it; `Capabilities.MaxNodes` reports the effective value; values above the hard cap 512 are rejected explicitly. `Validate` returns an actionable capacity message. |

New adapter tests import the neutral parser (no cycle) and parse the real TASK
fixtures (`vless_xhttp_reality.txt`, `hysteria2.txt`, `clash.yaml`,
`uri-list.txt`, base64 variants), then assert `Supports`→`Validate`→render
agreement, exact option mapping, TUIC transport, SS `udp`, Hysteria2 advanced
options, XHTTP reuse/download settings, WS early data and `name-cert-verify`.

`TestPinnedMihomoAcceptsParserFixtureConfig` (opt-in `MIHOMO_BINARY`) renders the
fixture-derived pool plus TUIC/WS/Hysteria2 advanced nodes and runs the real
pinned `mihomo -t`, which accepts the exact schema.

Contract-document gap reported to the Stage 3 owner: the parser currently emits
`ws.max-early-data`, `ws.early-data-header-name` and `name-cert-verify`, which
the contract document does not list. The adapter maps all three faithfully
(`ws-opts.max-early-data`, `ws-opts.early-data-header-name`,
`name-cert-verify`); the document should either list them or the parser should
reject them.

## Re-review remediation (Stage 2 re-review N1–N11)

`docs/reports/stage-2-rereview.md` confirmed the original review as PASS and
reported one new P1 blocker plus residuals. Fixed on the adapter/supervisor side:

| ID | Fix |
|---|---|
| N1 `dialer-proxy` | Every provider value is rejected with an actionable reason. `Supports` is false for that node only, so it cannot invalidate the rest of the pool. `Validate` rejects it if it still reaches the runtime. A pinned `mihomo -t` test proves a dangling reference is rejected by the backend, justifying the adapter rejection. |
| N2 JSON controls | `reuse-settings`/`download-settings` are decoded from a single object (trailing JSON rejected); every decoded scalar is re-validated for C0/C1/DEL and Unicode line separators, host/header token rules and size bounds; header count/total size bounded. |
| N3 download `skip-cert-verify` | Rendered only when explicitly true and surfaced as a warning. |
| N4 VMess cipher | `ProtocolOptions.Encryption` maps to `cipher` (`none`, `zero`, `aes-128-cfb`, `aes-128-gcm`, `chacha20-poly1305`), absent → `auto`; unknown ciphers rejected. The allowlist mirrors pinned sing-vmess. |
| N5 VLESS `spx` | Rejected with an actionable reason instead of warning-only support; the `vless_xhttp_reality` fixture is truthfully unsupported while the remaining fields map when `spx` is absent. |
| N6 fingerprint key | Verified against pinned source: Trojan/TUIC/Hysteria2 use `fingerprint`; VLESS/VMess use `client-fingerprint`. Tests cover all five. `mihomo -t` ignores unknown keys, so runtime application is documented as unverified (source-verified only). |
| N7 capacity | Values above the hard cap 512 are rejected explicitly by `New`/`Factory.New` rather than silently clamped; `Capabilities.MaxNodes` reports the effective value. Config validation now enforces 1..512 (`internal/config/validate.go`), so configured and effective values agree. |
| N8 docs | This report and the ledger updated (advanced XHTTP and `udp:true` acceptance, version post-apply reload check, new tests). |
| N9 production probe lock | `Probe` caps the caller timeout at the adapter `ProbeTimeout`, bounding how long `opMu` can be held; `boundedProbeTimeout` is unit-tested. The serialization itself is intentional (atomic check/measure/re-confirm). |
| N10 `failStart` lock | `finishFailedStart` keeps the runtime lock and controller socket when `sup.Stop` does not confirm child exit, returning a joined typed error; `Stop`/`failClosedAndStop` already did this. Unit-tested. |
| N11 strictness | Trailing JSON rejected; C1 controls and Unicode separators rejected; `packetEncoding` and `bbr-profile` enum-validated. |
| P3-4 bounds | Supervisor output-queue drop and line bounds are now exercised by tests, in addition to the adapter watcher/stream/sample/header caps. |

### Final-review remediation (F1, M1–M7)

`docs/reports/stage-2-final-review.md` confirmed the original review and N1–N11
as resolved except the F1 cross-field blocker. Fixed:

| ID | Fix |
|---|---|
| F1 XHTTP cross-field | `planNode` now calls `validateXHTTPCrossFields` before `Supports` can be true. It rejects `mode: stream-one` with `download-settings`, a REALITY security mode (explicit download `reality-opts` or inherited node REALITY) with effective download TLS false, and HTTP/3 (`alpn: ["h3"]`) with TLS false or REALITY. Effective TLS/ALPN/security inherit from the node exactly as the pinned `xhttp` transport does. A rejected node is excluded per-node and never rendered. |
| M1 explicit VMess `auto` | Added to the cipher allowlist; explicit `auto` renders `auto`. |
| M2 h3 + `tls:false` | Covered by F1 even though pinned `-t` accepts it; the regression test documents that `-t` gap. |
| M3 retained-lock recovery | `Stop` now attempts supervisor termination and releases the retained lock/socket once child exit is confirmed, instead of returning early when `started == false`. Ownership is only released on confirmed exit. |
| M4 stale capacity doc | Updated: config validation enforces `core.max_nodes` 1..512, so configured and effective values agree. |
| M5 `name-cert-verify` | Pinned source passes this value as the x509 `DNSName` to `NewNameCertVerifier`; it is a concrete verification name, not a wildcard pattern. Rejecting wildcards/underscores is intentional and security-conservative (a wildcard cert is verified by passing the concrete host). |
| M6 spx/dialer-proxy | Deliberate per-node incompatibility trade-off, documented; the rest of the pool remains usable. |
| M7 resource caps | Added deterministic tests for `maxProbeSamples`, `maxStreams` and `maxLifecycleWatchers`. |

Cross-field source derivation (pinned v1.19.34): `adapter/outbound/vless.go`
rejects `stream-one` with download-settings and a download security mode with
TLS disabled; `transport/xhttp/client.go` selects HTTP/3 only for exactly
`alpn == ["h3"]`, and the QUIC dialer rejects TLS-disabled and REALITY HTTP/3 at
runtime (which `mihomo -t` does not catch).

## Startup cache / final-architecture I2 closure

`docs/reports/final-architecture-review.md` I2 observed that
`profile.store-selected: true` let the pinned binary restore a previously
selected node at process start, while the SOCKS listener could already be bound
and before readiness confirmed `REJECT`. The audit used v1.19.3; this closure was
verified against the pinned v1.19.34 source and the real pinned binary.

Pinned source (v1.19.34):

- `hub/executor/executor.go` `updateProfile`: `patchSelectGroup` (which calls
  `ForceSet`) runs only when `profile.store-selected` is true.
- `component/profile/cachefile/cache.go`: `SelectedMap` returns nil and
  `SetSelected` no-ops when `StoreSelected` is false.

Guarantees now:

- Rendered config sets `profile.store-selected: false`, so a cached selection is
  never read and never written. The group's `default-selected`/first member is
  `REJECT`, so the initial route is fail-closed before any controller call.
- `Start` removes a stale `cache.db` before spawning. On supervisor restart the
  config still disables restore, so even a cache file re-installed while running
  cannot route.
- Readiness still confirms `REJECT` and verifies the listener; the daemon owns
  the desired node in its DB and performs a fresh selection round.

Evidence (`TestStartupIgnoresLegacyCachedSelection`, opt-in pinned):

1. Runs the real pinned binary with `store-selected: true`, selects the SS node,
   stops, and keeps the resulting `cache.db` (legacy persisted state).
2. Installs that cache in the adapter runtime dir, then starts the adapter while
   continuously polling the production SOCKS endpoint with real HTTPS requests.
   The local SS upstream counts accepted connections; it records zero until an
   explicit `Core.Select`. Readiness reports `REJECT` (`ErrNoSelection`).
3. Re-installs the legacy cache path, `SIGKILL`s the core, and polls production
   through the supervisor restart. The SS upstream still records zero new
   connections until an explicit `Select` after readiness.
4. `TestPinnedStoreSelectedRestoresLegacySelectionControl` is a negative control:
   the pinned binary with `store-selected: true` and the same legacy cache does
   restore the node and route before any `PUT`, proving the poller is sensitive
   and that `store-selected: false` is what closes the window.

Precise remaining guarantee/limit: this closes the *core cache* window. The
daemon's own persisted "last selected" value is advisory only; the adapter never
restores it, and a new core always starts on `REJECT` until the daemon calls
`Select`. No remote endpoint was contacted; the routing evidence uses the local
deterministic Shadowsocks AEAD upstream.

### I2 harness stability (flake root cause and fix)

The independent verifier observed the pinned I2 tests failing intermittently
(5 race runs: 2 pass / 3 fail; non-race 2 of 3 fail) at
`startup_failclosed_test.go:253/403 legacy selectProxy() 404 Resource not found`
and one `group() not_found`.

Root cause: the test harness waited only for `GET /version` before issuing
`PUT /proxies/KURCL`. The pinned binary registers the controller `/version`
route before the `KURCL` selector group appears in `/proxies`, so the harness
raced group registration. This was a test-harness readiness bug, not a product
defect: the adapter's real readiness path (`Start`) verifies the controller,
confirms `REJECT`, and verifies the SOCKS CONNECT path before reporting ready,
and the product zero-upstream poller was never weakened.

Fix (test-only):

- `waitForSelectorGroup` polls `GET /proxies/KURCL` with bounded context and
  exponential backoff until the group exists and `all` contains both `REJECT`
  and the expected `k_<node-id>` proxy; no fixed readiness sleep.
- After `PUT`, `waitForGroupSelection` polls until `now` equals the expected
  node (bounded), so the selection is confirmed rather than assumed.
- `waitForCacheSelection` polls the bbolt `cache.db` bytes for the group and
  selected proxy name before `SIGTERM`, confirming the legacy selection is
  actually persisted; the stop wait is bounded (`SIGTERM`, then `SIGKILL`).
- The negative control also waits for the SOCKS listener handshake and then a
  real proxied request with bounded retry (no selection mutation), because the
  listener can accept a greeting a few ms before its CONNECT path is warm. The
  control still never issues a `PUT`, so it still proves the cached selection
  routes; the product poller and its zero-upstream assertions are unchanged.
- The product test's post-`Select` and post-restart routing probes use the same
  bounded `probeUntilSuccess` helper, because the first routed request after a
  selection change can transiently fail while the outbound path warms. The
  strict zero-upstream poller and its pre-`Select` assertions are unchanged, and
  `probeUntilSuccess` still fails if routing never succeeds.

Evidence after the fix (pinned `v1.19.34`, same verified binary):

```text
$ MIHOMO_BINARY=... go test -race -count=10 -timeout 180s \
    -run 'TestStartupIgnoresLegacyCachedSelection|TestPinnedStoreSelectedRestoresLegacySelectionControl' \
    ./internal/core/mihomo
ok   (3 consecutive batches, 30 race iterations)

$ MIHOMO_BINARY=... go test -count=10 -timeout 180s \
    -run 'TestStartupIgnoresLegacyCachedSelection|TestPinnedStoreSelectedRestoresLegacySelectionControl' \
    ./internal/core/mihomo
ok

$ MIHOMO_BINARY=... go test -race -count=3 -timeout 180s ./internal/core/mihomo
ok   (full adapter package, all pinned integration included)
```

No product behavior changed in this fix; only the startup integration test
harness readiness and its report were updated.

## Verification (exact commands/results)

Environment: Go `go1.27.4-X:nodwarf5 linux/amd64`; Mihomo
`Mihomo Meta v1.19.34 linux amd64 with go1.26.11`; release archive SHA-256
`223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`
(verified before execution; binary kept only under `/tmp/opencode`).

```text
$ go build ./internal/supervisor ./internal/core/mihomo
exit 0

$ go test -count=1 ./internal/supervisor ./internal/core/mihomo ./internal/boundarytest
ok   github.com/Technik12345/kurcl/internal/supervisor       0.340s
ok   github.com/Technik12345/kurcl/internal/core/mihomo      2.098s
ok   github.com/Technik12345/kurcl/internal/boundarytest     0.002s

$ go vet ./internal/supervisor ./internal/core/mihomo ./internal/boundarytest
exit 0 (no output)

$ go test -race -count=1 ./internal/supervisor ./internal/core/mihomo ./internal/boundarytest
ok   github.com/Technik12345/kurcl/internal/supervisor       1.369s
ok   github.com/Technik12345/kurcl/internal/core/mihomo      3.229s
ok   github.com/Technik12345/kurcl/internal/boundarytest     1.016s

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -run 'TestMihomoIntegration|TestMihomoShadowsocksEndToEnd' ./internal/core/mihomo
ok   github.com/Technik12345/kurcl/internal/core/mihomo      2.294s

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -race -count=1 -run 'TestMihomoIntegration|TestMihomoShadowsocksEndToEnd' ./internal/core/mihomo
ok   github.com/Technik12345/kurcl/internal/core/mihomo      3.411s

$ go test -count=1 ./api ./internal/archtest ./internal/core ./internal/core/fake \
    ./internal/node ./internal/selector
ok   github.com/Technik12345/kurcl/api                        0.005s
ok   github.com/Technik12345/kurcl/internal/archtest          0.004s
ok   github.com/Technik12345/kurcl/internal/core              0.004s
ok   github.com/Technik12345/kurcl/internal/core/fake         0.004s
ok   github.com/Technik12345/kurcl/internal/node              0.005s
ok   github.com/Technik12345/kurcl/internal/selector          0.298s
```

Re-review (N1–N11) verification at the remediation commit:

```text
$ go build ./internal/supervisor ./internal/core/mihomo ./internal/subscription/parser
exit 0

$ go test -count=1 -timeout 120s ./internal/core/mihomo ./internal/supervisor \
    ./internal/boundarytest ./internal/core ./internal/archtest ./internal/subscription/parser
ok   github.com/Technik12345/kurcl/internal/core/mihomo      2.211s
ok   github.com/Technik12345/kurcl/internal/supervisor       0.416s
ok   github.com/Technik12345/kurcl/internal/boundarytest     0.015s
ok   github.com/Technik12345/kurcl/internal/core             0.015s
ok   github.com/Technik12345/kurcl/internal/archtest         0.026s
ok   github.com/Technik12345/kurcl/internal/subscription/parser 0.029s

$ go vet ./internal/core/mihomo ./internal/supervisor ./internal/boundarytest \
    ./internal/core ./internal/subscription/parser
exit 0 (no output)

$ go test -race -count=1 -timeout 180s ./internal/core/mihomo ./internal/supervisor \
    ./internal/boundarytest ./internal/core ./internal/subscription/parser
ok   github.com/Technik12345/kurcl/internal/core/mihomo      3.345s
ok   github.com/Technik12345/kurcl/internal/supervisor       1.395s
ok   github.com/Technik12345/kurcl/internal/boundarytest     1.030s
ok   github.com/Technik12345/kurcl/internal/core             1.016s
ok   github.com/Technik12345/kurcl/internal/subscription/parser 1.043s

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -timeout 180s \
    -run 'TestPinnedMihomo|TestMihomoShadowsocksEndToEnd|TestMihomoIntegration' \
    ./internal/core/mihomo
ok   github.com/Technik12345/kurcl/internal/core/mihomo      2.314s

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -race -count=1 -timeout 180s \
    -run 'TestPinnedMihomo|TestMihomoShadowsocksEndToEnd|TestMihomoIntegration' \
    ./internal/core/mihomo
ok   github.com/Technik12345/kurcl/internal/core/mihomo      3.387s
```

Final-review (F1) verification at the remediation commit:

```text
$ go test -count=1 -timeout 120s ./internal/core/mihomo ./internal/supervisor \
    ./internal/boundarytest ./internal/core ./internal/archtest ./internal/subscription/parser
ok   github.com/Technik12345/kurcl/internal/core/mihomo      2.1s
ok   github.com/Technik12345/kurcl/internal/supervisor       ...
ok   github.com/Technik12345/kurcl/internal/boundarytest     ...
ok   github.com/Technik12345/kurcl/internal/core             ...
ok   github.com/Technik12345/kurcl/internal/archtest         ...
ok   github.com/Technik12345/kurcl/internal/subscription/parser ...

$ go vet (same set)   exit 0
$ go test -race -count=1 -timeout 180s (same set)   PASS

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -timeout 120s \
    -run 'TestPinnedMihomo|TestMihomoShadowsocksEndToEnd|TestMihomoIntegration' \
    ./internal/core/mihomo
ok   github.com/Technik12345/kurcl/internal/core/mihomo      ...
```

`TestXHTTPCrossFieldSupportsAgreement` covers the full matrix of
`auto`/`packet-up`/`stream-up`/`stream-one` × download present/absent ×
download TLS true/false/inherit × TLS/REALITY/no-TLS × h3/h2 ALPN, asserting
`Supports == true` implies render/Validate success and every rejected node never
produces a runtime config. `TestPinnedMihomoXHTTPCrossFieldRegressions` proves the
pinned `-t` rejection for `stream-one`+download and REALITY+TLS-off, documents
that h3+TLS-off passes `-t` yet is runtime-invalid, and asserts every
adapter-supported combination renders and passes the pinned `-t`.

Startup cache closure at the same commit:

```text
$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -timeout 180s \
    -run 'TestStartupIgnoresLegacyCachedSelection|TestPinnedStoreSelectedRestoresLegacySelectionControl' \
    ./internal/core/mihomo
--- PASS: TestStartupIgnoresLegacyCachedSelection (0.50s)
--- PASS: TestPinnedStoreSelectedRestoresLegacySelectionControl (0.12s)
ok   github.com/Technik12345/kurcl/internal/core/mihomo

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -race -count=1 -timeout 180s \
    -run 'TestStartupIgnoresLegacyCachedSelection|TestPinnedStoreSelectedRestoresLegacySelectionControl' \
    ./internal/core/mihomo
ok   github.com/Technik12345/kurcl/internal/core/mihomo
```

The real-binary integration test verifies:

- Start readiness, version, PID and fail-closed initial selection.
- Runtime directory `0700` and controller socket `0600`.
- `Selected` returns `ErrNoSelection` before selection and after `Reject`.
- Production-path probe is `rejected` while fail-closed.
- `Select` confirms the requested node; standby probes do not change it.
- Membership reload preserves the active selection; removing it rejects.
- Invalid candidates fail with `ErrInvalidConfig` without stopping the core.
- A reload that breaks the production listener rolls back and restores both the
  listener and the selected node.
- `SIGKILL` of the core restarts under supervision and returns to a ready,
  fail-closed state with no selection.
- Logs, traffic and lifecycle streams are available.
- Real Shadowsocks (`type: ss`) outbound through a deterministic local AEAD
  upstream: successful production SOCKS path with exact 204 status, standby
  probe isolation, no direct leak while rejected, listener-changing reload and
  restart after that reload on the new listener, socket mode re-tightened to
  `0600`, and reloaded credentials redacted.

Repository-wide verification was also run against a clean extraction of the
Stage 2 commit tree (which includes the concurrently committed Stage 4
healthcheck package but not untracked Stage 3 work-in-progress):

```text
$ go test -count=1 ./...
ok   github.com/Technik12345/kurcl/api                        0.005s
?    github.com/Technik12345/kurcl/api/gen/kurcl/v1            [no test files]
ok   github.com/Technik12345/kurcl/internal/archtest          0.003s
ok   github.com/Technik12345/kurcl/internal/boundarytest      0.004s
ok   github.com/Technik12345/kurcl/internal/core              0.003s
ok   github.com/Technik12345/kurcl/internal/core/fake         0.003s
ok   github.com/Technik12345/kurcl/internal/core/mihomo       2.087s
ok   github.com/Technik12345/kurcl/internal/healthcheck       0.068s
ok   github.com/Technik12345/kurcl/internal/node              0.006s
ok   github.com/Technik12345/kurcl/internal/selector          0.297s
ok   github.com/Technik12345/kurcl/internal/supervisor        0.338s

$ go vet ./...
exit 0 (no output)
```

`go test -race -count=1 ./...` on the same clean tree now passes every package,
including the concurrently owned Stage 4 healthcheck package (the earlier
`TestSchedulerBoundsConcurrencyQueueAndPerNodeOverlap` flake was fixed by its
owner before this verification):

```text
$ go test -race -count=1 ./...
ok   github.com/Technik12345/kurcl/api                        1.017s
ok   github.com/Technik12345/kurcl/internal/archtest          1.022s
ok   github.com/Technik12345/kurcl/internal/boundarytest      1.020s
ok   github.com/Technik12345/kurcl/internal/cli               1.033s
ok   github.com/Technik12345/kurcl/internal/config            1.020s
ok   github.com/Technik12345/kurcl/internal/core              1.012s
ok   github.com/Technik12345/kurcl/internal/core/fake         1.013s
ok   github.com/Technik12345/kurcl/internal/core/mihomo       3.292s
ok   github.com/Technik12345/kurcl/internal/healthcheck       1.054s
ok   github.com/Technik12345/kurcl/internal/node              1.035s
ok   github.com/Technik12345/kurcl/internal/rpc               1.108s
ok   github.com/Technik12345/kurcl/internal/selector          1.323s
ok   github.com/Technik12345/kurcl/internal/storage/sqlite    1.395s
ok   github.com/Technik12345/kurcl/internal/subscription      1.601s
ok   github.com/Technik12345/kurcl/internal/subscription/parser 1.025s
ok   github.com/Technik12345/kurcl/internal/supervisor        1.382s
ok   github.com/Technik12345/kurcl/pkg/client                 1.407s
```

Untracked Stage 3/4/5 work-in-progress in the live worktree
(`internal/app`, `internal/daemon`, `internal/events`, `internal/tui`, review
artifacts) is intentionally not part of the Stage 2 commit and was not
verified here. The clean extraction of the Stage 2 commit includes the
concurrently committed Stage 3/4/5 packages and passes.

`golangci-lint` could not run: the installed binary was built with Go 1.26 and
panics on a file requiring Go 1.27 (`file requires newer Go version go1.27`).
`go vet` was used instead.

## Limitations / unverified

- No real remote VLESS XHTTP or Hysteria2 endpoint was contacted. Adapter
  mapping is based on the pinned v1.19.34 source research; protocol
  interoperability remains unverified until opt-in credentials are available.
- Shadowsocks is runtime-tested locally (`aes-256-gcm` AEAD against the real
  pinned Mihomo). VMess, Trojan and TUIC are mapped and schema-validated by the
  pinned `mihomo -t`, but not runtime-tested end-to-end. SS 2022 ciphers and
  plugins are not tested.
- Advanced XHTTP `download-settings`/`reuse-settings` are supported with strict
  validation; Hysteria2 `ports`/hop/realm and other unmodeled options are
  rejected, not supported.
- UDP ASSOCIATE is not advertised at the listener level; a node-level
  `udp: true` is rendered for protocols whose pinned adapter supports UDP, but
  the Kurcl production listener still does not expose UDP ASSOCIATE.
- `dialer-proxy` and `spx` are rejected (see re-review N1/N5); a provider that
  requires them will mark those nodes incompatible rather than break the pool.
- XHTTP `download-settings` cross-field combinations that the pinned backend
  rejects at runtime are rejected per node (see final-review F1).
- `download-settings.name-cert-verify` is validated as a concrete x509
  verification name; wildcard patterns and underscores are rejected. The pinned
  backend passes the value as `VerifyOptions.DNSName`, so a wildcard certificate
  must be verified by naming the concrete host, not the wildcard pattern.
- Trojan/TUIC fingerprint keys are source-verified (`fingerprint`), but
  `mihomo -t` does not prove runtime application; treat runtime fingerprinting as
  unverified without a live endpoint.
- Probe measurement uses cold `GET` requests, not Mihomo's delay API. This
  avoids the v1.19.34 delay/status-mismatch problem but is not the same as the
  delay API's `HEAD` measurement; semantics are documented.
- Logs/traffic streams set up asynchronously. A missing endpoint closes the
  channel rather than returning a synchronous `ErrUnsupported`; capabilities
  advertise the streams and the real pinned endpoints were verified.
- Reload is not atomic. Mihomo `ApplyConfig` can briefly suspend handling and
  can disrupt sessions; rollback is best-effort and may fail, in which case the
  adapter reports `CORE_ERROR` and rejects production.
- Crash recovery rejects production and leaves reselection to the Stage 4
  daemon/selector; the adapter does not restore a desired node by itself.
- The composition root does not exist yet. The boundary test allows only
  `cmd/kurcld`, `internal/app` and `internal/wiring` (plus the adapter and test
  files) to import the concrete adapter.
- One probe listener per node bounds the default pool at 128 and the hard cap at
  512, consuming a loopback port per node. Larger pools need a different probe
  strategy.
- `ProbeFailureRejected` on scheduled production checks is still a normal
  `ProbeResult`; whether that should be node-unhealthy or a local-path error is
  a healthcheck-owned semantic decision. Adapter `Checker.Verify` behavior is
  unchanged. Routed to the health agent, not modified in Stage 2.
- Only the pinned `1.19.34` binary is accepted. An operator upgrading Mihomo
  must update the adapter's required version after re-verification; there is no
  best-effort range.
- The local Shadowsocks test covers TCP AEAD only; it does not prove remote
  provider interoperability or UDP.
- Full repository verification must be rerun after concurrent Stage 3/4 work
  lands.

## Decisions and assumptions

- `gopkg.in/yaml.v3 v3.0.1` is the YAML encoder; generated YAML is a strict
  typed subset, not a passthrough of provider content.
- Backend proxy types are mapped explicitly; Shadowsocks renders as `type: ss`.
- The configured binary must report the pinned `1.19.34`; version is checked
  before `Start` render and re-checked against the running controller after
  `Reload` apply; capabilities are version-gated.
- XHTTP `download-settings` cross-field constraints are enforced before
  `Supports` is true: `stream-one` + download, REALITY with effective TLS false,
  and HTTP/3 with TLS false or REALITY are rejected per node. These mirror the
  pinned transport-construction checks that `mihomo -t` does not catch.
- Reload installs a redactor for the union of active and candidate credentials
  before validation, keeps it through rollback, and narrows it on commit.
- Fail-closed rejection that cannot be confirmed stops the supervised core and
  returns a typed error rather than assuming production is closed.
- Probe listeners are pre-provisioned at Start/Reload so standby probes never
  mutate production configuration.
- The production listener is verified with a full SOCKS5 CONNECT only while
  fail-closed; post-reload verification uses a handshake to avoid routing a
  probe through the selected node.
- `Reject` is Mihomo's built-in `REJECT` proxy; no listener stop is needed.
- Backoff defaults: 500 ms initial, 30 s maximum, factor 2, reset after 60 s.
- Runtime defaults: start 30 s, stop 10 s, API 5 s, probe 10 s, max 128 nodes.
