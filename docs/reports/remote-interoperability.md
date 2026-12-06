# Remote Interoperability Diagnostics — Kurcl

Date: 2026-12-06 (UTC)
Code snapshot: committed `HEAD` `1c671d9d01d567f6ede6c011cb4ab503b9b4a287`
Pinned core: `Mihomo Meta v1.19.34 linux amd64 with go1.26.11`
(binary verified before use; only the pinned `/tmp/opencode` binary was used,
never the system `v1.19.3`).

**Status: superseded by the Hysteria2 pin fix.** The sections below describe
the pre-fix diagnostics (when `pinSHA256` was rejected). `pinSHA256` is now a
typed, normalized certificate pin rendered as Mihomo `fingerprint`; see the
follow-up at the end and `docs/reports/hysteria2-fix.md`.

Scope: **diagnostics only**. No product code, parser, adapter, supervisor, or
service configuration was changed; nothing was committed. The existing user
daemon/service was not touched. All probes ran through an isolated in-process
adapter instance with a private runtime directory and ephemeral loopback ports,
using only the parsed nodes and the adapter-generated `REJECT` selector. No
provider rules, controllers, executables, TUN/DNS, or arbitrary config were
loaded.

## Inputs (sanitized aliases)

- `SUB-A`: the HTTPS subscription URL supplied by the user. Raw URL withheld.
- `HY2-A`: the `hysteria2://` URI supplied by the user. Raw URI, password,
  obfuscation password, SNI, and certificate pin withheld.
  Options present: `insecure=1`, `obfs=salamander`, `obfs-password`,
  `pinSHA256`, `sni`.
- Secrets were handled only in ephemeral `0700` directory
  `/tmp/opencode/remote-interop` with `0600` files; no secret was passed on a
  command line, written to the repo, or printed to tool output. Diagnostic
  logging used a scrubber for credentials, URLs, and hex strings.

## Fetch (actual subscription helper)

Authoritative fetch used the product helper
`internal/subscription/fetch.go` (`NewHTTPFetcherChecked` + `Fetch`), not a
hand-rolled client:

- direct transport (`base.Proxy = nil`, no environment proxy), 20 s timeout,
  8 MiB response cap, 1 attempt for this bounded diagnostic;
- redirect policy: max 5 redirects, only `http`/`https`, and an explicit
  refusal of HTTPS-to-HTTP downgrade;
- errors are sanitized by the helper and did not contain the raw URL.

Result: `HTTP 200`, `1061` bytes, no redirect, within all bounds. Parsing used
the real `internal/subscription/parser` with default options.

## Parse and support classification

- Format: URI list.
- Nodes: 4 parsed, 0 rejected, 0 warnings.
- All 4 subscription nodes: `VLESS` + `XHTTP` + `TLS`, `supported=true`.
- Rendered proxy shape (sanitized): identical across all four:
  `network=xhttp`, `tls=true`, `alpn=[h2]`,
  `client-fingerprint="chrome"`, `xhttp-opts` with `path`, `host`, `mode`;
  modes present: `stream-one`, `stream-up`, `stream-one`, `stream-up`.
  Server, SNI, and path are distinct per node (provider-side values withheld).
- `HY2-A`: parse rejected before any connection:
  `hysteria2 URI: pinSHA256 certificate pinning is not supported by the pinned
  backend; refusing to drop a security pin`.
  This is the intended fail-closed behavior: the pin is not stripped, TLS is
  not downgraded, and `insecure=1` is not treated as permission to drop the pin.

## `pinSHA256` vs TLS client fingerprint (critical distinction)

Verified against pinned Mihomo v1.19.34 sources:

- `adapter/outbound/hysteria2.go`: `Hysteria2Option` has both `fingerprint`
  (certificate pin) and the inherited `client-fingerprint` (browser/uTLS
  fingerprint). It passes `Fingerprint` into `ca.GetTLSConfig`, alongside
  `InsecureSkipVerify: option.SkipCertVerify`.
- `component/ca/fingerprint.go`: `NewFingerprintVerifier` strips colons, hex
  decodes, requires exactly 32 bytes (SHA-256), and compares against
  `sha256.Sum256(cert.Raw)` for each certificate in the presented chain. A
  non-leaf match re-verifies the chain with the pinned certificate as a trusted
  root. The same function explicitly rejects browser fingerprint names with:
  "`fingerprint` is used for TLS certificate pinning. If you need to specify
  the browser fingerprint, use `client-fingerprint`".
- Hysteria 2 URI specification: `pinSHA256` is "The pinned SHA-256 fingerprint
  of the server's certificate."

Therefore the correct mapping is:

- `pinSHA256` -> Mihomo `fingerprint` (SHA-256 of the DER certificate).
- `client-fingerprint` -> a browser TLS fingerprint; it is **not** a
  certificate pin and must never be used to satisfy `pinSHA256`.
- `insecure=1` -> `skip-cert-verify: true`. In Go TLS, `VerifyConnection` still
  runs when `InsecureSkipVerify` is true, so a configured certificate pin
  remains enforced. (This interaction should still be validated end-to-end
  after implementation, including the QUIC/qtls path.)

Current Kurcl model conflates the two concepts:

- `internal/node/model.go` has a single `SecurityOptions.Fingerprint`.
- `internal/core/mihomo/nodes.go` validates it against the browser-name list
  (`allowedFingerprints`) and maps it to `client-fingerprint` for VLESS/VMess
  but to `fingerprint` for Trojan/Hysteria2/TUIC.

So a certificate pin cannot be represented today without either being rejected
by validation or, for VLESS/VMess, being wrongly emitted as a browser
fingerprint. This is the exact root cause of the `pinSHA256` rejection.

## Probe outcomes (bounded, actual adapter path)

Method: 4 parsed supported nodes only; isolated `Core.Start`, private runtime
dir, ephemeral loopback SOCKS port; explicit `Core.Select`; small bounded
requests to public `generate_204` endpoints (no heavy traffic, no broad scan,
no server modification). `HY2-A` was never connected.

Node-bound path (per-node loopback SOCKS listener; bypasses the production
selector), 3 rounds per node, raw TLS + HTTP GET:

| Alias | Mode | Rounds 0-2 |
|---|---|---|
| VLESS-A | stream-one | TLS handshake EOF (all 3) |
| VLESS-B | stream-up | HTTP 204 (all 3) |
| VLESS-C | stream-up | TLS handshake EOF (all 3) |
| VLESS-D | stream-one | HTTP 204 (all 3) |

Production path (main SOCKS listener -> `KURCL` select group -> selected node),
with the selection confirmed via the controller before and after:

- VLESS-B and VLESS-D: HTTP 204 end-to-end through the production SOCKS exit.
- VLESS-A and VLESS-C: `network`/`timeout`; raw reproduction on the node-bound
  path fails at the remote TLS handshake, so the failure is independent of the
  production selector.
- One earlier run showed VLESS-B timing out and VLESS-A briefly answering a
  ping, i.e. some remote-side intermittency, but repeated rounds were stable.

Conclusion: the Kurcl fetch/parse/render/production-SOCKS path works end to end
for the reachable provided nodes (VLESS-B, VLESS-D). VLESS-A and VLESS-C fail
per-node at the remote TLS handshake despite an identical rendered config shape,
which points to provider/server-side availability or policy rather than a Kurcl
rendering defect. No claim is made that all provided nodes work.

## Actionable minimal fix (not applied; needs manager follow-up)

1. Add a distinct certificate-pin field to the node security model (for example
   `CertificateSHA256 string`) instead of overloading the browser-fingerprint
   field.
2. Accept `pinSHA256` in the Hysteria2 URI parser only, normalize it
   (trim, optional colon removal), and require exactly 64 hex characters.
   Keep rejecting it for schemes whose pinned backend cannot enforce it.
3. Render that field as `fingerprint` only for proxy types where pinned Mihomo
   uses it as a certificate pin (Hysteria2 at minimum; verify Trojan/TUIC
   semantics before enabling). Never render it as `client-fingerprint`.
4. Keep `insecure` mapped independently to `skip-cert-verify`, and keep the pin
   enforced when `insecure=1`.
5. Add unit tests for: valid/invalid pin shape, colon/case normalization,
   pin + `insecure=1` coexistence, rejection for unsupported schemes, and
   rendered YAML containing `fingerprint` (not `client-fingerprint`).
6. Validate end-to-end against the supplied `HY2-A` only after the mapping is
   implemented and reviewed; do not connect it before then.

## Cleanup and limitations

- Private credential files and the fetched subscription body were removed after
  testing; no private files remain under `/tmp/opencode/remote-interop`.
- No leftover pinned-core child processes remain.
- Evidence uses small bounded probes to public endpoints; no remote endpoint was
  contacted for `HY2-A`, and no certificate-pin bypass was attempted.
- The production-SOCKS interop evidence applies to the compatible VLESS nodes
  only. Hysteria2 certificate-pin interop remains **unverified** until the
  mapping above is implemented and tested.

## Follow-up (2026-12-06, after the pin fix)

The certificate-pin mapping was implemented in `internal/node`,
`internal/subscription/parser` and `internal/core/mihomo`. `pinSHA256` is now a
typed `SecurityOptions.CertificateSHA256` and is rendered as Mihomo
`fingerprint`; browser `client-fingerprint` stays separate. Local end-to-end
tests with a pinned-Mihomo Hysteria2 inbound prove a correct pin routes and a
wrong pin fails even with `insecure=1`.

Re-testing the supplied remote Hysteria2 endpoint (alias `HY2-A`) reached the
server and failed certificate verification with
`CRYPTO_ERROR 0x12a (local): certificate fingerprints do not match`. The failure
is a pin mismatch, not a network timeout, and the pin was not stripped. The
supplied pin therefore does not match the certificate currently presented by the
endpoint (likely provider rotation or a stale pin). Remote Hysteria2 interop
remains unverified until the provider pin or endpoint is corrected. See
`docs/reports/hysteria2-fix.md` for evidence and invariants.
