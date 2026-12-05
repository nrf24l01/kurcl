# Kurcl backend research — Mihomo and Charm v2 pins

Status: source/documentation verification plus a Charm **compile-only** check. No Mihomo binary was downloaded or executed, and no real XHTTP/Hysteria2 endpoint was contacted. Statements marked “source-verified” come from the pinned tag; they still need opt-in integration tests before being treated as runtime guarantees.

Repository state: at research start only `TASK.md` existed. Stage-1 implementation files appeared concurrently while this research ran; they were not modified. This report does not change `go.mod`, generated code, or implementation files.

---

## 1. Recommended pins (as of 2026-12-05)

| Component | Pin | Basis |
|---|---|---|
| Mihomo | **v1.19.34** | Latest non-prerelease GitHub release, published 2026-11-11; commit `0455d0d28c4526937380505153e65a843d8612e8` |
| Go | **`go 1.26.0`** in `go.mod`; build/CI on Go 1.26.11 or 1.27.4 | All three Charm v2.2.x modules declare `go 1.26.0` |
| Bubble Tea | **`charm.land/bubbletea/v2 v2.2.0`** | Latest stable on proxy.golang.org, 2026-11-26 |
| Bubbles | **`charm.land/bubbles/v2 v2.2.2`** | Latest stable, 2026-11-20 |
| Lip Gloss | **`charm.land/lipgloss/v2 v2.1.1`** | Latest stable, 2026-11-15 |

Recommended `go.mod` direct requirements:

```go
go 1.26.0

require (
    charm.land/bubbles/v2 v2.2.2
    charm.land/bubbletea/v2 v2.2.0
    charm.land/lipgloss/v2 v2.1.1
)
```

`go 1.26.0` is the minimum required by the pinned Charm modules. A `go 1.27.x` directive also satisfies this requirement; if the repository already pins Go 1.27, keep it and ensure CI uses a current stable 1.27 patch.

`bubbles v2.2.2` declares minimums `bubbletea v2.1.1` and `lipgloss v2.0.6`; pinning the newer stable versions is compatible under Go MVS. A throwaway module importing all required components compiled successfully with `go 1.26.0` in `go.mod` under the installed Go `1.27.4` (`go mod tidy && go build ./...`). This was compile-only; it was not run under Go 1.26.11 and is not a TUI behavior test.

Mihomo Linux/amd64 release asset example:

```text
mihomo-linux-amd64-v1.19.34.gz
sha256: 223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc
```

Do not silently install it. The install path is configurable and verification is the operator’s responsibility.

---

## 2. Mihomo controller: exact configuration and security

### 2.1 Keys

Source-verified in `config/config.go`:

```yaml
external-controller: ""                 # disable TCP controller
external-controller-tls: ""             # disable TLS controller
external-controller-pipe: ""            # disable Windows pipe
external-controller-unix: "/run/user/1000/kurcl/core.sock"
secret: ""                              # ignored for Unix socket, see below
```

`external-controller-unix` is the YAML key (`ExternalControllerUnix`); CLI override is `-ext-ctl-unix`. Relative paths resolve against the `-d` home directory; absolute paths are used as-is.

### 2.2 Critical Unix-socket behavior

Source-verified in `hub/route/server.go`:

- If the parent directory does not exist, Mihomo creates it with mode `0755` (`L264`).
- It unconditionally unlinks an existing path before binding (`L277`). Starting a second core will steal/unlink the first core’s socket.
- It explicitly `chmod`s the socket to `0666` (`L286`). This is not affected by `UMask`.
- The Unix server is constructed with `router(cfg.IsDebug, "", ...)` (`L290`); the secret argument is empty. **The Unix socket does not authenticate with `secret`.**
- The official docs say the same: Unix socket API calls do not verify `secret`; the operator must secure the path (`docs/config.yaml` L77–80).

Therefore:

1. Pre-create the socket parent with **0700**, before Mihomo starts. Do not let Mihomo create it.
2. Own the directory and socket with the daemon user only.
3. Do not put the socket in a shared directory; keep it under `$XDG_RUNTIME_DIR/kurcl/`.
4. Enforce a single core instance with a daemon-owned lock file. Check for a live socket before spawning.
5. Never set `SKIP_SAFE_PATH_CHECK` or broad `SAFE_PATHS`.
6. Keep `external-controller`, `external-controller-tls`, and `external-controller-pipe` empty.
7. Disable `external-ui` and `external-doh-server`; the DoH endpoint is explicitly unauthenticated in the docs (`docs/config.yaml` L97–99).
8. Do not call `/restart` or `/upgrade` as normal control operations. `/restart` uses `syscall.Exec` and replaces the process; `/upgrade` is also exposed on the Unix router. The supervisor should own lifecycle and upgrades.

The socket `0666` mode is acceptable only because the parent is 0700. Document this explicitly; otherwise another local user could control the proxy.

### 2.3 Minimal safe runtime config

```yaml
mode: rule
log-level: info
allow-lan: false
bind-address: 127.0.0.1

port: 0
socks-port: 1080
mixed-port: 0
redir-port: 0
tproxy-port: 0

external-controller: ""
external-controller-tls: ""
external-controller-pipe: ""
external-controller-unix: "/run/user/1000/kurcl/core.sock"
secret: ""
external-ui: ""
external-doh-server: ""

tun:
  enable: false
dns:
  enable: false

profile:
  store-selected: true
  store-fake-ip: false

proxies:
  # generated from normalized nodes; name is the stable internal node ID
  - name: k_0123456789abcdef
    type: vless
    # ...

proxy-groups:
  - name: KURCL
    type: select
    default-selected: REJECT
    proxies:
      - REJECT
      - k_0123456789abcdef

rules:
  - MATCH,KURCL
```

`REJECT` is a built-in proxy (`config/config.go` L893–899). `default-selected` is documented in `docs/config.yaml` L1820; if it is absent or names a missing proxy, the selector falls back to the first entry. Putting `REJECT` first and setting `default-selected: REJECT` makes the default fail closed. Do not add `DIRECT` to the production group and do not add a `MATCH,DIRECT` fallback.

### 2.4 Config validation

Exact CLI flags (`main.go` L60–78):

```text
-d <dir>       configuration/home directory
-f <file>      configuration file (absolute or resolved against cwd)
-t             test configuration and exit
-v             show version
```

Recommended validation command:

```sh
mihomo -t -d /run/user/1000/kurcl/core -f /run/user/1000/kurcl/core/runtime.next.yaml
```

Source-verified behavior (`main.go` L175–190):

- Exit 0 and print `configuration file ... test is successful`.
- Exit 1 and print `configuration test failed` on parse/construct errors.
- `-t` calls `executor.Parse()` only; it does **not** start listeners, bind the SOCKS port, start the controller, or apply runtime config.
- `-t` still calls `config.Init(homeDir)` first. That creates a missing home directory with `0777` and a missing `config.yaml` with `0644` (`config/initial.go` L11–29). Pre-create the directory and config file with private modes so this path is not taken.

Unknown YAML keys are **not** rejected:

- General config uses `yaml.Unmarshal` into a struct (`config/config.go` L608–624), which ignores unknown fields by default.
- Proxy parsing uses the custom structure decoder; it errors on unset *target* fields, but unused input keys are intentionally not an `ErrorUnused` (`common/structure/structure.go` L564–591).

Consequence: `mihomo -t` can accept a misspelled or unsupported option and silently drop it. Kurcl must validate the candidate config against a versioned, strict allowlist before invoking Mihomo, and must not claim support for an option merely because `-t` passed.

---

## 3. Fail-closed routing and selector verification

### 3.1 Selector API

Source-verified routes (`hub/route/server.go` L123–141; `hub/route/proxies.go`):

```http
GET /proxies/{group}
PUT /proxies/{group}       {"name":"REJECT"} or {"name":"<nodeID>"}
GET /proxies/{group}/delay?url=...&timeout=...&expected=204
GET /proxies/{id}
```

`PUT /proxies/{group}` returns **204** on success and **400** with `Selector update error: proxy not exist` for an unknown member. Use the stable group name `KURCL`; do not expose it in the UI.

`GET /proxies/{group}` returns a selector object whose `now` field is the selected name and whose `all` field is the member list. Always confirm `now` after `PUT`; do not assume the write succeeded.

### 3.2 Fail-closed semantics

- Selector fallback is `proxies[0]` when the selected name is missing (`adapter/outboundgroup/selector.go` L103–112). With `REJECT` first, a removed/invalid selection falls back to reject.
- `REJECT` returns EOF immediately (`adapter/outbound/reject.go`); `REJECT-DROP` is the slower drop variant. Use `REJECT` for fail-closed behavior.
- No `DIRECT` in the production group and no `MATCH,DIRECT` rule means there is no application-data path to the direct Internet.
- A missing core or failed listener means no SOCKS endpoint at all; that is also fail closed.

### 3.3 Selection persistence across reload

`profile.store-selected: true` makes Mihomo persist selector choices in `cache.db` under `-d` and restore them by group name after `ApplyConfig` (`hub/executor/executor.go` L439–466). This is useful because adding a subscription should not disturb a healthy active node.

Risks:

- The cache is keyed by group name, not node settings. After reload, explicitly verify the active node still exists, is enabled, compatible, and has unchanged effective settings. If not, `PUT /proxies/KURCL {"name":"REJECT"}` and reselect.
- If the cached name is absent, fallback is `proxies[0]`; keep `REJECT` first.
- The bbolt cache file is opened with mode `0666` (`component/profile/cachefile/cache.go` L15–18). Rely on `UMask=0077` and a private `-d`, or chmod it.

---

## 4. Safe reload: exact `PUT /configs` behavior

Source-verified in `hub/route/configs.go` L405–453 and `hub/executor/executor.go` L84–123, L186–208:

Request:

```http
PUT /configs?force=false
Content-Type: application/json

{"path":"/run/user/1000/kurcl/core/runtime.next.yaml"}
```

or:

```json
{"payload":"<full YAML>"}
```

- `path` must be absolute and `IsSafePath` under `-d` or `SAFE_PATHS` (`constant/path.go` L87–100). Otherwise 400. If `path` is omitted, Mihomo uses its configured `-f` file.
- `payload` bypasses the path check; use it only if the config is not under `-d`.
- Parse/construct failure returns **400** with the error message. Success returns **204 No Content**.
- `ApplyConfig` returns no error. Errors during apply are logged and not propagated. The 204 means “parsed and apply started/finished,” not “runtime verified.”
- `ApplyConfig` calls `tunnel.OnSuspend()` before changes and `tunnel.OnRunning()` at the end. During suspend, non-inner connections are not handled (`tunnel/tunnel.go` L270–273). Expect a brief fail-closed gap for new connections, not a seamless hot swap.
- `force=false`:
  - Always replaces proxies, rules, DNS, hosts, providers, etc.
  - Always patches custom `listeners` (`listener.PatchInboundListeners(..., true)`).
  - **Does not recreate** built-in HTTP/SOCKS/redir/TProxy/mixed/SS/VMess/TUIC listeners (`if !force { return }`). The production SOCKS listener stays open; changes to `socks-port` are not applied.
- `force=true` recreates built-in listeners, causing a listener gap; use only when listener settings actually change.
- `PATCH /configs` exists but is not needed for node membership and increases the attack surface; avoid it.

Recommended reload algorithm:

1. Serialize all core mutations in the daemon reconciliation loop.
2. Render candidate YAML to `runtime.next.yaml` with mode 0600 in the private core directory.
3. Run `mihomo -t -d <coreDir> -f runtime.next.yaml` with a bounded timeout. On failure, discard the candidate and keep current state.
4. Before applying, set the production group to `REJECT` if the candidate might remove or change the active node; otherwise leave the healthy selection for a non-disruptive membership addition.
5. `PUT /configs?force=false` with the candidate path. Expect 204.
6. Verify `GET /version` still works and the SOCKS listener still accepts a connection.
7. Verify `GET /proxies/KURCL`; if the selected node is no longer valid, select `REJECT`, then select the daemon’s chosen node.
8. Verify the production SOCKS path with an exact-status HTTPS request. If it fails, select `REJECT`, apply the last-known-good config, verify again, and report `CORE_ERROR`.
9. Atomically rename candidate to current; retain the previous file for rollback.
10. Use `force=true` only for listener/controller changes, and preferably restart the core under the supervisor for controller-path changes. Never use `/restart` as the reload mechanism.

Because `ApplyConfig` is not transactional, a rollback reload is also best-effort. If the controller socket is lost or the core is unhealthy, stop and restart the core with the last-known-good config.

---

## 5. Per-node probes: exact delay API and status limitation

### 5.1 `GET /proxies/{id}/delay`

Source-verified in `hub/route/proxies.go` L106–148 and `adapter/adapter.go` L166–284.

Query:

| Parameter | Meaning |
|---|---|
| `url` | Target URL. Required in practice. |
| `timeout` | Milliseconds, parsed with `bitSize 16`; max **32767 ms**. Invalid -> 400. |
| `expected` | Status ranges; empty or `*` means any. Supports `204`, `200/302`, `200-400`, `200,204,401-429`; max 28 ranges (`common/utils/ranges.go`). |

Measurement semantics:

- `HEAD` request through the specific node (`http.MethodHead`).
- Timer starts before dialing; includes proxy dial, TLS handshake, and response headers. This is a suitable application-level latency metric, not ICMP/TCP RTT.
- Redirects are disabled (`CheckRedirect` returns `ErrUseLastResponse`).
- Target TLS is verified with the default CA pool (`ca.GetTLSConfig(ca.Option{})`), independent of the node’s `skip-cert-verify`.
- `unified-delay: false` is the default; if true, Mihomo issues a second request and measures the second one. Keep it false for consistent Kurcl ping semantics.
- Delay is `uint16` milliseconds; 0 is clamped to 1.

Status codes:

| Condition | HTTP | Body |
|---|---|---|
| Success and status satisfies `expected` | 200 | `{"delay":N}` |
| Success but status does **not** satisfy `expected` | **200** | `{"delay":N}` |
| Invalid timeout or expected syntax | 400 | `{"message":"Body invalid"}` |
| Timeout | 504 | `{"message":"Timeout"}` |
| Other error / zero delay | 503 | `{"message":"An error occurred in the delay test"}` or the error message |
| Unknown proxy | 404 | `{"message":"Resource not found"}` |

**Critical limitation:** `Proxy.URLTest` computes `satisfied` but returns only `(delay, err)`. A status mismatch leaves `err == nil` and `delay != 0`, so `getProxyDelay` returns 200 with a delay. The mismatch is recorded only in the proxy’s per-URL state (`alive=false`, history delay 0), not in the HTTP response. Therefore the delay API alone must **not** be used to prove an exact HTTP status.

### 5.2 Two source-verified exact-status mechanisms

**A. Delay + per-URL state (scales; indirect)**

After `GET /proxies/{id}/delay?url=<fixed-url>&timeout=5000&expected=204`:

```http
GET /proxies/{id}
```

Parse `extra["<fixed-url>"].alive`:

- `true`: the last test for that exact URL satisfied `expected`.
- `false`: status mismatch or request failure.
- `extra["<fixed-url>"].history` contains delay records; the last record is 0 on failure.

Use one fixed URL per logical check (for example `vpn`, `fallback`, and a distinct `ping` URL) and serialize checks per node/URL. Do not append a unique nonce per probe: the `extra` map is keyed by URL and is not obviously bounded.

This is source-verified but relies on Mihomo’s internal JSON shape. Pin v1.19.34 and test it. It does not change production selection.

**B. Node-bound loopback SOCKS listener (direct; strongest)**

Mihomo custom listeners support `proxy: <name>`: traffic through that listener is sent directly to the named proxy and bypasses rules and the production selector (`listener/inbound/base.go` L92–119; `tunnel/tunnel.go` L317–325). This is an officially documented option (`docs/config.yaml` L2037–2045).

```yaml
listeners:
  - name: probe-k_0123456789abcdef
    type: socks
    listen: 127.0.0.1
    port: 39001
    proxy: k_0123456789abcdef
    udp: false
    users:
      - username: "<random per-probe user>"
        password: "<random per-probe password>"
```

Then run a normal SOCKS5 client through `127.0.0.1:39001` with a GET/HEAD, redirects disabled, TLS verification on, and check the exact status. This is the most direct proof of “this node reached this endpoint with this status.” It is also the right mechanism for opt-in integration tests.

Cost: one listener per node. For large pools, use it for a bounded active/failover candidate set or only in tests; use mechanism A for routine background checks.

**Production path check:** separately send the same exact-status request through the production SOCKS endpoint `127.0.0.1:1080`. This catches a broken local listener or a selector that is on `REJECT`. It must fail closed, not fall back direct.

### 5.3 Recommended logical checks

- `vpn_connect`: exact GET/HEAD through the node; expected 204; TLS verified; redirects disabled.
- `fallback_connect`: same semantics, different fixed URL, same node.
- `ping`: same measurement semantics as the connectivity probe (HTTPS response headers including connection setup), three samples, median of successes. If using the delay API, use the same fixed URL and require `extra[url].alive == true`; otherwise use the node-bound listener.
- Never count a direct-Internet success as proxy health.
- Never change the production selector to test a standby.

---

## 6. XHTTP and Hysteria2 support at v1.19.34

### 6.1 Version limits (tag-presence verified)

| Capability | First release observed | Notes |
|---|---|---|
| Hysteria2 outbound | **v1.16.0** (2023-09-25) | Basic fields only in that tag |
| VLESS XHTTP | **v1.19.22** (2026-04-01) | Basic `xhttp-opts` only |
| Full current XHTTP option set | **v1.19.34** | Session/padding/reuse/download settings |
| Full current Hysteria2 option set | **v1.19.34** | Ports/hop, gecko, realm, ECH, receive windows |

The v1.19.22 XHTTP struct had only `path`, `host`, `mode`, `headers`, `no-grpc-header`, `x-padding-bytes`, and `download-settings`. Session/uplink placement, padding obfuscation, and `reuse-settings` are not present there. Do not assume v1.19.22 accepts the full v1.19.34 XHTTP schema; unknown keys are silently ignored.

### 6.2 VLESS XHTTP settings

Source-verified `VlessOption` and `XHTTPOptions` (`adapter/outbound/vless.go` L58–153):

VLESS fields relevant to XHTTP:

```text
name, server, port, uuid, network: xhttp, tls, alpn, servername,
client-fingerprint, fingerprint, skip-cert-verify, name-cert-verify,
certificate, private-key, reality-opts, ech-opts, xhttp-opts
```

`xhttp-opts` fields:

```text
path, host, mode, headers, no-grpc-header, x-padding-bytes,
x-padding-obfs-mode, x-padding-key, x-padding-header,
x-padding-placement, x-padding-method, uplink-http-method,
session-placement, session-key, session-table, session-length,
seq-placement, seq-key, uplink-data-placement, uplink-data-key,
uplink-chunk-size, sc-max-each-post-bytes, sc-min-posts-interval-ms,
reuse-settings, download-settings
```

`reuse-settings` (XMUX):

```text
max-concurrency, max-connections, c-max-reuse-times,
h-max-request-times, h-max-reusable-secs, h-keep-alive-period
```

`download-settings`:

```text
path, host, headers, reuse-settings,
server, port, tls, alpn, ech-opts, shadow-tls-opts, restls-opts,
jls-opts, reality-opts, skip-cert-verify, name-cert-verify,
fingerprint, certificate, private-key, servername, client-fingerprint
```

Modes (`transport/xhttp/client.go` L245–251; `transport/xhttp/config.go` L77–89):

| Mode | Behavior |
|---|---|
| `auto` | REALITY + download-settings -> `stream-up`; REALITY without download-settings -> `stream-one`; otherwise `packet-up` |
| `packet-up` | Per-packet POST uplink; GET download |
| `stream-up` | Streaming POST uplink; GET download |
| `stream-one` | Single POST stream |

Unknown modes error with `xhttp mode <mode> is not implemented yet`.

ALPN/transport (`transport/xhttp/client.go` L158–228):

| `alpn` value | Transport |
|---|---|
| exactly `["h3"]` | HTTP/3 (QUIC); requires TLS; incompatible with REALITY/ShadowTLS/Restls/JLS |
| exactly `["http/1.1"]` | HTTP/1.1 |
| any other/empty | HTTP/2 (h2c-style over the wrapped connection) |

Constraints (source-verified):

- REALITY, ShadowTLS, Restls, and JLS are mutually exclusive (`vless.go` L536–550).
- Any of those security modes requires `tls: true` (L556–558).
- `stream-one` cannot be used with `download-settings` (L720–723).
- HTTP/3 requires TLS and does not support those security modes (L693–698).
- `download-settings` has its own mutually exclusive security-mode check (L771–793).

Actionable: preserve every XHTTP field that affects connectivity or security. Reject unsupported modes/fields with a reason; do not silently downgrade `mode`, drop `download-settings`, or ignore `reuse-settings`. Treat `headers` as untrusted: reject CR/LF and control characters, bound key/value sizes, and YAML-quote everything.

### 6.3 Hysteria2 settings

Source-verified `Hysteria2Option` (`adapter/outbound/hysteria2.go` L39–73):

```text
name, server, port, ports, hop-interval, up, down, password,
obfs, obfs-password, obfs-min-packet-size, obfs-max-packet-size,
sni, ech-opts, skip-cert-verify, name-cert-verify, fingerprint,
certificate, private-key, alpn, cwnd, bbr-profile, udp-mtu,
handshake-timeout, realm-opts,
initial-stream-receive-window, max-stream-receive-window,
initial-connection-receive-window, max-connection-receive-window
```

`realm-opts`:

```text
enable, server-url, token, realm-id, stun-servers,
sni, skip-cert-verify, name-cert-verify, fingerprint,
certificate, private-key, alpn
```

Constraints (source-verified):

- Hysteria2 is always TLS 1.3 (`MinVersion: tls.VersionTLS13`, L174). There is no `tls: true` field for this outbound.
- At least one of `port` or `ports` must be usable; otherwise `invalid port` (L267).
- `obfs` requires `obfs-password` (L149–153). Supported values observed: `salamander` and `gecko`; unknown values error (L155–162).
- `ports` with `hop-interval`: default hop 30s; values below 5s are raised to 5s (L29–30, L250–258).
- `up`/`down` are bandwidth strings; preserve them exactly or parse with the same accepted syntax.
- `realm-opts` may cause external HTTP/STUN traffic to `server-url`; treat it as a network-affecting security option. If Kurcl does not implement realm support, reject the node rather than dropping it.
- `skip-cert-verify` must default to false; if a subscription sets it, surface it as an insecure setting.
- `fingerprint`/`name-cert-verify` are pinning-related; preserve them.
- Hysteria2 advertises UDP; do not claim UDP ASSOCIATE unless the backend actually supports it in the tested configuration.

### 6.4 URI parsing caution

Mihomo consumes YAML proxy definitions, not subscription URIs. There is no upstream Mihomo URI parser to rely on. Kurcl’s parser must map URI fields to the exact YAML fields above, reject unknown/unsupported query keys, and keep a fixture per provider. Do not pass a raw URI through as YAML.

For VLESS, common URI keys map roughly as: `type` -> `network`, `security` -> `tls`/`reality`, `sni` -> `servername`, `fp` -> `client-fingerprint`, `pbk`/`sid` -> `reality-opts`, and `path`/`host`/`mode` -> `xhttp-opts`. This is a convention, not a Mihomo source guarantee; test it with fixtures. For Hysteria2, common keys include `sni`, `insecure`, `obfs`, `obfs-password`, `alpn`, and `mport`; map `insecure=1` to `skip-cert-verify: true` and flag it. Verify every fixture before claiming support.

---

## 7. Charm v2: exact API notes

### 7.1 Compatibility facts

From official module metadata:

- `charm.land/bubbletea/v2 v2.2.0`: `go 1.26.0`
- `charm.land/bubbles/v2 v2.2.2`: `go 1.26.0`; requires bubbletea `v2.1.1`, lipgloss `v2.0.6`
- `charm.land/lipgloss/v2 v2.1.1`: `go 1.26.0`

Use only the `charm.land/...` v2 module paths; do not mix `github.com/charmbracelet/.../v2` or v1 modules.

### 7.2 Bubble Tea v2 breaking changes

Source-verified in `bubbletea/v2.2.0/tea.go`:

```go
type Model interface {
    Init() Cmd
    Update(Msg) (Model, Cmd)
    View() View
}
```

Key points:

- `Init()` returns only `tea.Cmd`; no error.
- `View()` returns `tea.View`, not `string`.
- Use `tea.NewView(content)` and set fields on the returned value.
- Alternate screen is a **view** field, not a program option:

```go
func (m model) View() tea.View {
    v := tea.NewView(body)
    v.AltScreen = true
    v.WindowTitle = "Kurcl"
    return v
}
```

- Key events are `tea.KeyPressMsg` (and `tea.KeyReleaseMsg`); `tea.KeyMsg` is an interface. Type-switch on `tea.KeyPressMsg` and use `msg.String()`.
- `tea.Quit` is a function of type `Cmd`; `return m, tea.Quit` is valid.
- `tea.WindowSizeMsg` is delivered for resize.
- There is no `tea.WithAltScreen()` program option in v2.2.0; setting `View.AltScreen` is the verified way.

### 7.3 Bubbles v2 constructors and methods used

Source-verified against `bubbles/v2.2.2`:

| Component | Constructor / key API |
|---|---|
| `table` | `table.New(WithColumns([]table.Column), WithRows([]table.Row), WithFocused(bool), WithHeight(int), WithWidth(int))`; `SelectedRow() table.Row`; `SetRows`, `SetCursor`, `MoveUp`, `MoveDown`, `GotoTop`, `GotoBottom`, `Focus`, `Blur`, `Update`, `View` |
| `textinput` | `textinput.New() textinput.Model`; `Placeholder`, `Focus() tea.Cmd`, `Blur()`, `SetValue`, `Value`, `Width`, `SetWidth`, `Update`, `View` |
| `viewport` | `viewport.New(viewport.WithWidth(int), viewport.WithHeight(int)) viewport.Model`; `SetContent`, `SetContentLines`, `SetYOffset`, `PageUp`, `PageDown`, `GotoTop`, `GotoBottom`, `Update`, `View` |
| `spinner` | `spinner.New(spinner.WithSpinner(spinner.Dot)) spinner.Model`; `Tick() tea.Msg`, `Update`, `View` |
| `progress` | `progress.New(progress.WithWidth(int), progress.WithoutPercentage()) progress.Model`; `SetPercent(float64) tea.Cmd`, `ViewAs(float64) string`, `Percent`, `Update`, `View` |
| `help` | `help.New() help.Model`; `View(help.KeyMap) string`, `ShortHelpView`, `FullHelpView`, `SetWidth` |
| `key` | `key.NewBinding(key.WithKeys("q"), key.WithHelp("q","quit"))`; `key.Matches(msg, binding)`; `Binding.Enabled` |
| `list` | `list.New([]list.Item, list.NewDefaultDelegate(), width, height) list.Model`; `Item` requires `FilterValue()`, `Title()`, `Description()`; `SelectedItem`, `SetItems`, `SetSize`, `Update`, `View` |

`help.KeyMap` is:

```go
type KeyMap interface {
    ShortHelp() []key.Binding
    FullHelp() [][]key.Binding
}
```

Implementation implications:

- `textinput.New()` returns a value; its mutators are pointer receivers. Store it as a field and reassign on `Update`; call `Focus`/`Blur` through the addressable field.
- `progress.SetPercent` returns a `tea.Cmd`; do not treat it as a plain setter if you need animation.
- Bubbles components still return `string` from `View()`; only the top-level Bubble Tea model returns `tea.View`.
- Use `tea.Cmd` for all RPC/stream work; never block in `Update` or `View`.
- Because v2 changed `View()` and `Init()`, older v1 examples will not compile unchanged. The compile check used the v2 shapes above.

---

## 8. Security pitfalls checklist

1. **Unix socket is unauthenticated.** `secret` is ignored on the Unix router. Only the 0700 parent directory protects it. Never expose the socket in a shared directory.
2. **Socket is chmod 0666, not umask-controlled.** Pre-create the parent 0700; do not rely on `UMask` for the socket.
3. **Mihomo unlinks an existing socket before binding.** A second core can steal the first’s controller. Enforce a singleton lock and check for a live core before start.
4. **Mihomo creates a missing parent 0755.** Pre-create it 0700.
5. **`PUT /configs` accepts paths under `-d`/`SAFE_PATHS`.** Keep `-d` private and narrow; never set `SKIP_SAFE_PATH_CHECK` or broad `SAFE_PATHS`.
6. **`ApplyConfig` is not transactional.** 204 does not prove runtime success. Validate first, verify after, keep last-known-good, roll back by reloading the old file; restart the core if the controller is lost.
7. **Unknown YAML/proxy keys are silently ignored.** `mihomo -t` is not a strict schema check. Reject unsupported options in Kurcl with actionable incompatibility reasons.
8. **Delay API status mismatch returns 200.** Do not use the delay endpoint alone as proof of `expected_status`. Use `extra[url].alive` or a node-bound listener, and test this behavior.
9. **`force=true` recreates listeners.** It can interrupt new connections and does not preserve listener identity. Use `force=false` for node-only reloads.
10. **`/restart` uses `syscall.Exec`.** It can confuse a PID-based supervisor; do not use it as normal reload. `/upgrade` can replace the binary; keep it out of the control surface.
11. **`external-doh-server` is unauthenticated.** Disable it. Disable `external-ui` and external UI downloads too.
12. **Cache DB mode is 0666.** Use `UMask=0077`, private `-d`, and verify file modes.
13. **XHTTP `headers` are untrusted.** Reject CR/LF/control characters, bound sizes, YAML-quote values, and do not let subscription content inject YAML keys.
14. **XHTTP `download-settings` can point at a different server/port/security mode.** Preserve it only if fully supported; otherwise reject the node rather than silently using the upload path.
15. **Hysteria2 `realm-opts` can cause external HTTP/STUN traffic.** Reject if unsupported; do not silently drop it.
16. **`skip-cert-verify` must never be enabled by default.** Preserve it only as an explicit insecure node flag and surface it.
17. **`unified-delay` changes ping semantics.** Keep it false for Kurcl’s documented ping measurement.
18. **`mihomo -t` can create files with loose modes** if the core dir/config is missing. Pre-create 0700/0600.
19. **Logs may contain node names, target URLs, or errors.** Use internal node IDs, never raw subscription URLs/URIs/credentials, and redact core stderr where possible.

---

## 9. Actionable implementation guidance

1. Pin Mihomo **v1.19.34** and verify `mihomo -v` (or `/version`) before enabling XHTTP/Hysteria2 capabilities. Gate:
   - Hysteria2: >= 1.16.0 (but use 1.19.34 for current options).
   - XHTTP: >= 1.19.22 for basic support; require 1.19.34 if any advanced XHTTP field is used.
2. Render only a strict, typed subset of Mihomo YAML. Do not pass provider rules, scripts, listeners, controller settings, proxy providers, or includes from subscriptions.
3. Use deterministic safe proxy names (`k_` + hash, `[a-z0-9_-]`) and a fixed select group name (`KURCL`). Exclude `DIRECT` from the group; include `REJECT` first and as `default-selected`.
4. Set `profile.store-selected: true` so membership-only reloads preserve a healthy active node, but explicitly verify and correct the selection after every reload.
5. Put the core `-d` directory and runtime files under `$XDG_RUNTIME_DIR/kurcl/` with 0700/0600; keep the controller socket there. Pre-create the directory before Mihomo starts.
6. Configure only `external-controller-unix`; explicitly empty `external-controller`, `external-controller-tls`, `external-controller-pipe`, external UI, and DoH. Set a random `secret` anyway as defense in depth, but do not rely on it over Unix.
7. Validate with `mihomo -t -d <coreDir> -f <candidate>` before every start/reload. Treat `-t` as syntax/proxy-construction validation only, not listener/controller validation.
8. Apply node changes with `PUT /configs?force=false`; use `force=true` only for listener changes. Before applying a potentially disruptive candidate, select `REJECT`. After apply, verify `/version`, the SOCKS listener, `GET /proxies/KURCL`, and a production SOCKS exact-status request. Roll back on failure.
9. Implement per-node checks with one of the two verified mechanisms:
   - delay API + `GET /proxies/{id}` `extra[url].alive` for scalable routine checks; use fixed URLs per check and serialize per node;
   - node-bound loopback SOCKS listeners for direct exact-status probes and integration tests.
   Never test a standby by changing the production selector.
10. Use exact-status GET/HEAD with TLS verification and redirects disabled. Do not count direct-path success. Run the same check through the production SOCKS endpoint to verify the listener and selected node.
11. For ping, use three samples and median of successes, with the same HTTPS response-header measurement semantics as connectivity. Record failures separately, never as zero. Keep the target URL and timestamp.
12. Use Bubble Tea v2’s `View() tea.View`, `Init() tea.Cmd`, and `tea.KeyPressMsg`; use the Bubbles v2 constructors above and compile against the pinned versions. Do not copy v1 TUI examples.
13. Add opt-in integration tests for: actual Mihomo startup, socket mode/dir mode, reload/rollback, selector verification, delay status mismatch, XHTTP/Hysteria2 real endpoints. Clearly distinguish these from source-verified and fake-core tests.

---

## 10. Verification status

**Source/documentation verified:**

- Mihomo v1.19.34 tag, release date, commit, Linux/amd64 asset digest.
- Controller keys, Unix socket mode/dir behavior/unauthenticated router, `secret` behavior.
- `-t`/`-d`/`-f` flags and validation behavior.
- `PUT /configs`, `force` semantics, listener recreation behavior, `tunnel.OnSuspend` gap.
- Selector fallback to `proxies[0]`, `default-selected`, `REJECT` builtin, cache-based selection restore.
- Delay API route, parameters, timeout limit, status codes, HEAD/TLS/redirect semantics, and the status-mismatch 200 behavior.
- XHTTP fields, modes, auto behavior, ALPN transport selection, constraints.
- Hysteria2 fields and constraints.
- Custom listener `proxy:` bypass of rules/selector.
- Unknown YAML/proxy key behavior.
- Charm module `go` directives and minimum dependency versions.
- Bubble Tea v2 model/view/key APIs and Bubbles v2 constructors.

**Compile-only verified:**

- `charm.land/bubbletea/v2 v2.2.0` + `charm.land/bubbles/v2 v2.2.2` + `charm.land/lipgloss/v2 v2.1.1` compile together in a throwaway module with `go 1.26.0`, using all required Bubbles components. Run under Go 1.27.4; not run under Go 1.26.11.

**Not verified / not run:**

- No Mihomo binary was downloaded or executed.
- No actual Unix socket permissions, controller startup, reload, selector, or delay behavior was exercised.
- No real VLESS XHTTP or Hysteria2 endpoint was contacted.
- No TUI runtime, terminal resize, or component interaction test was run.
- The delay status-mismatch behavior is source-derived and must be confirmed by an opt-in integration test.

---

## 11. Sources

Mihomo v1.19.34:

- Release: https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.34
- Controller config: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/config/config.go#L424-L433
- Unix controller: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/hub/route/server.go#L253-L292
- Controller docs/warnings: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/docs/config.yaml#L67-L99
- CLI flags: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/main.go#L60-L78
- Validation path: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/main.go#L175-L190
- Config init modes: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/config/initial.go#L11-L29
- Safe path: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/constant/path.go#L87-L100
- Reload endpoint: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/hub/route/configs.go#L405-L453
- Apply/reload: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/hub/executor/executor.go#L84-L123
- Listener force behavior: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/hub/executor/executor.go#L186-L208
- Selection cache restore: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/hub/executor/executor.go#L439-L466
- Selector fallback: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/outboundgroup/selector.go#L83-L112
- Built-in REJECT: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/config/config.go#L893-L899
- Proxy API: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/hub/route/proxies.go#L62-L148
- URLTest/delay semantics: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/adapter.go#L166-L284
- Status ranges: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/common/utils/ranges.go
- XHTTP VLESS options: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/outbound/vless.go#L58-L153
- XHTTP mode/ALPN: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/transport/xhttp/config.go#L70-L89
- XHTTP transport: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/transport/xhttp/client.go#L158-L251
- XHTTP security-mode constraints: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/outbound/vless.go#L536-L558
- XHTTP HTTP/3/download constraints: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/outbound/vless.go#L693-L723
- XHTTP download-settings constraints: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/outbound/vless.go#L771-L793
- Hysteria2 options: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/outbound/hysteria2.go#L39-L73
- Hysteria2 constraints: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/adapter/outbound/hysteria2.go#L149-L267
- Custom listener `proxy`: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/listener/inbound/base.go#L92-L119
- Special proxy bypass: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/tunnel/tunnel.go#L317-L325
- Listener docs: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/docs/config.yaml#L2037-L2045
- Unknown-key behavior: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/common/structure/structure.go#L564-L591
- Cache file mode: https://github.com/MetaCubeX/mihomo/blob/v1.19.34/component/profile/cachefile/cache.go#L15-L18

Charm v2:

- Bubble Tea module metadata: https://proxy.golang.org/charm.land/bubbletea/v2/@v/v2.2.0.mod
- Bubbles module metadata: https://proxy.golang.org/charm.land/bubbles/v2/@v/v2.2.2.mod
- Lip Gloss module metadata: https://proxy.golang.org/charm.land/lipgloss/v2/@v/v2.1.1.mod
- Bubble Tea v2 model/view: https://github.com/charmbracelet/bubbletea/blob/v2.2.0/tea.go#L59-L192
- Bubble Tea v2 key messages: https://github.com/charmbracelet/bubbletea/blob/v2.2.0/key.go
- Bubbles v2 table: https://github.com/charmbracelet/bubbles/blob/v2.2.2/table/table.go
- Bubbles v2 textinput: https://github.com/charmbracelet/bubbles/blob/v2.2.2/textinput/textinput.go
- Bubbles v2 viewport: https://github.com/charmbracelet/bubbles/blob/v2.2.2/viewport/viewport.go
- Bubbles v2 spinner: https://github.com/charmbracelet/bubbles/blob/v2.2.2/spinner/spinner.go
- Bubbles v2 progress: https://github.com/charmbracelet/bubbles/blob/v2.2.2/progress/progress.go
- Bubbles v2 help: https://github.com/charmbracelet/bubbles/blob/v2.2.2/help/help.go
- Bubbles v2 key: https://github.com/charmbracelet/bubbles/blob/v2.2.2/key/key.go
- Bubbles v2 list: https://github.com/charmbracelet/bubbles/blob/v2.2.2/list/list.go
- Go releases: https://go.dev/dl/?mode=json

Version-limit tag checks:

- XHTTP absent at v1.19.21; present at v1.19.22 (raw path `transport/xhttp/client.go`).
- Hysteria2 absent at v1.15.1; present at v1.16.0 (raw path `adapter/outbound/hysteria2.go`).
