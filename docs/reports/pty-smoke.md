# Real-PTY Paired CLI + TUI Smoke — Idle Actual Daemon

Date: 2026-12-06
Worker: independent PTY smoke (no subagents, no product-code edits, no commits)
HEAD: `ca83c070e87ef4fc134d11252483d94db5153ce5`
Verdict: **PASS — 65/65 checks** for the requested real-binary, real-PTY,
idle-daemon smoke. This is not an MVP acceptance sign-off and it makes no
real-traffic claim.

> This worker did not run the full `go build/test/vet/race` gates; those are
> being run independently at the current HEAD. This report covers only the
> actual `kurcld` + `kurctctl` CLI/TUI PTY smoke. No product code, test, ledger
> or existing report was edited. Only this report file was added. Nothing was
> committed or staged.

---

## 1. What was exercised

- Built the actual `kurcld` and `kurctctl` binaries from HEAD `ca83c07` into a
  private short path under `/tmp/opencode`.
- Launched the actual `kurcld` binary directly (no systemd, no fake RPC
  server) with an isolated private HOME/XDG config/data/state/runtime.
- Ran the actual `kurctctl tui` in a real PTY (`xterm-256color`, 24x100),
  reached a real gRPC `RPC CONNECTED` dashboard, and compared the rendered
  values against the daemon's real `status --json` snapshot.
- Ran `kurctctl status --json` and `kurctctl nodes list --json` concurrently
  against the same Unix socket while the TUI was open (shared multi-client).
- Sent `Tab`, resized the PTY to 30x120, then sent `q`.
- Verified TUI exit 0, alt-screen/cursor/termios restoration, and no traceback.
- Re-ran `status --json` after TUI quit: same daemon PID, same desired
  connectivity, same state, no core started.
- Sent SIGTERM to the exact daemon PID; verified bounded exit, socket removal,
  no children, no TUI process, no core socket, and clean logs.

**Idle scope:** `auto_connect: false`, zero subscriptions, zero nodes, desired
connectivity `DISCONNECTED`. The core binary was configured and verified but
**never started**, so there was no SOCKS5 listener, no proxy traffic and no core
lifecycle counters to compare. The TUI-quit check proves the TUI did not mutate
desired connectivity or the daemon lifecycle; it does **not** prove a live
connected proxy survives TUI quit. No real traffic was attempted.

---

## 2. Exact environment and paths

All paths below are private test paths, mode `0700` for directories and `0600`
for files.

```sh
BASE=/tmp/opencode/fsmoke.ca83c07
HOME=$BASE/home
XDG_CONFIG_HOME=$BASE/xdg/config
XDG_DATA_HOME=$BASE/xdg/data
XDG_STATE_HOME=$BASE/xdg/state
XDG_RUNTIME_DIR=$BASE/run
CONFIG=$BASE/xdg/config/kurcl/config.yaml
SOCK=$BASE/run/kurcl/daemon.sock
LOGS=$BASE/logs/final
```

- Config file: `$CONFIG` (`0600`). Test-only values:
  - `daemon.auto_connect: false`
  - `core.type: mihomo`
  - `core.binary: /tmp/opencode/kurcl-stage2/mihomo`
  - `core.max_nodes: 8`
  - `socks5: 127.0.0.1:18080`
  - health targets: `https://127.0.0.1:9/generate_204` (unused; no nodes)
  - no subscription URLs, no credentials, no provider endpoints.
- Daemon socket: `$SOCK` (`0600`, parent `$BASE/run/kurcl` `0700`).
- No user XDG directory, systemd unit, system service or user service was
  touched. The daemon was started as a direct child process.
- Build cache/temp were private (`$BASE/gocache`, `$BASE/gotmp`); the Go module
  cache was read-only (`GOFLAGS=-mod=readonly`).

---

## 3. Binaries and core verification

Build commands (both exit `0`):

```sh
cd /home/Technik12345/vscodeprojects/kurcl
GOCACHE=$BASE/gocache GOTMPDIR=$BASE/gotmp GOFLAGS=-mod=readonly \
  go build -trimpath -o $BASE/bin/kurcld ./cmd/kurcld
GOCACHE=$BASE/gocache GOTMPDIR=$BASE/gotmp GOFLAGS=-mod=readonly \
  go build -trimpath -o $BASE/bin/kurctctl ./cmd/kurctctl
```

| Artifact | SHA-256 |
|---|---|
| `$BASE/bin/kurcld` | `867b2b36f4a107f815672a3d8ac0bcdf65db2deafaba52aab1889f4e57184acc` |
| `$BASE/bin/kurctctl` | `9d6b42137f33aa5e584bfdaf7d4feb3d63379c7a71b4f6f94386eed579c3f471` |
| Mihomo binary `/tmp/opencode/kurcl-stage2/mihomo` | `0a68807c7c93963bb66d07717fe0f3ac3945b422b525f8a1e19438d278d7ae11` |
| Mihomo archive `/tmp/opencode/kurcl-stage2/mihomo.gz` | `223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc` |

- Go: `go version go1.27.4-X:nodwarf5 linux/amd64`.
- `mihomo -v`: `Mihomo Meta v1.19.34 linux amd64 with go1.26.11 ...`
- Archive SHA-256 matches the known pin `223fab...9ccc`.
- The core binary was verified but **not launched** in this idle smoke.

---

## 4. Exact commands and PIDs

Daemon launch (actual binary, direct child, isolated env):

```sh
$BASE/bin/kurcld \
  --config $BASE/xdg/config/kurcl/config.yaml \
  --socket $BASE/run/kurcl/daemon.sock
```

Daemon PID: **954488** (session leader, `start_new_session=True`).
Daemon socket appeared and was mode `0600`.

Concurrent CLI clients while the TUI was open, same Unix socket:

```sh
$BASE/bin/kurctctl --socket $BASE/run/kurcl/daemon.sock status --json
$BASE/bin/kurctctl --socket $BASE/run/kurcl/daemon.sock nodes list --json
```

Both exited `0`. A third `status --json` was run after `Tab` while the TUI was
still open; exit `0`.

TUI command, run in a real PTY by the Python stdlib harness:

```sh
TERM=xterm-256color \
$BASE/bin/kurctctl --socket $BASE/run/kurcl/daemon.sock tui
```

TUI PID: **954537**; PTY 24x100 initially, resized to 30x120; `q` exit `0`.

Harness invocation:

```sh
python3 $BASE/pty-smoke.py
```

Harness exit: `0`; transcript result `PASS`; 65 checks, 0 failures.

Bounded shutdown:

```sh
kill -TERM 954488
```

Daemon exit: `0` (clean SIGTERM handling, not signal-killed).

---

## 5. Results

### 5.1 Initial daemon snapshot (actual RPC)

`status --json` and `nodes list --json` returned:

```text
state:        DAEMON_STATE_IDLE
desired:      DESIRED_CONNECTIVITY_DISCONNECTED
core:         mihomo, version "", CORE_LIFECYCLE_STATE_STOPPED
selection:    null
socks5:       127.0.0.1:18080
nodes:        []
subscriptions: []
config path:  $BASE/xdg/config/kurcl/config.yaml
app version:  dev
```

- Socket exists, mode `0600`; daemon process alive.
- No daemon children.
- No core socket (`$BASE/run/kurcl/core/core.sock` absent).
- No listener on TCP port 18080 (`ss -ltn`).

### 5.2 Real PTY TUI vs real daemon snapshot

The PTY reached:

```text
Kurcl RPC CONNECTED  IDLE
 [Dashboard]  Nodes  Subscriptions  Logs  Settings
Daemon
state: IDLE   desired: DISCONNECTED   uptime: 0m 00s
core: mihomo — (STOPPED)
socks5: 127.0.0.1:18080
app version: dev

Active node
selected: none
...
rpc connected  •  IDLE
```

The harness asserted the TUI displayed the same values returned by the
concurrent CLI snapshot: state `IDLE`, desired `DISCONNECTED`, core `mihomo`
`STOPPED`, SOCKS5 `127.0.0.1:18080`, selection `none`. No mock/hardcoded node or
traffic values were rendered.

### 5.3 Shared multi-client

While the TUI was connected, two independent `kurctctl` processes (status and
nodes list) completed successfully against the same socket, and a third status
call succeeded after the TUI switched views. The daemon PID stayed **954488**
throughout; no daemon child processes appeared.

### 5.4 Tab, resize, quit, terminal restoration

- `Tab` switched to `[Nodes]`; the real empty node list rendered
  `No nodes match the current filter...`.
- PTY resize to 30x120 succeeded; TUI and daemon stayed alive; no traceback.
- `q` exited `0`.
- PTY bytes contain alt-screen enter and exit (`\x1b[?1049h` / `\x1b[?1049l`)
  and cursor show (`\x1b[?25h`).
- Termios after exit matches before: `lflag=35387`, `ECHO=true`,
  `ICANON=true`, same `ECHO|ICANON|ISIG|IEXTEN` flags.
- No `panic:`, `goroutine ...`, or Python traceback in PTY bytes.

### 5.5 After TUI quit

- Daemon PID still **954488**, alive.
- `status --json` and `nodes list --json` exit `0`.
- Desired connectivity unchanged: `DISCONNECTED`.
- Daemon state unchanged: `IDLE`.
- Core unchanged: `STOPPED`; selection `null`.
- No daemon children; TUI PID 954537 gone.
- No SOCKS5 listener on 18080.
- Socket still present.

### 5.6 Bounded SIGTERM and cleanup

- Daemon exit code `0` within the 15 s bound.
- `daemon.sock` removed.
- No daemon children before or after stop; `ps --ppid 954488` empty.
- TUI not alive; no core socket; no core process.
- Daemon log ends with `rpc server stopped` and `kurcl daemon stopped`.
- No `level=ERROR`, panic or traceback in daemon logs.
- `run/kurcl/` after shutdown contains only `daemon.sock.lock` (0-byte lock
  file); the socket itself is gone.
- Cleanup used only the exact PIDs and private paths owned by this run. No
  broad process kill was used.

---

## 6. Check summary

65 checks, 0 failures. Groups:

| Group | Result |
|---|---|
| HEAD, binaries, hashes, core pin | PASS |
| Private dirs `0700`, config/socket `0600` | PASS |
| Daemon startup, socket, initial status | PASS |
| No core process/children/core socket, no 18080 listener | PASS |
| Real PTY TUI reached `RPC CONNECTED` dashboard | PASS |
| TUI values match concurrent `status --json` | PASS |
| Concurrent `status` + `nodes list` on same socket | PASS |
| Tab to Nodes, resize 30x120, no traceback | PASS |
| `q` exit 0, alt-screen/cursor/termios restoration | PASS |
| Same daemon PID, desired/state unchanged after TUI | PASS |
| SIGTERM exit 0, socket removed, no children/orphans | PASS |
| Clean logs, no real traffic | PASS |

---

## 7. Observed diagnostics and limitations

- **Idle scope limitation:** no core, no proxy listener and no real traffic.
  The “TUI quit does not disconnect the proxy” property is verified only as
  “TUI quit does not mutate desired connectivity, daemon state or daemon PID.”
  A live connected proxy surviving TUI quit was not exercised in this idle run.
- The TUI emitted a transient `RPC RECONNECTING` / `event stream: canceled`
  frame during shutdown after `q`. The process still exited `0`, restored the
  terminal and left the daemon untouched. This is shutdown stream cancellation,
  not a daemon state change.
- With the core intentionally stopped, the TUI dashboard reports
  `traffic: reconnecting — MonitorService.WatchTraffic: FailedPrecondition:
  mihomo.WatchTraffic: not_ready: core is not ready`. The daemon logs the same
  as `level=WARN`. This is expected idle behavior, not a failure.
- No core start/stop lifecycle occurred, so there are no core shutdown counters
  to compare; the core state remained `STOPPED` throughout.
- No systemd unit was installed or invoked. No user XDG config/data/state or
  service was touched.
- `ss -ltn` showed unrelated pre-existing user listeners; none was on port
  18080, which is the port this test configured.

---

## 8. Evidence paths

All evidence is private under `$BASE`:

```text
/tmp/opencode/fsmoke.ca83c07/pty-smoke.py
/tmp/opencode/fsmoke.ca83c07/harness.stdout
/tmp/opencode/fsmoke.ca83c07/harness.stderr
/tmp/opencode/fsmoke.ca83c07/logs/final/transcript.json
/tmp/opencode/fsmoke.ca83c07/logs/final/status-initial.json
/tmp/opencode/fsmoke.ca83c07/logs/final/status-concurrent.json
/tmp/opencode/fsmoke.ca83c07/logs/final/status-after-tab.json
/tmp/opencode/fsmoke.ca83c07/logs/final/status-after-tui.json
/tmp/opencode/fsmoke.ca83c07/logs/final/nodes-initial.json
/tmp/opencode/fsmoke.ca83c07/logs/final/nodes-concurrent.json
/tmp/opencode/fsmoke.ca83c07/logs/final/nodes-after-tui.json
/tmp/opencode/fsmoke.ca83c07/logs/final/tui.raw
/tmp/opencode/fsmoke.ca83c07/logs/final/tui.stripped.txt
/tmp/opencode/fsmoke.ca83c07/logs/final/tui-before-tab.raw
/tmp/opencode/fsmoke.ca83c07/logs/final/tui-before-tab.stripped.txt
/tmp/opencode/fsmoke.ca83c07/logs/final/tui-after-tab.stripped.txt
/tmp/opencode/fsmoke.ca83c07/logs/final/tui-after-resize.stripped.txt
/tmp/opencode/fsmoke.ca83c07/logs/final/daemon.stdout
/tmp/opencode/fsmoke.ca83c07/logs/final/daemon.stderr
```

`transcript.json` contains the exact commands, environment, PIDs, hashes,
check results, status snapshots, shutdown results and the full check list.
