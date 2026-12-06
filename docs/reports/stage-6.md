# Stage 6 Report — Bubble Tea v2 / Bubbles v2 TUI

Date: 2026-12-06
Status: **Stage 6 implemented in `internal/tui`**. The Kurcl MVP is **not**
complete; Stage 7 (deployment, integration tests, README) remains.

Naming note: the client command/binary is `kurctctl`; the daemon remains
`kurcld`. Earlier evidence and commit messages in this report refer to the
pre-rename `curclctl` and are kept as historical evidence.

Resumed after the 2026-12-06 provider interruption without spawning subagents.
`docs/reports/recovery-2026-12-06.md` and the owned diff were read first. Only
`internal/tui`, `docs/reports/stage-6.md`, `docs/reports/tui-contract.md` and the
three direct Charm requirements in `go.mod` were changed; no
`cmd/curclctl` (now `cmd/kurctctl`)/app/daemon/core/CLI/config/storage edits were
made.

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
- Live traffic: `up_bytes`/`down_bytes` are deltas since the previous sample,
  matching `internal/core.TrafficSample`. The TUI sums them into monotonic
  totals and computes throughput from the real sample interval; it never
  differences the fields twice. If the core reports traffic unsupported, the
  dashboard says so instead of simulating samples.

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

New tests in `internal/tui` (87 passing):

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
- Event gap, changed snapshot id and `ResyncRequired` trigger resnapshot;
  snapshot-id/resync checks precede sequence dedupe so a restarted daemon with
  lower sequence numbers is honored. Event/log/traffic stream errors schedule
  visible reconnects; stale generation messages are dropped; an in-flight
  snapshot older than live state is ignored instead of rolling the UI back.
- Unimplemented log/traffic streams are marked unsupported without reconnect;
  an unimplemented test stream marks probe capability unsupported; a failed
  manual snapshot with a live event stream stays connected.
- In-flight operation cancellation closes probe streams and ignores late
  results; log buffer bound; pause/follow/level/search; delta-sample traffic
  totals/rates; config load/reload confirmation and failure warnings.
- Completed health results update cached detail checks; ping results update
  latency only and never mask aggregate connectivity health; the real daemon
  aggregate `vpn=DEGRADED, fallback=DEGRADED` sequence (both orders, with ping
  before/after) yields DEGRADED; idealized per-check `vpn=UNHEALTHY,
  fallback=HEALTHY` and partial connectivity states also yield DEGRADED;
  in-progress results do not overwrite completed health; a disconnected status
  clears active markers.
- A new snapshot generation resets the event cursor and recreates log/traffic
  streams after a daemon restart.
- Entering Logs renders entries buffered while another view was active.
- Untrusted strings cannot inject terminal escapes in any view; trusted Lip
  Gloss ANSI remains after sanitization; encoded credentials in submitted
  URLs/URIs are preserved.
- Background detail-load failures render `unavailable`, and a 15-second
  bounded refresh requests a snapshot plus active-node detail.
- A log cursor rejected as outside the replay window resets to 0, shows a
  bounded `source=tui` WARN gap marker, resubscribes once to the real stream and
  dedupes replay with a bounded generation-scoped seen set; replayed sequences
  advance `lastLogSeq` without being appended, new entries are accepted, a new
  snapshot generation clears the set, and sequence-0 markers never collide.
  Event cursor, pause/follow and buffer bounds are preserved. Persistent resync
  at cursor 0 stops after three bounded attempts instead of retrying forever.
- Failed subscription add keeps the entered URL and refocuses the URL field;
  Shift+Tab returns from the name field to the URL field; an unimplemented test
  stream marks probes unsupported; oversized node detail is truncated; a new
  snapshot generation resets stream cursors. Review regressions P1-1..P1-4,
  P2-1..P2-3 also have observed RED runs before the fixes (TDD evidence).
- Bubbles component type assertions plus real table cursor movement prove the
  components are integrated, not merely imported.
- Import-boundary test: no TUI production file imports daemon, storage, core,
  selector, health-check, supervisor, subscription or `internal/rpc`.
- `TestClientAPISatisfiesTUIClient` and a compile-time `var _ Client =
  (*client.Client)(nil)` prove Stage 5 integration.
- `Run` rejects a nil client, returns immediately on an already-canceled
  context, and does not disconnect.

## Review remediation (2026-12-06 review)

All P1 and P2 findings from `docs/reports/stage-6-review.md` are fixed in
`internal/tui` with regression tests that were observed failing first.

| ID | Fix | Regression test |
|---|---|---|
| P1-1 | Aggregate health is derived only from `vpn_connect`/`fallback_connect`; `DEGRADED` is accepted as a real aggregate state and outranks `UNHEALTHY`, so real daemon `vpn=DEGRADED, fallback=DEGRADED` sequences and fallback-first ordering stay DEGRADED. Ping updates latency only. | `TestReviewPingResultDoesNotMaskConnectivityFailure`, `TestReviewRealAggregateDegradedConnectivity`, `TestReviewRealTestStreamAggregateDegraded`, `TestReviewPingOnlyNeverChangesAggregateHealth` |
| P1-2 | A same-generation snapshot older than `lastEventSeq` is ignored (state and cursor are not rolled back); changed `snapshot_id` still applies. | `TestReviewSnapshotInFlightDoesNotRevertNewerEventState` |
| P1-3 | Entering Logs rebuilds the viewport from the bounded buffer and follows to bottom when enabled. | `TestReviewLogsViewShowsBufferedLogsOnSwitch` |
| P1-4 | C0/C1 controls, ESC/CSI/OSC introducers, DEL, invalid UTF-8 and bidi/zero-width overrides are stripped from all untrusted strings before trusted Lip Gloss styling. Newline/tab are preserved only for log/detail/config. Focused inputs display safely while submitted URLs/URIs keep encoded credentials. | `TestReviewTerminalEscapesAreSanitized`, `TestReviewRPCErrorAndConfigAreSanitized`, `TestReviewTextInputSanitizesControlCharacters`, `TestReviewTextInputSubmissionPreservesEncodedCredentials`, `TestReviewSubscriptionURLNotEchoedInStatusOrLogs` |
| P2-1 | Traffic bytes are treated as deltas per `internal/core.TrafficSample`; the TUI accumulates totals and computes rate from the real interval. Contract/report updated. | `TestReviewTrafficDeltaSemantics`, `TestTrafficRateUsesDeltaSamples` |
| P2-2 | `snapshot_id` mismatch and `ResyncRequired` are checked before sequence dedupe. | `TestReviewSnapshotIDChangeWithLowerSequenceTriggersResync`, `TestReviewResyncRequiredWithLowerSequenceTriggersResync` |
| P2-3 | Failed/nil detail loads are recorded and rendered as `unavailable`; a bounded 15-second tick refreshes the snapshot and active-node detail. | `TestReviewDetailErrorIsVisibleNotLoading`, `TestReviewPeriodicRefreshRequestsSnapshot` |
| M-1 (final audit) | Log resync beyond the replay window resets the log cursor to 0, marks the gap visibly, resubscribes once to the real stream, dedupes replay and stops persistent retries after three attempts. Event cursor/pause/follow/bounds untouched. | `TestReviewLogResyncResetsCursorAndResubscribes`, `TestReviewLogResyncDoesNotLoopOnReplayDuplicates`, `TestReviewLogResyncStopsOnCancel`, `TestReviewIsLogResyncErrorTyped`, `TestReviewPersistentLogResyncStopsRetrying` |
| M-1b (final audit closure) | Replay after the cursor reset is deduped against a bounded generation-scoped seen set (`maxLogEntries + 64`, FIFO-pruned): buffered sequences are not re-appended, `lastLogSeq` still advances to consume the backlog, new entries are accepted, a new `snapshot_id` clears the set, and sequence-0 gap markers never collide. | `TestFinalAuditLogResyncReplayNotDuplicated`, `TestFinalAuditLogSeenResetsOnNewGeneration`, `TestFinalAuditLogSeenBounded`, `TestFinalAuditLogGapMarkersSeqZeroDoNotCollide`, `TestFinalAuditLogRecoveryPreservesStateAndResetsOnSnapshot` |

### Stage 7 follow-up (notified)

- Keep `TrafficSample.up_bytes/down_bytes` as **deltas** end-to-end. Do not
  convert the daemon/app adapter to cumulative values and do not difference
  them again in the TUI. Add an integration test against the real monitor
  adapter once live traffic is wired.
- Background health freshness now depends on the 15-second snapshot refresh
  (the proto `Event` oneof has no health payload). If a health event is added
  later, the TUI can consume it in addition to the bounded refresh.
- The TUI is already wired in `cmd/kurctctl`; a real PTY smoke test remains a
  Stage 7/acceptance item and is not part of this stage's scoped test suite.

## Verification commands and results

Run with `TMPDIR=/home/Technik12345/.cache/kurcl-tui-tmp` because `/tmp` was
temporarily out of quota during this session.

```sh
go get charm.land/bubbletea/v2@v2.2.0 charm.land/bubbles/v2@v2.2.2 charm.land/lipgloss/v2@v2.1.1
go get charm.land/bubbles/v2/progress@v2.2.2 charm.land/bubbles/v2/textinput@v2.2.2
go mod verify                    # all modules verified
gofmt -l internal/tui            # no output
go vet ./internal/tui            # pass
go test ./internal/tui -count=1  # ok (87 tests)
go test -race ./internal/tui -count=1
                                 # ok
go build ./internal/tui ./pkg/client ./internal/cli ./cmd/kurctctl
                                 # ok (run as cmd/curclctl before the rename)
go test ./pkg/client ./internal/cli -count=1
                                 # ok (Stage 5 packages still green)
go build ./...
                                 # ok at final verification
```

At the final verification pass the whole module built successfully:
`go build ./...` returned 0. Earlier in the same session the build was
transiently blocked by concurrently owned WIP in `internal/daemon`,
`internal/app`, `internal/storage/sqlite` and `internal/cli`; those were fixed by
their owners, not by Stage 6. This matches the recovery checkpoint
`docs/reports/recovery-2026-12-06.md`, which was read before resuming and whose
ownership was respected: no app/daemon/core/CLI/config/storage edits were made
by this stage. The full repository test suite was not run here (scoped Stage 6
verification only).

## Known limitations / unverified

- No real terminal session was exercised end-to-end; tests drive the model
  directly with `tea.KeyPressMsg`/`tea.WindowSizeMsg` and assert `tea.View`
  content/alt-screen fields. Bubble Tea v2's runtime, TTY/OSC behavior and
  actual cursor rendering are not integration-tested here.
- The TUI is wired through `cmd/kurctctl` (`newTUICallback` calls
  `tui.Run(ctx, api)`). That file is Stage 5 ownership and was not edited by
  this stage. No real PTY session was run; the model/update/view tests use the
  controlled fake RPC client and do not touch the user's terminal.
- `list` component was not used: all menus/lists are tables or modal prompts.
  TASK marks `list` optional.
- Live traffic depends on the daemon adapter emitting deltas per the published
  contract; no end-to-end monitor-adapter test exists yet (Stage 7 follow-up).
- Log search/filtering is client-side over the bounded buffer, not server-side.
- Full manual node import and subscription add will only work once the daemon
  side returns real data for those RPCs (Stage 4/5 integration).
- No real remote protocol or Mihomo runtime claims are made by this stage.
