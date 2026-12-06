# Hysteria2 certificate-pin review — security/correctness (rereview)

**Rereviewed series:** `c1bac6c` (P1–P4 fix), `c0de5ad` (stale-test rename),
`d389817` (nested non-secret retention), `2c4075c` (raw+canonical log tokens).
Tip reviewed: `2c4075c` (parent of the series: `6419d8e`).
Prior review and findings: earlier revision of this file (P1–P5) against
`2142d82`/`5f69f96`.
Scope only: `internal/node`, `internal/subscription/parser`,
`internal/core/mihomo`, the pin tests and the pin docs/contract.
Unrelated TUI/API/daemon work in the shared tree (including the API worker's
uncommitted `internal/rpc` changes) was not reviewed and `go test ./...` was not
run. No product code was edited by this review; two findings are routed below.

**Pinned core:** Mihomo Meta `v1.19.34` linux amd64
(`/tmp/opencode/kurcl-stage2/mihomo`, verified, not the system `v1.19.3`).

## Verdict

**Security: pass with one low residual.** Every prior security finding is
closed on the enforce path. The only residual is a nested-empty-pin import
nuance (R1): the parser stores an empty nested `download-settings.fingerprint`,
but the adapter rejects it at `Supports`/`Validate`/render, so no unpinned
traffic and no unpinned rendered config can result. That is fail-closed, but the
docs overstate it as an “import boundary” rejection.

**Compliance: pass with documentation nits.** P1 (top-level URI/Clash), P2, P3,
P4, P5 are implemented and tested with synthetic pins only. Residual doc
numbering (R2) and one conversion regression test (R3, assigned to the API
worker who owns RPC) remain.

**Quality: pass.** Scoped `go vet`, unit, race and the real-QUIC e2e (3× race)
are green; the redactor preserves useful non-secret nested values; the domain
package uses generic pin/credential token classification, not a Mihomo schema.

**Publish:** no security blocker. Before publish, fix R1 wording (or reject
nested empty pins at parse) and land the API-worker converter regression (R3).
History is public certificate metadata, not a secret; user decision, no
automatic rewrite.

## P1 — explicit present-but-empty pin (fixed at top level; residual R1 nested)

Prior finding: a present empty `pinSHA256`/`fingerprint`/nested
`download-settings.fingerprint` silently became “no pin”.

Verified now:

- URI `pinSHA256=` / `pinSHA256=%20` / `pinSHA256=:::` → rejected at parse
  (`internal/subscription/parser/uri.go` presence check before normalize).
- Clash `fingerprint: ""` / whitespace → rejected
  (`internal/subscription/parser/clash.go`).
- Adapter nested `download-settings.fingerprint: ""`/whitespace → rejected at
  `Supports`/`Validate` (`internal/core/mihomo/nodes.go`
  `buildXHTTPDownloadSettings`), so the node is filtered and never rendered.
- Absent pin still allowed at URI, Clash and nested; empty is “absent” only at
  `node.NormalizeCertificateSHA256`.
- Duplicate `pinSHA256` query parameter rejected by `parseQuery`.
- Duplicate nested/JSON keys rejected by strict decoders in both the parser
  (`decodeStrictJSON`, any depth) and the adapter (`decodeStrictJSONValue`,
  any depth); duplicate Clash YAML keys are rejected by `yaml.v3`.
  Different-case aliases (e.g. `Fingerprint`) are unknown keys, not silent
  merges.

**Residual R1 (low):** a present empty nested pin supplied through the URI
`extra=` param (or a Clash `xhttp-opts.download-settings` map) is accepted by
the **parser** and stored in opaque `Extra`; only the adapter rejects it. I
confirmed end-to-end that the node is then `supported=false`
(`download-settings.fingerprint is present but empty …`) and therefore excluded
— no unpinned traffic. So the security outcome is fail-closed, but
`docs/reports/hysteria2-fix.md` and `docs/redesign/HYSTERIA-CONTRACT.md` claim
rejection “at the import boundary / every import boundary (URI, Clash, XHTTP
download-settings)”, which is not true for the nested case. Fix by validating
nested pin keys in the parser, or by correcting the wording to “adapter
boundary for nested XHTTP options”.

## P2 — nested XHTTP pin redaction (fixed)

`internal/node/redact.go` now performs backend-neutral structured redaction of
opaque `ProtocolOptions.Extra` values:

- pin-shaped scalars (64 hex, optional colons, any case) replaced, including
  nested JSON and arrays;
- generic pin keys (`fingerprint`, `pinSHA256`, `certificate_sha256`,
  `cert-pin`, …) replaced;
- nested credential-like keys (password/token/authorization/private-key/…) and
  credential-shaped values replaced via a narrower `sensitiveOpaqueKey`;
- useful non-secret fields preserved: `path`, `host`, `mode`, `headers` (sans
  auth), browser `client-fingerprint`, REALITY `public-key`, padding keys.

Independent provisional evidence (not a repo test): importing a Clash
VLESS/XHTTP node with a `download-settings` pin, then `Redacted()` +
`json.Marshal`, yields the pin absent, `"fingerprint":"<redacted>"` (JSON-escaped
`\u003credacted\u003e`), and `path`/`host`/`client-fingerprint` intact.

**Conversion path inspected:** `internal/rpc/convert.go`
`nodeDetailToProto` serializes `value.Node.Redacted()`; `connectionToProto`
copies `ProtocolOptions.Extra` verbatim from that redacted copy;
`nodeSummaryToProto` carries no pin or `Extra`. This is the only RPC projection
of `ProtocolOptions` (no un-redacted sibling path found). The API worker is
changing `convert.go`; its converter-level regression test is **not** present in
this tree, so this review does **not** claim one exists. The node-level marshal
test is the provisional evidence (R3).

## P3 — adapter normalization (fixed)

`planNode` normalizes `Security.CertificateSHA256` before building the plan, so
colon-separated/uppercase input renders canonical lowercase 64-hex
`fingerprint`. Test `TestCertificatePinRenderedNormalized` covers it; I confirmed
the colon/uppercase → lowercase rendering independently in the prior review and
the current test is green. Malformed typed pins are still rejected.

## P4 — core-log redaction (fixed)

`newRedactor` (`internal/core/mihomo/events.go`) now seeds the scrubber from
`node.CertificatePinTokens`, which returns the typed pin **and** pin-shaped
values from opaque options (including nested JSON), adding both the raw and
canonical forms (2c4075c). `TestRedactorScrubsCertificatePins` proves a
colon/uppercase nested pin and its canonical lowercase form are scrubbed while
unrelated text is untouched. Logs go through this scrubber at
`internal/core/mihomo/lifecycle.go` supervisor output.

## P5 — wording/UX (fixed, one nit)

The report/contract overstated claims were corrected and Clash
`fingerprint: chrome` now returns a hint mentioning `client-fingerprint`.
**Residual R2 (nit):** `docs/redesign/HYSTERIA-CONTRACT.md` invariant list now
numbers `… 6, 7, 8, 7, 8` (duplicate 7/8). Cosmetic only.

## Residual risks (non-security-blocking)

- **R1** nested empty/whitespace (and nested malformed) pin accepted by the
  parser, rejected fail-closed by the adapter; docs overstate “import boundary”.
- **R2** contract invariant numbering 8/7/8.
- **R3** converter-level RPC regression test pending, owned by the API worker;
  provisional node-marshal evidence only.
- **R4** structured redaction/`CertificatePinTokens` only parse *valid* JSON
  inside `Extra`. A hand-mutated DB/API value that is malformed JSON containing
  an embedded pin would be neither redacted nor scrubbed. Normal import paths
  reject malformed JSON, so this is defense-in-depth only.
- **R5** pre-existing over-redaction: top-level `Extra` keys containing
  `session`/`auth` substrings (e.g. `xhttp.session-placement`) are redacted, and
  `sensitiveOpaqueKey` carries the protocol-ish token `obfs-password`. These are
  credential-token heuristics, not a Mihomo schema dependency, and predate this
  fix; display-only, no functional impact.

## Domain-boundary check

`internal/node` now contains `IsCertificatePinShaped`, `CertificatePinTokens`,
`isPinKey`, and `sensitiveOpaqueKey`. Classification is generic (pin-shaped
value shape; generic pin key names; credential-token substrings). No traversal
of Mihomo-specific option structs and no backend schema keys (e.g.
`xhttp.download-settings`, `client-fingerprint`) are hardcoded as domain logic —
`client-fingerprint` is preserved by *not* matching generic pin/credential
tokens. The one protocol-flavoured token, `obfs-password`, is a credential name
that already existed in `sensitiveKey`.

## Compliance matrix

| Requirement | Result |
|---|---|
| Explicit present-empty `pinSHA256` (URI) rejected | Pass |
| Explicit present-empty Clash `fingerprint` rejected | Pass |
| Explicit present-empty nested `download-settings.fingerprint` rejected | Pass at adapter; parser accepts (R1, fail-closed) |
| Absent pin allowed | Pass (URI, Clash, nested) |
| Duplicate `pinSHA256` / duplicate JSON keys (ambiguous pins) fail | Pass |
| `Node.Redacted` redacts typed + nested pin, keeps useful non-secret values | Pass |
| Redaction is backend-neutral/generic, not Mihomo schema | Pass |
| Adapter renders typed pin as canonical strict 64-hex `fingerprint` | Pass |
| Redactor scrubs raw and canonical pin tokens incl. nested | Pass |
| `insecure` independent; wrong pin fails; no target hits | Pass (real QUIC e2e, 3× race) |
| RPC `NodeDetail` cannot carry the pin | Path inspected; converter test pending (R3) |
| Import boundary / daemon abstraction / UI unchanged | Pass (pin files only) |
| No actual pin in docs/review; synthetic fixtures only | Pass |

## Source verification (precise target; no broad scan)

The pinned source was not re-swept. Prior targeted verification of
`/tmp/opencode/kurcl-stage2` (`v1.19.34`) stands: `fingerprint` is the SHA-256
certificate pin; browser names are rejected; colon/case accepted; `GetTLSConfig`
installs `VerifyConnection` only when `len(Fingerprint) > 0` and sets
`InsecureSkipVerify=true` when a pin is present. That empty-means-no-pin backend
behaviour is why R1's adapter rejection matters.

## Verification run (scoped; not a broad rerun)

```text
go vet ./internal/node ./internal/subscription/parser ./internal/core/mihomo
go test -count=1 ./internal/node ./internal/subscription/parser \
    ./internal/core/mihomo ./internal/subscription ./internal/storage/sqlite
go test -race -count=1 (same set)
MIHOMO_BINARY=<pinned v1.19.34> go test -count=3 -race \
    -run '^TestMihomoHysteria2CertificatePinEndToEnd$' ./internal/core/mihomo
```

All passed. The e2e uses a real pinned-Mihomo Hysteria2 QUIC inbound (not
`mihomo -t` or a TLS-only helper) with a self-signed fixture cert and a counting
HTTPS target: correct pin routes (204), wrong pin fails with `insecure=1` and
the target count does not increase, and the correct pin recovers. Temporary
independent tests (redaction-on-marshal, empty matrix, nested parse-vs-adapter,
Clash nested duplicate/absence) were removed after use; no product file changed.

## Remote outcome (qualified)

Not retried; no URI/credential available to this review and no secret is
reproduced. The recorded opt-in result remains a certificate-pin mismatch
(`certificate fingerprints do not match`), enforced and not stripped, so
**remote Hysteria2 interoperability remains unverified** until the provider
corrects the pin/endpoint or rotates the certificate.

## History/privacy note (sanitized; no value reproduced)

The real endpoint certificate fingerprint introduced in `2142d82` was replaced
by a synthetic value in `5f69f96`; it remains only in git trees
`2142d82..ba635c7`, absent from `HEAD` and the working tree. It is a public
certificate SHA-256, not a credential/private key/URI/password/UUID, though it
is endpoint-identifying and this project treats pins as private diagnostic data.
Treat as public-metadata/privacy, not a secret leak. No URI/host/password/UUID/
private key found in the pin commits. No history rewrite performed; **do not
publish until the user decides** whether to rewrite history or accept the
metadata. Never quote the value in reports, issues or chat.

## Blockers / routing

1. **No security blocker.** P1/P2/P4 security behavior is fail-closed and
   verified; P3/P5 implemented.
2. **R1 (pin owner):** validate nested pin keys in the parser or correct the
   “import boundary” wording. Fail-closed today, so not blocking security.
3. **R3 (API worker):** land the converter-level RPC regression for
   `NodeDetail.ProtocolOptions`; this review only asserts the inspected path and
   provisional node-marshal evidence.
4. **History:** user decision; no automatic rewrite, no publish before it.
