# Stage 3 Final Review — Fix Commit `d762e5e`

Reviewed commit: `d762e5e` (`fix(stage3): re-review parser drops, base64 routing and shared-parent safety`)
Prior reviews: `docs/reports/stage-3-review.md` (`653194e`), `docs/reports/stage-3-rereview.md` (`cc2bb37`)
Contract: `docs/reports/parser-adapter-contract.md`
Date: 2026-12-06
Review type: final scoped review of the Stage 3 fix commit. No implementation
changes, no subagents, no broad re-review beyond the fix sites and the items
requested.

## Method

- Read `git show --stat d762e5e` and the diff only at the fix sites:
  `internal/subscription/parser/{parser,uri,clash,contract_test,rereview_test}.go`,
  `internal/config/{config,load,validate,security_test}.go`,
  `internal/storage/sqlite/{open,security_test,sqlite_test}.go`,
  `internal/storage/storage.go`, `configs/config.sample.yaml`, and the updated
  `docs/reports/stage-3.md` / `parser-adapter-contract.md`.
- Confirmed no Stage 3-owned file changed after `d762e5e`:
  `git diff --stat d762e5e..HEAD -- internal/config internal/storage internal/subscription migrations configs`
  is empty. Adapter/app changes after `d762e5e` are Stage 2/5 commits and were
  inspected only to classify cross-stage residuals.
- Verified the parser remains backend-neutral: no `internal/core` or `mihomo`
  import in `internal/subscription`, `internal/subscription/parser`,
  `internal/config`, or `internal/storage` (grep exit 1).
- Ran scoped Stage 3 package tests and targeted overlay probes in
  `/tmp/opencode` for suspected defects only. No repository files were modified.
- Did not run the full repository suite, the race suite, or remote endpoint
  tests.

## Verdict

**PASS for the Stage 3-owned fixes.** All requested re-review findings (F1, F2,
F3, F4, F5, F8, F12, F13, F14) are resolved at the Stage 3 layer, with one
minor type-validation parity gap in the Clash TUIC path. The shared-parent
change is correct and does not chmod `/tmp`, `$HOME`, or other existing
directories. Base64 routing and nesting bounds are correct. The parser is
neutral and does not leak Mihomo; unsupported-but-valid nodes are surfaced
through `Core.Supports` rather than dropped. `core.max_nodes` is consistently
1–512. The partial-invalid refresh policy is fail-closed and honestly
documented.

No remaining Stage 3-owned blocking findings. The items still open are minor
parser hygiene/documentation nits or cross-stage work owned by Stage 1/2/app.

## Requested checks

### 1. Silent drops are rejected

Verified in code and by the new tests:

- Clash Hysteria2 `hop-interval` is now rejected with an actionable reason
  (`internal/subscription/parser/clash.go:249-254`; test
  `TestParseClashRejectsHysteriaHopInterval`).
- VMess URI inapplicable fields are rejected: `type` for ws/grpc/h2/http,
  `host` for grpc/kcp, `host`/`path` for tcp
  (`internal/subscription/parser/uri.go:554-599`; test
  `TestParseVMessRejectsInapplicableFields`).
- URI transport applicability remains a strict per-transport allowlist
  (`transportAllowedOptions`), with `quicSecurity`/`key`/`seed`/`headerType`/
  `serviceName`/`mode`/`extra`/XHTTP direct keys rejected where inapplicable.
- Common Clash options are now type-checked (`udp`/`tfo`/`mptcp` bool,
  `ip-version` enum, `routing-mark` non-negative, non-empty
  `interface-name`/`dialer-proxy`), and Hysteria2 numeric options are
  non-negative integers.
- Clash `servername` vs `sni` conflicts are rejected instead of silently
  preferring one (`clash.go:608-625`; `TestParseClashRejectsConflictingServernameAndSNI`).

Minor residual (not a reachable silent drop): Clash VMess still lists `type` in
its allowed-key set (`clash.go:167`) but never reads it. A YAML proxy cannot
legally contain a second top-level `type` key (duplicate keys are rejected by
yaml.v3), so this entry is dead rather than a reachable drop. Recommend removing
it for clarity.

### 2. Base64 format and bounded decoding are correct

`Parse` now:

1. detects Clash/URI plaintext first,
2. otherwise decodes base64 and routes the decoded content by detected format
   (`parseEncodedPayload`),
3. bounds nested wrappers to `maxBase64DecodeDepth = 2`.

Base64-encoded Clash is now dispatched to `ParseClash` and reports
`FormatBase64` (`parser.go:115-151`). Tests: `TestParseBase64ClashDispatch`
with fixture `testdata/base64_clash.txt`.

Overlay boundary probe:

```text
double-encoded: err=<nil> nodes=1
triple-encoded: err=unsupported subscription format: expected URI list, base64 URI list or Clash proxies YAML
```

This matches the intended “decode at most twice, no unbounded loop” behavior.
Decoded content is never larger than the already `MaxBytes`-bounded input, so
the recursion does not bypass the payload bound.

### 3. Existing parent permissions are unchanged; shared parents are rejected

`ensurePrivateDir` in both `internal/config/load.go:205-247` and
`internal/storage/sqlite/open.go:116-158` now:

- rejects the filesystem root,
- creates a missing directory with `0700` and tightens only a directory it
  created,
- for an existing directory, validates `Perm()&0o077 == 0` and returns an
  actionable error instead of calling `os.Chmod`.

Verified by the added tests and by overlay:

```text
TestLoadAndWriteRejectSharedParentWithoutChmod  PASS
TestLoadCreatesMissingPrivateParent             PASS
TestOpenRejectsSharedParentWithoutChmod         PASS
TestOpenCreatesMissingPrivateParent             PASS
TestFinalSharedParentUnchangedAndNoCreate       PASS  (parent stays 0755,
                                                      missing config not created)
TestFinalRootRejected                           PASS
```

A `/tmp`-style parent (`1777`) fails the `Perm()&0o077` check and is left
untouched; a `$HOME` that is `0755` is rejected; a private `0700` `$HOME` is
accepted without modification. No code path chmods an existing parent anymore.

### 4. Parser is neutral; unsupported nodes are exposed, not leaked to Mihomo

- The parser maps only to `internal/node` types and imports nothing from
  `internal/core` or `mihomo`.
- `parser-adapter-contract.md` now explicitly separates parser normalization
  from current backend support: `http`, `h2`, `quic`, `kcp` are valid neutral
  nodes and are reported as `INCOMPATIBLE` by `Core.Supports` with a reason,
  never silently dropped.
- At `d762e5e` the adapter reports `http`/`h2` as “transport … is not verified”
  and `quic`/`kcp` as “unsupported transport …”, both actionable
  (`git show d762e5e:internal/core/mihomo/nodes.go:577-601`).
- The daemon consumes `Core.Supports` and records excluded reasons
  (`internal/daemon/reconcile.go`, `Supports` call at `d762e5e:288`), so
  neutral-but-unsupported nodes remain visible with a reason.
- Test `TestNeutralNodeMayBeAdapterUnsupported` pins the parser-side behavior.

The one architecture smell is that TUIC is normalized to `TransportTCP`
“because the pinned Mihomo adapter has no transport selector”
(`parser-adapter-contract.md:60-62`). The adapter at `d762e5e` accepts both
`quic` and `tcp` for TUIC, so the neutral model could carry `quic`; the TCP
choice is a backend-driven workaround in the neutral layer. This predates
`d762e5e` (Stage 1 node-model decision) and is a minor design note, not a
blocker.

### 5. Intrinsically invalid security cases are rejected correctly

Verified in code and `TestParseNeutralSecurityValidation`:

- REALITY without a public key and/or SNI — rejected (URI and Clash).
- `h3` ALPN with REALITY — rejected (URI and Clash).
- `xtls-rprx-vision` without TLS/REALITY — rejected.
- Unknown VLESS flow values — rejected.
- Trojan without TLS — rejected.
- Hysteria2/TUIC without TLS — structurally impossible (parser always sets TLS).
- Shadowsocks plugins, Hysteria2 port hopping/ECH/`pinSHA256`/`user:pass`,
  inline certificates, unknown XHTTP/proxy keys — rejected.

XHTTP without TLS is deliberately left as a valid neutral node and reported
`INCOMPATIBLE` by the adapter, which is consistent with the documented
neutrality rule.

### 6. `core.max_nodes` is consistently 1..512

- Default `128` (`internal/config/config.go:130-134`), sample `128`
  (`configs/config.sample.yaml:15`).
- Validation `1..512` with an actionable message
  (`internal/config/validate.go:18-20`); test accepts `512`, rejects `0`, `-1`,
  `513`, `100000` (`TestCoreMaxNodesIsBounded`).
- Adapter hard cap `512`, errors above it
  (`internal/core/mihomo/config.go:19-23,110-116`).
- Contract/doc state the stored subscription pool may exceed the runtime cap and
  must be partitioned by the daemon.

### 7. Partial-invalid refresh policy is honest

`Manager.fetchAndParse` fails the refresh when any entry is rejected and the
last known good membership is retained (`internal/subscription/manager.go:315-320`);
the error includes the rejected count and first sanitized reason. Tests:
`TestRefreshPartialPayloadFailsClosedAndRetainsLastKnownGood`,
`TestRefreshRetainsLastKnownGoodOnEmptyOrInvalidPayload`. `stage-3.md` documents
that a partially invalid payload is a failed refresh and that an intentional
empty subscription must be disabled/removed rather than refreshed to empty.
This is a deliberate safety trade-off (no silent shrink); the usability caveat
for mixed subscriptions with one unsupported scheme remains documented.

## Prior finding disposition

| Prior ID | Status |
|---|---|
| F1 Clash `hop-interval` | Fixed; test added. |
| F2 VMess URI silent fields | Fixed; test matrix added. |
| F3 contract gaps (`quic.*`, `kcp.*`, `name-cert-verify`, ws early data, `spx`) | Fixed; contract doc and `TestContractCoversEveryTransportAndExtraFamily` cover the families; Clash `reality-opts.spx` mapped. |
| F4 parser vs adapter transports | Resolved by explicit neutrality: parser accepts, adapter reports `INCOMPATIBLE`, daemon surfaces reason. |
| F5 semantic combinations | Intrinsically invalid cases rejected at parse; valid-but-adapter-unsupported cases remain neutral and visible. |
| F8 shared-parent chmod | Fixed; existing parents are never chmodded, shared parents rejected, root rejected. |
| F12 base64 Clash routing | Fixed; routed by format, nested decode bounded to two. |
| F13 Clash `servername`/`sni` | Fixed; conflict rejected. |
| F14 advanced option types | Fixed for URI and Clash Hysteria2; **minor residual** for Clash TUIC and `ws.max-early-data` (below). |
| F9 DB first-open race | Unchanged; acknowledged low-probability same-user race. |
| F11 fail-closed policy | Retained and documented; not a defect, a policy trade-off. |
| F16 stale docs | Fixed (schema version 3 / migration 0003). |
| F17 remaining P2s | Partly open (below). |
| P1-10 `Node.Redacted` | Reported fixed in `cf2a19f` (Stage 1); not re-verified here. |

## Remaining findings

### Minor — Stage 3-owned

1. **Clash TUIC advanced option types are not validated at parse.** The URI
   path validates TUIC enums/booleans/integers, but the Clash path stores
   `congestion-controller`, `udp-relay-mode`, `fast-open`, `request-timeout`,
   etc. as raw strings (`internal/subscription/parser/clash.go` TUIC case).
   Overlay probe:

   ```text
   congestion: accepted by parse; extra=map[congestion-controller:fast]
   bool:       accepted by parse; extra=map[fast-open:maybe]
   negative:   accepted by parse; extra=map[request-timeout:-5]
   ```

   These are not silently used: the adapter rejects invalid values via
   `Supports`. Still, validate at parse time for parity with the URI path, or
   state that Clash advanced types are adapter-validated.

2. **`ws.max-early-data` is stored without the contract’s non-negative-int
   check** (Clash ws path). Same class as (1); adapter validates.

3. **Dead allowlist entry:** Clash VMess `type` is unreachable (duplicate-key
   rejection). Remove it to avoid implying header-type support.

4. **Contract wording for `quic.*`/`kcp.*`:** the “Adapter mapping” column says
   “QUIC/KCP transport options”, but the current adapter reports those
   transports `INCOMPATIBLE`, so the extras are preserved but never rendered.
   Clarify the column or move them under “neutral-only”.

5. **`stage-3.md` P0-3 wording** still says “parser no longer emits options the
   adapter does not accept”, which is no longer literally true under the
   neutrality model (`quic.*`/`kcp.*`, http/h2 transports). The contract doc is
   correct; the remediation table wording is stale.

6. **Flow with a non-TCP transport** (e.g. VLESS `flow=xtls-rprx-vision` +
   `type=ws`) is accepted by the parser and rejected by the adapter as
   `INCOMPATIBLE`. Acceptable under neutrality, but a parser-level rejection
   would be more actionable.

### Minor — prior P2s still open

- `core.type` is validated only for non-empty; unknown backends are rejected by
  the registry at the composition root.
- Applied migrations have no checksum, so editing an applied migration is
  undetected.
- Display names can still carry control characters (percent-encoded fragment,
  VMess `ps`, Clash `name`); `Node.Validate` does not check `Name`. Overlay
  confirmed `#a%0Ab` yields name `"a\nb"`.
- `url.ParseQuery` still decodes `+` as space; documented provider-encoding
  requirement.

### Cross-stage (not `d762e5e`)

- **Adapter full contract agreement.** At `d762e5e`, VMess `Encryption` from
  `scy`/`cipher` was rejected by the adapter’s generic “unsupported encryption”
  check and `buildProxy` always emitted `cipher: auto`; later Stage 2 commit
  `a316725` fixed cipher mapping at HEAD. Stage 2 owns the remaining per-family
  agreement; `d762e5e` did not touch the adapter.
- **`core.max_nodes` wiring** through `FactoryConfig`/app: Stage 2/app-owned.
- **`Node.Redacted` path/header retention**: Stage 1-owned; reported fixed in
  `cf2a19f`, not re-verified.
- **F9 DB first-open Lstat/OpenFile/Chmod race**: still present; same-user,
  low probability.

## Compliance / quality assessment

| Area | Status | Notes |
|---|---|---|
| Parser silent drops | Pass | F1/F2 fixed; strict transport allowlist; one dead unreachable allowlist entry and Clash TUIC type-parity gap (minor). |
| Base64 detection/routing/bounds | Pass | Clash routed correctly; nested decode bounded to two; tests. |
| Shared-parent / private file safety | Pass | No chmod of existing dirs; shared/root rejected; missing dirs created 0700; DB/config/WAL/SHM private; tests. |
| Parser neutrality / no Mihomo leak | Pass | Parser imports only `internal/node`; contract documents neutrality; adapter `Supports` + daemon filter surface `INCOMPATIBLE`. |
| Intrinsically invalid security | Pass | REALITY/SNI/pbk, h3+REALITY, vision/TLS, unknown flow, Trojan TLS, Hysteria2/TUIC TLS, plugins/hopping/ECH/pinning rejected. |
| `core.max_nodes` | Pass | 1..512 validation, default/sample 128, adapter hard cap 512, tests. |
| Partial-invalid transaction policy | Pass (documented trade-off) | Fail-closed, last-known-good retained, count+reason reported. |
| Health in-progress persistence | Pass (documented) | Separate table; `ListHealth` may return both; `HealthRecord` doc updated. |
| Config validation/XDG/atomic writes | Pass | Strict YAML, absolute/non-symlink/regular/0600, size-before-read, private-parent policy, atomic write. |
| Tests | Good | New targeted tests cover every re-review finding; minor gaps for Clash TUIC/ws early-data types. |

## Evidence (scoped)

Stage 3 package tests:

```text
go test -count=1 ./internal/config ./internal/storage/sqlite ./internal/subscription ./internal/subscription/parser
ok  internal/config
ok  internal/storage/sqlite
ok  internal/subscription
ok  internal/subscription/parser
```

Targeted new tests:

```text
TestParseClashRejectsHysteriaHopInterval                      PASS
TestParseVMessRejectsInapplicableFields (8 subtests)          PASS
TestParseBase64ClashDispatch                                  PASS
TestParseNestedBase64IsBounded                                PASS
TestParseClashRejectsConflictingServernameAndSNI              PASS
TestParseRejectsInvalidAdvancedOptionTypes (5 subtests)       PASS
TestParseNeutralSecurityValidation (8 subtests)               PASS
TestNeutralNodeMayBeAdapterUnsupported                        PASS
TestContractCoversEveryTransportAndExtraFamily                PASS
TestLoadAndWriteRejectSharedParentWithoutChmod                PASS
TestLoadCreatesMissingPrivateParent                           PASS
TestOpenRejectsSharedParentWithoutChmod                       PASS
TestOpenCreatesMissingPrivateParent                           PASS
TestCoreMaxNodesIsBounded                                     PASS
TestRefreshPartialPayloadFailsClosedAndRetainsLastKnownGood   PASS
```

Overlay probes (temporary, no repo edits):

```text
double-encoded base64: works; triple-encoded: rejected
shared parent 0755: Load/WriteFile reject, mode stays 0755, missing file not created
root path: rejected
Clash TUIC invalid enum/bool/negative: accepted at parse (adapter rejects later)
```

## Residual unknowns

- Adapter changes after `d762e5e` were not reviewed in depth; the `d762e5e`
  adapter behavior was inspected to classify cross-stage items, and HEAD was
  spot-checked only for the VMess cipher mapping.
- Remote VLESS XHTTP/Hysteria2 interoperability remains unverified; this review
  makes no endpoint claim.
- Full repository build/test/vet/race was not rerun; Stage 3 package tests and
  the targeted cases above are the evidence for this review.
