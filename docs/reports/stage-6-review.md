# Stage 6 Review — Bubble Tea v2 / Bubbles v2 TUI

Date: 2026-12-06
Reviewer: independent Stage 6 review
Scope: `7e43b8a` through the current TUI tree (`962b4d6`, `fee97cc`;
`cf2a19f` and `bad8129` are not TUI changes), plus
`docs/reports/stage-6.md`, `docs/reports/tui-contract.md`, the Charm pins and
the current `cmd/curclctl` wiring.

Method: source review, existing TUI tests, `go vet`, `gofmt`, and targeted
temporary overlay tests kept in `/tmp/opencode` (never committed). No
implementation files were edited. The full repository suite was not re-run
because unrelated packages are still WIP.

## Verdict

**Changes requested — not approved as-is.**

This is a real Bubble Tea/Bubbles TUI, not a mock: the required components are
genuinely used, the views exist, the client boundary is clean, and the
async/cancel/reconnect design is largely sound. However, four P1 defects break
required behavior or security, and the published traffic contract does not
match the current daemon wire semantics. Stage 7 must not claim live throughput
or truthful node health until those are fixed.

## Findings (prioritized)

### P1-1 — Per-check health results overwrite aggregate node health

- Location: `internal/tui/update.go:1510` (`n.Health = r.GetState()`), reached
  for every `TestEvent.result`.
- The daemon's test stream emits three logical checks per node. Ping reports
  `HEALTHY`/`UNKNOWN` based only on latency (`internal/daemon/test.go:97-105`),
  while the connectivity checks carry the aggregate status. The TUI applies
  each result in arrival order, so the last result (ping) becomes the node's
  aggregate health and health reason.
- Evidence: temporary overlay test
  `TestReviewPingResultDoesNotMaskConnectivityFailure` failed:
  `vpn=UNHEALTHY` followed by `ping=HEALTHY` left the node at
  `HEALTH_STATE_HEALTHY`.
- Impact: after `t`/`T`, the Nodes table and Dashboard can show a connectivity
  failure as healthy (or a connectivity-healthy node as `UNKNOWN` when only
  ping failed). This is a truthfulness defect in required views.
- Fix: keep per-check results for detail, but derive `NodeSummary.Health` only
  from the connectivity checks (or compute the same aggregate precedence the
  daemon uses for snapshots). Update `HealthReason` from the same source.

### P1-2 — An in-flight snapshot can revert newer live-event state

- Location: `internal/tui/update.go:701-704` applies snapshot state
  unconditionally; `internal/tui/update.go:1268-1275` advances the event cursor.
  The monotonic-cursor check at `update.go:715-719` prevents a backward cursor,
  but does not prevent stale snapshot *state* from being applied.
- Evidence: temporary overlay test
  `TestReviewSnapshotInFlightCanRevertNewerEventState` failed. A status event
  at sequence 11 (`IDLE`) was overwritten by a snapshot response captured at
  sequence 10 (`CONNECTED`); the cursor stayed at 11, so no gap/resync followed.
- Impact: dashboard, nodes and settings can roll back to older daemon state and
  lose an event-driven update until the next snapshot.
- Fix: for the same `snapshot_id`, if `cursor.sequence < lastEventSeq`, do not
  apply the snapshot's state (or buffer/replay events captured during the
  request). A changed `snapshot_id` should still reset and apply.

### P1-3 — Logs view does not render already-buffered entries when entered

- Location: `internal/tui/update.go:1591-1593` sets `logsDirty` while another
  view is active; `internal/tui/model.go:161` stores it; `switchView`
  (`update.go:166-185`) never rebuilds the log viewport; `logsDirty` is never
  read anywhere.
- Evidence: temporary overlay test
  `TestReviewLogsViewShowsBufferedLogsOnSwitch` failed. After appending a log on
  the Dashboard and switching to Logs, `View().Content` contained an empty log
  viewport.
- Impact: the required Logs view can appear empty after switching if no new log
  arrives. Filter/pause flows can similarly leave stale viewport content.
- Fix: when entering `viewLogs`, call `rebuildLogs()` and follow to bottom when
  `logsFollow` is set; consume or remove `logsDirty`.

### P1-4 — Untrusted daemon strings can inject terminal escape sequences

- Locations: `internal/tui/state.go:62-69` (node names), `state.go:261-265`
  (subscription names), `internal/tui/views.go:312` (dashboard name),
  `views.go:385-402` (log messages/fields), `views.go:443` (detail name), and
  `internal/tui/update.go:1571` (raw log append). No production path strips C0/
  C1 control characters or ANSI/OSC sequences.
- Evidence: temporary overlay test `TestReviewTerminalEscapesPassThrough`
  failed. A node named `evil\x1b]0;pwned\x07node` appeared verbatim in
  `View().Content`.
- Impact: a malicious subscription, node name, log line, health reason or
  daemon error can alter the terminal title, clipboard, cursor or screen.
  Imported content is explicitly untrusted in TASK §14.
- Fix: sanitize all RPC/stream strings before storing or rendering: strip
  ESC/C0/C1 controls, OSC/CSI sequences and invalid UTF-8; allow only newline/
  tab where the field is genuinely multi-line. Apply to names, source IDs,
  errors, warnings, log messages/fields, config warnings and node-detail text.

### P2-1 — Traffic contract assumes cumulative counters; current daemon emits deltas

- The TUI contract and report say `TrafficSample.up_bytes/down_bytes` are
  cumulative (`docs/reports/tui-contract.md:100-103`,
  `docs/reports/stage-6.md:58-62`). The TUI differences them in
  `internal/tui/update.go:1551-1569`.
- The backend-neutral core type says these values are **deltas since the
  previous sample** (`internal/core/types.go:237-239`). The current RPC adapter
  forwards the daemon service directly (`internal/app/rpc_adapters.go:226-229`),
  and the daemon service returns `s.core.WatchTraffic(ctx)` unchanged
  (`internal/daemon/test.go:270-271`).
- Impact: once traffic is wired, the Dashboard will mislabel per-interval
  deltas as cumulative totals and may compute a meaningless rate whenever
  consecutive deltas happen to increase. This violates “real counters only”
  and dashboard truthfulness.
- Fix: normalize in the daemon/app adapter (sum deltas per subscriber into
  monotonic totals, as the earlier monitor scaffold did) or change the TUI
  contract to delta semantics and compute rate from `delta / interval`. Add an
  integration test against the real monitor adapter.
- This is a cross-stage contract finding against the current WIP app/daemon
  tree; re-verify it after those packages settle, before Stage 7 acceptance.

### P2-2 — Snapshot-ID change and `ResyncRequired` are checked after sequence dedupe

- Location: `internal/tui/update.go:1268-1282`. A sequence `<= lastEventSeq`
  returns early at `:1272-1273`, before the `snapshot_id` mismatch check
  (`:1277-1279`) and before `ResyncRequired` (`:1280-1282`).
- Evidence: temporary overlay test
  `TestReviewSnapshotIDChangeWithLowerSequenceTriggersResync` failed. An event
  with `snapshot_id=snap-2`, sequence 5, after `snap-1` sequence 10 was silently
  ignored; connection stayed `CONNECTED` and no resync snapshot was requested.
- Impact: after a daemon restart or sequence rewind where the stream survives,
  the TUI can ignore the new generation indefinitely. The published contract
  says a changed snapshot id or `ResyncRequired` must force resync.
- Fix: evaluate `snapshot_id` mismatch and `ResyncRequired` before sequence
  gap/dedupe; only suppress same-generation duplicate sequences.

### P2-3 — Background health is stale; detail-load failure is shown as “loading”

- Active-node detail is fetched only on snapshot and status/selection events
  (`internal/tui/update.go:746-748`; `handleEvent` at `:1284-1324`). The proto
  `Event` oneof has no health payload (`api/proto/kurcl/v1/common.proto:321-335`),
  and the daemon’s health observations do not publish a health event.
- The node table and dashboard therefore keep the health/ping/last-check values
  from the last snapshot or explicit test. Background health changes are not
  reflected.
- When `GetNode` fails, `handleNodeDetail` only writes the error into the detail
  viewport if it is already open (`update.go:906-912`). The dashboard keeps
  `primary/fallback: loading node detail…` forever (`views.go:350-354`).
- Impact: required health status can be stale or permanently “loading”; this is
  not truthful.
- Fix: add a bounded periodic refresh of the active node/snapshot, or add a
  health event to the RPC contract. Store a per-node detail error and render
  “unavailable: …” instead of “loading”.

### P3-1 — `g`/`G` help hints do not work in viewport views

- `internal/tui/keymap.go:69-70` defines Top/Bottom, and
  `internal/tui/help.go:50` lists them for every view. `viewportKeyMap`
  (`keymap.go:124-134`) has no top/bottom bindings, and Logs/detail/Settings
  pass keys to `viewport.Update`. `g`/`G` therefore do nothing there.
- Fix: handle `g`/`G` explicitly for viewport views (call `GotoTop`/
  `GotoBottom`) or omit them from those views’ help.

### P3-2 — Config/CoreStatus responses are not generation-guarded

- `getConfigCmd`/`getCoreStatusCmd` (`internal/tui/commands.go:163-182`) and
  their handlers (`internal/tui/update.go:996-1059`) have no request generation.
  Repeated `r` or a reload can let an older response overwrite newer config or
  capabilities.
- Fix: add a generation/token and ignore stale responses.

### P3-3 — Log buffer is count-bounded only; detail is clipped after building

- `maxLogEntries = 2000` (`internal/tui/format.go:17`) bounds count, not bytes.
  The core line limit is 256 KiB (`internal/core/mihomo/streams.go:14`), so the
  worst case is large; `appendLog` (`update.go:1583-1587`) does not enforce a
  total byte budget. `renderNodeDetail` builds the full detail string before
  `clipDetail` (`state.go:424-430`).
- Fix: add per-entry and total-byte limits for logs, and truncate detail fields
  while building rather than after.

### P3-4 — Minor recovery gaps

- `handleSnapshot` treats a nil response without error as an error but does not
  schedule a retry (`update.go:690-694`).
- `handleNodeDetail` ignores a nil detail without error (`update.go:913-915`),
  leaving “loading” indefinitely.
- These are unlikely with the current client but should be handled explicitly.

### P3-5 — Test coverage gaps

- The 20-column assertion in `TestResizeNarrowTerminalKeepsFrameBounded` only
  exercises the Dashboard; `TestRenderAllViewsAtCommonSizes` stops at 40
  columns. The code survives extreme sizes (temporary 1x1/2x2/5x3 overlay test
  passed), but all-view narrow coverage is missing.
- No tests cover P1-1, P1-2, P1-3, P1-4, P2-2, or the traffic wire semantics.
- No real PTY session was exercised. That is an accepted limitation per the
  review brief, not itself a defect.

## Spec compliance summary

| Requirement | Result | Notes |
|---|---|---|
| Bubble Tea v2 + Bubbles v2 + Lip Gloss v2 direct deps | PASS | `go.mod` pins the expected v2 modules |
| Real `table` for nodes/subscriptions | PASS | Used for rows, columns, navigation, cursor |
| Real `textinput` for URL/name/URI/search/filter | PASS | All five inputs are genuine models |
| Real `viewport` for logs/detail/config | PASS | Used; error panels are status lines |
| Real `spinner` for in-flight operations | PASS | Started by every operation |
| Real `progress` with real counters | PASS | Uses `Progress.completed/total`, no timer |
| Real `help` + centralized `key` map | PASS | Context-sensitive; minor g/G drift |
| Required views present | PARTIAL | Logs entry bug P1-3; health caveats P1-1/P2-3 |
| Keymap and focused-input isolation | PASS | `qjk t` test; Tab field switching |
| Async RPC, cancellation, no UI-close disconnect | PASS | `tea.Cmd`, op IDs, child RPC context |
| Resize, narrow layout, terminal restoration | PASS | Alt screen; no panics at 1x1–120x40 |
| Stream cursors, gap/resync, unsupported, retry | PARTIAL | P1-2 and P2-2 ordering defects |
| Independent log/traffic/event reconnect | PASS | Separate generations and backoff |
| No duplicate event/log/traffic consumption | PASS | Cursor dedupe and capability fallback |
| Bounded buffers/goroutines | PARTIAL | One Recv per stream; log byte bound missing |
| Modal confirmation for destructive actions | PASS | Remove, disconnect, restart, reload |
| Client boundary (no core/storage/direct backend) | PASS | Import-boundary test |
| Secret redaction in add flows/errors | PARTIAL | URL/config redaction good; control chars not |
| No mock/random production data | PASS | None found |

## Verification performed

```sh
go test ./internal/tui -count=1     # ok, 8.475s
go vet ./internal/tui               # clean
gofmt -l internal/tui               # clean
```

Temporary overlay tests (not committed; `/tmp/opencode`):

- `TestReviewPingResultDoesNotMaskConnectivityFailure` — FAIL (P1-1)
- `TestReviewSnapshotInFlightCanRevertNewerEventState` — FAIL (P1-2)
- `TestReviewLogsViewShowsBufferedLogsOnSwitch` — FAIL (P1-3)
- `TestReviewTerminalEscapesPassThrough` — FAIL (P1-4)
- `TestReviewSnapshotIDChangeWithLowerSequenceTriggersResync` — FAIL (P2-2)
- `TestReviewExtremeResize` — PASS (1x1, 2x2, 5x3, 0x0; no panics)

No implementation edits were made. The full `go test ./...` was not re-run
because unrelated packages remain WIP; this review only needed the TUI package
and targeted repros.

## Notes

- The current tree wires `cmd/curclctl tui` through
  `cmd/curclctl/main.go:42-49`; the Stage 6 report’s “not yet wired” limitation
  is stale.
- `list` is optional and unused; full interactive config editing is optional and
  not implemented. Neither is a defect.
- The missing real-TTY session is acknowledged by the Stage 6 report and is not
  itself a defect under the review brief.
- Recommended gate: fix P1-1..P1-4 and add regression tests; resolve P2-1/P2-2/
  P2-3 before Stage 7 acceptance. P3 items can follow.
