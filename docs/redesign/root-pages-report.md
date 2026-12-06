# Root + Overview/Nodes implementation report

Date: 2026-12-06
Owner: root/pages worker (`internal/tui` root, `pages/overview`,
`pages/nodes`, `viewmodel`, `fixtures`, `cmd/fixture`).
Status: **root presentation replaced; Overview and Nodes working; all five
pages wired through their published constructors.**

## 1. What replaced the old presentation

The old flat presentation was deleted, not wrapped:

```text
removed: internal/tui/{model,update,views,state,config,format,help,keymap,styles}.go
removed tests: model_test.go, review_regression_test.go, final_audit_test.go,
               render_test.go, fake_test.go, boundary_test.go (old form)
kept and reused: client.go (now an alias of pages.Client), run.go (public
                 Run(ctx, Client)), sanitize.go (shared sanitizer)
```

New root layout (focused files, not one god model):

```text
internal/tui/app.go        root tea.Model: shell, navigation, focus, modal stack,
                           action dispatch, pending ops, View composition
internal/tui/session.go    snapshot apply, stream lifecycle, resync, ring buffers
internal/tui/commands.go   typed tea.Cmd RPC wrappers (no I/O in Update/View)
internal/tui/messages.go   typed async message envelopes
internal/tui/options.go    theme/profile detection
internal/tui/render_once.go headless one-frame driver (fixture/golden only)
internal/tui/support.go    help modal, transitional placeholder page
internal/tui/format/       pure label/unit/status formatting shared by pages
internal/tui/viewmodel/    immutable Snapshot + Project
internal/tui/pages/        frozen contract + overview, nodes, confirmdialog
```

## 2. Ownership and contracts honored

- One `tea.Program`, one authoritative `viewmodel.Snapshot`. Root owns stream
  lifecycle, navigation, focus restoration, modal stack, pending operations and
  theme/keymap construction.
- Pages own widgets, cursor, scroll, filter/sort drafts and form drafts.
- Root imports pages only through their published constructor packages
  (`overview`, `nodes`, `subscriptions`, `logs`, `settings`, `confirmdialog`).
  A boundary test enforces this and forbids fixture imports outside
  `internal/tui/cmd/fixture`.
- `tui.Run(ctx, Client) error` is unchanged; `cmd/kurctctl` is untouched.

## 3. Key routing

Order per keypress: `Ctrl+C` → open modal → page text focus → `1`–`5` page
switch → `?` help → `q` quit → page `Update`.

- `Tab`/`Shift+Tab` never switch pages; Overview and Nodes cycle their own
  focusables.
- Typing `q`, `c`, `R`, `1` in a text input cannot quit, connect, reconnect or
  switch pages (tested at root and in Nodes).
- `Enter` never selects a production node. `s` selects explicitly and opens a
  Cancel-default confirm when it would replace a healthy active node.
- `R` is page-owned (reconnect on Overview, refresh-all on Subscriptions).
- Help is generated from `keymap.FullHelpFor` plus the page's `Hints()`, so it
  never lists actions that cannot run.

## 4. Modal host and result delivery

- Root records each modal's origin page, restores focus there on close, and
  dispatches `Modal.Result()` exactly once:
  1. root actions are executed by root;
  2. `pages.PageMessage{PageID, Msg}` is delivered to that page;
  3. any other result goes to the origin page (fixes the Logs source/level
     chooser being dropped by root).
- `MutationResult` is delivered by root to the top modal first, then to pages.
  A successful form closes immediately with no extra keypress; recoverable
  errors keep the modal open with the draft. Root issues no second mutation RPC
  from a result message.
- Root forwards snapshots to `SnapshotAware` modals (revision-conflict recovery)
  and theme changes to `ThemeAware` modals.

## 5. Overview

- Connection hero with distinct states: CONNECTED, CONNECTING, FAILOVER,
  NO USABLE NODES, CORE STOPPED, CORE VERSION BLOCKED / CORE NOT FOUND,
  DISCONNECTED (manual), DAEMON UNREACHABLE, FIRST RUN, IDLE.
- Verified state only: `CONNECTED` comes from the daemon state, never from RPC
  or a running process. Unverified SOCKS5 renders as `Configured SOCKS5`.
- Pool panel shows imported/eligible/loaded/tested/healthy/degraded/failed/
  untested/incompatible/disabled from one snapshot.
- Checks panel uses typed `CheckOutcome` (PASS / FAIL / NOT NEEDED / NOT RUN /
  STALE / UNSUPPORTED / UNAVAILABLE); fallback-not-needed is not an error.
- Traffic uses real samples only: rates from interval, session counters from the
  daemon, gaps as gaps, and distinct `unavailable — core not running` vs
  `not supported by this core`; stale marker on stream loss.
- Activity shows a bounded list of meaningful transitions.
- Safe compact mode (`<60` columns or `<15` rows) renders a plain essential
  status plus a resize notice instead of collapsing bordered panels.

## 6. Nodes

- Responsive Bubbles-backed `components.DataTable` with 2-cell marker column:
  focus `›` (ASCII `>`) and independent active `●`/`*`.
- Stable-ID cursor across sorts, filters and live snapshots; a disappearing
  selected node moves to the nearest surviving row and notifies without changing
  production selection.
- Search (`/`) over name, source, protocol and server; filter menu (`f`) and
  sort menu (`o`) as page-owned modals; `N matching / M total` footer.
- Detail pane at wide sizes, replaces the table on `Enter` at narrower sizes;
  full redacted detail with eligibility, load state, compatibility reason,
  checks with typed outcomes, cooldown and connection metadata.
- Actions: `s` select (confirm when replacing a healthy active node), `t` test
  focused, `T` test all eligible, `Space` enable/disable with confirm, `a` add
  manual URI (masked), `r` reload snapshot. Incompatible/disabled/cooldown nodes
  explain the exact reason instead of silently ignoring the key.
- 5,000-node path: index recomputed only when inputs change (revision, filter,
  sort, search, active ID), visible-row rendering only. Benchmarks:
  `BenchmarkNodes5000` ≈ 8.1 ms/op (full build+render) and
  `BenchmarkNodes5000StableEvent` ≈ 2.2 ms/op (repeated snapshot, no rebuild),
  0.47 MB/op.

## 7. Fixtures and launcher

- `internal/tui/fixtures` provides F01–F15 scenarios, a deterministic fixed
  clock, and a fake `pages.Client`/`pages.ExtendedAPI` over real protobuf
  response types. No network, disk, SQLite, socket or credentials.
- `internal/tui/cmd/fixture` is the test-only launcher: environment/flags per
  `FIXTURE-CONTRACT.md`, `--render-once` for a single headless frame, and a real
  Bubble Tea program otherwise. A boundary test proves nothing else imports
  `fixtures`.
- `RenderOnce` drives the real root model, not a static view.

## 8. Tests and verification

Scoped commands and results:

```text
go build ./internal/tui/... ./cmd/kurctctl              PASS
go test ./internal/tui/...                              PASS (all packages)
go test -race ./internal/tui ./internal/tui/pages/overview
        ./internal/tui/pages/nodes ./internal/tui/fixtures
        ./internal/tui/viewmodel                        PASS
go vet ./internal/tui/...                               PASS
go test -bench . ./internal/tui ./internal/tui/pages/nodes
   BenchmarkLogsBusy       ~1.0 µs/op,  791 B/op, 19 allocs
   BenchmarkTrafficTick    ~0.88 µs/op, 655 B/op, 19 allocs
   BenchmarkNodes5000      ~8.1 ms/op,  4.4 MB/op
   BenchmarkNodes5000StableEvent ~2.2 ms/op, 0.47 MB/op
```

Coverage added by the root/pages work:

- Geometry at 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12 for every
  page; width/height bounds, non-blank footer, footer help at ≥24 rows.
- Breakpoint transitions 119→120 and 95→96; resize while editing keeps draft.
- Keymap: digits switch pages; `q` quits; `Ctrl+C` always quits; typing
  `q/c/R/1` in a text field does not; modal consumes navigation and `q` closes
  it; Esc restores focus.
- Stale/offline: snapshot error marks RPC offline and the hero shows
  DAEMON UNREACHABLE without claiming CONNECTED; a stale snapshot cannot
  overwrite newer event state; late snapshot generations are rejected; event
  gaps request a resync.
- Security: no-color emits zero ANSI; malicious names/logs cannot inject OSC;
  sanitizer strips C0/C1/CSI/bidi.
- Session: log ring bounded and deduped; traffic gaps are missing, not zero;
  activity bounded; streams closed on reset.
- Modal delivery: success closes without a keypress; error keeps the draft;
  unrelated mutations do not close; Logs source/level chooser results reach the
  Logs page exactly once; settings shows no no-op editable controls.
- Golden files: `internal/tui/testdata/golden/*` (shell across sizes/themes/
  scenarios) and `pages/{overview,nodes}/testdata/golden/*` (normalized text).

### Old-test migration rationale

The old presentation tests were replaced rather than deleted wholesale:

| Old intent | New coverage |
|---|---|
| Non-empty render at widths | Exact geometry/bounds/footer at 7 sizes, all pages |
| Resize keeps frame bounded | Breakpoints 119→120, 95→96, resize while editing |
| Sanitization of untrusted text | Root + Nodes no-color/OSC tests, shared sanitizer |
| Quit does not disconnect | `TestRunStopsOnContextCancellation`, `TestDigitsSwitchPagesAndQQuits` |
| Stream resync/cancel | `TestOlderSnapshotCannotOverwriteNewerEvents`, `TestEventGapRequestsSnapshot`, `TestStreamCloseOnReset` |
| Log dedupe/bounded buffer | `TestLogRingBoundedAndDeduped` |
| Node selection safety | `TestCursorMovementNeverSelectsProduction`, `TestExplicitSelectEmitsAction...` |

Expected focus/keymap behavior changed by the user-requested keymap (`1`–`5`
pages, `Tab` focus, `Enter` inspect, `s` select) and the new shell; those
expectations are re-encoded in the new tests above.

## 9. Known limitations / follow-ups

- Whole-tree `go build ./...` currently fails in `internal/daemon/ops.go`
  (API worker's in-progress `buildNodeWithSelection` signature). Not owned here;
  scoped TUI build/tests pass.
- `pages/subscriptions` still re-forwards `MutationResult` into its own form even
  though root now delivers it. The form ignores duplicates, so behavior is
  correct, but the forms/subscriptions worker should remove the duplicate
  forwarding per `PAGE-CONTRACT.md` §7.1.
- Fixture screenshots are not captured here (screenshot worker owns the PTY
  pipeline). The launcher, scenarios and `--render-once` are ready.

## 10. Visual review fixes (2026-12-06)

Applied after inspecting the actual preview frames at 120×40, 100×30 and 60×18:

1. **Hero facts prioritized.** Removed the redundant hero action row (the footer
   already carries keys). The connected hero now always keeps state, selected
   node, right-aligned latency, SOCKS5 endpoint, uptime and core version;
   protocol is the first line merged/dropped when height is tight. Verified at
   100×30 and 120×40.
2. **100×30 layout is two-pane.** The wide threshold now uses the content width
   (≥96) at sufficient height, so 100×30 no longer stacks panels into a cropped
   column. Region heights are budgeted before composition; panels are never
   clipped by the final fit. Traffic keeps rates+session when short.
3. **Activity is bounded.** The activity card is capped (3 lines empty, min(10,
   events+2) otherwise) and followed by intentional blank space instead of being
   stretched to the footer. Fixtures seed typed event history (test-only);
   production activity still comes only from real daemon events.
4. **Nodes list breakpoints.** <96 columns uses the compact name/state/ping
   policy (`layout.NodeColumnsCompact()` is used below 96; rows are rebuilt to
   match the active column set so header/row fields cannot mismatch). 60×18
   shows the list essentials; help remains reachable.
5. **Pool summary.** When the pool pane is narrower than 38 cells it renders a
   compact 4-line summary that still includes imported/eligible/loaded/tested/
   healthy/degraded/failed/incompatible/disabled.
6. **Page header strip.** Overview now renders a page title/action strip when
   height allows, with state-aware actions.
7. **Contextual Overview footer.** Overview advertises only connect/disconnect/
   reconnect/copy/add/inspect (plus global help/quit/tabs); refresh/test/restart
   shortcuts no longer leak into it.
8. **Check semantics.** NOT_NEEDED/SKIPPED/NOT_RUN are muted informational
   states; only real FAIL is danger. The node detail no longer renders
   `PRIMARY_SUCCEEDED` as a red failure reason.
9. **Alignment.** Hero latency uses the shared right-aligned `Metric`.

Headless fixtures now use `pages.FrameSeed` for a deterministic settled frame
(logs/traffic/activity/details) without executing blocking stream commands;
production clients never implement it.

## 11. Final verification (after visual fixes)

Scoped commands:

```text
go build ./internal/tui/... ./cmd/kurctctl                       PASS
go test ./internal/tui -run 'Test[^Z]'                           PASS
go test ./internal/tui/pages/overview ./internal/tui/pages/nodes
        ./internal/tui/fixtures ./internal/tui/viewmodel
        ./internal/tui/cmd/fixture                               PASS
go vet ./internal/tui/...                                        PASS
go test -race ./internal/tui ./internal/tui/pages/overview
        ./internal/tui/pages/nodes ./internal/tui/fixtures
        ./internal/tui/viewmodel                                 PASS
```

Real-PTY captures (fixture-labeled, sanitized, `TEST FIXTURE` visible) produced
locally with `scripts/tui-capture` from the fixture binary:

```text
F01 overview 120x40 dark   balanced panels, hero facts, activity bounded
F01 overview 100x30 dark   two-pane, no cropped panel borders, pool categories
F01 overview  60x18 dark   safe essentials + resize notice
F01 overview  40x12 none   ASCII safe mode, footer reachable
F01 nodes    120x40 dark   table + detail, focus/active markers
F01 nodes     60x18 dark   list essentials name/state/ping
F05 overview 100x30 dark   version-blocked hero + pool denominators
F12 overview 100x30 dark   manual disconnect
F06 logs     100x30 dark   daemon logs with core stopped
```

Each capture passed `--deterministic`, `--require-text 'TEST FIXTURE'` and the
sanitizer. The PNGs are available for visual review; this report does not claim
full-matrix visual acceptance.

### Untracked debug probes (not mine; must be removed by their owner)

`internal/tui/zz_probe_test.go`, `internal/tui/forms/zz_probe_test.go`,
`internal/tui/forms/zz_probe2_test.go` and
`internal/tui/pages/subscriptions/zz_probe_test.go` are untracked debugging
artifacts from the subscriptions/forms worker. They are not in any commit. Two
issues if left in the tree:

- `internal/tui/zz_probe_test.go` asserts on `strings.Contains(view, "X")`, which
  matches the `X` in `PROXY`, so it reports a false failure; it also drains
  Bubble Tea tick commands, so it hangs (~60–120 s).
- They therefore make `go test ./internal/tui/...` fail even though every
  committed test passes. `go test ./internal/tui -run 'Test[^Z]'` is green.

Root routing of non-key modal command messages is fixed and covered by
`TestOpenModalOwnsNonKeyCommandMessages`, so the underlying Tab-focus concern is
addressed.

## 12. Traffic contract, scripted fixtures, stable activity card

### Traffic (TRAFFIC-CONTRACT.md)

- `viewmodel.ProjectTrafficSample` now carries `HasTotals`, `UpTotal`,
  `DownTotal`, `CounterReset`, `CounterEpoch` from the wire, plus a
  `RateAvailable()` helper (`Interval > 0`).
- Root `appendTraffic` (moved to `internal/tui/traffic.go`):
  - Rate only from the sample's own positive `Interval`; no fallback to client
    receipt time, so a priming sample shows `Measuring traffic…` instead of a
    fabricated first-point rate.
  - A real 0-byte delta with a positive interval is a legitimate 0 rate and
    marks `RateValid`.
  - `CounterReset`/epoch change inserts a discontinuity gap sample and never
    subtracts totals across epochs (no huge spike or underflow).
  - Session totals come from the daemon; a decrease marks a reset.
  - Real timestamp gaps become explicit `Missing` samples (chart spaces), never
    fabricated zeros.
- `TrafficView.RateValid`/`RateEpoch`; the Overview only prints rates when
  valid and the sparkline skips priming/gap samples.
- Fixtures use a contract-shaped sequence: priming (no interval), 1s deltas, a
  skipped 2s tick, a duplicate-totals 0-delta sample, and a counter reset with a
  new epoch. No production rates are hardcoded.

### Test-all progress

- Root ignores zero-valued `TestEvent.Progress`, so skipped/unsupported nodes
  reported outside the eligible total never reset or inflate progress.
  Covered by `TestTestAllProgressIgnoresSkippedNodes`.

### Scripted fixture input (F15)

- `Options.AutoInput` applies a deterministic key script through the real root
  router after the first snapshot; steps are ordered so a step's own commands
  (OpenModal, form init) are processed before the next key.
- F15 script: `key:a;key:tab;text:not-a-url;key:enter;key:enter` — opens the real
  Add form, moves to the URL field, types an invalid value into the **masked**
  URL input, and the form refuses to submit. `kurcl-fixture --list` prints the
  stable script string for capture metadata.
- Covered by `TestFixtureF15ShowsMaskedURLValidation`.

### Activity border root cause (fixed)

The live-PTY missing `╰` was caused by the activity card **changing height** as
events arrived: the terminal line diff left the moved bottom border stale (raw
bytes had 5 `╰`, the grid showed 4). The card now has a **fixed** height
(`activitySlots = 6`, `activityPanelRows = 9`) so the border row never moves;
space below stays blank, not stretched. Guarded by
`TestActivityPanelHeightIsStable` and `TestEveryOverviewPanelClosedAllSizesThemes`
(all 7 sizes × 8 themes × 12 scenarios, styled and plain), plus live PTY
captures at 100×30 and 150×70 (5/5 borders, stable across 4 runs).

## 13. Root review closure (P1/P2)

Full closure table and commands: `docs/redesign/root-review-closure.md`.
Summary:

- **P1-1** Page-local Overview confirm and Nodes filter/sort/uri now route
  through `pages.OpenModal`; root renders and owns keys; `Result()` goes to the
  origin page; narrow Nodes detail Esc closes.
- **P1-2** Snapshot request-ID + epoch: reloads coalesce without invalidating the
  active request, the response relaunches the queued reload, and a stale-epoch
  response cannot clobber the new pending request.
- **P1-3** Active-node detail refreshes on revision advance / 15s staleness,
  deduped by ID+revision, never the whole pool; older responses discarded.
- **P1-4** Height-aware stacked Overview keeps connection facts, all pool
  counts and the three checks at 72×24/80×24; page tests render through
  `layout.Compute` and the real `Body` rect.
- **P1-5** Failure precedence: FIRST RUN → manual disconnect → core
  missing/version → core stopped → NO NODES YET → NO USABLE NODES. F07 shows
  CORE NOT FOUND with binary path/versions/detection reason; F08 stays FIRST RUN.
- **P1-6** Traffic rejects duplicate/out-of-order samples; session counters stay
  monotonic; priming has no rate; gaps are Missing, not zeros.
- **P1-7** Scripted input supports `wait:<ms>`; F15 types into the masked URL
  field and submit is refused.
- **P2** Real log staleness; pending ops projected and duplicate test/refresh
  refused; EOF is incomplete not success; CoreCapabilities/last_refresh/
  failure_reason projected; snapshot-ID change clears details/activity;
  scenario-specific fixture activity; F10/F11/F14 exercise transitions;
  KURCL_FIXTURE/seed/id enforced; Hints dedupe and advertise C Restart; F12
  traffic says manual disconnect; fixed-height activity card keeps its border.

The activity-card border fix is structural: the card no longer changes height as
events arrive, so the terminal line diff never leaves a moved bottom border
stale. Live PTY at 100×30/120×40/150×70 shows 5/5 balanced borders, stable.
