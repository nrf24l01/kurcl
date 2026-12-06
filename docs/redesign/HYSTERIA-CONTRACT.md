# Hysteria2 certificate-pin contract (Kurcl)

Status: implementation contract, owned by the Hysteria2 pin fix.
Audience: `internal/node`, `internal/subscription/parser`, `internal/core/mihomo`
and the parallel API/UI worker (notification only; no protobuf change is
requested or made by this work).

## Problem

Kurcl previously overloaded one field, `node.SecurityOptions.Fingerprint`, for
two unrelated security concepts:

- a browser TLS/ClientHello fingerprint (`chrome`, `firefox`, …), rendered as
  Mihomo `client-fingerprint`;
- a SHA-256 certificate pin (`pinSHA256` in a Hysteria2 URI, `fingerprint` in a
  Clash proxy), rendered as Mihomo `fingerprint`.

Because the two were conflated, a Hysteria2 `pinSHA256` was rejected as
"unsupported", and a browser fingerprint on Hysteria2/Trojan/TUIC could be
mis-rendered as a certificate pin. Pinned Mihomo v1.19.34 rejects browser names
in `fingerprint` (`component/ca/fingerprint.go`), so that was also broken.

## Exact field

```go
// internal/node/model.go
type SecurityOptions struct {
    Mode          SecurityMode
    ServerName    string
    ALPN          []string
    Fingerprint   string // browser TLS identity (Mihomo client-fingerprint)
    CertificateSHA256 string // certificate pin (Mihomo fingerprint); empty = none
    AllowInsecure bool
    Reality       *RealityOptions
}
```

- Field name: `CertificateSHA256` (exported, string).
- Canonical wire key: `certificate_sha256` (JSON, `omitempty`).
- Backend-neutral: it means "SHA-256 of the DER-encoded server certificate",
  not a backend-specific option name.
- `Fingerprint` keeps its existing meaning: browser TLS identity only. It is
  never a certificate pin.

## Normalization (single source of truth)

`node.NormalizeCertificateSHA256(raw string) (string, error)`:

- trims surrounding ASCII whitespace;
- removes every `:` separator (so colon-separated fingerprints are accepted);
- lowercases ASCII hex;
- requires exactly 64 hex characters after normalization;
- empty input returns `("", nil)` (absent pin);
- any other length, non-hex character, or internal whitespace/other separator is
  rejected with a `*node.ValidationError` on
  `security.certificate_sha256`.

`node.ValidateConnection` enforces this for every node, so a malformed pin can
never be persisted, hashed into an ID, or rendered.

## Identity (stable node ID)

- Empty `CertificateSHA256` must not change any existing node ID. The canonical
  JSON omits the field when empty, so unpinned IDs are byte-identical to before.
  This is covered by literal-ID regression tests.
- A non-empty pin is normalized and included in the canonical JSON, so:
  - two pins that differ only by case/colons produce the same ID;
  - a different effective pin produces a different ID.

## Parser mapping

| Source | Option | Maps to |
|---|---|---|
| Hysteria2 URI | `pinSHA256` | `Security.CertificateSHA256` (normalized) |
| Clash/Mihomo proxy | `fingerprint` | `Security.CertificateSHA256` (normalized; this is a cert pin) |
| Clash/Mihomo proxy | `client-fingerprint` | `Security.Fingerprint` (browser identity) |
| VLESS/VMess/Trojan URI | `fp` | `Security.Fingerprint` (browser identity) |

Pin validation happens at two distinct boundaries, and the node model stays
backend-neutral:

- **Top-level import parsers** (`internal/subscription/parser`): a malformed
  `pinSHA256` (Hysteria2 URI) or top-level Clash `fingerprint`, and a key that is
  **present but empty or whitespace-only**, are rejected at parse time. Empty
  means absent only at the node-normalizer level, where a programmatically
  constructed connection may legitimately omit the field.
- **Nested opaque options** (for example XHTTP `download-settings`): the generic
  node model stores these as opaque `ProtocolOptions.Extra` and does not import
  backend schema. A nested empty/malformed `download-settings.fingerprint` is
  therefore *not* rejected by the parser; the Mihomo adapter rejects it in
  `Supports`/`planNode`, so the node is reported incompatible and filtered
  fail-closed before it can reach a running core. No empty pin is ever rendered.

Duplicate/ambiguous aliases are rejected where the layer can see them: a
repeated `pinSHA256` query parameter, a duplicate Clash YAML key, and duplicate
keys inside parser-decoded nested JSON (strict decoding). `pinSHA256` remains
rejected for URI schemes that do not define a certificate pin (only Hysteria2
defines it in this model). `client-fingerprint` and `fingerprint` are distinct
keys and may coexist.

## Adapter rendering (pinned Mihomo v1.19.34, source-verified)

| Proxy type | `Security.CertificateSHA256` | `Security.Fingerprint` |
|---|---|---|
| VLESS | `fingerprint` | `client-fingerprint` |
| VMess | `fingerprint` | `client-fingerprint` |
| Trojan | `fingerprint` | `client-fingerprint` |
| Hysteria2 | `fingerprint` | not applicable (rejected, never emitted) |
| TUIC | `fingerprint` | not applicable (rejected, never emitted) |

Pinned source evidence: `adapter/outbound/{vless,vmess,trojan,hysteria2,tuic}.go`
each declare `Fingerprint` (certificate pin) and pass it to
`component/ca.GetTLSConfig`; VLESS/VMess/Trojan additionally declare
`ClientFingerprint` (`client-fingerprint`). `ca.NewFingerprintVerifier` compares
`sha256.Sum256(cert.Raw)` and explicitly rejects browser names in `fingerprint`.

`allow_insecure`/`skip-cert-verify` remains an independent setting. The pin is
still enforced when TLS chain verification is skipped: Go `crypto/tls` and the
qtls path used by the pinned QUIC client invoke `VerifyConnection` even when
`InsecureSkipVerify` is true. A wrong pin must fail with `insecure=1`.

The adapter re-normalizes the typed pin before rendering, so the emitted
`fingerprint` is always the canonical 64-lowercase-hex form (colon-separated or
uppercase input is accepted at the domain boundary and normalized on output).
An empty `download-settings.fingerprint` that is present in an opaque XHTTP
option is rejected, not emitted as an empty key.

## Redaction

`Node.Redacted()` replaces a non-empty `CertificateSHA256` with `<redacted>`,
like other security-sensitive values. It also performs backend-neutral
structured redaction of opaque `ProtocolOptions.Extra` values: a pin-shaped
scalar (64 hex with optional colons, any case) and any value under a generic
pin key (`fingerprint`, `pinSHA256`, `certificate_sha256`, `cert-pin`, …) or a
credential-like key is replaced with `<redacted>`, including inside nested JSON
such as `xhttp.download-settings`. Useful non-secret nested fields (path, host,
mode, headers, browser `client-fingerprint`) are preserved; the browser
fingerprint remains a distinct typed field. This is what keeps the pin out of
`NodeDetail.ProtocolOptions` and other display/RPC projections, because the RPC
converter serializes `Node.Redacted()`.

The pin is not a credential, but it identifies the endpoint and is treated as
private diagnostic data. The core-log redactor also scrubs the typed pin and
pin-shaped values found in opaque options.

## API/UI worker notification (no protobuf edit here)

If diagnostics or node detail must show pin presence, project it as a boolean
("certificate pin configured") from `node.Redacted()`/adapter support data. Do
not add the raw pin to any RPC message, log, event or UI fixture. This work does
not modify `.proto`, `internal/rpc`, `internal/daemon`, `internal/app`,
`internal/cli` or `go.mod`.

## Invariants tested

1. `pinSHA256` is accepted, normalized and rendered as `fingerprint`.
2. A browser fingerprint never becomes `fingerprint`, and a cert pin never
   becomes `client-fingerprint`.
3. Unpinned node IDs are unchanged (literal regression vectors).
4. A changed pin changes the ID; case/colon variants do not.
5. Malformed pins are rejected by node validation, the top-level parser, or the
   adapter for nested opaque options.
6. A present-but-empty or whitespace-only pin is rejected at the top-level URI
   and Clash parser boundaries, and by the adapter for XHTTP
   `download-settings`; no empty pin is rendered ("no pin" is never silently
   substituted for an explicitly present pin).
7. Duplicate/ambiguous pin aliases (repeated query parameter, duplicate Clash
   key, duplicate parser-decoded nested JSON key) are rejected.
8. A correct pin works end to end against a local pinned-Mihomo Hysteria2
   inbound even with `insecure=1`.
9. A wrong pin fails even with `insecure=1`, and no traffic reaches the target.
10. The real provided Hysteria2 endpoint is verified only in an opt-in test that
    reads a private credential file; no secret is printed, committed or logged.
