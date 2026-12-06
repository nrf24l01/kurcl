# Stage 2 Re-review — Mihomo adapter and generic supervisor

Reviewed: `14f57e1` (parser→adapter contract alignment), `3295977` (review
remediation), `15b9a5c` (version-check serialization), with the prior Stage 2
report `docs/reports/stage-2.md` and the authoritative
`docs/reports/parser-adapter-contract.md`. P1-3 was fixed outside Stage 2 by
`e4b910c` (`internal/healthcheck`).
Review date: 2026-12-06
Scope: Stage 2 adapter and supervisor plus the cross-stage parser contract and
the `core.Probe` / healthcheck boundary. No implementation file was changed by
this review. No subagents. Storage/RPC/TUI/daemon internals were not expanded;
the known app-WIP debug-helper gap is not attributed to the adapter.

## Verdict

- **Original Stage 2 review: PASS.** All previously reported P0 and P1 findings
  are resolved and still pass at `14f57e1`: Shadowsocks renders as `type: ss`,
  the real local SS end-to-end path works, listener-changing reload + crash
  restart uses the new listener, the pinned version gate works, redaction covers
  committed/rolled-back credentials, and failed fail-closed rejection stops the
  core.
- **Parser → adapter contract: FAIL (one new cross-stage blocker).** A
  subscription `dialer-proxy` value is rendered verbatim, but provider proxy
  names are never present in the generated config (only `k_<node-id>` and
  `REJECT`). The pinned binary rejects the whole config
  (`dialer-proxy [...] not found`), so one such node breaks `Start`/`Reload` for
  the entire pool while `Supports` still returns true. This contradicts the new
  claim “`Supports == true` implies render/Validate success” and the contract’s
  “common option” mapping.
- **Code quality: PASS with residuals.** Fail-closed routing, private runtime
  files, serialized mutations, rollback, exact-status cold probes, process-group
  supervision and stream cancellation remain coherent. The new option mapper is
  mostly strict and allowlisted; the residuals below are validation and
  documentation gaps, not fail-open paths.

## Verification performed (targeted)

```text
$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -run 'TestMihomoShadowsocksEndToEnd|TestMihomoIntegrationLifecycle' \
    -v ./internal/core/mihomo
--- PASS: TestMihomoShadowsocksEndToEnd (1.56s)
--- PASS: TestMihomoIntegrationLifecycle (2.36s)

$ MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo \
    go test -count=1 -run \
    'TestPinnedMihomoAcceptsParserFixtureConfig|TestParserFixturesAdapterAgreement|TestVLESSXHTTPRealityFixtureMaps|TestTUICFixtureUsesTCPAndMapsOptions|TestShadowsocksUDPTrueRenders|TestClashCommonFlagsAndSSUDP|TestHysteria2AdvancedOptionsMap|TestTUICAdvancedOptionsMap|TestFactoryPassesMaxNodesToAdapter|TestRuntimeCapacityIsReportedAndActionable' \
    -v ./internal/core/mihomo
all PASS (including the opt-in pinned `mihomo -t` fixture-schema test)

$ go test -count=1 -run 'TestParserAdapterContractFixtures|TestContractRejectsUnmappedSecurityOptionAtParse' \
    -v ./internal/subscription/parser
all PASS

$ go test -count=1 -run \
    'TestPinnedVersionRequired|TestStartRejectsOldBinaryBeforeRendering|TestBeforeVersionVerificationSupportsIsFalse|TestProbeMixedSamplesStatusReflectsSuccess|TestRedactorRefreshesForRetainedRollbackCredentials|TestRenderRejectsProbeProductionPortCollision|TestShadowsocksRendersTypeSS|TestStrictApplicabilityAndBounds|TestShadowsocksUDPFalseIsAccepted' \
    ./internal/core/mihomo
PASS

$ go test -count=1 -run 'TestTrailingOutputIsNotLostBeforeWait|TestStopEscalatesToKillWhenProcessIgnoresTerm|TestRestartAfterUnexpectedExit' \
    ./internal/supervisor
PASS
```

Additional real-binary checks (temporary files only, no repo changes):

- `dialer-proxy: provider-name-not-rendered` → `mihomo -t` fails with
  `proxy [k_a] dialer-proxy [provider-name-not-rendered] not found`.
- `dialer-proxy: DIRECT`, `REJECT`, `KURCL` all pass `mihomo -t`; the first is
  benign, the last two are self/closed loops at runtime.
- `reuse-settings` with string scalars, `packet-encoding: xudp`, and
  `download-settings` including `skip-cert-verify: true` all pass `mihomo -t`.
- JSON-escaped `\n` inside `download-settings.headers` / `server` decodes to a
  real newline and is emitted as a YAML block scalar (see N2).

## Prior finding disposition

| ID | Status | Evidence |
|---|---|---|
| P0-1 SS type | **Resolved** | `backendProxyType` maps `shadowsocks -> ss` (`nodes.go:23-30`); `TestShadowsocksRendersTypeSS` and real SS end-to-end pass. |
| P0-2 restart listener | **Resolved** | Readiness reads `c.current.Listener.Socks5Address` (`lifecycle.go:531-545`); `current` set before spawn (`lifecycle.go:95`) and on reload commit. SS test restarts on the new listener. |
| P0-3 version gate | **Resolved** | `ensureVersion` before lock/render in `Start` (`lifecycle.go:44-49`); capabilities/support gated (`version.go:108-151`, `core.go:94-123`); post-spawn/post-apply verification (`lifecycle.go:130-136,328-337,563-570`); `versionMu` serializes checks (`version.go:30-32`, `15b9a5c`). |
| P1-1 redactor | **Resolved** | Union of active+candidate before validation, kept through rollback, narrowed on commit (`lifecycle.go:291-293,388,430`); streams resolve per line (`streams.go:68`); test passes. |
| P1-2 probe status | **Resolved** | Successful sample status wins (`probe.go:45-75`); mixed-sample test passes. |
| P1-3 healthcheck semantics | **Resolved outside Stage 2** | `e4b910c` classifies rejected/local faults as `FaultProductionPath`/`FaultCore`, not node failure (`healthcheck/fault.go`, `checker.go:194-259,283-322`); targeted fault tests pass. |
| P1-4 reject failure | **Resolved** | `Select`/`Reject`/`Reload`/restart paths stop the core and join errors (`core.go:187-207,250-268`; `lifecycle.go:314-322,435-449,451-499`). Code-reviewed; no dedicated test. |
| P2-1 SS `udp` | **Resolved** | Strict bool parse; `udp=true` now genuinely renders (`nodes.go:673-692`, `parser_interop_test.go:189-217`). |
| P2-2 typed option drops | **Partial** | Applicability is strict (`nodes.go:476-516,604-630`), but VMess `Encryption` is not faithfully rendered (N4). |
| P2-3 port collision | **Resolved** | Allocation reserves production port (`listeners.go`); render rejects collision (`render.go:56-83`); test passes. |
| P2-4 bounds/control | **Partial** | Typed fields are bounded/checked (`nodes.go:216-391`), but JSON-decoded XHTTP values bypass control/host/header validation (N2). |
| P2-5 probe race | **Resolved functionally** | Production-path probe serializes check/measure/re-confirm (`core.go:304-357`); lock-held-during-I/O trade-off remains (N9). |
| P2-6 stale generation | **Resolved** | `Reload` rejects older generations (`lifecycle.go:287-290`); integration test covers it. |
| P3-1 socket mode | **Resolved** | Readiness re-applies `0700`/`0600` each spawn (`lifecycle.go:571-575`); SS restart test checks `0600`. |
| P3-2 live socket | **Resolved** | `checkStaleControllerSocket` refuses live/unknown, removes only refused/ENOENT (`lifecycle.go:501-520`); tests pass. |
| P3-3 supervisor wait | **Resolved** | Scanners joined before `cmd.Wait` (`process.go:47-70`); trailing-output test passes. |
| P3-4 resource bounds | **Implemented, still untested** | Sample/watcher/stream/header/API caps exist (`core.go:53-57,300-303`; `events.go:103-107`; `streams.go:16-32`; `probe.go:22`); no test exercises the limits. |
| P3-5 stream body | **Resolved** | Non-200 stream body drained/closed (`api.go:196-201`). |
| P3-6 stop ownership | **Partial** | `Stop`/`failClosedAndStop` retain lock/socket unless termination is confirmed (`lifecycle.go:221-242,451-499`); `failStart` still releases the lock and removes the socket after ignoring `sup.Stop` error (`lifecycle.go:175-199`). |

## New / remaining findings (prioritized)

### N1 — P1 blocker: `dialer-proxy` is rendered verbatim and breaks the whole config

**Evidence:** `buildExtraProxy` accepts any non-empty `dialer-proxy` and copies
it to the proxy (`nodes.go:737-744`); `buildProxyFromPlan` copies it into the
rendered proxy (`nodes.go:1274-1307`). Provider values are preserved verbatim by
the parser (`internal/subscription/parser/clash.go:114,719-726`). Generated proxy
names are only `k_<node-id>` (`nodes.go:17-18`) plus `REJECT`; display names are
never rendered. Real pinned check:

```text
proxy [k_a] dialer-proxy [provider-name-not-rendered] not found
configuration file ... test failed
```

**Impact:** A single subscription node with `dialer-proxy` makes `mihomo -t`
reject the entire runtime config. `Supports`/`Validate` return true (they only
run `buildProxy`), so the daemon includes the node; `Start`/`Reload` then fail
and production fail-closes. This contradicts `docs/reports/stage-2.md:272`
(“`Supports == true` implies `buildProxy`/`Validate` success”) in practice, and
the contract lists `dialer-proxy` as a supported common option. `KURCL`/`REJECT`
values also validate and can create self/closed loops at runtime.

**Recommendation:** reject `dialer-proxy` unless it is `DIRECT` or can be
resolved to a generated proxy name; preferably resolve provider display names to
`k_<id>` at render time (with duplicate-name ambiguity rejected). Add a pinned
`mihomo -t` test containing `dialer-proxy`.

### N2 — P2: JSON-escaped control characters bypass XHTTP validation

**Evidence:** `decodeExtraObject` decodes `xhttp.download-settings` /
`xhttp.reuse-settings` (`nodes.go:994-1005`); `extraScalarText` returns decoded
strings unchanged (`nodes.go:1126-1137`); `extraScalarStringMap` copies header
names/values without token/control checks (`nodes.go:1180-1194`). The outer
`hasControl(value)` check sees the raw JSON (`nodes.go:668-671`), where `\n` is
the two-character escape, not a control byte. Demonstration (the input JSON has
a literal backslash-n; the rendered YAML below contains real newlines):

```text
input: {"headers":{"X-Test":"a\nb"},"server":"down.example.net\nHost: evil"}

rendered:
  xhttp-opts:
    download-settings:
      headers:
        X-Test: |-
          a
          b
      server: |-
        down.example.net
        Host: evil
```

**Impact:** Untrusted subscription JSON can place real newlines (and other C0
controls) into `download-settings.headers` values/names, `server`, `path`,
`host`, `servername`, `alpn` items and `reality-opts` values. YAML quoting
prevents structural YAML injection, and keys are allowlisted (no `rules`,
`listeners`, `proxy-groups` or controller keys), but the backend receives
malformed/injectable HTTP fields, contradicting the “control characters
rejected” guarantee. `decodeExtraObject` also ignores trailing JSON values.

**Recommendation:** validate every decoded scalar with the same
`validateText`/`validateHostLike`/header-token rules, reject C0/C1 controls and
trailing JSON, and bound decoded header count/size.

### N3 — P2: `download-settings.skip-cert-verify` is preserved without a warning

**Evidence:** `buildXHTTPDownloadSettings` maps `skip-cert-verify` directly
(`nodes.go:1053-1059`) and adds no warning. Node-level `AllowInsecure` is
surfaced via `SecurityWarnings`; the download-path setting is not.

**Impact:** A provider can disable TLS verification for the download transport
while `SupportResult.Warnings` stays clean, contrary to TASK §14 (“flag explicit
insecure provider settings rather than silently enabling them”).

**Recommendation:** add a warning (or a distinct insecure flag) whenever
`download-settings.skip-cert-verify` is true.

### N4 — P2: VMess `Encryption` contract mismatch

**Evidence:** `validateTransport` rejects any non-empty encryption except
`"none"` (`nodes.go:612-615`), so a parsed VMess `scy=aes-128-gcm` is rejected
as unsupported. `buildProxyFromPlan` always emits `cipher: "auto"`
(`nodes.go:1242-1246`), so a parsed `scy=none` is silently changed to auto
encryption. The contract says “VMess cipher” should be mapped
(`parser-adapter-contract.md:33`).

**Impact:** Common VMess ciphers are unusable (safe rejection, not a drop), and
the explicit `none` choice is silently strengthened. Low frequency, but it is a
credential/security-affecting option mismatch.

**Recommendation:** render the VMess cipher faithfully (or reject `none` with an
actionable reason) and add a fixture.

### N5 — P2: VLESS `spx` is warning-only while marked supported

**Evidence:** `buildExtraProxy` adds a warning for `spx` but emits nothing
(`nodes.go:778-784`). The contract explicitly chooses warning-only
(`parser-adapter-contract.md:85`); the pinned backend cannot apply spider-x.

**Impact:** TASK §4.4 says unsupported options that affect connectivity or
security must not be dropped and incompatible nodes should be marked with an
actionable reason. A server that requires `spx` will fail while the node is
reported supported. The warning is visible, so this is not “silent”, but it is a
fidelity gap and a selection-failure source.

**Recommendation:** either reject `spx` (like `pinSHA256`) or make it an explicit
opt-in with a clearly documented limitation. Do not claim full option fidelity.

### N6 — P3: Trojan/TUIC fingerprint key is unverified

**Evidence:** `applyTLS` emits `client-fingerprint` for VLESS/VMess and
`fingerprint` for everything else (`nodes.go:1325-1331`). The pinned research
lists `fingerprint` for Hysteria2 but does not establish the Trojan/TUIC key;
`mihomo -t` silently ignores unknown keys, so the opt-in test cannot prove it.
The fixture Trojan node has no fingerprint.

**Impact:** A provider `client-fingerprint` on Trojan/TUIC may be silently
ignored (connectivity/security option drop).

**Recommendation:** verify the pinned struct for Trojan/TUIC and add a fixture
that exercises a fingerprint; if `client-fingerprint` is the correct key, fix
the mapping.

### N7 — P3: `core.max_nodes` config range is inconsistent with the adapter cap

**Evidence:** `internal/config/validate.go:18-20` accepts 1–100000; the adapter
clamps to `hardMaxNodes = 512` (`config.go:18-26,54-70`) and reports the
effective value. The sample/default is 128.

**Impact:** An operator setting `core.max_nodes: 1000` silently gets 512. The
daemon partitions correctly because it reads `Capabilities.MaxNodes`, so this is
a UX/documentation inconsistency, not a correctness bug.

**Recommendation:** cap/validate `core.max_nodes` at 512 (or emit a startup
warning) so the configured and effective values agree.

### N8 — P3: documentation is stale after `14f57e1`

- `docs/reports/stage-2.md:421-423` still says advanced XHTTP
  (`download-settings`, padding, reuse) is rejected and `udp: true` is rejected;
  both are now supported/rendered.
- `docs/reports/stage-2.md:235,458` says the version is checked before
  “rendering/start/reload”; `Reload` renders and applies first, then verifies the
  version post-apply and stops on mismatch (`lifecycle.go:303-337`).
- The Verification block does not include the new parser-interop or pinned
  fixture commands, although those tests exist.
- The P2-4 claim “extras … control-character checked” is incomplete for
  JSON-decoded XHTTP values (N2).

### N9 — P3: production-path probe holds `opMu` across network I/O

**Evidence:** `Probe` with `VerifyProductionPath` takes `opMu` and holds it
through the SOCKS/TLS/HTTPS measurement and re-confirm (`core.go:304-357`). The
request timeout is caller/config controlled and not capped by the adapter
(`probe.go:34-45`; `ProbeRequest.Validate` only requires > 0).

**Impact:** A slow/hung production probe blocks `Reject`, `Stop`, `Select` and
`Reload` for its duration. The post-measure re-confirm already detects selection
changes; the lock additionally prevents an A→B→A ABA change. This is an
availability trade-off, not a fail-open path.

**Recommendation:** use a selection generation token (check before/after) and
release `opMu` during measurement, or cap the production probe timeout.

### N10 — P3: `failStart` can release the runtime lock without confirmed exit

**Evidence:** `failStart` ignores `sup.Stop`’s error and clears `c.lockFile`
(`lifecycle.go:175-199`); `Start`’s deferred `releaseLock` still runs while
`lockHeld` is true (`lifecycle.go:57-62`). The `Stop` and `failClosedAndStop`
paths correctly retain the lock on failure.

**Impact:** Theoretical: a stuck/uninterruptible child during a failed start can
leave a second core able to acquire the lock. The normal supervisor terminate
path blocks until the child is reaped, so this is a narrow race.

**Recommendation:** propagate `sup.Stop` failure from `failStart` and retain the
lock/socket unless termination is confirmed, matching the other paths.

### N11 — P3: minor validation strictness

- `decodeExtraObject` accepts a valid object followed by trailing JSON
  (`nodes.go:994-1005`); reject trailing data.
- `hasControl` checks C0 and DEL only (`nodes.go:269-276`); C1 controls and
  Unicode line separators are not rejected.
- `packetEncoding` and `bbr-profile` values are not enum-validated; the pinned
  `mihomo -t` accepts an unknown value (verified with `packet-encoding: bogus`),
  so a bad provider value may be silently ignored at runtime.

## Contract-boundary conclusion

The critical `Probe.VerifyProductionPath` contract remains correct and matches
the healthcheck after `e4b910c`:

- `Checker.Verify` sends `vpn_connect`, one sample, `VerifyProductionPath=true`;
  the adapter checks the confirmed `KURCL` selection, measures through the
  production SOCKS endpoint, re-confirms, and returns `ProbeFailureRejected` for
  rejected/mismatched/changed production; `Checker.Verify` maps that to
  `core.ErrRejected`.
- Scheduled active checks classify rejected/local-path results as
  `FaultProductionPath`/`FaultCore` and do not charge them to the node;
  node-bound diagnosis distinguishes a broken local path from a real dual remote
  failure.

No mismatch remains in the `Verify` path. N9 is an availability trade-off, not a
semantic mismatch.

## MaxNodes / TUIC / parser-fixture assessment

- **MaxNodes:** additive `core.FactoryConfig.MaxNodes` is forwarded by
  `mihomo.Factory.New`; default 128, hard cap 512, `Capabilities.MaxNodes`
  reports the effective value, and `Validate` returns an actionable
  `core.max_nodes` message. Runtime is consistent; only the config range (N7)
  is loose.
- **TUIC transport:** Stage 3 `cc2bb37` emits `tcp`; the adapter accepts `tcp`
  (and the legacy `quic` marker) and renders no `network` for TUIC/Hysteria2/SS
  (`nodes.go:518-546,1344-1352`). The parser contract test and adapter fixture
  test both pass.
- **Parser fixtures:** the new adapter test imports the neutral parser and
  asserts `Supports` → `buildProxy` → `Validate` agreement for
  `uri-list`, base64 variants, `vless_xhttp_reality.txt` and `clash.yaml`; the
  opt-in pinned `mihomo -t` test accepts the rendered fixture pool plus TUIC/WS/
  Hysteria2 advanced nodes. This is good evidence. The blind spot is
  `dialer-proxy` (N1): no pinned test includes it, and `buildProxy` success does
  not imply `mihomo -t` success.

## Limitations / not re-verified

- No remote VLESS XHTTP/Hysteria2 endpoint was contacted; interoperability
  remains unverified. VMess/Trojan/TUIC are not runtime-tested; SS is tested only
  for `aes-256-gcm` TCP AEAD.
- The full repository `go test`/`go test -race` evidence in
  `docs/reports/stage-2.md` was not independently re-run; only targeted Stage 2,
  parser-contract and supervisor tests were run, plus the pinned binary checks
  above.
- The fail-closed-stop path (P1-4) and resource caps (P3-4) are code-reviewed but
  have no dedicated tests.
- No implementation changes were made by this review; the only modified file is
  this report.

## Explicit unresolved prior IDs

- **P2-2 (partial):** VMess cipher handling (N4).
- **P2-4 (partial):** JSON-decoded XHTTP control/host/header validation (N2).
- **P3-4 (partial):** caps implemented but untested.
- **P3-6 (partial):** `failStart` lock/socket release on unconfirmed child exit
  (N10).
- **New blocker:** N1 `dialer-proxy`; plus P2 N3/N5 and P3 N6–N11 above.