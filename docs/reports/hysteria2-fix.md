# Hysteria2 certificate-pin fix — report

Date: 2026-12-06 (UTC)
Base snapshot: `1c671d9` plus this work
Code commits:
- `2142d82` — `fix(hysteria2): enforce certificate SHA-256 pins securely`
- `5f69f96` — synthetic fixture replacement
- `e05e0e3` / `fb7694c` — reports
- `b045691` — `core.DiagnosticsProvider` on the committed neutral contract
  (`4b1f57a`/`26172b7`); this is committed, not blocked
- follow-up P1/P2/P3/P4 hardening commit (this review cycle)
Pinned core: `Mihomo Meta v1.19.34 linux amd64 with go1.26.11`
(only the verified `/tmp/opencode` binary was used; never the system v1.19.3).

Coordination note: commit `b9375f2` was intended as these pin docs but the
shared index already contained concurrent API/TUI work, so that commit also
contains other owners' staged changes. It is left intact per the manager ruling;
the API/TUI owner verifies its own code separately. This report documents only
the pin work.

## Root cause

Kurcl used one field, `SecurityOptions.Fingerprint`, for two unrelated
security concepts:

- a browser TLS/ClientHello identity (`chrome`, `firefox`, …), rendered as
  Mihomo `client-fingerprint`;
- a SHA-256 certificate pin (Hysteria2 URI `pinSHA256`, Clash `fingerprint`),
  rendered as Mihomo `fingerprint`.

Consequences:

1. Hysteria2 `pinSHA256` was rejected as unsupported, so a verifiable pinned
   endpoint could not be used without weakening security.
2. Browser fingerprints on Hysteria2/Trojan/TUIC could be emitted as
   `fingerprint`. Pinned Mihomo interprets `fingerprint` as a certificate pin
   (`component/ca/fingerprint.go`: `sha256.Sum256(cert.Raw)`, 32 bytes, browser
   names explicitly rejected), so such configurations were broken and
   security-semantically wrong.
3. The neutral model could not carry a real certificate pin, so parser,
   identity and rendering disagreed.

Verified pinned-source facts:

- `adapter/outbound/{vless,vmess,trojan,hysteria2,tuic}.go` each have a
  `Fingerprint` field passed to `ca.GetTLSConfig` (certificate pin).
- VLESS/VMess/Trojan additionally have `client-fingerprint` (browser identity).
- Hysteria2/TUIC have no `client-fingerprint`.
- The official Hysteria2 client computes `sha256` of the end-entity
  certificate (`rawCerts[0]`) for `pinSHA256`, matching the Hysteria2 URI
  specification and pinned Mihomo.
- Go TLS (and the qtls path used by the pinned QUIC client) invokes
  `VerifyConnection` even when `InsecureSkipVerify` is true, so a pin remains
  enforced when the provider explicitly sets `insecure=1`.

## Contract and API

Full contract: `docs/redesign/HYSTERIA-CONTRACT.md`.

- New field: `node.SecurityOptions.CertificateSHA256 string`.
- Canonical JSON key: `certificate_sha256`, `omitempty`.
- Normalizer: `node.NormalizeCertificateSHA256` — trims, removes `:` separators,
  lowercases, requires exactly 64 hex characters; empty means "no pin";
  malformed input is rejected with `security.certificate_sha256`.
- Identity: a non-empty pin is included in the canonical connection, so a
  different effective pin changes the stable ID. Empty pin is omitted, so all
  existing unpinned IDs are byte-identical (literal regression vectors).
- Redaction: `Node.Redacted()` replaces the typed pin with `<redacted>` and
  performs backend-neutral structured redaction of pin-shaped values inside
  opaque `ProtocolOptions.Extra` JSON (for example
  `xhttp.download-settings.fingerprint`). The RPC converter serializes
  `Node.Redacted()`, so `NodeDetail.ProtocolOptions` no longer carries the pin.
- `SecurityOptions.Fingerprint` keeps its existing browser-only meaning.
- Adapter rendering re-normalizes the typed pin, so the emitted `fingerprint`
  is always canonical lowercase 64-hex even if a programmatic node supplied a
  colon-separated or uppercase value.

Parser mapping:

| Source | Maps to |
|---|---|
| Hysteria2 URI `pinSHA256` | `CertificateSHA256` (normalized) |
| Clash `fingerprint` | `CertificateSHA256` (normalized) |
| Clash `client-fingerprint` | `Fingerprint` (browser) |
| VLESS/VMess/Trojan URI `fp` | `Fingerprint` (browser) |
| XHTTP download-settings `fingerprint` | certificate pin (normalized) |
| XHTTP download-settings `client-fingerprint` | browser fingerprint |

`pinSHA256` remains rejected for URI schemes that do not define a certificate
pin. A top-level `pinSHA256`/Clash `fingerprint` that is present but
empty/whitespace-only is rejected by the parser; empty means absent only at the
node normalizer. A nested XHTTP `download-settings.fingerprint` is generic
opaque data in the node model (no backend schema imported), so an empty or
malformed nested value is accepted by the parser and rejected by the Mihomo
adapter in `Supports`/`planNode`, filtering the node fail-closed before a core
can run it; no empty pin is rendered. Duplicate/ambiguous pin aliases (repeated
query parameter, duplicate Clash key, duplicate parser-decoded nested JSON key)
are rejected. A Clash `fingerprint: chrome` error suggests `client-fingerprint`.
`fingerprint` and `client-fingerprint` are distinct and may coexist.

Adapter rendering (pinned v1.19.34, source-verified):

| Proxy type | `CertificateSHA256` | `Fingerprint` |
|---|---|---|
| VLESS | `fingerprint` | `client-fingerprint` |
| VMess | `fingerprint` | `client-fingerprint` |
| Trojan | `fingerprint` | `client-fingerprint` |
| Hysteria2 | `fingerprint` | rejected (no backend field) |
| TUIC | `fingerprint` | rejected (no backend field) |

`insecure`/`skip-cert-verify` remains independent. A wrong pin must fail even
with `insecure=1`; the pin is never stripped to force connectivity.

## Verification

Commands (scoped to the owned packages):

```text
go vet ./internal/node ./internal/subscription/parser ./internal/core/mihomo
go test -count=1 ./internal/node ./internal/subscription/parser \
    ./internal/core/mihomo ./internal/storage/sqlite ./internal/subscription
go test -race -count=1 (same set)
```

All passed.

Unit coverage includes:

- normalization (case/colons, wrong length, non-hex, internal whitespace,
  separators, browser names);
- literal unpinned-ID regression vectors for Trojan, Hysteria2 and VLESS;
- pin-bearing identity changes; colon/case variants do not;
- malformed pins rejected by node validation, parser and adapter;
- parser mapping for Hysteria2 URI and Clash VLESS/VMess/Trojan/Hysteria2/TUIC;
- browser fingerprints never become `fingerprint`;
- rendering matrix above; pin + browser coexistence;
- redaction and clone safety;
- diagnostics (prepared follow-up): older binary reports the actual detected
  version with `VERSION_MISMATCH`/`BLOCKED`, while the protocol stays
  `SUPPORTED`; a stopped process reports `STOPPED`, not unsupported; detection
  failure is typed.

### Local end-to-end proof (actual pinned Mihomo)

`TestMihomoHysteria2CertificatePinEndToEnd` runs a second pinned-Mihomo process
as a local Hysteria2 inbound (self-signed test certificate, fixture credentials
only) and a controlled HTTPS target. The node uses `insecure=1` plus a
certificate pin, so chain verification is skipped but the pin must still match.

Observed:

- correct pin: primary production-SOCKS request reaches the target, HTTP 204,
  latency recorded;
- wrong pin (only the pin changed): node-bound and production requests fail,
  and the controlled target sees no additional request;
- correct pin still works after the wrong-pin attempt;
- repeated 3× with `-race`, all passed.

This proves the pin is enforced independently of `insecure=1`.

### Remote opt-in status (alias `HY2-A`)

The supplied Hysteria2 endpoint was tested once, bounded, through the real
adapter (`KURCL_REMOTE_HY2_URI_FILE` pointing at a private `0600` file; no
command-line secret, no credential/host/pin logging).

Result: the TLS/QUIC handshake reached the server (obfuscation and SNI path
worked) and failed with:

```text
CRYPTO_ERROR 0x12a (local): certificate fingerprints do not match
```

Classification: **certificate-pin mismatch**, not a network timeout and not a
Kurcl rendering failure. The supplied `pinSHA256` does not match the
certificate currently presented by the endpoint. The pin was enforced and was
not stripped. Consequently remote Hysteria2 interoperability remains
**unverified** until the provider corrects the pin or endpoint (for example
after certificate rotation or a regenerated URI). No claim of remote success is
made.

Wrong-pin behavior was demonstrated locally (above) and is also what the remote
endpoint produced naturally: the configured pin did not match, so no
production request was allowed.

## Diagnostics follow-up (committed)

`b045691` implements `core.DiagnosticsProvider` in
`internal/core/mihomo/diagnostics.go` on the neutral contract committed by the
API worker (`4b1f57a`/`26172b7`):

- actual `mihomo -v` version is reported even when the pinned gate blocks
  capabilities;
- static `Support` is separate from runtime `Availability`;
- an older binary yields `VERSION_MISMATCH`/`BLOCKED` while protocols remain
  `SUPPORTED`;
- a stopped process yields `STOPPED`/`CORE_STOPPED`, never `UNSUPPORTED`;
- `mihomo -v` is bounded and cached; diagnostics do no network I/O and do not
  start/stop/validate the core;
- the pinned v1.19.34 path is asserted `READY` with Hysteria2
  `SUPPORTED`/`READY` in the local end-to-end test.

The earlier note that this was blocked is historical and has been corrected.

## Review closure (P1–P5)

An independent review (`docs/redesign/reviews/hysteria-review.md`) confirmed the
core pin enforcement and raised P1–P5. This follow-up closes them in the owned
`internal/node`, `internal/subscription/parser` and `internal/core/mihomo`
files; no RPC/daemon/UI/proto files were edited.

- **P1 (explicit empty pin fail-open) — closed.** Top-level `pinSHA256` and
  Clash `fingerprint` values that are empty or whitespace-only are now rejected
  by the parser; empty remains "absent" only at
  `node.NormalizeCertificateSHA256`. A nested XHTTP
  `download-settings.fingerprint` is opaque generic data in the node model, so
  the parser still stores it and the Mihomo adapter rejects an empty/malformed
  nested value in `Supports`/`planNode`, filtering the node fail-closed before
  it can reach a running core (R1 in the re-review). Duplicate `pinSHA256`
  query parameters, duplicate Clash YAML keys, and duplicate parser-decoded
  nested JSON keys are rejected instead of silently collapsing. Regression
  tests cover URI empty/whitespace, Clash empty/whitespace, adapter
  nested-empty/whitespace, and duplicate nested JSON.
- **P2 (XHTTP nested pin not redacted) — closed.** `Node.Redacted()` now
  performs backend-neutral structured redaction of opaque
  `ProtocolOptions.Extra` values: pin-shaped scalars and generic pin keys are
  replaced inside nested JSON while useful non-secret fields and the browser
  `client-fingerprint` are preserved. Because `internal/rpc/convert.go`
  serializes `Node.Redacted()`, the pin no longer reaches
  `NodeDetail.ProtocolOptions`. The node-level regression test marshals the
  redacted node and asserts the pin is absent. A converter-level RPC regression
  test is assigned to the API/RPC owner and is **not yet added**; this report
  does not claim it exists.
- **P3 (adapter rendered raw pin) — fixed.** `planNode` normalizes the typed pin
  before rendering; a colon/uppercase input renders canonical lowercase 64-hex.
- **P4 (core-log scrubber missing pin) — fixed.** `newRedactor` now includes
  `node.CertificatePinTokens`, which returns the typed pin and pin-shaped
  values from opaque options; a unit test proves both are scrubbed.
- **P5 (report/contract wording) — fixed.** The overstated claims above are
  corrected, and a Clash browser-name `fingerprint` error now suggests
  `client-fingerprint`.

## Limits

- Local Hysteria2 end-to-end uses a self-signed test certificate with
  `insecure=1`; the pin is the enforced identity in that test. A CA-trusted
  positive path was not added because no public CA can sign `127.0.0.1`.
- Remote Hysteria2 interop is unverified due to the supplied pin mismatch. The
  endpoint was not retried and the pin was not stripped or weakened.
- The pin is not secret in a cryptographic sense, but it identifies the
  endpoint; it is redacted from display and never written to reports, logs or
  fixtures. All fixtures use synthetic pin values.
- Private credential files and the fetched URI were removed after testing; no
  owned child processes remain. The user's existing daemon/core process was not
  touched.