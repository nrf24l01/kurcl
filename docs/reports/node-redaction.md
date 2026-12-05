# Node redaction contract (Stage 3 review P1-10)

Date: 2026-12-06
Scope: `internal/node` only. No RPC, adapter, health or selector changes.

## Problem

`Node.Redacted` previously cleared credentials, extensions and
`ProtocolOptions.Extra`, but kept `Transport.Path` and `Transport.Headers`.
WS/XHTTP paths frequently carry a token, and `Authorization` /
`Proxy-Authorization` / `Cookie` headers carry credentials. The old comment also
claimed the result was “safe for logs, CLI output and default RPC responses”,
which was false for those fields.

## Policy

`Node.Redacted()` now returns a display-only copy with:

- **Credentials** cleared (`Credential{}`).
- **Opaque extensions omitted entirely** (`Extensions{Format: "redacted"}`).
  An opaque payload cannot be selectively scrubbed safely; omitting it is the
  only fail-safe option. Documented limitation: display views lose any
  extension-only detail.
- **Sensitive headers fully replaced** with `<redacted>` when the header name is
  credential-like (case-insensitive substring match: `authorization`,
  `proxy-authorization`, `cookie`, `set-cookie`, `token`, `api-key`, `secret`,
  `password`, `credential`, `session`, `auth`, …). The whole value is replaced,
  not just the first token, so `Bearer <token>` does not leave a prefix.
- **Credential-looking values in non-sensitive headers** (for example
  `X-Custom: Bearer …`, `token=…`, `secret=…`) are replaced whole.
- **Transport path** is replaced with `<redacted-path>` when it contains a query
  (`?`), fragment (`#`), a secret keyword, or a 24+ character token-like path
  segment. Ordinary short paths such as `/api/v1` are preserved because they are
  connectivity-relevant.
- **Sensitive protocol option values** (key or value credential-like) become
  `<redacted>`; non-secret options such as `udp` and `packet-encoding` are kept.
- **Preserved non-secret metadata**: protocol, server, port, transport type,
  transport host, service name, mode, simple path, security mode, SNI, ALPN,
  fingerprint, REALITY public key/short ID, flow, encryption, obfuscation, name,
  enabled flag and source IDs.

Exported helper: `RedactTransportPath(path) (string, bool)` so other layers can
adopt the same policy.

## Identity and mutation guarantees

- `Redacted()` deep-copies first; the original node, its credentials, headers,
  path, options and extensions are never mutated.
- The original node keeps its stable ID and still passes `Validate()`.
- The redacted copy keeps `ID` for display correlation but intentionally fails
  `Validate()` because its scrubbed connection no longer reproduces the stable
  ID. It is display-only and must not be persisted or fed back into selection.

## Tests

`internal/node/redact_test.go` seeds unique secrets into UUID, password,
username, `Authorization`, a mixed-case duplicate `Authorization`,
`Proxy-Authorization`, `Cookie`, a custom `Bearer` header, a token query path,
`obfs-password`, `private-key`, and the opaque extension payload. It asserts:

- `json.Marshal(Redacted())` contains none of the seeded secrets and no
  `Bearer`/`Basic ` scheme prefix.
- Sensitive header values are exactly `<redacted>` (full value).
- Simple paths and non-secret transport/protocol/security metadata survive.
- Extensions are omitted.
- The original node’s ID, credentials, path, headers and extension bytes are
  unchanged and still validate.
- Mutating the redacted copy does not affect the original.

## Remaining limits

- Any secret placed in a non-sensitive-named field with a value that does not
  look like a credential (no auth scheme, no `token=`-style marker) cannot be
  detected generically. Parsers should keep secrets in typed credential fields
  or sensitive-named options.
- Certificates/private keys are not modeled as typed node fields; if they appear
  in opaque extensions they are dropped with the extension payload.
- The RPC layer still owns its own response shaping; it may adopt
  `RedactTransportPath` later. No RPC file was changed here.
