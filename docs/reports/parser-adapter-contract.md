# Parser → Adapter Contract (Stage 3 ↔ Stage 2)

Status: authoritative for Stage 3 parser output and Stage 2 Mihomo adapter
acceptance. Source of truth for the neutral node fields each parser maps and the
exact `ProtocolOptions.Extra` keys/types the adapter must render. A parser must
not emit an option outside this contract; the adapter must not accept a node it
cannot render (`Supports` implies `Validate`/render success).

This document is the cross-package handoff. Stage 3 tests encode it in
`internal/subscription/parser/contract_test.go` without importing the concrete
adapter (architecture boundary). Stage 2 owns the matching adapter tests.

## Neutral model fields (typed, always mapped)

| Parser input | Node field | Notes |
|---|---|---|
| protocol | `Protocol` | `vless`, `vmess`, `trojan`, `hysteria2`, `shadowsocks`, `tuic` |
| server/port | `Server`, `Port` | IPv6 brackets stripped and canonicalized |
| uuid | `Credential.UUID` | VLESS, VMess, TUIC |
| password | `Credential.Password` | Trojan, Hysteria2, Shadowsocks, TUIC |
| cipher | `Credential.Method` | Shadowsocks only |
| network/type | `Transport.Type` | see transport table |
| path/host/serviceName | `Transport.Path/Host/ServiceName` | transport-specific |
| xhttp mode | `Transport.Mode` | `auto`, `packet-up`, `stream-up`, `stream-one` |
| headers | `Transport.Headers` | validated names/values, no CR/LF |
| tls/reality/none | `Security.Mode` | `none`, `tls`, `reality` |
| sni/servername | `Security.ServerName` | |
| alpn | `Security.ALPN` | order preserved |
| fp/fingerprint | `Security.Fingerprint` | |
| insecure/skip-cert-verify | `Security.AllowInsecure` | explicit warning |
| pbk/sid | `Security.Reality.PublicKey/ShortID` | VLESS REALITY only |
| flow | `ProtocolOptions.Flow` | VLESS `xtls-rprx-vision` |
| encryption | `ProtocolOptions.Encryption` | VLESS `none`, VMess cipher |
| obfs | `ProtocolOptions.Obfuscation` | Hysteria2 `salamander`/`gecko` |
| up/down | `ProtocolOptions.UpMbps/DownMbps` | Hysteria2, integer Mbps |

`Node.Name` is display-only. `Node.Metadata` is non-identity provenance and is
never rendered. `Node.Extensions` is empty: the parser maps every option to a
typed field or an allowed `Extra` key.

## Backend support vs parser normalization

The parser is backend-neutral. It normalizes syntactically valid proxy settings
and rejects intrinsically invalid or unrepresentable security combinations. It
does **not** reject a node merely because the current Mihomo adapter cannot use
it: a future core may support it.

Current Mihomo adapter (`internal/core/mihomo`) support is narrower:

- Supported transports: `tcp`, `ws`, `grpc`, `xhttp` (VLESS only).
- Unsupported by the adapter and therefore reported as `INCOMPATIBLE` by
  `Core.Supports` (never silently dropped): `http`, `h2`, `quic`, `kcp`.
- Semantic combinations the adapter rejects (for example XHTTP without TLS,
  `stream-one` with h3) remain valid neutral nodes and are surfaced as
  `INCOMPATIBLE` with an actionable reason.

The daemon must consult `Core.Supports` for every candidate and expose
incompatible nodes to the user; it must not assume that a successfully parsed
node is usable by the configured backend.

Intrinsically invalid combinations are rejected at parse time instead:
REALITY without a public key/SNI, `h3` ALPN with REALITY, `xtls-rprx-vision`
without TLS/REALITY, unsupported VLESS flow values, Trojan without TLS,
Hysteria2/TUIC without TLS, and unrepresentable port hopping/ECH/pinning.

## Transport applicability (URI parameters)

Parameters are rejected when they do not apply to the selected transport; they
are never silently dropped.

| Transport | Allowed URI keys | Current Mihomo adapter |
|---|---|---|
| `tcp` | `headerType` (must be empty or `none`) | supported |
| `ws` | `path`, `host` | supported |
| `grpc` | `serviceName` | supported |
| `http` | `path`, `host` | **INCOMPATIBLE** (`Supports` reason) |
| `h2` | `path`, `host` | **INCOMPATIBLE** |
| `xhttp` | `path`, `host`, `mode`, `extra` (JSON), direct XHTTP keys | supported (VLESS only, TLS/REALITY required) |
| `quic` | `quicSecurity`, `key`, `headerType` | **INCOMPATIBLE** |
| `kcp` | `seed`, `headerType` | **INCOMPATIBLE** |

`quicSecurity`, `key`, `seed`, `headerType`, `serviceName`, `mode`, `extra` and
direct XHTTP keys are rejected on transports where they are not listed.

TUIC and Hysteria2 are represented as `Transport.Type = tcp` because the pinned
Mihomo adapter has no transport selector for those protocols. Parsed TUIC/Hysteria2
nodes must not use `quic`.

## `ProtocolOptions.Extra` keys (adapter must render or reject explicitly)

Keys are canonical lowercase except the parser-preserved casing shown. Values are
strings in the neutral model; the adapter parses the declared type.

### Common (all protocols unless stated)

| Key | Type | Adapter mapping |
|---|---|---|
| `udp` | bool | `udp: true` for VLESS/VMess/Trojan/Shadowsocks; Hysteria2/TUIC always UDP, so `udp=false` is rejected |
| `tfo` | bool | `tfo: true` |
| `mptcp` | bool | `mptcp: true` |
| `ip-version` | enum | `dual`, `ipv4`, `ipv6`, `ipv4-prefer`, `ipv6-prefer` |
| `interface-name` | string | `interface-name` |
| `routing-mark` | non-negative int | `routing-mark` |
| `dialer-proxy` | non-empty string | `dialer-proxy` |

### VLESS

| Key | Type | Adapter mapping |
|---|---|---|
| `spx` | string | REALITY spider-x; preserved in the node with a warning; not rendered by pinned Mihomo. Accepted from URI `spx` and Clash `reality-opts.spx`. |
| `packetEncoding` | non-empty string | `packet-encoding` |
| `name-cert-verify` | non-empty string | `name-cert-verify`; requires TLS or REALITY |
| `quic.security`, `quic.key`, `quic.header` | string | QUIC transport options; only VLESS `quic` transport |
| `kcp.seed`, `kcp.header` | string | KCP transport options; only VLESS `kcp` transport |
| `xhttp.*` | see below | `xhttp-opts.*`; only VLESS XHTTP |

### VMess

| Key | Type | Adapter mapping |
|---|---|---|
| `alterId` | non-negative int | `alterId` |
| `packetEncoding` | non-empty string | `packet-encoding` |
| `name-cert-verify` | non-empty string | `name-cert-verify`; requires TLS |
| `ws.max-early-data`, `ws.early-data-header-name` | non-negative int / non-empty string | merged into `ws-opts`; websocket only |

### Trojan

| Key | Type | Adapter mapping |
|---|---|---|
| `name-cert-verify` | non-empty string | `name-cert-verify`; Trojan is TLS-only |
| `ws.max-early-data`, `ws.early-data-header-name` | non-negative int / non-empty string | merged into `ws-opts`; websocket only |

### Hysteria2

| Key | Type | Adapter mapping |
|---|---|---|
| `obfs-password` | string | `obfs-password`; requires `Obfuscation` |
| `obfs-min-packet-size`, `obfs-max-packet-size`, `cwnd`, `udp-mtu`, `handshake-timeout`, `initial-stream-receive-window`, `max-stream-receive-window`, `initial-connection-receive-window`, `max-connection-receive-window` | non-negative int | same key |
| `bbr-profile` | non-empty string | `bbr-profile` |
| `name-cert-verify` | non-empty string | `name-cert-verify` |

`pinSHA256` is **not** in the contract: the pinned backend cannot apply a
certificate pin, so the parser rejects it instead of preserving an unenforceable
security setting. Hysteria2 `user:pass` userinfo is rejected; only a single
password is representable.

### TUIC

| Key | Type | Adapter mapping |
|---|---|---|
| `disable-sni`, `reduce-rtt`, `fast-open`, `disable-mtu-discovery` | bool | same key (only `true` emitted) |
| `request-timeout`, `max-udp-relay-packet-size`, `max-open-streams`, `heartbeat-interval` | non-negative int | same key |
| `udp-relay-mode` | enum | `native`, `quic` |
| `congestion-controller` | enum | `bbr`, `cubic`, `new_reno` |
| `bbr-profile` | non-empty string | `bbr-profile` |

### XHTTP (`xhttp.` prefix, VLESS XHTTP only)

| Key | Type |
|---|---|
| `xhttp.no-grpc-header` | bool |
| `xhttp.x-padding-bytes`, `xhttp.x-padding-key`, `xhttp.x-padding-header`, `xhttp.x-padding-placement`, `xhttp.x-padding-method`, `xhttp.uplink-http-method`, `xhttp.session-placement`, `xhttp.session-key`, `xhttp.session-table`, `xhttp.session-length`, `xhttp.seq-placement`, `xhttp.seq-key`, `xhttp.uplink-data-placement`, `xhttp.uplink-data-key`, `xhttp.uplink-chunk-size`, `xhttp.sc-max-each-post-bytes`, `xhttp.sc-min-posts-interval-ms` | non-empty string |
| `xhttp.x-padding-obfs-mode` | bool |
| `xhttp.reuse-settings` | JSON object: `max-concurrency`, `max-connections`, `c-max-reuse-times`, `h-max-request-times`, `h-max-reusable-secs` (scalars), `h-keep-alive-period` (non-negative int) |
| `xhttp.download-settings` | JSON object: `path`, `host`, `server`, `servername`, `client-fingerprint`, `fingerprint`, `name-cert-verify` (scalars); `port` (1–65535); `tls`, `skip-cert-verify` (bool); `alpn` (string list); `headers` (string map); `reuse-settings` (object); `reality-opts` (object with `public-key`, `short-id`) |

## Explicitly unsupported (parser rejects)

- Shadowsocks `plugin` / `plugin-opts`.
- Hysteria2 `ports`/`mport`/`hop-interval`, `ech`, `pinSHA256`, `user:pass`.
- Inline `certificate` / `private-key` in Clash proxies.
- Clash `ech-opts`, unknown `xhttp-opts` keys, unknown proxy keys.
- Any unknown URI query parameter or transport-inapplicable parameter.

## Node limit handoff

`subscriptions.max_nodes` (parser/storage bound, default 5000) and
`core.max_nodes` (runtime adapter cap, default 128) are distinct. The stored pool
may exceed the core cap; the daemon must partition/prioritize candidates instead
of failing the entire valid pool. `internal/core/mihomo` advertises its cap via
`Capabilities.MaxNodes`; the composition root passes `core.max_nodes` into
`core.FactoryConfig`/adapter construction (Stage 2/app wiring).

## Verification ownership

- Stage 3: `internal/subscription/parser/contract_test.go` parses every fixture,
  validates nodes, checks TUIC/Hysteria2 transport and asserts no extra key is
  outside this contract.
- Stage 2: adapter tests must assert `Supports(node) == true` implies
  `buildProxy(node)`/`Validate` success for each fixture-derived node, including
  `udp`, `packetEncoding`, `spx`, XHTTP extras, Hysteria2 advanced options and
  TUIC options.
