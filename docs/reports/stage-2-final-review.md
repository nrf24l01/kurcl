# Stage 2 Final Review — Mihomo adapter and generic supervisor

Reviewed: `2ec1745` (`fix(stage2): validate XHTTP download-settings cross-field
constraints`), plus test-only harness commits `58d23e2` (I2 startup readiness
race) and `e4bc78e` (post-Select routing warmup), on top of the previously
reviewed `a316725` / `15b9a5c` / `3295977`, with `docs/reports/stage-2.md`,
`docs/reports/stage-2-rereview.md`, `docs/reports/parser-adapter-contract.md`
(`d762e5e`) and the config contract (`core.max_nodes` 1..512).
Review date: 2026-12-06
Scope: Stage 2 adapter/supervisor plus the parser → adapter contract, the
`core.Probe` / healthcheck boundary, and the I2 startup fail-closed test harness.
No implementation file was changed by this review. No subagents. Storage/RPC/TUI/
daemon internals were not expanded; the client rename to `kurctctl` is outside
the adapter and does not affect it.

## Verdict

- **F1 is CLOSED.** The XHTTP `download-settings` cross-field combinations that
  could previously be reported supported and then invalidate the whole runtime
  config are now rejected per node before `Supports` can return true. Effective
  TLS/ALPN/security inheritance matches the pinned v1.19.34 `xhttp` construction
  path, and the pinned binary evidence agrees.
- **Overall Stage 2 adapter/supervisor: PASS** for the reviewed scope.
- **I2 startup fail-closed harness: stable, assertion-preserving.** The harness
  readiness race is fixed test-only; the strict pre-`Select` zero-upstream
  poller and restart assertions are unchanged, and the post-`Select` retry does
  not touch selection. Targeted re-runs pass; the author-reported high-count
  evidence is qualified below.
- **Code quality: PASS with non-blocking residuals.** Fail-closed routing,
  private runtime files, serialized mutations, rollback, exact-status cold
  probes, process-group supervision and stream cancellation remain coherent.
  No blocking finding remains; the residuals are documented trade-offs and
  unverified remote interoperability, not defects in the reviewed code.

## Verification performed (targeted; scoped evidence reused where valid)

```text
$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -timeout 300s \
    ./internal/core/mihomo ./internal/supervisor \
    ./internal/subscription/parser ./internal/boundarytest
ok  internal/core/mihomo          5.792s
ok  internal/supervisor          0.397s
ok  internal/subscription/parser 0.028s
ok  internal/boundarytest        0.025s

$ go vet ./internal/core/mihomo ./internal/supervisor ./internal/subscription/parser
exit 0

$ go test -race -count=1 -timeout 240s ./internal/core/mihomo ./internal/supervisor
ok  internal/core/mihomo          3.413s
ok  internal/supervisor          1.405s
```

New final-review tests (all pass, real pinned binary where required):

```text
TestXHTTPCrossFieldSupportsAgreement          (54 subtests: 48 base matrix + 6 targeted)
TestXHTTPCrossFieldBadNodeDoesNotInvalidatePool
TestExplicitVMessAutoAccepted
TestResourceBoundsDeterministic
TestStopReleasesRetainedLockAfterConfirmedExit
TestFailedStartRetainsLockWhenStopUnconfirmed
TestPinnedMihomoXHTTPCrossFieldRegressions    (29 subtests: 26 supported renders + 3 rejections; 30 test runs with the parent)
```

Reviewer-side adversarial checks (detached worktree, no repo changes):

```text
node TLS ALPN [h3] + download tls:false          -> unsupported (HTTP/3 requires TLS)
node REALITY + download alpn [h3] + tls:true     -> unsupported (HTTP/3 does not support REALITY)
node REALITY + download alpn [h3] + tls inherit  -> unsupported (HTTP/3 does not support REALITY)
node TLS ALPN [h3] + download inherit            -> supported (QUIC download; pinned -t accepts)
```

Pinned source cross-checks:

- `transport/xhttp/client.go` v1.19.34 selects HTTP/3 only for
  `len(alpn) == 1 && alpn[0] == "h3"` (case-sensitive); `isHTTP3ALPN` matches
  exactly.
- `adapter/outbound/vless.go` computes `downloadTLS`/`downloadALPN`/security
  with `lo.FromPtrOr` inheritance from the node, rejects `stream-one` with
  download-settings, rejects a download security mode with TLS disabled, and
  rejects HTTP/3 with TLS disabled or REALITY at transport construction.

## F1 closure analysis

**Implementation:** `planNode` calls `validateXHTTPCrossFields` after
`buildExtraProxy` and before the plan is built (`nodes.go:175,223-277`), so
`Supports`, `Validate`, `renderRuntime` and `Start`/`Reload` all see the same
rejection.

Rejected combinations:

- `Transport.Mode == "stream-one"` with `download-settings` present
  (pinned: `xhttp mode "stream-one" cannot be used with download-settings`).
- Effective download security REALITY (explicit download `reality-opts` or
  inherited node REALITY) with effective download TLS false
  (pinned: `xhttp download-settings: REALITY requires TLS`).
- Effective download ALPN exactly `["h3"]` with TLS false
  (pinned runtime: `xhttp HTTP/3 requires TLS`) or with REALITY
  (pinned runtime: `xhttp HTTP/3 does not support REALITY`).

**Inheritance parity:** the adapter mirrors the pinned construction:

| Setting | Pinned v1.19.34 | Adapter |
|---|---|---|
| download TLS | `lo.FromPtrOr(ds.TLS, node TLS)` | node mode TLS/REALITY, overridden by explicit download `tls` |
| download ALPN | `lo.FromPtrOr(ds.ALPN, node ALPN)` | node `Security.ALPN`, overridden by explicit download `alpn` |
| download security | inherited node REALITY or explicit download `reality-opts` | same |
| HTTP/3 selector | exactly one ALPN value `h3` | `isHTTP3ALPN` same exact match |

**Pool isolation:** a rejected node returns `Supports=false` with an actionable
reason; the daemon `filterSupported` excludes only that node; `Validate` and
render reject it; `TestXHTTPCrossFieldBadNodeDoesNotInvalidatePool` proves a
supported node still validates alongside a rejected one. The pinned regression
proves `stream-one`+download and REALITY+TLS-off are rejected by `-t`, and that
h3+TLS-off passes `-t` but is correctly rejected by the adapter because the
runtime transport would fail.

**Trust boundary:** the new checks only inspect allowlisted, proxy-scoped
`xhttp-opts` values. They add no top-level Mihomo keys and do not weaken the
existing typed-YAML boundary; no arbitrary rules/listeners/providers can be
injected.

## Stop / retained-lock fix

`Stop` now handles the `!started` retained-failure state instead of returning
early (`lifecycle.go:237-288`):

- It snapshots the retained supervisor/API/lock and, when present, attempts
  `sup.Stop` on a bounded context.
- On unconfirmed termination it keeps the lock/socket, records `StateError`, and
  returns a typed error.
- On confirmed exit it releases the lock and socket, clears retained state and
  reports `StateStopped`.

Tests cover both branches (`TestFailedStartRetainsLockWhenStopUnconfirmed`,
`TestStopReleasesRetainedLockAfterConfirmedExit`). The daemon reconciliation path
already calls `Stop` when the core state is not `StateStopped`, so a retained
`StateError` is released before a retry; a direct `Start` retry without `Stop`
would still fail closed on the held flock, which is acceptable.

Minor observability note: the retained-release path does not emit a lifecycle
event (the normal stop path does not either; watchers are closed). Not a
correctness issue.

## I2 startup fail-closed harness stability closure

**Product behavior unchanged.** `58d23e2` and `e4bc78e` touch only
`internal/core/mihomo/startup_failclosed_test.go` and `docs/reports/stage-2.md`.
No adapter/supervisor code changed; `renderRuntime` still emits
`profile.store-selected: false`, `Start` removes a stale `cache.db`
(`lifecycle.go:68-75`), and supervisor restart readiness still confirms `REJECT`
before readiness success.

**Root cause fixed test-only.** The legacy/control harness previously waited
only for `GET /version` before `PUT /proxies/KURCL`; the pinned binary registers
`/version` before the `KURCL` group, producing intermittent 404 / group-not-found.
The harness now:

- `waitForSelectorGroup`: bounded `GET /proxies/KURCL` until the group exists
  and `all` contains `REJECT` and the expected `k_<node-id>`.
- `waitForGroupSelection`: bounded `GET` until `now` equals the selected node.
- `waitForCacheSelection`: bounded poll of `cache.db` bytes for the group and
  selected proxy name before `SIGTERM`, with a bounded `SIGTERM`→`SIGKILL` stop.
- Negative control: bounded SOCKS greeting wait, then a real proxied request with
  bounded retry and no selection mutation, so it still proves cached restore.

**Fail-closed assertions unchanged (verified against the diff).**

- `productionPoller` and `stopAndCheck` are untouched: they capture
  `baseline := ss.Connections()`, hammer production with raw `probeNode` requests
  before/through readiness, set `violated` when `ss.Connections() > baseline`,
  and fail if `attempts == 0`.
- Startup still asserts `ss.Connections() == 0` before any `Select`, then
  `Selected()` is `ErrNoSelection`, then explicit `Select` routes.
- Restart still asserts no new SS connections beyond the captured baseline
  during the kill/restart window, `Selected()` is `ErrNoSelection`, then explicit
  `Select` routes.
- The only `e4bc78e` change is two post-`Select` probes
  (`probeNode` → `probeUntilSuccess`); `probeUntilSuccess` issues no selection
  mutation and still fails if routing never succeeds within 30s.

**Reviewer-side targeted verification** (pinned
`/tmp/opencode/kurcl-stage2/mihomo`, verified `v1.19.34`):

```text
$ MIHOMO_BINARY=... go test -count=3 -timeout 300s \
    -run 'TestStartupIgnoresLegacyCachedSelection|TestPinnedStoreSelectedRestoresLegacySelectionControl' \
    ./internal/core/mihomo
PASS (3/3 iterations; 6 test runs)

$ MIHOMO_BINARY=... go test -race -count=2 -timeout 300s \
    -run 'TestStartupIgnoresLegacyCachedSelection|TestPinnedStoreSelectedRestoresLegacySelectionControl' \
    ./internal/core/mihomo
PASS (2/2 iterations; 4 test runs)
```

The higher-count evidence in `docs/reports/stage-2.md` (race `count=10` ×3
batches = 30 iterations, non-race `count=10`, full adapter race `count=3`) was
authored with the same verified binary; this review reuses it as reported
evidence and independently re-ran the targeted subset above, not the full
counts.

**Harness quality note.** `waitForCacheSelection` is a raw-byte heuristic. A
controlled check with the pinned binary and `store-selected: true` but no
selection produced a `cache.db` containing neither `KURCL` nor the proxy name, so
the check is meaningful for this scenario (single proxy, `store-fake-ip: false`).
It is not a structural bbolt assertion, so a future cache layout with incidental
matches would need a real reader. Non-blocking.

## M1–M7 disposition

| ID | Status | Note |
|---|---|---|
| M1 explicit VMess `auto` | **Resolved** | `auto` added to the cipher allowlist; explicit `auto` renders `auto`; tested. |
| M2 h3 + `tls:false` | **Resolved via F1** | Adapter rejects; pinned `-t` gap documented by the regression test. |
| M3 retained-lock recovery | **Resolved** | `Stop` confirms termination and releases only on success; tested. |
| M4 stale capacity doc | **Resolved** | `docs/reports/stage-2.md` updated; config validation enforces 1..512. |
| M5 `name-cert-verify` strictness | **Resolved as documented** | Pinned passes the value as an x509 `DNSName`; host-like validation is intentional and security-conservative. |
| M6 `spx`/`dialer-proxy` trade-off | **Accepted, non-blocking** | Per-node incompatibility is honest and keeps the pool usable; documented. |
| M7 resource caps | **Resolved** | Deterministic tests cover `maxProbeSamples`, `maxStreams` and `maxLifecycleWatchers`. |

## Residual non-blocking items

- **Fingerprint runtime application is unverified.** The `fingerprint` vs
  `client-fingerprint` keys are source-verified against pinned Trojan/TUIC/
  VLESS/VMess structs, but `mihomo -t` ignores unknown keys; no live endpoint
  proves runtime application. Documented.
- **Remote interoperability remains unverified.** No real VLESS XHTTP or
  Hysteria2 endpoint was contacted; VMess/Trojan/TUIC are schema-validated, and
  Shadowsocks is tested only for `aes-256-gcm` TCP AEAD.
- **M6 trade-off.** `spx` and any `dialer-proxy` value mark the node
  incompatible; real provider nodes that require them are excluded rather than
  broken. Deliberate and documented.
- **Minor test-coverage gap.** The matrix covers download ALPN overrides and the
  main h3 node ALPN separately; the inherited-node-ALPN `h3` combinations
  (e.g. node REALITY + inherited `h3`) are handled by the same code but are not
  a named matrix row. Reviewer-side probes confirmed the behavior.
- **Evidence counts.** The docs describe the matrix and pinned regressions
  without numeric claims; actual subtests are 54 matrix (48 base + 6 targeted)
  and 29 pinned subtests (26 supported renders + 3 rejections), i.e. 48 base
  matrix cases and 30 pinned test runs including the parent. The report prose
  itself makes no numeric claim, though its matrix wording is imprecise (see
  above).
- **I2 cache check is a byte heuristic.** `waitForCacheSelection` matches raw
  `cache.db` bytes rather than reading bbolt structurally. It was confirmed to be
  negative before selection in this scenario, so it is meaningful here; a future
  cache layout with incidental matches would need a real reader.
- **I2 high-count evidence is author-reported.** The targeted subset was
  re-run here (non-race `count=3`, race `count=2`, all pass); the race
  `count=10`×3 / non-race `count=10` / full-adapter race `count=3` claims in
  `docs/reports/stage-2.md` were reused as reported evidence, not independently
  reproduced at those counts.
- **Matrix wording is imprecise.** `docs/reports/stage-2.md` describes the
  matrix as crossing modes × download × TLS/REALITY × h3/h2 ALPN, which reads as
  a full ALPN cross product. The actual test is 48 base cases (4 modes × 3
  securities × 4 download variants, ALPN fixed at h2) plus 6 targeted
  ALPN/REALITY cases = 54 subtests. The test coverage is adequate; only the prose
  overstates the cross product.

## Compliance matrix (Stage 2 scope)

| Area | Result |
|---|---|
| Fail closed, no `DIRECT` production choice | PASS |
| Startup ignores legacy `store-selected` cache (real pinned binary) | PASS; zero upstream before explicit `Select` and across restart |
| Probe routing / `VerifyProductionPath` semantics | PASS (healthcheck boundary matches) |
| Private runtime dir, socket mode, singleton lock | PASS |
| Reload, rollback, serialization, stale generation | PASS |
| Generic supervisor restart/termination/bounds | PASS |
| Per-node authenticated loopback listeners | PASS |
| Exact status, TLS verification, cold latency | PASS |
| Pinned version gate | PASS |
| Strict option mapping / no silent drops | PASS; F1 cross-field closed |
| Parser → adapter contract (`Supports`/`Validate`/render) | PASS; malformed nodes excluded per node |
| `core.max_nodes` additive cap 512 / default 128 | PASS |
| Streams cancellation | PASS |

## Limitations

- No remote VLESS XHTTP or Hysteria2 endpoint was contacted; interoperability
  remains unverified. VMess/Trojan/TUIC are schema-validated by pinned
  `mihomo -t`, not runtime-tested.
- Fingerprint runtime application is source-verified only.
- The full repository `go test`/`go test -race` was not independently re-run;
  only the scoped Stage 2, parser-contract, supervisor, boundary, pinned and I2
  targeted checks above were run. Scoped race was re-run because the `Stop` and
  I2 changes are concurrency-sensitive.
- I2 high-count evidence was reused as reported; only a targeted subset was
  re-run.
- No implementation changes were made by this review; only this report was
  updated.

## Explicit remaining items

**Blocking:** none. F1 is closed and the I2 harness no longer flakes while
preserving the fail-closed assertions; no new blocking issue was found.

**Non-blocking:** fingerprint runtime verification; remote XHTTP/Hysteria2
interoperability; M6 `spx`/`dialer-proxy` trade-off; minor inherited-h3 matrix
coverage note; retained-release lifecycle-event observability; I2 cache-byte
heuristic and author-reported high-count evidence qualification; Stage 2 report
matrix-wording imprecision.