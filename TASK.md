# Kurcl — Implementation Task

## 0. Instructions to the coding agent

Implement a production-quality, Linux-first SOCKS5 proxy client named Kurcl. This is an implementation task, not a request for another architecture proposal or a mock UI. Inspect the repository first, preserve relevant existing work, and implement the requirements below incrementally. If the repository is empty, initialize it. Provide working code, tests, installation instructions and a systemd user unit. Do not mark an unimplemented feature as complete.

**Mandatory architectural constraints:**

- Use Go for both executables: `kurcld` (daemon) and `kurctctl` (CLI/TUI). Use the exact spelling `kurctctl` for the client binary.
- Put all proxy-core-specific code behind a core abstraction. Mihomo is the first implementation, not the application architecture.
- Use **Bubble Tea and Bubbles** for the TUI; both are mandatory dependencies. Use Lip Gloss for styling. Do not replace these with a custom terminal framework.
- Use a single long-lived user-level daemon, controlled over gRPC via a Unix-domain socket.
- The managed core owns the SOCKS5 listener; the daemon is a control plane, not a traffic-forwarding proxy.
- Use sticky lowest-latency selection, not periodic fastest-node switching and not round-robin balancing.
- No root, TUN, firewall modifications or system routing changes are required.

## 1. User experience and scope

The primary use case is: install Kurcl, enable the daemon, add a few subscription URLs, and forget about it. Nodes from all enabled subscriptions form one shared pool. At initial connection or failover, the daemon selects the fastest usable node; it sticks to that node until it fails or is explicitly invalidated. Applications use a stable SOCKS5 endpoint, by default `127.0.0.1:1080`.

Expected workflow after installation:

```sh
systemctl --user enable --now kurcld.service
kurctctl sub add 'https://provider-a.example/sub'
kurctctl sub add 'https://provider-b.example/sub'
kurctctl status
kurctctl tui
curl --proxy socks5h://127.0.0.1:1080 https://example.com/
```

Auto-connect is enabled by default; adding the first usable subscription must automatically initiate connection without a separate `connect` command. Adding another subscription must not interrupt a healthy active node. Both CLI and TUI can be closed while the daemon and proxy remain running. Explicit `disconnect` persists until `connect` is requested again.

## 2. Technology stack

| Area | Requirement |
|---|---|
| Language | Go; pin a supported Go version in `go.mod` |
| CLI | Cobra |
| TUI | Bubble Tea v2, Bubbles v2, Lip Gloss v2 |
| IPC | gRPC, Protocol Buffers, Unix-domain socket |
| Persistence | SQLite, preferably a pure-Go driver; versioned migrations |
| Configuration | YAML, XDG Base Directory Specification |
| Logging | Structured `log/slog`, journald-compatible |
| Initial core | External Mihomo executable |
| Service | systemd user unit |

Use mutually compatible stable dependency versions, pin them, and commit `go.sum`. Prefer the official v2 Charm module paths (`charm.land/bubbletea/v2`, `charm.land/bubbles/v2`, `charm.land/lipgloss/v2`); do not mix incompatible major versions. Verify against the chosen releases.

## 3. Architecture

```text
kurctctl CLI   kurctctl TUI   future GUI
      |             |             |
      +-------------+-------------+
             gRPC / Unix socket
                      |
                   kurcld
   +------------------+------------------+
   | subscriptions | node registry | DB  |
   | health checks | sticky selector     |
   | event hub     | core supervisor     |
   +------------------+------------------+
                      |
             core.Core interface
                      |
             core/mihomo adapter
                      |
             Mihomo subprocess
                      |
Applications --> SOCKS5 :1080 --> selected remote node
```

The daemon is the sole owner of persistent state and runtime decisions. The CLI and TUI use a shared typed RPC client and never read/write the database, render core configurations, manage core processes or call Mihomo directly. The daemon must remain available when no core is running or no nodes are usable. One production core instance is sufficient for MVP.

## 4. Core abstraction — mandatory, non-negotiable

**Do not hardcode Mihomo into daemon orchestration, subscription management, health checks, selector, API handlers, storage or UI.** The ability to replace the core must be designed and tested from the beginning. Do not implement multiple real cores just to demonstrate the abstraction; ship Mihomo plus a fake core for tests.

### 4.1 Package boundaries

- `internal/core`: backend-neutral contracts, runtime status, node capabilities, probe requests/results, typed errors, backend registry/factory interfaces.
- `internal/core/mihomo`: Mihomo-specific config rendering, REST/Unix-socket API client, node encoding, capability mapping, process launch arguments, validation, reload, runtime selection, probe implementation and metrics/log adaptation.
- `internal/supervisor`: generic subprocess lifecycle, exit notification, cancellation, restart backoff, output handling; do not make it aware of Mihomo YAML or APIs.
- `internal/selector`: consumes only backend-neutral contracts and normalized node models; owns sticky selection and failover.
- `internal/healthcheck`: scheduling, check policy and aggregation; delegates node-specific probing to the core interface.
- `internal/node`: core-neutral domain model and canonicalization. Preserve source-specific fields in an explicitly opaque extension payload when necessary.
- Composition root: `cmd/kurcld` or a dedicated wiring package registers real adapters and constructs services. This is the only layer outside `internal/core/mihomo` that may import that concrete adapter.

No backend-specific config structs, HTTP response structs, YAML keys, proxy-group names, or controller URLs may escape the adapter into domain services. Avoid a giant universal configuration struct that merely reproduces Mihomo's schema. Do not introduce global core singletons.

### 4.2 Required contract

The exact Go signatures can be adjusted for clean ownership and testability, but the following capabilities must exist behind a typed interface:

```go
// Illustrative contract; define all referenced domain types in the implementation.
type Core interface {
    ID() string
    Version(ctx context.Context) (string, error)
    Capabilities(ctx context.Context) (Capabilities, error)
    Supports(node Node) SupportResult

    Validate(ctx context.Context, cfg RuntimeConfig) error
    Start(ctx context.Context, cfg RuntimeConfig) error
    Stop(ctx context.Context) error
    Reload(ctx context.Context, cfg RuntimeConfig) error
    Status(ctx context.Context) (Status, error)

    Select(ctx context.Context, nodeID NodeID) error
    Selected(ctx context.Context) (Selection, error)
    Reject(ctx context.Context) error
    Probe(ctx context.Context, req ProbeRequest) (ProbeResult, error)

    WatchTraffic(ctx context.Context) (<-chan TrafficSample, error)
    WatchLogs(ctx context.Context) (<-chan LogEntry, error)
    WatchLifecycle(ctx context.Context) (<-chan LifecycleEvent, error)
}
```

Use smaller composed interfaces if helpful. `RuntimeConfig` contains normalized nodes and generic listener settings, not raw Mihomo YAML. `ProbeRequest` identifies a node, endpoint, timeout, expected status and measurement requirements. Define explicit timeout, unsupported, unavailable, invalid-config and transient error semantics. `Reject` switches production traffic to a fail-closed state (or stops the listener if the backend cannot support safe rejection). The contract must define readiness, cancellation, channel closure and whether reload can disrupt sessions. Separate optional capabilities from mandatory ones; unsupported features must be visible to users, not silently simulated.

Build a backend registry/factory so future Xray or sing-box(-lx) adapters can be registered through composition without rewriting higher-level logic. Config selects a backend by ID. Switching backend at runtime is not required in MVP; changing config and restarting is acceptable. Do not advertise support for unimplemented cores.

### 4.3 Mihomo integration

- Run the external Mihomo binary as a supervised subprocess; do not embed its internal Go packages or fork Mihomo.
- Generate a private runtime YAML file from normalized nodes and listener settings. Never use downloaded provider rules, scripts, listeners or controller settings as trusted application configuration.
- Use a private Unix-socket controller (`external-controller-unix`) on Linux and disable public controller listeners. Restrict its directory permissions.
- Use one explicit `select` group as the production route, with an explicit reject option. Every application request must route through that group. Do not include DIRECT as a production choice.
- Use runtime selector updates for ordinary node changes. Do not use Mihomo `url-test`, `fallback`, or `load-balance` groups to own the policy.
- Implement per-node probes via the core API when it can guarantee the requested endpoint and success semantics. Otherwise use isolated node-bound loopback probe listeners or another verified core-specific mechanism; never change the production selector to test a standby. Keep probe listeners private and bound to loopback; protect them from accidental application use.
- Verify exact API/config syntax and status-code handling against the pinned Mihomo version. The delay API alone must not be assumed to prove an exact HTTP status if that version cannot enforce it.
- Validate configs before applying. After reload, explicitly verify the selected node and restore or reject as necessary; prevent a transient default selection from routing traffic through an unintended node. If safe atomic reload is not achievable, briefly reject/stop and restore rather than silently switching. Preserve the last working config and roll back on failure. Serialize mutations.
- Use stable internal node IDs as core proxy names so duplicate display names do not collide. Hide backend-generated names from the UI.
- Start only after control API readiness and validate the SOCKS5 listener before reporting connectivity. Detect unexpected exit, retry with bounded exponential backoff and recover desired state. Reset backoff after sustained successful operation.

### 4.4 Protocols and compatibility

Prioritize VLESS XHTTP (including applicable modes and TLS settings), VLESS REALITY/Vision, Hysteria2, VMess, Trojan, Shadowsocks and TUIC; support additional protocols as the pinned backend permits. Preserve credentials, IPv4/IPv6/hostname, SNI, ALPN, transport, path, host header, XHTTP mode, fingerprint, and protocol-specific options. Do not silently drop unsupported options that affect connectivity or security. Mark nodes incompatible with actionable reasons. Verify XHTTP and Hysteria2 using real test endpoints in opt-in integration tests. Parser support is not proof of working protocol support.

## 5. Subscription manager and persistence

Support multiple HTTP(S) subscription URLs, individual URI import, plain URI lists, base64-encoded lists, and Clash/Mihomo YAML proxy lists. Support VLESS and Hysteria2 URI parsing at minimum; correctly handle URL escaping, base64 variants, IPv6 brackets and duplicate display names. Validate required fields. Reject or report unsupported formats explicitly.

Persist subscriptions, normalized nodes, source associations, node enable flags, latest health results, schema version, desired connectivity state, and last selected node in SQLite. Use deterministic stable node IDs based on canonical effective connection settings (exclude display name and subscription metadata). Deduplicate identical nodes while preserving their source associations. A node stays in the pool while at least one enabled source references it or it was manually imported. Preserve credentials securely in private storage; never log raw source URLs or URIs.

Refresh every 6 hours by default, configurable per subscription. Fetch with cancellation, timeouts, size limits and bounded concurrency. Direct fetching is the default for bootstrap; optional fetching through an existing working SOCKS5 connection is allowed. Proxy fetch failure must not create an uncontrolled retry loop. Parse and validate a complete update before committing. Retain the last known good data on failed/invalid updates. Treat unexpected empty or entirely invalid payloads as failed refreshes; document behavior for intentional empty subscriptions. Commit membership changes atomically and preserve the active node unless its membership or effective settings are invalidated. No periodic refresh may trigger latency-only reselection.

## 6. Health checks — exactly three logical check types

Health checks must operate per node, not merely on the proxy server's listening TCP port. All URLs, expected statuses, timeouts, intervals and sample counts are configurable. Defaults are proposals; document their semantics.

| Check | Default target | Purpose |
|---|---|---|
| `vpn_connect` | `https://www.gstatic.com/generate_204` | Verify real HTTPS connectivity through the specific node; expect HTTP 204 |
| `fallback_connect` | `https://cp.cloudflare.com/generate_204` | Independent connectivity target through the **same node**; expect HTTP 204 |
| `ping` | Same as `vpn_connect` by default | Comparable effective proxied request latency in milliseconds |

`fallback_connect` is not a direct Internet fallback and is not another proxy node. It runs if the primary check fails. A successful fallback means the node remains usable (`DEGRADED`); do not disconnect it. Validate TLS and expected HTTP status. No direct-path success may count as proxy health. Separately verify the active production SOCKS5 path within `vpn_connect`/`fallback_connect` when appropriate so a healthy remote node cannot mask a broken local listener. A standby probe must never change production selection.

For ping, use a consistent proxied application-level measurement (e.g. HTTPS response-header latency including connection setup, with cold/warm semantics explicitly documented and consistent across nodes); do not use ICMP or raw TCP RTT as the ranking metric. Take three samples by default and use the median of successful values. Record failures separately, not as zero. A node with no valid ping can remain connectivity-healthy and be selected only after candidates with valid fresh latency have been exhausted, using a stable deterministic tie-break. If the primary ping target is down globally, rank using the fallback target with the same measurement semantics, without directly comparing timings from different endpoints. Keep ping target and measurement timestamp with each result. Reuse connectivity probe timing only if it meets the exact ping semantics.

Default scheduling:

```yaml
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
```

Run primary/fallback connectivity checks for the active node on schedule and prioritize them over background ping work. Ping is mandatory at selection time and may be collected periodically for display; ping failure alone does not trigger failover. Count a failure only when both connectivity targets fail in a completed cycle. Reset consecutive failures on primary or fallback success. Record `UNKNOWN`, `HEALTHY`, `DEGRADED`, `UNHEALTHY`, `INCOMPATIBLE`, `DISABLED`; keep in-progress check status independently so it does not overwrite the last known health state. Include error category, timestamp, duration, node ID, check type and optional latency in results. `SKIPPED`/`NOT_RUN` must not be rendered as success or failure.

Bound global concurrency and per-node probe overlap. Prioritize active-node and failover checks. Cancel obsolete work on subscription changes, core reload, backend restart or explicit disconnect; guard results using generation/revision IDs. Use monotonic time for durations and invalidate stale results after suspend/resume. Do not allow an unbounded queue of checks.

## 7. Sticky lowest-latency selector

Selection policy identifier: `sticky-lowest-latency`. Implement this in backend-neutral Go code. Exactly one node is selected for production traffic. The active node remains selected until it fails, is removed/disabled, its effective settings change, the backend becomes incompatible, or a user explicitly requests selection/reconnect. Faster standby nodes, newly imported subscriptions, and recovery of previously failed nodes are **not** reasons to switch.

### Initial connection and failover

1. Ensure the core is ready with all compatible candidates and production route fail-closed.
2. Collect enabled, compatible candidates across all enabled subscriptions, excluding nodes in recovery cooldown.
3. Run a bounded concurrent selection round, obtaining fresh comparable ping and connectivity results. Use a documented overall deadline; wait for the round to finish or expire, not just for the first successful result. At failover, fresh cached results may be used if the configured freshness policy permits; stale results must be refreshed.
4. Rank healthy candidates by lowest valid latency; use a stable tie-break by node ID. Degraded nodes with successful fallback are eligible. Handle missing latency as described above.
5. Apply the best candidate through `Core.Select`, confirm actual selection, then test the production SOCKS5 path. If verification fails, reject production traffic, cool down the candidate and try the next one.
6. Publish `CONNECTED` only after successful verification. Do not automatically switch on subsequent latency changes.

When the active node reaches two consecutive dual-target failures (configurable), enter `FAILOVER`, reject the failed production route, and repeat selection. Failed candidates enter a recovery cooldown (30s initial, exponentially increasing up to 5m). A recovered standby never preempts a healthy active node. If no candidates are usable, enter `NO_AVAILABLE_NODES`, fail closed and keep retrying with bounded backoff; wake early on relevant changes. Ordinary node switching must not restart the entire core. Existing connections may terminate or remain associated with the previous node depending on backend behavior; new connections must use the new selection. Document this behavior.

On daemon restart, restore the desired connectivity state. For auto-connected state, run a new initial selection round (the old connection no longer exists); do not blindly restore a stale node. A manually selected preference need not survive restart for MVP; persist explicit disconnect. Manual selection is validated, becomes sticky upon success and reverts to automatic failover upon failure.

### Selection acceptance examples

| Event | Node A | Node B | Expected active |
|---|---|---|---|
| Initial connect | 24 ms, healthy | 42 ms, healthy | A |
| B becomes faster | 24 ms, healthy | 19 ms, healthy | A |
| A primary fails; fallback works | Degraded | 19 ms, healthy | A |
| A repeatedly fails both checks | Unhealthy | 19 ms, healthy | B |
| A recovers and becomes faster | 18 ms, healthy | 19 ms, healthy | B |
| All nodes fail | Unhealthy | Unhealthy | None; fail closed |

## 8. Daemon state and concurrency

Expose daemon states `STARTING`, `IDLE`, `CONNECTING`, `CONNECTED`, `FAILOVER`, `NO_AVAILABLE_NODES`, `CORE_ERROR`, `STOPPING`. Keep desired connectivity, actual core state and actual node selection distinct. Use a serialized reconciliation/state-machine loop (or equivalent rigorously tested synchronization) for subscription changes, selection, manual commands and core lifecycle. Never hold global locks during network I/O. Use revision tokens to discard obsolete asynchronous results. Maintain a consistent state snapshot and monotonically increasing event sequence. Slow subscribers must not block the daemon; allow bounded queues, disconnect or signal resync on overflow. CLI/TUI reconnect should resnapshot after a lost event stream.

## 9. CLI — `kurctctl`

Implement these commands with context-aware RPC calls, useful exit codes and machine-readable `--json` on read commands. Print human-readable diagnostics by default; never leak credentials. Support shell completion.

```text
kurctctl status [--json]
kurctctl connect
kurctctl disconnect
kurctctl reconnect
kurctctl tui
kurctctl sub add <url> [--name <name>]
kurctctl sub list
kurctctl sub remove <id>
kurctctl sub enable <id>
kurctctl sub disable <id>
kurctctl sub refresh <id> | --all
kurctctl nodes list
kurctctl nodes show <id>
kurctctl nodes add <uri>
kurctctl nodes test <id> | --all
kurctctl nodes select <id>
kurctctl nodes enable <id>
kurctctl nodes disable <id>
kurctctl core status
kurctctl core version
kurctctl core restart
kurctctl logs -f
kurctctl traffic
kurctctl config show
kurctctl config reload
kurctctl version
```

`connect` enables desired connectivity; `disconnect` disables it without stopping the daemon. `reconnect` explicitly initiates fresh selection. Long-running refresh/test operations report progress and errors. If the daemon is unavailable, show how to start it using systemd; the CLI must not silently launch an independent core.

## 10. TUI — mandatory Bubble Tea + Bubbles

Use Bubble Tea's model/update/view architecture. Use the actual component library at https://github.com/charmbracelet/bubbles for UI primitives; it must appear as a direct dependency, and the components below must be genuinely integrated, not merely imported. Use Lip Gloss for spacing, status colors, layout and styling. Use compatible v2 dependencies.

Required Bubbles components:

- `table`: node and subscription tables, keyboard navigation and selection.
- `textinput`: subscription URL/name, node URI and search/filter input.
- `viewport`: scrollable logs, node detail and error/detail panels.
- `spinner`: in-flight refreshes, probes and connection operations.
- `progress`: batch probe/refresh progress, showing real completed/total counters.
- `help` and `key`: context-sensitive key hints and a centralized key map.
- `list`: optional for action menus or lists where a table is not suitable.

Do not reimplement table scrolling, text editing, spinner animation or key handling when a suitable Bubbles component exists. Avoid blocking RPC calls inside `Update` or `View`. Use `tea.Cmd` for RPC, stream consumption and timers, passing typed messages back into `Update`. Handle cancellation when the TUI closes, resize events, terminal restoration, disconnected/reconnecting state, errors and narrow terminal sizes. Do not use mock or randomly generated traffic/health data in the real application. Use ASCII or suitable Unicode indicators with textual labels; status must be understandable without color.

Required views:

1. Dashboard: desired/actual daemon status, core/version, SOCKS5 address, selected node, protocol/transport, latency, primary/fallback status, uptime and live throughput if supported.
2. Nodes: searchable/sortable table with name, source, protocol/transport, health, ping, last check, active marker. Test single/all, select, enable/disable, show details.
3. Subscriptions: URL redacted in display, name, enabled state, node count, last refresh and errors; add, refresh, remove, enable/disable. Confirmation before destructive actions.
4. Logs: real daemon/core event stream in viewport, pause/follow, level/source filter and search. Bounded buffer.
5. Settings/status: current core, SOCKS5 settings, health-check parameters, config path, connection controls; safe config reload. Full interactive config editing is optional.

Keymap: `Tab`/`Shift+Tab` views, arrows or `j/k` navigation, `/` filter, `Enter` select/action, `t` test, `T` test all, `r` refresh, `a` add, `d` remove (confirmation), `?` help, `q` quit TUI only. Text-entry focus must prevent navigation hotkeys from consuming typed text.

## 11. IPC and event API

Use protobuf package `kurcl.v1`. Define complete `.proto` files, commit generated Go bindings or document reproducible generation, and use typed RPC errors. Services may be grouped as follows:

- `DaemonService`: GetStatus/GetSnapshot, Connect, Disconnect, Reconnect.
- `NodeService`: List/Get/Add/Select/Enable/Disable, Test (stream results/progress).
- `SubscriptionService`: List/Add/Remove/Enable/Disable, Refresh (stream progress).
- `CoreService`: Status, Version, Capabilities, Restart.
- `ConfigService`: GetConfig (redacted), Reload.
- `MonitorService`: WatchEvents, WatchTraffic, WatchLogs.

Use `$XDG_RUNTIME_DIR/kurcl/daemon.sock`, a private parent directory (`0700`) and restrictive socket permissions. Fail clearly if a live daemon already owns the socket; do not blindly unlink a live socket. Use a snapshot plus event sequence/cursor with replay or explicit resync on gaps. All clients share the same state. No TCP management listener is required. No credentials in default RPC responses or logs. Support multiple simultaneous clients and clean stream cancellation.

## 12. Configuration and filesystem layout

Use XDG paths (honor environment overrides):

- `$XDG_CONFIG_HOME/kurcl/config.yaml` (default `~/.config/kurcl/config.yaml`).
- `$XDG_DATA_HOME/kurcl/state.db` (default `~/.local/share/kurcl/state.db`).
- `$XDG_STATE_HOME/kurcl/` (default `~/.local/state/kurcl/`) for bounded persistent operational state if needed.
- `$XDG_RUNTIME_DIR/kurcl/daemon.sock`, `core.sock`, generated core configs and temporary files.

Config, DB, WAL files, runtime YAML and other secrets must be user-private. Write config atomically; validate and preserve working runtime on invalid changes. Document how desired-connectivity persistence interacts with `auto_connect`: use `auto_connect` on first initialization, then honor explicitly persisted connect/disconnect state.

Example top-level config (merge with the health-check section in §6):

```yaml
daemon:
  auto_connect: true
core:
  type: mihomo
  binary: /usr/bin/mihomo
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
logging:
  level: info
  format: text
```

Reject non-loopback SOCKS bindings by default unless explicit opt-in and appropriate authentication are implemented. The MVP need not expose LAN access. SOCKS5 TCP CONNECT is mandatory; preserve and verify backend UDP ASSOCIATE support if advertised. Do not introduce an additional data-plane implementation.

## 13. systemd user service and installation

Ship `deployments/systemd/kurcld.service`, an install target/script that installs both executables and the unit, and README instructions for installing the external core. Do not silently download or execute unverified binaries. Support a configurable core executable path. The unit must work without root and supervise the daemon and subprocess within the same cgroup.

Example (adjust ExecStart to the actual documented installation path):

```ini
[Unit]
Description=Kurcl Proxy Daemon

[Service]
Type=simple
ExecStart=%h/.local/bin/kurcld
Restart=on-failure
RestartSec=3s
RuntimeDirectory=kurcl
RuntimeDirectoryMode=0700
UMask=0077
KillMode=control-group
TimeoutStopSec=15s
NoNewPrivileges=true

[Install]
WantedBy=default.target
```

```sh
systemctl --user daemon-reload
systemctl --user enable --now kurcld.service
systemctl --user status kurcld.service
journalctl --user -u kurcld.service -f
```

Document optional `loginctl enable-linger "$USER"` for operation before login and after logout (authorization may depend on local policy). Do not require lingering for ordinary operation. Gracefully handle SIGTERM, terminate/wait for the core, close DB and RPC resources, and avoid orphan processes. The daemon must tolerate absent network at startup and retry independently of systemd. Explicit daemon stop must stop the core too.

## 14. Security and reliability

- Fail closed for application traffic during startup, failover, no available nodes, disconnect and core errors. Never silently route application requests directly.
- Direct traffic for subscription bootstrap and remote proxy transport is separate from application routing.
- TLS verification on by default. Preserve security parameters; flag explicit insecure provider settings rather than silently enabling them.
- No secret values in logs, CLI list output or default RPC objects. Redact credentials, tokens, subscription URLs, private keys, and core log/error text where possible.
- Treat imported content as untrusted. Do not execute commands, scripts, remote includes or arbitrary core configuration supplied by a subscription. Bound response size, parser depth/resources, node count and check concurrency.
- Use private runtime files, no shell interpolation and safe subprocess argument handling.
- Bound event queues, logs, health history and restart rate; do not store every traffic sample forever.
- Handle DNS failure, network loss/recovery, suspend/resume, malformed subscriptions, IPv6, concurrent commands and core crashes without manual intervention.

## 15. Suggested repository structure

```text
cmd/kurcld/
cmd/kurctctl/
api/proto/kurcl/v1/
internal/
  daemon/
  core/
    mihomo/
    fake/           # test implementation of neutral contracts
  supervisor/
  node/
  subscription/
    parser/
  healthcheck/
  selector/
  storage/sqlite/
  config/
  events/
  rpc/
  cli/
  tui/
    views/
    components/
    theme/
pkg/client/
migrations/
deployments/systemd/
configs/
tests/integration/
Makefile
README.md
go.mod
go.sum
```

Adapt the layout to existing conventions if appropriate, but preserve dependency boundaries. Do not introduce PostgreSQL, Redis, message brokers, distributed services or a second local proxy layer.

## 16. Testing and acceptance criteria

Write deterministic unit tests with fake core, fake clock and controllable probe outcomes. Include parser fixtures for VLESS XHTTP, Hysteria2, IPv6, duplicate names, malformed URI/base64/YAML and unknown options. Test database migrations, deduplication, source removal, transactional refresh and persisted disconnect. Test selector scenarios from §7, stale results, simultaneous commands, cooldown, missing ping, primary-only failure, all-nodes-down recovery and core crash. Test RPC cancellation, event gaps and multiple clients. Add TUI update/model tests using fake RPC client and resize/key events; verify actual Bubbles components are used.

Provide integration tests for Mihomo config validation, controller socket permissions, real selector operations, independent node probes, production SOCKS5 verification, fail-closed behavior, core crash recovery and safe subscription reload. Local controllable endpoints should be used for deterministic tests; real remote VLESS XHTTP/Hysteria2 endpoints may be configured via environment variables in optional tests. Never embed credentials or require a paid subscription for the default test suite.

MVP is accepted only when:

- `go build ./cmd/kurcld ./cmd/kurctctl`, `go test ./...`, `go vet ./...` and `go test -race ./...` pass (document any platform-specific limitations).
- Both binaries and a usable systemd user unit are installable.
- Adding two subscriptions merges their nodes; adding the first triggers auto-connect without a manual command.
- The core abstraction is demonstrably replaceable by a fake backend without changing the daemon, selector, health-check scheduler, storage, or UI. Enforce import boundaries in a test or static check.
- Actual Mihomo process runs, exposes a usable SOCKS5 listener and supports tested VLESS XHTTP/Hysteria2 configurations. If remote credentials are unavailable, clearly distinguish unverified remote interoperability from locally passing integration tests.
- Exactly three logical checks work, and a fallback-only success does not cause failover.
- Fastest healthy candidate wins a connection round; a faster standby never preempts a healthy active node; failed nodes are replaced automatically and no auto-failback occurs.
- Application traffic cannot leak directly when no usable node exists.
- CLI and real Bubble Tea/Bubbles TUI can connect simultaneously; closing either does not disconnect the proxy.
- Restarting the daemon restores automatic connectivity or persisted explicit disconnect; stopping the unit terminates the child core.

## 17. Implementation order and deliverables

1. Define domain types, protobuf API, core contracts and test fake. Implement and test the core-neutral selector before wiring Mihomo.
2. Implement Mihomo adapter, generic supervisor, runtime validation and private SOCKS/controller endpoints.
3. Add storage, parsers and transactional subscription manager.
4. Implement health-check scheduling and daemon reconciliation, including fail-closed behavior.
5. Implement gRPC server, shared client and CLI.
6. Implement Bubble Tea/Bubbles TUI against the same RPC client; no direct backend access.
7. Deliver systemd unit, install target, example config, integration tests and README with quick start and troubleshooting.

At each stage run relevant tests. At completion report what is implemented, exact verification commands/results, known limitations and any assumptions. Do not substitute stubs, hardcoded demo values or a design document for working functionality.

## 18. References

- Mihomo: https://github.com/MetaCubeX/mihomo
- Mihomo API: https://wiki.metacubex.one/en/api/
- Mihomo configuration: https://wiki.metacubex.one/en/config/general/
- Bubble Tea: https://github.com/charmbracelet/bubbletea
- **Bubbles (mandatory): https://github.com/charmbracelet/bubbles**
- Bubbles v2 migration guide: https://github.com/charmbracelet/bubbles/blob/main/UPGRADE_GUIDE_V2.md
- Lip Gloss: https://github.com/charmbracelet/lipgloss

Use documentation matching the pinned dependency/core versions. The proposed defaults and probe semantics are implementation requirements, not a claim that every backend API already exposes them directly.
