# Kurcl

Kurcl is a Linux-first SOCKS5 proxy client made of two Go executables:

- `kurcld` — a single long-lived **user-level daemon**. It owns configuration,
  SQLite state, subscription refresh, health checks, sticky selection, the event
  stream and the lifecycle of the managed core process.
- `curclctl` — the CLI and Bubble Tea TUI. It talks to the daemon over gRPC on a
  private Unix socket and never reads the database, renders core configuration
  or starts a proxy itself.

The managed core (Mihomo by default) owns the SOCKS5 listener. The daemon is a
control plane, not a traffic forwarder. Applications point at a stable endpoint,
by default `127.0.0.1:1080`. Nodes from all enabled subscriptions form one
shared pool. Selection is **sticky lowest-latency**: the fastest healthy node is
chosen at connect/failover time and kept until it fails, leaves the pool or the
user explicitly reconnects. Faster standbys never preempt a healthy active node.

Kurcl never requires root, TUN, firewall or routing changes.

---

## Requirements

- Linux with systemd (user units). Rootless operation is the default.
- Go **1.26+** only if you build from source. Released binaries do not need Go.
- An external **Mihomo v1.19.34** executable (see below). Mihomo is pinned and
  version-checked by the adapter.

---

## Install

### 1. Install Mihomo (you choose the method)

Kurcl does **not** download or execute anything by itself. Install a verified
`mihomo` binary yourself, for example:

- **Distribution package**, if your distribution ships a current build. Verify
  `mihomo -v` reports `v1.19.34`.
- **Official release**, from <https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.34>.
  Pick the asset for your architecture (`mihomo-linux-amd64-v1.19.34.gz` for
  x86-64), download the release checksum file from the same release, and verify
  before installing:

  ```sh
  # Example layout; substitute the exact asset name from the release page.
  sha256sum -c mihomo-linux-amd64-v1.19.34.gz.sha256
  gunzip mihomo-linux-amd64-v1.19.34.gz
  chmod +x mihomo-linux-amd64-v1.19.34
  install -m 0755 mihomo-linux-amd64-v1.19.34 ~/.local/bin/mihomo
  mihomo -v   # must print v1.19.34
  ```

Then set `core.binary` in the Kurcl config to the absolute path of that binary
(`~/.local/bin/mihomo`). The daemon refuses a different core version rather than
silently running untested behavior.

> Do not pipe an unverified download straight into a shell. If your platform's
> package or release verification is unavailable, stop and verify manually.

### 2. Build and install Kurcl

```sh
make build-binaries          # produces ./kurcld and ./curclctl
make install                 # PREFIX=~/.local, user unit to ~/.config/systemd/user
```

`make install` is `DESTDIR`-aware for packaging and installs:

- `$(PREFIX)/bin/kurcld` and `$(PREFIX)/bin/curclctl`
- `$(HOME)/.config/systemd/user/kurcld.service`, generated so `ExecStart`
  matches the actual `$(BINDIR)/kurcld` path.

If you change `PREFIX`, install the unit through the same `make install` so the
generated `ExecStart` stays consistent. The shipped unit defaults to
`%h/.local/bin/kurcld`.

Enable and start the user service:

```sh
systemctl --user daemon-reload
systemctl --user enable --now kurcld.service
systemctl --user status kurcld.service
journalctl --user -u kurcld.service -f
```

For operation before login and after logout, optionally enable lingering:

```sh
loginctl enable-linger "$USER"
```

Lingering is **not** required for ordinary logged-in operation and may depend on
local policy.

### 3. First run

`kurcld` creates the default configuration and private state on first start:

- config: `$XDG_CONFIG_HOME/kurcl/config.yaml` (`~/.config/kurcl/config.yaml`)
- database: `$XDG_DATA_HOME/kurcl/state.db` (`~/.local/share/kurcl/state.db`)
- runtime: `$XDG_RUNTIME_DIR/kurcl/daemon.sock` (socket `0600`, directory `0700`)

Edit the config and set `core.binary` to your Mihomo path. The daemon validates
the file strictly and keeps the last working runtime on invalid changes.

---

## Quick start

```sh
curclctl sub add 'https://provider-a.example/sub'
curclctl sub add 'https://provider-b.example/sub'
curclctl status
curclctl tui
curl --proxy socks5h://127.0.0.1:1080 https://example.com/
```

Auto-connect is enabled by default. Adding the **first usable subscription**
triggers a selection round automatically; no separate `connect` is needed.
Adding another subscription merges its nodes without interrupting a healthy
active node.

`curclctl` and the TUI can be closed at any time; the daemon and proxy keep
running.

---

## Configuration

See `configs/config.sample.yaml` for a complete example. Paths honor the XDG
Base Directory variables (`XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`,
`XDG_RUNTIME_DIR`). Relative XDG values are rejected.

```yaml
daemon:
  auto_connect: true

core:
  type: mihomo
  binary: /home/you/.local/bin/mihomo
  # Maximum runtime pool the core loads. Default 128.
  max_nodes: 128

socks5:
  listen: 127.0.0.1
  port: 1080

selector:
  strategy: sticky-lowest-latency
  failback: false
  selection_timeout: 60s
  cooldown:
    initial: 30s
    maximum: 5m

subscriptions:
  refresh_interval: 6h
  fetch_mode: direct
  # proxy_url: socks5h://127.0.0.1:1080   # opt-in fetch through the proxy
  fetch_timeout: 30s
  max_concurrent_fetches: 4
  max_response_bytes: 8388608
  max_nodes: 5000
  max_line_bytes: 65536
  max_attempts: 3

healthcheck:
  active_interval: 10s
  standby_interval: 120s
  concurrency: 8
  failure_threshold: 2
  max_result_age: 120s
  vpn_connect:
    url: https://www.gstatic.com/generate_204
    expected_status: 204
    timeout: 5s
  fallback_connect:
    url: https://cp.cloudflare.com/generate_204
    expected_status: 204
    timeout: 5s
  ping:
    url: https://www.gstatic.com/generate_204
    expected_status: 204
    samples: 3
    timeout: 5s
    aggregation: median

logging:
  level: info
  format: text
```

### Desired connectivity vs `auto_connect`

`auto_connect` is applied **only when the database is first initialized**. After
that, explicit `curclctl connect` / `curclctl disconnect` always wins and
persists across daemon restarts. A restarted daemon with persisted "connected"
runs a fresh selection round (the old connection no longer exists); it does not
blindly restore a stale node. A persisted disconnect stays disconnected until an
explicit connect.

### Node capacity (default 128)

The Mihomo adapter pre-allocates one private loopback probe listener per loaded
node and defaults to a **128-node runtime pool**. `core.max_nodes` bounds this
(and is capped by the adapter's advertised capacity). The subscription pool may
be larger: Kurcl never silently drops nodes and never fails the whole pool.

- Eligible nodes beyond capacity are excluded deterministically by node ID.
- Excluded nodes stay stored, visible in `curclctl nodes list --all`, and show
  an actionable `excluded: core node capacity reached` warning.
- Disable nodes (`curclctl nodes disable <id>`) or reduce subscriptions to bring
  the pool under the limit; previously excluded nodes become eligible again.
- Incompatible nodes are likewise kept and marked with the adapter's reason.

`curclctl core status` reports the core's advertised `Max nodes`.

### Reload behavior

`curclctl config reload` validates first, writes atomically and applies safe
changes. Listener changes are applied through a serialized core reload. Mihomo
reload can disrupt existing sessions; Kurcl sets the production route to reject
before a potentially disruptive change and restores the previous selection only
after verification, otherwise it fails closed and reports the error. Changes to
selector, health-check, subscription scheduling, logging, or the core
type/binary require a daemon restart and are reported as warnings rather than
silently ignored.

---

## Health checks (exactly three)

| Check | Default target | Meaning |
|---|---|---|
| `vpn_connect` | `https://www.gstatic.com/generate_204` (expect 204) | Real HTTPS through the specific node |
| `fallback_connect` | `https://cp.cloudflare.com/generate_204` (expect 204) | Independent same-node target, runs only if the primary fails |
| `ping` | Same as `vpn_connect` (3 samples, median) | Comparable proxied latency in ms |

- A fallback-only success means `DEGRADED` and the node stays usable; it does
  not trigger failover.
- Two consecutive **dual-target** failures (configurable) trigger failover.
- Ping uses a cold SOCKS5 + TLS + HTTPS response-header measurement. It never
  uses ICMP or raw TCP RTT, and timings from different targets are never
  compared. Missing ping does not make a connectivity-healthy node unusable.
- Standby probes use isolated node-bound loopback listeners and never change
  production selection.

---

## Commands

```text
curclctl status [--json]
curclctl connect
curclctl disconnect
curclctl reconnect [--node <id>]
curclctl tui
curclctl sub add <url> [--name <name>] [--refresh-interval 6h]
curclctl sub list | remove <id> | enable <id> | disable <id> | refresh <id>|--all
curclctl nodes list [--all] [--search] [--subscription] | show <id>
curclctl nodes add <uri> | test <id>|--all | select <id> | enable <id> | disable <id>
curclctl core status | version | restart [--no-restore]
curclctl logs [-f] [--level] [--source]
curclctl traffic
curclctl config show | reload
curclctl version
```

Read commands support `--json`. Exit codes: `0` success, `1` generic failure,
`2` usage error, `3` daemon unreachable, `4` typed RPC/operation failure, `130`
cancelled. If the daemon is unreachable the CLI prints the systemd hint instead
of launching anything itself.

The TUI is a pure RPC client with dashboard, nodes, subscriptions, logs and
settings views; quitting it never disconnects the proxy.

---

## Security model

- Application traffic is **fail closed**: during startup, failover, no available
  nodes, disconnect and core errors the production route is rejected; Kurcl
  never silently routes directly.
- Subscription bootstrap fetching is direct by default and separate from
  application routing. Optional proxied fetching is explicit.
- TLS verification is on by default. Nodes with `skip-cert-verify`/`insecure`
  are preserved and flagged rather than silently altered.
- Secrets (credentials, tokens, subscription URLs, private keys, controller
  secrets) are redacted from logs, default RPC responses and CLI output. Raw
  subscription URLs are never logged.
- Runtime files, the database and WAL files are private (`0700` directories,
  `0600` files); the daemon socket is `0600` in a private runtime directory.
- Imported subscription content is untrusted: payload/line/node limits,
  allowlisted parsing and bounded fetch concurrency are enforced. No downloaded
  rules, scripts, includes or controller settings are trusted.
- The systemd unit uses `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=strict`,
  `UMask=0077`, `KillMode=control-group` and a bounded stop timeout. Stopping
  the unit sends SIGTERM, rejects production, terminates and reaps the core
  child, then closes RPC and the database.

---

## Troubleshooting

- **`curclctl` says the daemon is unavailable** — start it with
  `systemctl --user enable --now kurcld.service` and check
  `journalctl --user -u kurcld.service -n 100`. Pass `--socket` for a custom
  runtime directory.
- **Daemon is up but state is `CORE_ERROR`** — check `curclctl core status`,
  `core.binary`, the Mihomo version (`v1.19.34`), and the journal. The control
  plane intentionally stays available without a core or network and retries with
  bounded backoff.
- **State is `NO_AVAILABLE_NODES`** — all candidates failed or no nodes are
  enabled. Run `curclctl nodes test --all`, check subscription refresh errors,
  and confirm nodes are not disabled.
- **A node shows a capacity warning** — the core runtime pool is full; disable
  nodes or reduce subscriptions. See "Node capacity" above.
- **`curl` fails through `socks5h://127.0.0.1:1080`** — confirm the state is
  `CONNECTED` and that the listener address matches `socks5.listen`/`port`.
  During failover/disconnect the route is deliberately rejected.

---

## Testing

Default tests are deterministic and require no network, credentials or Mihomo:

```sh
go build ./cmd/kurcld ./cmd/curclctl
go test ./...
go vet ./...
go test -race ./...
```

Composition/integration tests use the real daemon, gRPC server and shared client
with the neutral fake backend (`tests/integration`). They cover auto-connect on
the first subscription, multi-subscription merge without preemption, sticky
selection, persisted disconnect across restart, node-capacity partitioning,
control-plane availability when the core cannot start, and bounded shutdown.

Optional real-backend tests are opt-in and skip when the environment variable is
absent:

```sh
MIHOMO_BINARY=/path/to/verified/mihomo-v1.19.34 go test -run Integration ./internal/core/mihomo/...
```

They exercise a real Mihomo process against deterministic local endpoints,
including a local Shadowsocks fixture. No paid subscription or remote
credentials are required. Real remote VLESS XHTTP and Hysteria2 endpoints are
**not** part of the default suite.

---

## Truthful limitations

- **Remote interoperability is unverified.** VLESS XHTTP and Hysteria2 parser
  support and local integration are not proof of working remote protocols. No
  remote credentials were available for this implementation.
- **UDP is unsupported.** Mihomo is not configured or advertised for SOCKS5 UDP
  ASSOCIATE; nodes requesting `udp: true` are rejected rather than silently
  downgraded. Only TCP CONNECT is supported.
- **Node cap.** The default runtime pool is 128 nodes because the adapter
  pre-allocates one probe listener per node. `core.max_nodes` can be raised only
  up to what the adapter advertises.
- Advanced XHTTP fields, Hysteria2 port hopping/hop/realm/ECH and some TUIC
  options outside the mapped subset are rejected rather than dropped.
- VMess, Trojan, Shadowsocks and TUIC mappings are unit-tested but not
  runtime-verified against remote servers.
- Configuration reload may disrupt existing sessions; safe rollback is
  best-effort. The daemon fails closed with `CORE_ERROR` rather than routing
  unexpectedly.
- SQLite migrations are forward-only; there is no downgrade tool.
- Linux/systemd is the supported deployment target. No Windows/macOS service
  integration is provided.
