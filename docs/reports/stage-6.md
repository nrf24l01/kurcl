# Stage 6 Report — Bubble Tea v2 / Bubbles v2 TUI

Date: 2026-12-06
Status: **Stage 6 implemented in `internal/tui`**. The Kurcl MVP is **not**
complete; Stage 7 (deployment, integration tests, README) remains.

Resumed after the 2026-12-06 provider interruption without spawning subagents.
`docs/reports/recovery-2026-12-06.md` and the owned diff were read first. Only
`internal/tui`, `docs/reports/stage-6.md`, `docs/reports/tui-contract.md` and the
three direct Charm requirements in `go.mod` were changed; no
`cmd/curclctl`/app/daemon/core/CLI/config/storage edits were made.

## Scope delivered

- `internal/tui` implements the required TUI as a pure RPC client. It uses
  generated `kurcl.v1` protobuf types and the shared `pkg/client.Stream` shape;
  it has no SQLite, daemon, core, supervisor, selector, health-check,
  subscription or Mihomo imports.
- Views: Dashboard, Nodes, Subscriptions, Logs, Settings/status with a
  centralized key map and context-sensitive help.
- Genuinely integrated Bubbles v2 components:
  - `table` for nodes and subscriptions (real Bubbles table navigation,
    selection, row/column updates).
  - `textinput` for node filter, node URI, subscription URL/name and log search.
  - `viewport` for logs, node detail and the settings config panel.
  - `spinner` for in-flight refresh/test/connect/select/restart/reload.
  - `progress` for batch probe/refresh progress using real gRPC
    `Progress.completed/total`, never a timer.
  - `help` and `key` for centered help and a single keymap source.
- `Run(ctx, Client) error` is the CLI integration entry point. The Stage 5
  `client.API` is directly assignable to the TUI `Client`; a compile-time
  assertion and an interface-to-interface test enforce this.
- Early contract: `docs/reports/tui-contract.md` publishes the exact expected
  `Client` methods, stream semantics and lifecycle guarantees for Stage 5.

## Pinned dependencies (TASK §2, §10)

Added with `go get` (no `go mod tidy`; Stage 5 Cobra changes preserved):

```text
charm.land/bubbletea/v2 v2.2.0
charm.land/bubbles/v2 v2.2.2
charm.land/lipgloss/v2 v2.1.1
```

All three are **direct** requirements in `go.mod`; `go 1.26.0` is unchanged.
`go mod verify` passes. `go.sum` was already updated by Stage 5's commit with
the same pins; this stage only promotes them to direct requirements. The Bubbles
optional dependencies (`atotto/clipboard` for textinput, `harmonica` for
progress) are indirect entries.

## Required behavior implemented

### Dashboard
- Desired/actual daemon state, core id/version/lifecycle, SOCKS5 address,
  selected node, protocol/transport, security, latency, primary/fallback/ping
  results from `NodeDetail.checks`, uptime, app version and config path.
- Live traffic: `up_bytes`/`down_bytes` are treated as cumulative counters.
  Throughput is computed only while both counters are monotonic over sample
  timestamps. On a counter reset the counters are still shown and labeled
  `cumulative counters`; no rate is invented. If the core reports traffic
  unsupported, the dashboard says so instead of simulating samples.

### Nodes
- Searchable table (`/`) with source, protocol/transport, health, ping, last
  check and active marker. Server-side search is not required; the TUI filters
  the snapshot client-side.
- Sort cycles: active/name, name, health, latency, last check, with stable node
  ID ties.
- `t` test selected, `T` test all via `TestNodes` stream; `s` select; `e`
  enable/disable; `Enter`/`i` details; `a` add URI.
- Node detail panel uses `viewport` and shows redacted connection metadata,
  warnings (including insecure certificate verification), REALITY identifiers,
  transport details, protocol options and the three check results separately
  from in-progress state. Rendered detail text is bounded to 64 KiB with an
  explicit truncation note.

### Subscriptions
- Table shows name, redacted URL, enabled state, node count, last refresh and
  error.
- `a` adds URL then name (Tab/Enter switches fields); `r` refreshes the selected
  subscription; `R` refreshes all; `e` enables/disables; `d` removes only after
  explicit `y`/Enter confirmation. Destructive prompts are never auto-accepted.

### Logs
- Bounded 2000-entry in-memory buffer; older entries are dropped deterministically.
- Real `WatchLogs` stream with sequence tracking; a sequence gap is surfaced as
  a visible status warning, not hidden.
- `p` pause/follow toggle, `f` follow, `/` search, `l` minimum level cycle,
  `o` source cycle; filtering happens on the local bounded buffer.
- If log streaming is unsupported by the core, the view says so.

### Settings/status
- Daemon desired/actual state, core, SOCKS5, config path, redacted config
  summary (core type/binary, auto-connect, SOCKS listen, refresh mode,
  health-check parameters, logging), core capabilities and connection controls.
- `c` connect, `x` disconnect (confirmation), `R` reconnect, `C` restart core
  (confirmation), `L` reload config (confirmation). Reload failure with
  `applied=false` and warnings is shown without discarding the working config.
  Full interactive config editing is intentionally not implemented (optional).

## Async, cancellation and reconnection

- Every RPC and every stream `Recv` is a `tea.Cmd`; `Update`/`View` never block.
- Operation contexts are children of the TUI RPC context. `Esc` cancels an
  in-flight operation, closes test/refresh streams, increments the operation ID
  and ignores late results. Quitting cancels only the TUI's RPC context and
  sends no `Disconnect`, `Restart` or `Close` to the shared client.
- Event stream handling:
  - Sequence gap, changed `snapshot_id`, `ResyncRequired`, or `full_resync`
    closes the stream, takes a fresh `GetSnapshot`, and resumes from the new
    cursor.
  - Other stream errors show `RPC RECONNECTING` and schedule bounded exponential
    reconnect delays (1s, 2s, 4s, 8s, max 15s).
  - Log/traffic stream errors reconnect independently and are visible on the
    dashboard and in their views.
- Only one snapshot request is in flight; event-driven refreshes coalesce and
  run once after the current response. Snapshot requests carry a generation, so
  a response superseded by a resync is ignored instead of overwriting newer
  state. Snapshot cursor updates are monotonic within one snapshot generation,
  so live events received during a snapshot request do not create a false gap
  loop. When the daemon restarts and `snapshot_id` changes, the event cursor is
  trusted even when lower, log/traffic streams are recreated from fresh
  cursors, and stale traffic samples/rates are dropped.
- A failed manual snapshot while the event stream is still live shows the error
  but keeps the UI `CONNECTED`; it does not schedule a reconnect loop that would
  be suppressed by the live stream.
- If a log/traffic stream returns `codes.Unimplemented`, the capability is
  marked unsupported, the stream is closed, and reconnect is stopped. This is
  visible instead of retrying forever or simulating data.
- Probe `Unimplemented` results mark probe capability unsupported and surface
  the reason.
- Completed health results update the cached node detail checks and the active
  node dashboard; in-progress results are ignored for completed health.

## Layout, focus and terminal restoration

- Every `tea.WindowSizeMsg` recalculates component widths/heights, table
  columns, log viewport height and help width. Narrow widths (tested at 120, 80,
  60, 40 and 20) reduce columns and keep every rendered line within the terminal
  width.
- `View()` returns `tea.View` with `AltScreen=true` and `WindowTitle="Kurcl"`;
  Bubble Tea restores the terminal on exit.
- While any `textinput` is focused, printable keys (including `q`, `j`, `k`,
  `t`, `d`) go to the input; only Esc/Enter/Tab have explicit input behavior.
  This is covered by tests typing `qjk t` into a focused filter.
- Central key map (`keymap.go`) feeds navigation, table and viewport key maps so
  action letters (`d`, `f`, `p`) are not stolen by component defaults.

## Testing

New tests in `internal/tui` (60 passing):

- Snapshot populates dashboard/nodes/subs and starts all supported streams.
- Unsupported traffic/log streams are not started and are visibly reported.
- Resize/narrow-terminal bounds at 20/40/60/80/120 columns; all views render.
- Tab/Shift+Tab view switching; centralized help toggle.
- `q` cancels only the TUI context, returns `tea.Quit`, and issues no
  `Disconnect`.
- Text focus consumes navigation/quit keys; Enter commits node filter; filter
  hides non-matching rows; sort cycles and latency ordering.
- Async select/enable/disable/add node/add subscription/remove confirmation/
  refresh/enable-disable subscription/connect/disconnect/reconnect/restart/
  reload flows call the fake RPC client with the expected typed requests.
- Refresh and test streams render real `completed/total` counters and finish on
  `done=true`; test results update node health/latency.
- Event gap and changed snapshot id trigger resnapshot; event/log/traffic stream
  errors schedule visible reconnects; stale generation messages are dropped;
  stale snapshot generations are ignored.
- Unimplemented log/traffic streams are marked unsupported without reconnect;
  an unimplemented test stream marks probe capability unsupported; a failed
  manual snapshot with a live event stream stays connected.
- In-flight operation cancellation closes probe streams and ignores late
  results; log buffer bound; pause/follow/level/search; cumulative-counter rate
  and reset behavior; config load/reload confirmation and failure warnings.
- Completed health results update cached detail checks; in-progress results do
  not overwrite completed health; a disconnected status clears active markers.
- A new snapshot generation resets the event cursor and recreates log/traffic
  streams after a daemon restart.
- Failed subscription add keeps the entered URL and refocuses the URL field;
  Shift+Tab returns from the name field to the URL field; an unimplemented test
  stream marks probes unsupported; oversized node detail is truncated; a new
  snapshot generation resets stream cursors. These were added with observed RED
  runs before the implementation change (TDD evidence).
- Bubbles component type assertions plus real table cursor movement prove the
  components are integrated, not merely imported.
- Import-boundary test: no TUI production file imports daemon, storage, core,
  selector, health-check, supervisor, subscription or `internal/rpc`.
- `TestClientAPISatisfiesTUIClient` and a compile-time `var _ Client =
  (*client.Client)(nil)` prove Stage 5 integration.
- `Run` rejects a nil client, returns immediately on an already-canceled
  context, and does not disconnect.

## Verification commands and results

Run with `TMPDIR=/home/Technik12345/.cache/kurcl-tui-tmp` because `/tmp` was
temporarily out of quota during this session.

```sh
go get charm.land/bubbletea/v2@v2.2.0 charm.land/bubbles/v2@v2.2.2 charm.land/lipgloss/v2@v2.1.1
go get charm.land/bubbles/v2/progress@v2.2.2 charm.land/bubbles/v2/textinput@v2.2.2
go mod verify                    # all modules verified
gofmt -l internal/tui            # no output
go vet ./internal/tui            # pass
go test ./internal/tui -count=1  # ok (60 tests)
go test -race ./internal/tui -count=1
                                 # ok
go build ./internal/tui ./pkg/client ./internal/cli
                                 # ok
go test ./pkg/client ./internal/cli -count=1
                                 # ok (Stage 5 packages still green)
```

`go build ./...` is still blocked by concurrently owned WIP, not by Stage 6.
Observed during final verification: `internal/daemon` (`s.coreLifecycleLoop`
and `s.subscriptionLoop` undefined) and `internal/app` (`undefined:
debugDumpGoroutines`); earlier in the same session `internal/daemon`,
`internal/storage/sqlite` and `internal/cli` also had transient leaf errors while
other workers edited them. `internal/tui`, `pkg/client` and `internal/cli` build
and test independently. No Stage 6 file contributes to those failures. This
matches the recovery checkpoint
`docs/reports/recovery-2026-12-06.md`, which was read before resuming and whose
B1–B4 ownership was respected: no app/daemon/core/CLI/config/storage edits were
made by this stage.

## Known limitations / unverified

- No real terminal session was exercised end-to-end; tests drive the model
  directly with `tea.KeyPressMsg`/`tea.WindowSizeMsg` and assert `tea.View`
  content/alt-screen fields. Bubble Tea v2's runtime, TTY/OSC behavior and
  actual cursor rendering are not integration-tested here.
- The TUI is not yet wired into `cmd/curclctl`; `cmd/curclctl` is Stage 5
  ownership and already exposes `cli.Options.TUI`. Stage 5/7 must add:

  ```go
  TUI: func(ctx context.Context, api client.API) error {
      return tui.Run(ctx, api)
  },
  ```

  `cmd/curclctl` is intentionally not edited by this stage.
- `list` component was not used: all menus/lists are tables or modal prompts.
  TASK marks `list` optional.
- Live traffic has no dedicated daemon scaffold yet; the TUI shows
  unsupported/no samples honestly and computes rates only from cumulative
  counters.
- Log search/filtering is client-side over the bounded buffer, not server-side.
- Full manual node import and subscription add will only work once the daemon
  side returns real data for those RPCs (Stage 4/5 integration).
- No real remote protocol or Mihomo runtime claims are made by this stage.
