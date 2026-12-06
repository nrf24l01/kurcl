# Stage 3 Re-review — Fix Commit `cc2bb37`

Reviewed commit: `cc2bb37` (`fix(stage3): address review security, parser applicability and persistence`)
Prior review: `docs/reports/stage-3-review.md` (reviewed `653194e`)
Date: 2026-12-06
Review type: scoped re-review of Stage 3-owned fixes only. No implementation
changes, no subagents, no broad re-testing.

## Method

- Read `docs/reports/stage-3-review.md`, `docs/reports/stage-3.md`,
  `docs/reports/parser-adapter-contract.md`, and `git show --stat cc2bb37`.
- Inspected the `cc2bb37` diff only at the fix sites in `internal/config`,
  `internal/storage`, `internal/subscription`, `migrations/`, `configs/`, and the
  Stage 3 reports.
- Inspected the adapter/app only to classify remaining cross-handoff work. The
  adapter and app are not modified by `cc2bb37` (`git diff --stat cc2bb37^
  cc2bb37 -- internal/core/mihomo internal/app internal/daemon internal/rpc
  internal/tui` is empty); the current uncommitted adapter/app WIP was not
  reviewed as part of this commit.
- Ran targeted overlay tests in `/tmp/opencode` for suspected defects and a
  focused set of the new existing tests. No repository files were modified.
- Did not rerun the full Stage 3 suite or the race suite; the commit report
  already records those. Targeted runs are listed under “Targeted evidence”.

## Verdict

**Conditional pass for the security/transactional fixes; not fully closed.**

The commit fixes most P1 findings well: HTTPS downgrade, invalid proxy
fail-open, DB/config private-file handling, YAML scalar leaks, malformed listen
brackets, in-progress health persistence, partial-refresh last-known-good, and
several P2s. The fixes are generally well tested.

Stage 3 still cannot be marked fully complete because:

1. One parser silent-drop remains: Clash Hysteria2 `hop-interval` is accepted
   and ignored, despite the contract saying it is rejected.
2. The new parser→adapter contract is incomplete and its test does not cover
   several options the parser emits (`quic.*`/`kcp.*`, `name-cert-verify`,
   `ws.max-early-data`, `ws.early-data-header-name`). The parser also still
   accepts transports and semantic combinations the adapter rejects.
3. `config.Load` (and `sqlite.Open`) chmod the immediate parent directory
   unconditionally; with an absolute path directly in a shared directory
   (`/tmp/config.yaml`, `$HOME/config.yaml`, `/etc/config.yaml`) this can change
   permissions on that shared directory. Relative paths are now rejected, but
   the original “unintended parent chmod” concern is only partly resolved.

The remaining P0-1/P0-3/P0-5 end-to-end failures are adapter/app-owned and are
not regressions from `cc2bb37`; they must be completed before the product can
claim usable VLESS/XHTTP/REALITY, Hysteria2, TUIC, or large pools.

## Prior findings disposition

| Prior ID | Status | Notes |
|---|---|---|
| P0-1 parser/adapter option mismatch | **Partial — Stage 3 contract added but incomplete; adapter side cross-handoff** | Contract doc and `contract_test.go` added; parser now restricts common options and TUIC/Hysteria2 transport. But the contract/test omit options the parser still emits (`quic.*`, `kcp.*`, `name-cert-verify`, `ws.max-early-data`, `ws.early-data-header-name`). Parser still accepts `http`/`h2`/`quic`/`kcp` transports and semantic combinations (`xhttp` without TLS, vision flow without TLS, unknown flow, Trojan `security=none`) that the `cc2bb37` adapter rejects. See F3/F4/F5. |
| P0-2 TUIC transport | **Resolved (Stage 3)** | URI and Clash parsers now use `TransportTCP`; contract test asserts it. End-to-end TUIC still depends on adapter extras WIP (cross-handoff). |
| P0-3 `Supports` implies render | **Open — cross-handoff** | Not a Stage 3 change. At `cc2bb37` the adapter still accepts Shadowsocks `udp=true` in `Supports`/`Validate` but fails in `buildProxy`. Adapter tests for this are not in `cc2bb37`. |
| P0-4 silent parser drops | **Partial** | URI transport applicability is now strict and tested. Still open: Clash Hysteria2 `hop-interval` (accepted/ignored), VMess URI `type`/`host`/`path` ignored for some transports, and contract-external extras. See F1/F2/F3. |
| P0-5 node-limit contract | **Partial — Stage 3 config side resolved; wiring cross-stage** | `core.max_nodes` default 128, validation 1–100000, sample config added. Adapter/app wiring is not in `cc2bb37`; the current uncommitted WIP appears to pass it, but that is out of this commit’s scope. |
| P1-1 Hysteria2 `user:pass` | **Resolved** | Rejected as not representable; tests added. |
| P1-2 YAML scalar leaks | **Resolved** | YAML errors are categorized/line-numbered without scalars; backtick scalars redacted; manager tests assert no leak. |
| P1-3 malformed listen brackets | **Resolved** | `parseListenIP` requires a bare literal or one matched IPv6 bracket pair; malformed/nested brackets rejected; `Address` normalizes. |
| P1-4 DB permissions/symlinks | **Partial** | DB is pre-created `0600`, symlink DB rejected, pre/post-migration chmod added, tests added. Residual: arbitrary immediate-parent chmod and a Lstat/OpenFile/Chmod race. See F8/F9. |
| P1-5 HTTPS→HTTP redirect | **Resolved** | Redirect policy rejects downgrade, non-HTTP(S) schemes and >5 hops before contact; tests assert the plain target is not contacted. |
| P1-6 invalid proxy fail-open | **Resolved** | `NewHTTPFetcherChecked` validates; `NewHTTPFetcher` returns a fail-closed fetcher; invalid config never falls back to direct. |
| P1-7 existing config private | **Resolved with residual** | Absolute, regular, non-symlink config required; `0600`/`0700` enforced; oversized file rejected by stat. Residual: arbitrary immediate-parent chmod and Lstat/ReadFile race. See F8. |
| P1-8 in-progress health | **Resolved (storage); integration note** | Migration `0003_health_in_progress.sql` and separate table added; completed/in-progress never overwrite each other; test covers reopen and clearing. `ListHealth` now returns up to two records per check type; the storage comment still says “latest persisted result”, and current daemon `persistHealth` does not yet write in-progress rows (cross-stage). See F10. |
| P1-9 partial invalid refresh | **Resolved as designed; usability caveat** | Any rejected entry now fails the refresh and retains last-known-good. This prevents silent shrink, but one unsupported scheme in a mixed subscription blocks the entire source. See F11. |
| P1-10 `Node.Redacted` path/header | **Open — cross-stage (Stage 1)** | `internal/node` is not modified by `cc2bb37`; the “safe for default RPC” comment remains inaccurate for token-bearing paths/headers. |
| P2 typed unique detection | **Resolved** | Uses `modernc.org/sqlite` error code first, substring fallback. |
| P2 keyed lock growth | **Resolved** | Ref-counted `keyedLock` removes entries; test covers concurrent waiters. |
| P2 manual `migrations.Latest` | **Resolved** | Derived from embedded files; migration 0003 included. |
| P2 stat-before-read config | **Resolved** | `enforcePrivateConfig` checks size before `ReadFile`. |
| P2 uppercase `vmess://` | **Resolved** | Case-insensitive prefix; test added. |
| P2 UTF-8 BOM | **Resolved for direct URI/Clash** | `Parse`/`ParseClash` strip BOM. Base64-encoded Clash still misrouted; see F12. |
| P2 Clash transport control chars | **Resolved** | `validateClashTransportText` rejects control chars/oversize. |
| P2 `InPool` visibility | **Resolved** | `NodeRecord.InPool` computed from the effective pool; tests added. |
| P2 invalid last selection | **Resolved** | `SetLastSelectedNode` rejects nodes outside the effective pool; test added. |
| P2 `url.ParseQuery` `+` | **Open — documented** | Still decodes `+` as space; report documents that providers must percent-encode `+`. |
| P2 `core.type` allowlist | **Open** | Validation still only requires non-empty; unknown backend rejected later by the registry. |
| P2 migration checksums | **Open** | Applied migration edits are still undetected. |
| P2 stale Stage 3 docs | **Open** | `docs/reports/stage-3.md:13-14` still says schema version 2 and lists only `0001`/`0002`, although `0003` exists and `Latest` is 3. |

## Remaining Stage 3-owned findings

### F1 (P0-4 residual) Clash Hysteria2 `hop-interval` is accepted and ignored

`internal/subscription/parser/clash.go:230-239` includes `hop-interval` in the
allowed keys but only rejects `ports`. `applyClashHysteriaOptions`
(`clash.go:667-717`) never reads `hop-interval`, so the value is silently
dropped. The contract explicitly says Hysteria2 `ports`/`mport`/`hop-interval`
are rejected (`docs/reports/parser-adapter-contract.md:129-135`).

Targeted overlay evidence:

```text
Parse() accepted hop-interval silently; nodes=1 extra=map[]
```

Fix: reject `hop-interval` whenever present (same path as `ports`), or map it to
a typed field the adapter renders. Add a parser test.

### F2 (P0-4 residual) VMess URI fields are silently ignored for some transports

`internal/subscription/parser/uri.go:510-539`:

- `ws`, `grpc`, `h2`, `http` never read `type`; a non-`none` header type is
  ignored.
- `tcp` never reads `host` or `path`; both are ignored.
- `grpc` never reads `host`; `h2`/`http` never read `type`.

Targeted overlay evidence:

```text
vmess ws transport={Type:ws Host:example.net Path:/ws ServiceName: Mode: Headers:[]} extra=map[]
vmess tcp transport={Type:tcp Host: Path: ServiceName: Mode: Headers:[]} extra=map[]
```

The VMess JSON parser already rejects unknown JSON fields, so accepting these
fields and dropping them is inconsistent. Fix: reject inapplicable non-empty
fields (e.g. `type` for ws/grpc/h2/http, `host`/`path` for tcp) or map them.

### F3 (P0-1 contract gap) Parser emits extras outside the new contract

The contract is incomplete relative to the parser:

- `internal/subscription/parser/uri.go:533-539,674-680` emits `quic.security`,
  `quic.key`, `quic.header`, `kcp.seed`, `kcp.header`.
- `internal/subscription/parser/clash.go:653` emits `name-cert-verify`.
- `internal/subscription/parser/clash.go:341,346` emits `ws.max-early-data` and
  `ws.early-data-header-name`.

None of these keys appear in `docs/reports/parser-adapter-contract.md` (the
`name-cert-verify` occurrence at line 127 is nested under
`xhttp.download-settings`, not a top-level extra), and none are in
`internal/subscription/parser/contract_test.go:16-47`. The contract test only
parses fixtures that happen not to exercise them.

Targeted overlay evidence:

```text
quic transport=quic extra=map[quic.header:none quic.key:secret quic.security:aes-128-gcm]
kcp transport=kcp extra=map[kcp.header:none kcp.seed:seed-value]
outside-contract extra emitted: "quic.header" / "quic.security" / "quic.key"
outside-contract extra emitted: "kcp.header" / "kcp.seed"
```

At `cc2bb37` the adapter rejects all of these; the current adapter WIP supports
`name-cert-verify`/ws early-data but not `quic.*`/`kcp.*`. Fix: either add these
keys to the contract and adapter render/tests, or reject them at parse time.
The contract test should parse at least one node per transport and per extra
family, not only the current fixtures.

### F4 (P0-1 cross-handoff) Parser accepts transports the adapter rejects

The contract transport table (`parser-adapter-contract.md:46-55`) allows
`http`, `h2`, `quic` and `kcp`. The parser accepts them
(`internal/subscription/parser/uri.go:625-644,672-680`;
`internal/subscription/parser/clash.go:365-404`). At `cc2bb37` the adapter
rejects `http`/`h2` as “not verified” and has no `quic`/`kcp` transport case
(`git show cc2bb37:internal/core/mihomo/nodes.go`, `validateTransport`).

This is cross-handoff, not a `cc2bb37` adapter regression, but the Stage 3
report’s claim that “the parser no longer emits options the adapter does not
accept” is inaccurate. Either the contract should mark these transports
unsupported until the adapter implements them, or the parser should reject them
with an actionable reason.

### F5 (P0-1 cross-handoff) Parser accepts adapter-rejected semantic combinations

Targeted overlay evidence (all accepted by the parser):

```text
accepted: xhttp-no-tls   vless/xhttp security=none
accepted: flow-no-tls    vless/tcp  security=none flow=xtls-rprx-vision
accepted: flow-other     vless/tcp  security=tls  flow=other-flow
accepted: trojan-none    trojan/tcp security=none
```

The adapter rejects these (`xhttp` requires TLS/REALITY, vision flow requires
TLS/REALITY, only `xtls-rprx-vision` is mapped, Trojan requires TLS). This is
acceptable only if the adapter returns an actionable “incompatible” reason;
the contract should state these constraints and the contract test should cover
them. Otherwise the parser is advertising support the product cannot provide.

### F6 (P0-3 cross-handoff) `Supports`/`Validate` still disagrees with render at `cc2bb37`

At `cc2bb37`, `supportNode` only calls `planNode`; Shadowsocks `udp=true` is in
the extras allowlist but `buildProxy` returns an error. This was a prior P0-3
and remains open in the adapter. The current uncommitted adapter WIP appears to
address it, but it is not part of this commit and was not reviewed here.

### F7 (P0-5 cross-stage) `core.max_nodes` wiring is outside `cc2bb37`

Stage 3 config now has `core.max_nodes` default 128
(`internal/config/config.go:130-134`), validation
(`internal/config/validate.go:18-20`) and sample documentation
(`configs/config.sample.yaml:12-15`). The commit does not include
`internal/app` or adapter wiring; at `cc2bb37` the adapter still defaults to
128. The current WIP appears to pass `MaxNodes` through `core.FactoryConfig` and
cap eligible nodes, but that is cross-stage and uncommitted.

### F8 (P1-4/P1-7 residual) Immediate parent is chmodded unconditionally

`internal/config/load.go:203-210` and
`internal/storage/sqlite/open.go:119-137` resolve the parent and then
`os.Chmod(resolved, 0o700)` without checking whether the parent is a dedicated
private directory. Absolute paths are now required, but an absolute path can
still point directly into a shared directory.

Targeted overlay evidence:

```text
parent mode before=755 after=700 (Load chmods the immediate parent, which may be $HOME or /tmp)
```

Reachable via `kurcld --config /tmp/config.yaml` (the CLI makes the path
absolute, then `Load`/`WriteFile` chmods `/tmp`). Normal XDG paths
(`$XDG_CONFIG_HOME/kurcl/config.yaml`, `$XDG_DATA_HOME/kurcl/state.db`) are
dedicated and safe, but the public `Load`/`Open` APIs are not.

Fix options: reject filesystem root and known shared parents; require the
parent to already be `0700` instead of chmodding it; or only chmod directories
the function itself created. Add a test with a shared parent.

### F9 (P1-4 residual) DB first-open Lstat/OpenFile/Chmod race

`internal/storage/sqlite/open.go:92-112` does `Lstat` → `OpenFile(O_EXCL)` →
`Chmod`. Two concurrent first opens can make one process fail with `EEXIST`;
a symlink swapped in after `Lstat` can make `Chmod` follow it. This is a
same-user, low-probability race, but the commit’s security tests do not cover
it. Prefer `O_NOFOLLOW`/`fchmod` on the opened descriptor and tolerate `EEXIST`
by re-checking.

### F10 (P1-8 integration note) `ListHealth` now returns up to two records per check

`internal/storage/sqlite/health.go:95-118` returns completed and in-progress
rows as separate records. The storage contract comment still says
`HealthRecord` is “the latest persisted result for one logical check type on one
node” (`internal/storage/storage.go:110-112`). Current consumers append every
record to `Checks` (`internal/daemon/status.go:127-150`,
`internal/app/status.go:124-140`), so when a writer eventually persists
in-progress rows, the UI/RPC can show the same check type twice. No production
writer sets `InProgress=true` yet (`internal/daemon/persist.go` writes completed
results only), so this is not currently user-visible; it is an API/documentation
integration gap.

Fix: update the `HealthRecord`/`ListHealth` contract and either return the last
completed plus a separate in-progress map, or document that consumers must
deduplicate by `(check_type, InProgress)`.

### F11 (P1-9 usability caveat) Fail-closed on any rejected entry can block mixed subscriptions

`internal/subscription/manager.go:315-320` fails the whole refresh when
`len(parsed.Rejected) > 0`. The parser rejects unsupported schemes per entry
(`internal/subscription/parser/parser.go:167-210`), so a subscription containing
one `ssr://`, `hysteria://` or malformed line will fail entirely and retain the
previous membership, even if hundreds of VLESS/Hysteria2 entries are valid.

This is safe against silent shrink and is documented in `stage-3.md`, but it is
a significant usability change. Consider a policy such as “fail only when the
rejected fraction exceeds a threshold” or “retain previous nodes for rejected
canonical IDs”, while still never committing a partial shrink silently.

### F12 (P2) Base64-encoded Clash YAML is misrouted to the URI parser

`internal/subscription/parser/parser.go:106-107` calls `parseURIList` for every
successful base64 decode. `decodeBase64Payload` explicitly returns decoded
content when `isClashDocument(trimmed)` is true
(`parser.go:271-273`), so base64 Clash is detected but then parsed as a URI
list.

Targeted overlay evidence:

```text
Parse(base64 clash) format="" nodes=0 rejected=[] err=no valid nodes: entry 1: unsupported URI scheme "proxies"
```

Fix: after decoding, if `isClashDocument(decoded)` call `ParseClash(decoded,
opts)`; otherwise `parseURIList`. Add a fixture.

### F13 (P2) Clash `servername` silently wins over `sni`

`internal/subscription/parser/clash.go:589-600` reads `servername`, and only
falls back to `sni` when `servername` is absent. If both are present and
different, `sni` is silently ignored. Reject the conflict or document the
precedence. Add a test.

### F14 (P2) Advanced numeric option values are not validated at parse time

`internal/subscription/parser/uri.go:185-194,415-421` and
`internal/subscription/parser/clash.go:705-715` store advanced Hysteria2/TUIC
values as raw strings without checking the contract’s non-negative-int type.
Negative or non-numeric values are accepted by the parser and rejected later by
the adapter. Since the contract declares types, validate them at parse time
(or explicitly document that the adapter owns type validation).

### F15 (P2) Contract/test gaps beyond F3

- `xhttp.download-settings.headers` is supported by the current adapter WIP but
  is not listed in the contract (`parser-adapter-contract.md:127` lists no
  `headers`).
- `spx` is accepted by the URI parser but rejected inside Clash `reality-opts`
  (`clash.go:517-535` only allows `public-key`/`short-id`), while the contract
  says `spx` is preserved for VLESS REALITY.
- The contract does not state the semantic constraints from F5.
Update the contract and add fixtures/tests for each option family.

### F16 (P2) Stale Stage 3 documentation

`docs/reports/stage-3.md:13-14` still says schema version 2 and lists only
`0001`/`0002`; `migrations/0003_health_in_progress.sql` exists and
`migrations.Latest` is 3. Update the scope/migration section.

### F17 (P2) Remaining prior P2s

- `core.type` is still only checked for non-empty
  (`internal/config/validate.go:12-14`); unknown backends are rejected later by
  the registry.
- Applied migrations still have no checksum, so editing an applied migration is
  undetected.
- `url.ParseQuery` still decodes `+` as space; documented as a provider
  encoding requirement, not changed.
- Display names can still contain control characters via percent-encoded
  fragments/JSON `ps`/YAML names; `Node.Validate` does not check `Name`.
- `ParseClash`’s second `Decode` reports any non-EOF error as “multiple
  documents are not allowed” (`clash.go:35-37`), masking a syntax error.
- `Node.Redacted` path/header retention (P1-10) remains Stage 1-owned.

## Compliance / quality assessment

| Area | Status | Notes |
|---|---|---|
| Migrations, schema versioning, transactions | Pass | 0003 added; `Latest` derived; refresh rollback tests retained. |
| DB/WAL permissions and symlinks | Partial | Pre-create `0600`, pre/post-migration chmod, symlink DB rejection, tests. Residual shared-parent chmod and first-open race (F8/F9). |
| Config permissions, XDG, atomic write | Partial | Absolute/non-symlink/regular/`0600`/`0700`/size checks, tests. Residual shared-parent chmod (F8). |
| Desired state, pool membership, last selection | Pass | Persisted disconnect, source/node enable flags, manual preservation, `InPool`, pool-member validation. |
| Health persistence | Pass with integration note | Separate in-progress table and tests; `ListHealth` returns two records and no production writer uses in-progress yet (F10). |
| Parser resource limits / YAML safety | Pass | Size/line/node limits; YAML depth/alias guards; scalar redaction. |
| Parser→adapter contract | Partial | Contract doc/test added; incomplete for quic/kcp/name-cert/ws early-data and semantic combos; adapter side cross-handoff (F3/F4/F5). |
| Parser silent drops | Partial | URI transport applicability fixed; Clash `hop-interval` and VMess URI fields remain (F1/F2). |
| Fetch TLS / redirects / proxy | Pass | Downgrade, scheme, hop limit, invalid proxy fail-closed; tests. |
| Refresh atomicity / last-known-good | Pass with caveat | Fail-closed on any rejected entry; last good retained; usability caveat (F11). |
| Redaction | Pass for Stage 3 paths | URL and YAML errors sanitized; `Node.Redacted` cross-stage. |
| Node limit | Partial | Stage 3 config side complete; adapter/app wiring cross-stage (F7). |
| Tests | Good but incomplete | New security/contract tests are meaningful; missing tests for F1/F2/F3/F4/F5/F12/F13/F14. |

## Targeted evidence

Overlay tests (temporary files under `/tmp/opencode`, no repository edits):

```text
TestRereviewQUICKCPExtrasOutsideContract   -> quic.* / kcp.* extras emitted
TestRereviewVMessSilentDrop                -> VMess ws type, tcp host/path ignored
TestRereviewParserAcceptsAdapterRejectedCombinations
                                           -> xhttp-no-tls, vision-no-tls,
                                              flow-other, trojan-none accepted
TestRereviewBase64ClashMisrouted           -> base64 Clash parsed as URI list
TestRereviewClashHysteriaHopIntervalSilentDrop
                                           -> hop-interval accepted, extra empty
TestRereviewLoadChmodsArbitraryParent      -> parent 0755 -> 0700 on Load
```

Focused existing tests run and passed:

```text
go test -count=1 ./internal/storage/sqlite -run 'TestSubscriptionValidationAndRedaction|TestHealthInProgressIsIndependentOfLastCompleted|TestOpenTightensExistingDatabaseBeforeSchemaChecks|TestOpenCreatesPrivateWALFiles'
go test -count=1 ./internal/config -run 'TestSocksListen|TestLoadEnforcesPrivate|TestCoreMaxNodes|TestLoadRejectsOversized'
go test -count=1 ./internal/subscription -run 'TestRefreshPartialPayloadFailsClosed|TestHTTPFetcherRejects|TestRefreshYAMLErrorDoesNotLeak|TestKeyedLocker'
go test -count=1 ./internal/subscription/parser -run 'TestApplyTransport|TestParserAdapterContract|TestParseClashDoesNotEcho|TestParseHysteria2Rejects|TestParseTUIC|TestParseClashWithUTF8BOM|TestParseVMessUppercase'
```

## Required follow-ups

1. **Reject Clash Hysteria2 `hop-interval`** (or map it) and add a test. This is
   a direct contract violation and the clearest remaining silent drop.
2. **Complete the parser→adapter contract** for `quic.*`/`kcp.*`,
   `name-cert-verify`, `ws.max-early-data`, `ws.early-data-header-name`, and
   decide `http`/`h2`/`quic`/`kcp` transport support. Align parser, contract,
   tests and adapter; add a contract test that covers every transport and extra
   family.
3. **Stop chmodding arbitrary immediate parents** in `config.Load`/`WriteFile`
   and `sqlite.Open`; reject `/` and shared parents or only chmod directories
   the function created. Add a shared-parent test.
4. **Fix VMess URI silent drops** (`type` on ws/grpc/h2/http; `host`/`path` on
   tcp) by rejecting inapplicable fields.
5. **Fix base64 Clash dispatch** in `parser.Parse`; add a base64 Clash fixture.
6. **Update `HealthRecord`/`ListHealth` documentation and consumers** for the
   two-record representation (completed + in-progress).
7. **Reconsider the fail-closed policy** for mixed subscriptions containing
   unsupported schemes; document the chosen threshold/behavior.
8. **Update stale Stage 3 docs** (schema version 3 / migration 0003).
9. **Cross-handoff (not `cc2bb37`)**: adapter must implement the contract or
   parser must reject unsupported transports/options; app must pass
   `core.max_nodes`; add the adapter interop test for every contract family.

## Residual unknowns

- The current uncommitted adapter/app WIP was not reviewed. It appears to
  address some P0-1/P0-3/P0-5 items and includes a parser interop test, but it
  is not part of `cc2bb37` and may change before landing.
- Remote VLESS XHTTP/Hysteria2 interoperability remains unverified; this review
  makes no claim about real endpoints.
- I did not run the full Stage 3 suite or the race suite. The commit report’s
  evidence was accepted for those, with targeted runs above for the suspected
  fixes.
