# Hysteria2 certificate-pin fix — report

Date: 2026-12-06 (UTC)
Base snapshot: `1c671d9` plus this work
Code commit: `2142d82` — `fix(hysteria2): enforce certificate SHA-256 pins securely`
Prepared follow-up (not committed; blocked on the API worker's uncommitted
neutral contract): `core.DiagnosticsProvider` implementation in
`internal/core/mihomo/diagnostics.go` and its tests. The contract types
(`internal/core/diagnostics.go`, `internal/core/types.go`) are present in the
shared worktree but are still uncommitted and owned by the API worker, so
committing the adapter now would produce a non-building commit.
Pinned core: `Mihomo Meta v1.19.34 linux amd64 with go1.26.11`
(only the verified `/tmp/opencode` binary was used; never the system v1.19.3).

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
- Redaction: `Node.Redacted()` replaces the pin with `<redacted>`; it is never
  emitted by display/RPC/log paths as a real value.
- `SecurityOptions.Fingerprint` keeps its existing browser-only meaning.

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
pin. `fingerprint` and `client-fingerprint` are distinct and may coexist.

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

## Diagnostics follow-up (prepared; blocked on the neutral contract commit)

`internal/core/mihomo/diagnostics.go` implements `core.DiagnosticsProvider`
according to `docs/redesign/API-IMPLEMENTATION-CONTRACT.md`:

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

The implementation and its unit tests pass against the in-flight contract, but
they are intentionally **not committed** here: `internal/core/diagnostics.go`
and the `internal/core/types.go` contract additions are still untracked/modified
by the API worker. Committing only the adapter would not build from `HEAD`.
Once the worker commits the neutral types, the prepared files can be committed
unchanged as a separate adapter commit.

No protobuf/RPC/daemon/app/cli/tui/go.mod files were modified by this work; the
API worker owns those. The API worker was notified of the exact
`CertificateSHA256` field through `docs/redesign/HYSTERIA-CONTRACT.md`.

## Limits

- Local Hysteria2 end-to-end uses a self-signed test certificate with
  `insecure=1`; the pin is the enforced identity in that test. A CA-trusted
  positive path was not added because no public CA can sign `127.0.0.1`.
- Remote Hysteria2 interop is unverified due to the supplied pin mismatch.
- The pin is not secret in a cryptographic sense, but it identifies the
  endpoint; it is redacted from display and never written to reports, logs or
  fixtures.
- Private credential files and the fetched URI were removed after testing; no
  owned child processes remain. The user's existing daemon/core process was not
  touched.