# Kurcl

[![CI](https://github.com/nrf24l01/kurcl/actions/workflows/ci.yml/badge.svg)](https://github.com/nrf24l01/kurcl/actions/workflows/ci.yml)

Kurcl is a Linux-first SOCKS5 proxy client made of two Go executables:

- `kurcld` — a single long-lived **user-level daemon**. It owns configuration,
  SQLite state, subscription refresh, health checks, auto-switch selection, the event
  stream and the lifecycle of the managed core process.
- `kurctctl` — the CLI and Bubble Tea TUI. It talks to the daemon over gRPC on a
  private Unix socket and never reads the database, renders core configuration
  or starts a proxy itself.

The managed core (Mihomo by default) owns the application listener. The daemon
is a control plane, not a traffic forwarder. Applications point at a stable
endpoint, by default `127.0.0.1:1080`, which serves **SOCKS5 and an HTTP proxy on
the same port** (Mihomo mixed port), so any client works without a second
listener. Nodes from all enabled subscriptions form one
shared pool. The default is **auto-switch** (sticky lowest-latency): if a proxy stops working, the next working node is
chosen at connect/failover time and kept until it fails, leaves the pool or the
user explicitly reconnects. Faster standbys never preempt a healthy active node.
You can also select a persistent single-node pin or round-robin balancing.

Kurcl never requires root, TUN, firewall or routing changes.

## Screenshots

All screenshots come from the committed test-only fixture launcher, which renders
synthetic data (`198.51.100.0/24` / `203.0.113.0/24`, `provider.example`) and shows
a `TEST FIXTURE` banner. They illustrate the UI, not live connectivity.

### Overview

![Overview, 120x40, dark](docs/screenshots/readme/overview-120x40-dark/01-frame.png)

<details>
<summary>More screenshots (Nodes, Settings, compact and light/no-color)</summary>

### Nodes

![Nodes with detail pane](docs/screenshots/readme/nodes-120x40-dark/01-frame.png)

### Settings

![Settings](docs/screenshots/readme/settings-120x40-dark/01-frame.png)

### Edit any setting

![Settings editor](docs/screenshots/readme/settings-editor-120x40-dark/01-settings-editor-list.png)

### Install Mihomo from the TUI

![Install Mihomo](docs/screenshots/readme/settings-editor-120x40-dark/03-install-mihomo.png)

### Compact terminal (80x24)

![Overview at 80x24](docs/screenshots/readme/overview-80x24-dark/01-frame.png)

### Light theme

![Overview, light](docs/screenshots/readme/overview-120x40-light/01-frame.png)

### No color / ASCII

![Overview, no color](docs/screenshots/readme/overview-120x40-none/01-frame.png)

Regenerate with `scripts/readme-screenshots.sh`; provenance and per-frame text
live beside each PNG.

</details>


> The client executable is **`kurctctl`** and the daemon is **`kurcld`**. No
> client alias is shipped.

> **Current status:** the proxy and redesigned terminal UI are implemented,
> verified and architect-accepted. See [STATUS.md](STATUS.md) and
> [acceptance evidence](docs/redesign/ACCEPTANCE.md) for scope and limitations.

---

## Requirements

- Linux with systemd (user units). Rootless operation is the default.
- Go **1.26+** only if you build from source. Released binaries do not need Go.
- An external **Mihomo v1.19.34** executable (see below). Mihomo is pinned and
  version-checked by the adapter.

---

## Install

### 1. Install Mihomo (you choose the method)

Kurcl ships a pinned downloader for the exact Mihomo release it is tested with.
The daemon still verifies the version at startup; the downloader verifies the
archive SHA-256 and the binary's `-v` output before installing **only the
binary**:

```sh
kurctctl core install-mihomo            # installs ~/.local/bin/mihomo
kurctctl core install-mihomo --force    # replace a different existing build
```

In the TUI, press **`I` on Settings** to do the same interactively. It never
edits `core.binary`, starts a core or restarts the daemon; it prints the path to
set. If you prefer to manage Mihomo yourself, install a verified `mihomo`
binary manually, for example:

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

### 2. Install a released binary (optional)

Releases are built by GitHub Actions only after the full test, race and
pinned-core integration gates pass. Download the archive for your architecture
from <https://github.com/nrf24l01/kurcl/releases>, verify it against
`kurcl_<version>_checksums.txt` and install it:

```sh
sha256sum -c kurcl_0.1.1_linux_amd64.tar.gz.sha256
tar -xzf kurcl_0.1.1_linux_amd64.tar.gz
install -m 0755 kurcld kurctctl ~/.local/bin/
install -m 0644 kurcld.service ~/.config/systemd/user/
```

The release archive contains `kurcld`, `kurctctl` and `kurcld.service`; it does
not bundle Mihomo. Published checksums are `kurcl_<version>_checksums.txt`.

### Arch Linux

PKGBUILDs live in [`deployments/arch`](deployments/arch):

```sh
git clone https://github.com/nrf24l01/kurcl
cd kurcl/deployments/arch/kurcl-bin   # or kurcl/ for a source build
makepkg -si
```

`kurcl-bin` installs the prebuilt `x86_64`/`aarch64` release; `kurcl` builds from
the `v0.3.0` source tarball with Go. Both install to `/usr/bin` with a user unit
at `/usr/lib/systemd/user/kurcld.service`. The package installs no core binary;
run `kurctctl core install-mihomo` or install `mihomo` yourself.

If you prefer Go tooling, the module path is `github.com/nrf24l01/kurcl`:

```sh
go install github.com/nrf24l01/kurcl/cmd/kurcld@v0.1.1
go install github.com/nrf24l01/kurcl/cmd/kurctctl@v0.1.1
```

### 3. Build and install Kurcl from source

```sh
make build-binaries          # produces ./kurcld and ./kurctctl
make install                 # PREFIX=~/.local, user unit to ~/.config/systemd/user
```

`make install` is `DESTDIR`-aware for packaging and installs:

- `$(PREFIX)/bin/kurcld` and `$(PREFIX)/bin/kurctctl`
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

### 4. First run

`kurcld` creates the default configuration and private state on first start; the
directories do not need to pre-exist:

- config: `$XDG_CONFIG_HOME/kurcl/config.yaml` (`~/.config/kurcl/config.yaml`)
- database: `$XDG_DATA_HOME/kurcl/state.db` (`~/.local/share/kurcl/state.db`)
- runtime: `$XDG_RUNTIME_DIR/kurcl/daemon.sock` (socket `0600`, directory `0700`)
- core controller: the Mihomo adapter keeps its private controller socket and
  generated runtime files under `$XDG_RUNTIME_DIR/kurcl/core/` (controller
  socket `$XDG_RUNTIME_DIR/kurcl/core/core.sock`). This path is owned by the
  adapter, not the daemon socket directory; both honor `XDG_RUNTIME_DIR`.

Edit the config and set `core.binary` to your Mihomo path. The daemon validates
the file strictly and keeps the last working runtime on invalid changes.

---

## Quick start

```sh
kurctctl sub add 'https://provider-a.example/sub'
kurctctl sub add 'https://provider-b.example/sub'
kurctctl status
kurctctl tui
curl --proxy socks5h://127.0.0.1:1080 https://example.com/   # SOCKS5
curl --proxy http://127.0.0.1:1080   https://example.com/   # HTTP proxy, same port
```

Auto-connect is enabled by default. Adding the **first usable subscription**
triggers a selection round automatically; no separate `connect` is needed.
Adding another subscription merges its nodes without interrupting a healthy
active node.

`kurctctl` and the TUI can be closed at any time; the daemon and proxy keep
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
that, explicit `kurctctl connect` / `kurctctl disconnect` always wins and
persists across daemon restarts. A restarted daemon with persisted "connected"
runs fresh verification for its saved routing mode (the old connection no longer
exists); single mode revalidates only its saved pin, never a replacement.
A persisted disconnect stays disconnected until an explicit connect.

### Node capacity (default 128)

The Mihomo adapter pre-allocates one private loopback probe listener per loaded
node and defaults to a **128-node runtime pool**. `core.max_nodes` bounds this
(and is capped by the adapter's advertised capacity). The subscription pool may
be larger: Kurcl never silently drops nodes and never fails the whole pool.

- Eligible nodes beyond capacity are excluded deterministically by node ID.
- Excluded nodes stay stored, visible in `kurctctl nodes list --all`, and show
  an actionable `excluded: core node capacity reached` warning.
- Disable nodes (`kurctctl nodes disable <id>`) or reduce subscriptions to bring
  the pool under the limit; previously excluded nodes become eligible again.
- Incompatible nodes are likewise kept and marked with the adapter's reason.

`kurctctl core status` reports the core's advertised `Max nodes`.

### Reload behavior

`kurctctl config reload` applies the on-disk configuration to the **running**
daemon; a restart is not needed for most settings. Every difference is
classified first:

| Change | Applies | Consequence |
|---|---|---|
| `logging.level` | live | log level changes immediately |
| `healthcheck.*` | live | new targets, intervals and thresholds are rebuilt |
| `selector.*` | live | selection timeout, cooldown and failback are rebuilt |
| `subscriptions.*` | live | refresh interval and fetch limits are rebuilt |
| `socks5.listen` / `port` | live, after confirmation | **closes existing connections** |
| `core.max_nodes` | live, after confirmation | **reinterprets the core's listeners; connections drop** |
| `core.type` / `core.binary` | live, after confirmation | **the mihomo process is restarted** |
| `logging.format` | restart only | a logger's handler cannot be swapped |
| `daemon.auto_connect` | restart only | applies only at first initialization |

A change that would interrupt live connections is never applied silently. The
daemon first answers `requires_confirmation` with the list of affected settings;
nothing is applied and nothing is written until you confirm:

```sh
kurctctl config reload          # asks before breaking connections
kurctctl config reload --yes    # confirms non-interactively
kurctctl config set socks5.port=1081 --apply
```

In the TUI, `L` asks and then shows a second dialog listing exactly what will
break before applying.

Safety properties:

- A candidate that fails validation leaves the running daemon untouched.
- An unknown `core.type` is never persisted.
- If applying fails, the previous configuration is restored and the daemon fails
  closed; it never reports `applied=true` for a change it did not apply.
- `config reload` never connects, disconnects, or starts a stopped core.
- `kurctctl config show` always returns the **active** configuration plus a
  warning when the on-disk file differs.

Restarting the service is still correct and remains the recovery path if the
daemon itself cannot be reached.

---

## Health checks (exactly three)

| Check | Default target | Meaning |
|---|---|---|
| `vpn_connect` | `https://www.gstatic.com/generate_204` (expect 204) | Real HTTPS through the specific node |
| `fallback_connect` | `https://cp.cloudflare.com/generate_204` (expect 204) | Independent same-node target, runs only if the primary fails |
| `ping` | Same as `vpn_connect` (3 samples, median) | Comparable proxied latency in ms |

- A fallback-only success means `DEGRADED` and the node stays usable; it does
  not trigger failover.
- Share links with an option this build does not implement (for example
  `naive+https` or trojan+REALITY) are skipped with a warning instead of
  rejecting the whole subscription; a genuinely malformed payload still fails
  closed and keeps the last known-good set. `hiddify`, `uot` (Shadowsocks
  UDP-over-TCP) and `pcs` (SHA-256 certificate pin) are understood.
- Two consecutive **dual-target** failures (configurable) trigger auto-switch failover,
  balanced-member removal, or fail-closed rejection of a single pinned node.
- Ping uses a cold SOCKS5 + TLS + HTTPS response-header measurement. It never
  uses ICMP or raw TCP RTT, and timings from different targets are never
  compared. Missing ping does not make a connectivity-healthy node unusable.
- Standby probes use isolated node-bound loopback listeners and never change
  production selection.

### Endpoint/SNI diagnostics (separate from proxy health)

Press **`D` on Nodes** or run `kurctctl nodes diagnose <id> [--json]`.
The daemon runs actual verbose curl against the node endpoint's IP, retaining
the link's SNI/Host website name, independently on HTTPS **443** and HTTP **80**.
You see resolution, TCP/TLS/request/response stages, timings and the failure
stage. Any HTTP response, including 403/404/500, counts as a website response.

This is explicitly **DIRECT, not proxy health**. It works with a stopped core
or a disabled stored node and never changes health, latency ranking or routing.
Website TLS uses system CAs; tunnel REALITY, credentials, ALPN and certificate
pins are not tested or weakened. The existing proxied `fallback_connect` above
remains a separate tunnel-health check.

Curl is required only for this feature, at `/usr/bin/curl` or `/bin/curl` with
JSON write-out support (tested with curl 8.23). Missing curl is shown as
unavailable, not an unhealthy node. Curl config/proxy environment, credentials,
redirects and response bodies are disabled. Runs are bounded to two endpoint
addresses, 5 seconds/attempt, 20 seconds total and 32 KiB of sanitized transcript.
`Esc` closes/cancels the dialog; `Ctrl+C` quits the UI and cancels owned work.

### Live routing modes

Press **`m` on Overview or Settings → Selection**:

| Mode | Behavior |
|---|---|
| Auto-switch (recommended) | Default (`sticky` internally): if a proxy stops working, kurcl automatically moves you to the next working proxy. Fastest ping wins. |
| Pin this node (`single`) | Persist a chosen node ID; reject traffic if it fails or disappears. Nothing switches automatically. |
| Spread traffic (`round-robin`) | Distribute new connections across verified usable members; no single globally active node. |

```sh
kurctctl routing show
kurctctl routing set auto        # sticky, spelled by outcome
kurctctl routing set pin --node <id>
kurctctl routing set balancer
```

`kurctctl status` answers the question directly with `Auto-switch: on` /
`off (pinned)`. Mode/pin intent persists. Saving while disconnected does not
connect; it stays `INACTIVE` until explicit connect. The UI shows the
auto-switch state, configured/effective mode and apply state; `P`/`M` mark
pins/balanced members independently of cursor and health.

**No automatic core reload/restart for mode or balanced membership changes.**
Already-loaded members update live. Newly imported nodes without prepared core
entries stay not loaded with an explicit reconfiguration-required reason;
unsupported or unprepared cores refuse the change rather than reload.
Use an explicit core restart/reconfiguration when you want to load that pool.
In pin/spread mode, a stopped/crashed core likewise requires explicit
connect/restart: an automatic policy retry cannot inherit permission to start it.
Ordinary auto-switch supervision/membership behavior remains the baseline behavior.

---

## Commands

```text
kurctctl status [--json]
kurctctl connect
kurctctl disconnect
kurctctl reconnect [--node <id>]
kurctctl tui
kurctctl sub add <url> [--name <name>] [--refresh-interval 6h]
kurctctl sub list | remove <id> | enable <id> | disable <id> | refresh <id>|--all
kurctctl nodes list [--all] [--search] [--subscription] | show <id>
kurctctl nodes add <uri> | test <id>|--all | select <id> | enable <id> | disable <id>
kurctctl nodes diagnose <id> [--json]
kurctctl core install-mihomo [--dir <path>] [--force] [--json]
kurctctl config settings [--json]
kurctctl config set key=value [key=value ...] [--expected-revision N] [--json]
kurctctl routing show [--json]
kurctctl routing set auto|pin|spread [--node <id>] [--expected-generation N]
kurctctl core status | version | restart [--no-restore]
kurctctl logs [-f] [--level] [--source]
kurctctl traffic
kurctctl config show | reload
kurctctl version
```

Read commands support `--json`. Exit codes: `0` success, `1` generic failure,
`2` usage error, `3` daemon unreachable, `4` typed RPC/operation failure, `130`
cancelled. If the daemon is unreachable the CLI prints the systemd hint instead
of launching anything itself.

The TUI is a pure RPC client with dashboard, nodes, subscriptions, logs and
settings views; quitting it never disconnects the proxy.

### Terminal interface

Start the daemon, then run `kurctctl tui`. The five pages are Overview, Nodes,
Subscriptions, Logs and Settings. RPC connectivity, core availability and
verified proxy connectivity are displayed separately.

| Key | Context | Action |
|---|---|---|
| `1`–`5` | Normal mode | Switch pages |
| `Tab` / `Shift+Tab` | Page or form | Move focus |
| `Enter` / `Esc` | Table, detail or dialog | Inspect / close or cancel |
| `c` / `x` / `R` | Overview | Connect / disconnect / reconnect |
| `s`, `t`, `T` | Nodes | Select explicitly / test focused / test eligible |
| `D` | Nodes | Direct endpoint/SNI diagnostic |
| `m` | Overview / Settings Selection | Choose live routing mode and pin |
| `/`, `f`, `o` | Nodes | Search / filter / sort |
| `a`, `e`, `d`, `Space` | Subscriptions | Add / edit / remove / enable or disable |
| `r` / `R` | Subscriptions | Refresh focused / all |
| `/`, `f`, `l`, `Space`, `End` | Logs | Search / source / level / pause / follow |
| `e` | Settings | Edit any configuration setting (saved to disk) |
| `I` | Settings | Install the pinned Mihomo binary |
| `L` / `C` | Relevant Settings category | Apply config live / restart core |
| `?` | Normal mode | Contextual full help |
| `q` / `Ctrl+C` | Normal / all modes | Quit the UI, not the daemon |

Focused fields and dialogs consume their own keys; typing page numbers or `q`
in an input does not navigate or quit. Moving the node cursor never changes the
production selection. Destructive or disruptive actions use confirmations.
Press `e` on Settings to edit every configuration value through the typed config
API: each save is validated as a whole and written to the on-disk file, then the
UI reports the resulting apply state. Run `L` (or `config reload`) to apply the
saved change live; connection-breaking changes ask first.
The UI never claims a saved edit is live; `kurcld` applies configuration at
startup. `L` validates/reloads the file and `C` restarts the core. Use the
contextual footer and `?` for the actions available in the current mode.

The UI uses Bubble Tea v2, Bubbles v2 and Lip Gloss v2, with embedded Huh v2
subscription forms. A bounded Lip Gloss sparkline displays real traffic;
ntcharts is not included because the evaluated release depends on Charm v1.
The terminal background selects the light/dark palette, `TERM` controls the
color fallback, and `NO_COLOR=1 kurctctl tui` selects no-color/ASCII styling.
No mouse, patched font, graphical session or clipboard utility is required.

### Visual evidence and reproduction

[Screenshot documentation](docs/redesign/SCREENSHOTS.md) describes the
real-PTY capture tooling; the [matrix report](docs/screenshots/redesign/final/README.md)
records coverage and the exact binary/source provenance. Fixture images are
explicitly labelled and are not evidence of live remote proxy connectivity.
The separate fixture launcher is never installed or imported by `kurctctl`.

```sh
scripts/tui-capture-setup
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts
go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture smoke-fixtures \
  --out /tmp/opencode/kurcl-fixture-smoke --size 80x24 \
  -- /tmp/opencode/kurcl-fixture
```

See [STATUS.md](STATUS.md) for visual-acceptance gaps; do not infer acceptance
from the existence of images or a passing manifest validator.

`kurctctl traffic` and the TUI dashboard stream real core samples. The
`up_bytes`/`down_bytes` values are **byte deltas since the previous sample**, not
cumulative totals (`internal/core.TrafficSample` and the `kurcl.v1.TrafficSample`
comment agree). Mihomo's cumulative native counters, not its one-second rate
blips, provide those deltas. A rate requires a positive reported interval;
priming samples do not imply zero throughput. Daemon session totals are shared
across clients and survive stream reconnects, while counter resets are reported
explicitly. Samples are never synthesized when the core does not advertise
traffic support.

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
- The systemd unit uses `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=full`,
  `UMask=0077`, `KillMode=control-group` and a bounded stop timeout.
  `ProtectSystem=full` keeps `/usr`, `/boot` and `/etc` read-only while leaving
  the user's home and writable mounts available, so a fresh install can create
  its XDG config/data/state directories. If you point `XDG_CONFIG_HOME`,
  `XDG_DATA_HOME` or `XDG_STATE_HOME` at a read-only location, add a systemd
  drop-in with `ReadWritePaths` for those paths. Stopping the unit sends
  SIGTERM, which stops accepting RPC, fails production closed, terminates and
  reaps the core child, and only then closes storage — all within the unit's
  `TimeoutStopSec`.

---

## Troubleshooting

- **`kurctctl` says the daemon is unavailable** — start it with
  `systemctl --user enable --now kurcld.service` and check
  `journalctl --user -u kurcld.service -n 100`. Pass `--socket` for a custom
  runtime directory.
- **Daemon is up but state is `CORE_ERROR`** — check `kurctctl core status`,
  `core.binary`, the Mihomo version (`v1.19.34`), and the journal. The control
  plane intentionally stays available without a core or network and retries with
  bounded backoff.
- **State is `NO_AVAILABLE_NODES`** — all candidates failed or no nodes are
  enabled. Run `kurctctl nodes test --all`, check subscription refresh errors,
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
go build ./cmd/kurcld ./cmd/kurctctl
go test ./...
go vet ./...
go test -race ./...
```

Composition/integration tests use the real daemon, gRPC server and shared client
with the neutral fake backend (`tests/integration`). They cover auto-connect on
the first subscription, multi-subscription merge without preemption, auto-switch
selection, persisted disconnect across restart, node-capacity partitioning,
control-plane availability when the core cannot start, and bounded shutdown.

Optional real-backend tests are opt-in and skip when the environment variable is
absent:

```sh
MIHOMO_BINARY=/path/to/verified/mihomo-v1.19.34 go test -race ./internal/core/mihomo/...
```

They exercise a real Mihomo process against deterministic local endpoints,
including local Shadowsocks and Hysteria2 fixtures. The Hysteria2 test verifies
that a correct certificate pin succeeds and a wrong pin fails even when chain
verification was explicitly disabled. No paid subscription or remote credentials
are required. Real remote endpoints are **not** part of the default suite.

GitHub Actions runs the same gates: `.github/workflows/ci.yml` builds, vets and
tests every push and pull request plus the race suite; `.github/workflows/release.yml`
repeats them with the pinned Mihomo v1.19.34 integration and publishes
checksummed `linux/amd64` and `linux/arm64` archives on a `v*` tag.

---

## Truthful limitations

- **Remote interoperability is only partially verified.** Bounded checks of a
  supplied subscription reached two VLESS/XHTTP nodes; two others failed with
  TLS EOF/timeouts. The supplied Hysteria2 endpoint presented a certificate that
  did not match its supplied pin and remains fail-closed. These point-in-time
  diagnostics do not establish interoperability for every provider or protocol;
  no certificate pin is removed to obtain a successful result.
- **Client SOCKS5 UDP is unimplemented; node UDP flags are preserved.** The
  production listener advertises only TCP CONNECT (and HTTP CONNECT) on one
  mixed port. Kurcl does not expose SOCKS5
  UDP ASSOCIATE and reports `udp_associate=false` in core capabilities, so
  applications cannot send UDP through the local proxy. Separately, per-node
  protocol UDP flags (for example `udp: true` on VLESS/VMess/Trojan/Shadowsocks)
  are parsed and rendered into the core configuration rather than dropped, so
  the node's own UDP support is preserved for future client UDP support; this is
  not a claim that the local client proxies UDP today.
- **Node cap.** The default runtime pool is 128 nodes because the adapter
  pre-allocates one probe listener per node. `core.max_nodes` can be raised only
  up to what the adapter advertises.
- **Supported outbound protocols** (all validated by the pinned binary): VLESS,
  VMess, Trojan, Shadowsocks, ShadowsocksR, Hysteria, Hysteria2, TUIC, AnyTLS,
  Mieru, Sudoku, Snell, ShadowQUIC, WireGuard (including AmneziaWG via
  `amnezia-wg-option`), MASQUE and OpenVPN.
- **Deliberately not implemented:** Tailscale, ZeroTier, EasyTier, TrustTunnel
  and SSH. Their subscription entries are reported as unsupported and skipped.
- **Naive is not implementable here:** mihomo has no `naive` outbound at all, so
  `naive+https://` links (a sing-box scheme) cannot be mapped.
- Advanced options outside each protocol's mapped subset — for example XHTTP
  download-settings edge cases, Hysteria2 port hopping/realm/ECH, and exotic
  Sudoku HTTP-mask or AmneziaWG v3 fields — are rejected rather than dropped.
- Mappings are unit-tested and the rendered configuration is validated by the
  pinned `mihomo -t`; only VLESS/XHTTP, Shadowsocks, Hysteria2 and TUIC have
  additionally been exercised end-to-end against real servers.
- Configuration changes are applied by restarting the daemon; `config reload`
  validates and reports `restart required` but never hot-applies or rewrites a
  divergent file. See "Reload behavior".
- SQLite migrations are forward-only; there is no downgrade tool.
- Linux/systemd is the supported deployment target. No Windows/macOS service
  integration is provided.
