# TUI redesign — implementation plan (2026-12-06)

Status: actionable plan for the full presentation redesign. Phase 0 (audit and
contracts) is complete in this task; **no product code was written in Phase 0**.
Later phases are assigned to the existing non-overlapping workers. This plan is
the work order; the authoritative semantics are in
`docs/redesign/DESIGN.md` and `docs/redesign/API-CONTRACT.md`.

Repository: `/home/Technik12345/vscodeprojects/kurcl`
Baseline: `1c671d9` on `master`, Go `1.27.4`, Charm v2 pins
(`bubbletea v2.2.0`, `bubbles v2.2.2`, `lipgloss v2.1.1`).
Client name: **`kurctctl`**; never reintroduce `curclctl`.

## 0. Rules for every phase

- Preserve `TUI_SPEC.md` (user-owned, untracked) and
  `docs/reports/remote-interoperability.md`; never stage, edit, or overwrite
  them.
- Do not edit `internal/node`, `internal/subscription/parser`, or
  `internal/core/mihomo` Hysteria2 pin handling; that work is owned by the
  Hysteria2 worker.
- Do not bypass the Mihomo version gate. Diagnose it; do not pretend XHTTP
  works.
- No fake data in production. Fixtures are test/screenshot only and clearly
  labeled.
- Every visible control works, is disabled with a reason, or is explicitly
  read-only. No no-op buttons.
- No substring parsing of human messages for behavior.
- No page imports backend implementations. TUI stays a pure RPC client.
- Run the phase gates before claiming completion. Record exact commands and
  outputs in `docs/redesign/progress.md`.

## Phase 0 — Audit, contracts, and plan (DONE in this task)

Owner: audit/design lead (this task). No product code.

Deliverables (committed together):

```text
docs/redesign/AUDIT.md
docs/redesign/DESIGN.md
docs/redesign/API-CONTRACT.md
docs/redesign/progress.md
docs/superpowers/plans/2026-12-06-tui-redesign.md
```

Acceptance:

- Real PTY evidence of the current failure at 120×40, 100×30, 60×18.
- Isolated version-gate reproduction with installed `1.19.3` vs required
  `1.19.34`; daemon logs incorrectly gated.
- Huh v2 compile evidence and ntcharts v1 dependency evidence.
- Every `TUI_SPEC.md` §15 item and `F01`–`F15` tracked in the ledger.
- Only new docs committed; no product/proto/test/user file touched.

## Phase 1 — Foundation: theme, layout, shell, components, keymap

Owner: foundation worker (currently
`ses_db475f214ffeCJbX2WXZQCvB3a`). Parallel with Phase 2. This worker owns
`internal/tui/theme`, `internal/tui/layout`, `internal/tui/components`,
`internal/tui/keymap`, and `docs/redesign/foundation-contract.md`.

### Deliverables

```text
internal/tui/theme/{palette.go,styles.go,detect.go}
internal/tui/layout/{layout.go,columns.go,overlay.go}
internal/tui/components/{shell.go,panel.go,status.go,table.go,dialog.go,error.go,
                        footer.go,metric.go,empty.go,toast.go,sparkline.go}
internal/tui/keymap/{bindings.go,actions.go,help.go}
internal/tui/testdata/golden/...
docs/redesign/foundation-contract.md
```

Complex Huh forms are **not** a foundation deliverable. They live in
`internal/tui/forms` (subscriptions/forms worker, Phase 4) and implement
`pages.FormAdapter`/`pages.Modal`; root imports only `pages`, never Huh. The
binding adapter surface and ownership are in `docs/redesign/PAGE-CONTRACT.md`
§8. Bubbles `textinput` remains for search/single-value fields.

### Public type contracts

Exact signatures are owned by `docs/redesign/foundation-contract.md` and the
packages above. The root/pages worker must use them, not duplicate them:

```go
theme.New(theme.Options{Mode, Profile, ReducedMotion}) theme.Theme
theme.DarkTheme() / LightTheme() / ANSI256Theme(Mode) / ANSI16Theme(Mode) /
theme.NoColorTheme(Mode) / theme.AllVariants()
theme.Theme.StatusStyle(theme.Status) lipgloss.Style
theme.Theme.ActiveLabel(bool) / FocusMarker(bool) / ActiveMarker(bool)

layout.Compute(w, h int) layout.Layout
layout.Layout{Header,Tabs,Divider,Content,Body,Main,Detail,FooterSeparator,
              Footer,Notification,Help Rect; HasDetail,DetailFull,Minimal bool}
layout.OverlayRect(termW,termH,desiredW,desiredH,margin) (Rect,bool)
layout.AllocateColumns(available int, []layout.ColumnSpec, gap int) []layout.Column
layout.NodeColumns() / SubscriptionColumns()

keymap.Default() keymap.KeyMap
keymap.KeyMap.MatchPage(tea.KeyPressMsg, keymap.Page) (keymap.Action,bool)
keymap.KeyMap.MatchModal(tea.KeyPressMsg) (keymap.Action,bool)
keymap.KeyMap.MatchText(tea.KeyPressMsg) (keymap.Action,bool)
keymap.KeyMap.HintsFor(Context, func(Action) bool) []key.Binding

components.BoundedPanel(theme.Theme, PanelSpec) string
components.SectionHeader / StatusPill / KeyHint / TabBar / Metric / DetailField /
components.Toast / LoadingState / EmptyState / ErrorBanner / Footer /
components.SplitPane
components.ConfirmDialog(theme.Theme, ConfirmDialogSpec) Overlay
components.TextDialog(theme.Theme, TextDialogSpec) Overlay
components.RenderOverlay(background string, Overlay, termW, termH int) string
components.NewDataTable([]layout.ColumnSpec, ...DataTableOption) DataTable
components.DataTable.SetRows([]TableRow) / SelectedID() / Update / View
```

`DataTable` wraps `bubbles/table` for navigation but renders its own visible
window, 2-cell marker column, full-row focused surface, and stable-ID cursor.
It must render a full-row focused surface and a leading marker; if the stock
table cannot, use the documented adapter exception and retain Bubbles
navigation.

`internal/tui/viewmodel` is **not** foundation-owned; the root/pages worker
adds it in Phase 3 (pure projection, no protobuf in `View`).

### Behavior requirements

- `layout.Compute` reserves header/separator/footer first; footer is always at
  the bottom; safe mode never panics and keeps one footer line.
- Breakpoints exactly `>=120`, `96–119`, `72–95`, `60–71`, `<60 or H<18`;
  height modes `>=36`, `24–35`, `18–23`, `<18`.
- `1`–`5` tab keys; `Tab`/`Shift+Tab` focus within page; page-owned `R`; `f`
  filter, `e` edit, `o` sort, `Space` pause, per DESIGN §9.
- `?` opens a modal overlay; it never shrinks the body.
- Themes: dark, light, ANSI-256/16, no-color/ASCII; focused row/active node
  distinguishable without color.
- Fixtures use real projection types and a fixed clock; no network/secrets;
  fixture package is not imported by production `cmd/kurctctl`.

### Test acceptance

```sh
go test ./internal/tui/theme/... ./internal/tui/layout/... \
        ./internal/tui/components/... ./internal/tui/keymap/...
go test -race ./internal/tui/...
go vet ./internal/tui/...
```

Mandatory foundation tests:

- Geometry at `60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12`; assert
  total width/height bounds, footer at bottom, no negative rect, body ≥1.
- Transitions `119→120` and `95→96`, resize while a form is open.
- Every theme variant renders the same semantic states; no-color has no ANSI
  bytes and no color-only distinction.
- Keymap table test: digits switch pages only in Normal; typing `q/c/R/1` in a
  text field does not quit/connect/refresh/switch; `R` is page-owned.
- Modal overlay fits or becomes a full-screen scrollable dialog at 40×12.
- Golden snapshots for shell + components at three sizes, normalized text and
  semantic style assertions.

### Screenshots

Not yet page screenshots. Capture component/shell goldens as text; optional
foundation preview PNGs are labeled “fixture — foundation”.

## Phase 2 — API projection and diagnostics

Owner: API worker (currently
`ses_db4775908ffeeoDuFu2Sy6DwBd`). Parallel with Phase 1. Owns proto, generated
bindings, neutral domain DTOs, daemon/app/rpc/client/storage changes, and
`docs/redesign/API-IMPLEMENTATION-CONTRACT.md`. **Do not edit concrete
adapter/parser/node Hysteria2 pin code.**

### Deliverables

- `api/proto/kurcl/v1/*.proto` additions from `API-CONTRACT.md` §2–§10.
- Regenerated `api/gen/kurcl/v1/*.go` (reproducible command documented).
- Domain DTOs in `internal/core`, `internal/daemon`, `internal/rpc/contract`,
  `internal/subscription`, `internal/storage` (migration 0004).
- `internal/app` conversions; `internal/rpc` services; `pkg/client` methods and
  typed sentinels.
- Behavior fixes: daemon logs independent of core; version diagnostics on gate
  failure; node runtime/eligibility; check outcomes; subscription edit;
  operation IDs; typed resync/revision errors.
- `docs/redesign/API-IMPLEMENTATION-CONTRACT.md` early, aligned with this plan.

### Exact public contracts

See `API-CONTRACT.md` for every message/field number. The non-negotiable
signatures:

```go
// pkg/client (extended interface)
EditSubscription(ctx context.Context, req *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error)
CoreDiagnostics(ctx context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error)
// typed sentinel
var ErrResyncRequired = errors.New("kurcl: resync required")
func IsResyncRequired(error) bool
// RPCError.Code == ERROR_CODE_RESYNC_REQUIRED / ERROR_CODE_REVISION_CONFLICT
```

```go
// internal/subscription
type EditRequest struct {
    ExpectedRevision uint64
    Name             *string
    URL              *string
    ReplaceURL       bool
    Enabled          *bool
    RefreshInterval  *time.Duration
    FetchMode        *string
}
func (m *Manager) EditSubscription(ctx context.Context, id string, req EditRequest) (SubscriptionView, error)
```

```go
// internal/daemon
func (s *Service) EditSubscription(ctx context.Context, id string, req subscription.EditRequest) (subscription.SubscriptionView, error)
func (s *Service) MonitorCapabilities(context.Context) (MonitorCapabilities, error)
func (s *Service) CoreDiagnostics(context.Context) (core.Diagnostics, error)
```

RPC/client wiring for `SubscriptionService.Edit` and
`CoreService.GetDiagnostics` must land before Phase 3/4; the proto already
defines them. `pkg/client` exposes `EditSubscription` and `CoreDiagnostics` on
an extended interface; `client.ErrResyncRequired`/`IsResyncRequired` are the
typed resync API.

Behavior acceptance:

1. Version gate failure (`-v` prints 1.19.3): `GetDiagnostics` reports installed
   `1.19.3`, required `1.19.34`, `version_check.reason.code=VERSION_MISMATCH`;
   capabilities support `UNKNOWN`, availability `BLOCKED`; no diagnostic
   `Unimplemented`.
2. `WatchLogs` delivers daemon logs while core is stopped/blocked; `log_sources`
   reports core logs `STOPPED/BLOCKED` separately; `logs` CLI works.
3. Four rejected XHTTP nodes: `eligibility=INCOMPATIBLE/BLOCKED`,
   `load_state=NOT_LOADED`, `compatibility_support=UNKNOWN`,
   `compatibility_reason.code=VERSION_MISMATCH`; health stays `UNKNOWN`; pool
   `4 imported / 0 eligible / 0 loaded / 4 incompatible`.
4. Fallback not needed → `outcome=NOT_NEEDED`.
5. Subscription edit: `replace_url=false` keeps secret; replacement updates;
   stale revision → `REVISION_CONFLICT`; no URL in responses/logs.
6. Operation IDs correlate test/refresh streams and snapshot operations; late
   events for old IDs are ignored.
7. Resync uses typed `RESYNC_REQUIRED`; no substring parsing.
8. Config categories are read-only with reasons; reload returns
   `RESTART_REQUIRED`; no write endpoint.

### Test acceptance

```sh
go generate ./api/...        # or the documented protoc/buf command
go build ./...
go test ./internal/core/... ./internal/daemon/... ./internal/rpc/... \
        ./internal/app/... ./internal/subscription/... ./internal/storage/... \
        ./pkg/client/...
go test -race ./internal/daemon/... ./internal/rpc/... ./pkg/client/...
go vet ./...
```

Add conversion tests for every new field, a proto round-trip, a migration test,
a keep-secret edit test, a version-gate diagnostic test, and a daemon-log
independence test.

### Screenshots

None in this phase. Record CLI JSON evidence for the version-gate and
subscription-edit cases in the API implementation report.

## Phase 3 — Overview + Nodes

Owner: fresh UI page worker (assigned after Phases 1–2 land). Depends on
foundation and API contracts. This is the highest-value phase; the app should
already be useful here.

### Deliverables

```text
internal/tui/pages/overview/{model.go,view.go,update.go}
internal/tui/pages/nodes/{model.go,view.go,update.go,columns.go}
internal/tui/viewmodel/{projection.go,types.go}
internal/tui/fixtures/{scenarios.go,clock.go}
internal/tui/app.go (root navigation/focus/modal/session wiring)
internal/tui/session.go (stream lifecycle reuse, not old render)
internal/tui/messages.go, commands.go (typed envelopes)
```

### Requirements

- Overview hero with verified connection state, active node, protocol/transport,
  latency, SOCKS5, duration, core version; pool counts with denominators; three
  checks with typed outcomes; traffic real-only with unavailable/unsupported
  reasons; activity from structured events; state-specific failure/empty
  variants from `DESIGN.md` §4.3.
- Nodes table: responsive columns, full-row focus marker, independent
  `● ACTIVE`, stable-ID cursor, search/filter/sort, detail pane at `>=120`,
  detail replaces at smaller sizes, `Enter` inspect, `s` select with confirm,
  `t`/`T` probe without changing production, incompatible action reason.
- Reuse correct transport/session lifecycle (snapshot cursor, event resync,
  cancellation, bounded queues); do not reuse the old god model/render.
- 5,000-node path: cached filtered index, visible-row rendering, no full
  restyle per event; stable cursor recovery when a node disappears.

### Public contracts

Pages consume `viewmodel.Snapshot` only. Root exposes:

```go
type Deps struct { Client Client; Clock Clock; Theme theme.Theme; Keys keymap.KeyMap }
type Page interface {
    Init() tea.Cmd
    Update(tea.Msg) (Page, tea.Cmd)
    View(layout.Rect) string
    SetSnapshot(viewmodel.Snapshot)
    Focus() keymap.Focus
}
```

`Client` is the extended `internal/tui.Client` (existing methods + new API
methods). `Run(ctx, Client) error` stays the production entry point.

### Test acceptance

- F01 connected, F02 connecting/progress, F03 degraded/fallback, F04 failover,
  F05 four rejected XHTTP nodes, F06 core stopped, F07 version mismatch, F12
  manual disconnect, F13 traffic unsupported, F14 node disappears.
- Geometry at all seven sizes; footer reachable at 40×12; no overflow; detail
  columns/fields cannot mismatch.
- Moving cursor never selects; `s` selects; sort/event updates restore by ID;
  incompatible test explains reason; no fake ping/0 ms.
- 5k-node benchmark recorded (no invented target; record ns/op, allocs, peak
  memory) and busy-event path bounded.

### Screenshots

Real PTY fixture captures at 120×40 and 100×30: connected overview, failure/no
usable nodes, nodes, node detail, 60×18 compact. Label “fixture”.

## Phase 4 — Subscriptions

Owner: UI page worker (same as Phase 3 or a second page worker). Depends on
Phase 2 `EditSubscription`.

### Deliverables

```text
internal/tui/forms/{add_subscription.go,edit_subscription.go,adapter.go,
                     theme.go,sensitive.go}
internal/tui/pages/subscriptions/{model.go,view.go,update.go,form.go}
```

`internal/tui/forms` owns the Huh v2.0.3 adapter and fields; `form.go` wires the
page to the form modal. The forms worker adds `charm.land/huh/v2 v2.0.3` to
`go.mod`/`go.sum` **exactly once** (or root adds it once before hand-off), and
no worker runs a competing `go mod tidy`. Root does not import Huh; it sees only
`pages.Modal`/`pages.FormAdapter` from `docs/redesign/PAGE-CONTRACT.md` §8. The
form is never a nested `tea.Program`.

### Requirements

- Managed table + detail; columns name/state/nodes/last success/error indicator;
  detail shows safe origin, enabled, unique/shared, last attempt/success, next
  refresh, error.
- Add/edit uses the embedded Huh v2.0.3 form modal: display name, masked URL
  with explicit reveal, enabled, refresh interval, fetch mode. Root modal
  captures keys, blurs the page, owns Cancel/Add/Save, pending and server error.
- URL draft is empty on edit and valid-empty = keep secret; a non-empty
  replacement validates HTTP(S) and sets `replace_url=true`. Never preload or
  echo the stored URL. Clear the draft/secret on cancel and success via
  `Reset()`.
- Reveal re-fetches the current focused URL field and forces a rebuild; do not
  retain field pointers. Reject multiline/control characters in pasted URLs.
- Huh group help is disabled (`WithShowHelp(false)`) or one extra row is
  reserved; the form modal clamps to its rect and scrolls/fullscreens at narrow
  sizes.
- Server validation/conflict renders in a root-owned `ErrorBanner`; draft and
  focus survive. Huh has no programmatic field error; do not mutate it. If
  editing must resume after a completed submit, rebuild the form from the
  pointer-bound draft.
- Refresh one/all with real progress; enable/disable; remove with confirmation
  and accurate active-node impact; failed refresh preserves rows and says
  “using last valid snapshot”.
- No no-op edit fields; unsupported fields read-only with reason.

### Test acceptance

- F08 no subscriptions, F09 refresh failed/old snapshot valid, F15 add/edit
  pending/validation error.
- URL/token never appears in view, logs, fixture, or screenshot; form draft
  cleared on cancel/success; keep-secret edit sends no URL; stale revision
  conflict; deduplicated node removal semantics.
- Huh form: masked view contains no secret; reveal/hide works through the
  current focused field and preserves focus; empty URL is valid for edit;
  invalid URL blocks progression and keeps the draft; server error does not
  destroy the draft; cancel clears the buffer.
- Root modal captures `q/c/R/1`, `Tab`/`Shift+Tab`, `Enter`, `Esc`; background
  page does not move; no nested `tea.Program`.
- Form height fits at `40×12`/`60×18` (help disabled or one row reserved);
  geometry at all sizes; modal fits or scrolls at 40×12.

### Screenshots

Subscriptions table/detail, add form, edit form (masked), refresh progress,
failed refresh; 120×40 and 80×24; fixture-labeled.

## Phase 5 — Logs + Settings/Diagnostics

Owner: UI page worker. Depends on Phase 2 logs/diagnostics/config projection.

### Deliverables

```text
internal/tui/pages/logs/{model.go,view.go,update.go}
internal/tui/pages/settings/{model.go,view.go,update.go,categories.go}
```

### Requirements

- Logs: daemon logs visible while core stopped/blocked; typed source/level
  filters; search; follow/pause; bounded ring buffer; retention/drop metadata;
  resync banner; full-entry modal; no journald shell-out.
- Settings: structured categories, one active detail; typed read-only fields
  with reasons; diagnostics subview with installed/required version, version
  check, process state, capability support+availability+reason, counts, last
  start/validation error; raw redacted YAML secondary and read-only.
- No duplicated YAML/status columns; no Apply/Save button without a typed RPC;
  `L` reload validates and reports restart required.
- Capability false is never rendered as unsupported; stopped/blocked/error are
  distinct.

### Test acceptance

- F06 core stopped: daemon logs still stream; core logs show unavailable with
  reason; traffic shows unavailable, not unsupported.
- F07 version mismatch diagnostics; F10 RPC disconnect/reconnect stale state;
  F13 traffic unsupported; F11 long Unicode names/errors; no overflow.
- Settings read-only labels; reload `restart_required`; no mutation before
  success; no no-op controls.
- Logs follow/pause/filter/resync; bounded buffer; no jump while paused.
- Geometry at all sizes; 40×12 safe mode; modal fits.

### Screenshots

Logs (daemon + core sources, paused/follow), settings categories, diagnostics
(version mismatch and healthy), raw config; 120×40, 100×30, 60×18; fixture and
one real-daemon sanitized capture.

## Phase 6 — Verification, performance, screenshots, docs

Owner: screenshot/verification worker (currently
`ses_db476a480ffenIavDEOaew65xq`) plus a reviewer. Depends on Phases 3–5.

### Deliverables

```text
scripts/screenshots/*            # real PTY capture + ANSI→PNG
internal/tui/screenshots/*       # harness (test-only, labeled)
docs/screenshots/*.png
docs/redesign/verification.md
README TUI section update (only if owned/allowed)
```

### Toolchain (Linux, headless, no GUI)

1. Run the real `kurctctl tui` under a real Linux PTY
   (`scripts/tui_capture/pty_session.py`) at a fixed size, with a deterministic
   fixture client or an isolated real daemon.
2. Emulate the terminal with `pyte` and validate the cell grid
   (`scripts/tui_capture/terminal.py`); never synthesize cells.
3. Render PNG/SVG with a real monospace font
   (`scripts/tui_capture/render.py`; Pillow/fontTools). Missing glyphs are
   reported, not silently substituted. A pure-Go `tuios.dev/vt` + `shot`
   pipeline is an acceptable alternative; `freeze` is not a full-screen
   emulator.
4. Sanitize and scan before render (`scripts/tui_capture/sanitize.py`):
   subscription URLs, hostnames, UUIDs, tokens, passwords, pins. No secrets in
   screenshots/goldens; record the manifest (`tui-capture/v1`).
5. Fixture captures are labeled “fixture”; at least one real-daemon capture is
   labeled “real daemon (sanitized)” and uses private credentials/config.

### Full acceptance

- `TUI_SPEC.md` §15 checklist all checked; `F01`–`F15` all rendered.
- Sizes: `60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12`; transitions
  `119→120`, `95→96`; resize while editing.
- Themes: dark, light, ANSI, ASCII/no-color; status understandable without
  color.
- Interaction tests §13 (12 items) pass; quit sends no Disconnect; proxy stays
  up.
- Perf: 5k-node table benchmark and busy-log benchmark recorded; idle does not
  spin; bounded memory; no fabricated progress.
- Sanitization: malicious CSI/OSC/multiline/token-like strings cannot alter the
  terminal or leak.
- `go build ./cmd/kurcld ./cmd/kurctctl`, `go test ./...`, `go test -race ./...`,
  `go vet ./...` pass; document skips.
- README documents launch, keybindings, dependency choices, fixture/screenshot
  reproduction, and limitations.

### Screenshots required

Connected overview, no-loadable-nodes/version-blocked, nodes, node detail,
subscriptions, add form, logs, settings/diagnostics, compact 60×18, safe 40×12,
ASCII/no-color. Standard and wide sizes. All from real PTY rendering; fixture
vs real daemon labels visible in the report, not necessarily burned into the
image.

---

## Ownership and dependency graph

```text
P0 Audit/Contracts (done)
      |
      +---------------------+
      |                     |
P1 Foundation          P2 API projection
      |                     |
      +----------+----------+
                 |
          P3 Overview + Nodes
                 |
          P4 Subscriptions
                 |
          P5 Logs + Settings
                 |
          P6 Verification/Screenshots
```

- P1 and P2 are independent after P0 and may run concurrently.
- P3 depends on P1 public packages and P2 wire fields; it must not wait for
  optional polish.
- P4/P5 depend on P2 subscription/config/logs fields and P1 components.
- P6 depends on P3–P5 and owns the real-PTY screenshot pipeline.
- The Hysteria2 pin fix is parallel and owned by
  `ses_db8544c13ffeqiS5m9CYB4oW5F`; this plan consumes only neutral reason
  codes and does not edit its files.

## Risks and mitigations

| Risk | Mitigation |
|---|---|
| Foundation and API disagree on field names | `DESIGN.md` + `API-CONTRACT.md` are authoritative; foundation-contract must conform; API worker publishes early |
| Proto regeneration churn | Additive fields only; commit generated code; round-trip tests |
| Version gate misread as “make it green” | Keep strict gate; diagnostics only; no bypass |
| 5k-node O(n) rebuild | Cached filtered index + visible-row rendering; benchmark before/after |
| Busy log O(n) per entry | Coalesce per frame; incremental ring buffer; benchmark |
| Screenshot tooling unavailable | `tuios.dev/shot`/`vt` pure Go; fallback documented; no GUI requirement |
| User SPEC/untracked files touched | Explicit path staging only; never `git add .` |
| Huh/ntcharts temptation | Huh accepted for complex forms with a page-owned adapter; ntcharts rejected (v1 stack); Lip Gloss sparkline |

## Phase gate checklist (copy into progress.md)

- [ ] P1 foundation tests + goldens pass.
- [ ] P2 proto/domain/daemon/rpc/client tests pass; version-gate and log
      independence evidence recorded.
- [ ] P3 F01–F07/F12–F14 pass; 5k benchmark recorded.
- [ ] P4 F08/F09/F15 pass; keep-secret/revision tests pass.
- [ ] P5 F06/F07/F10/F11/F13 pass; daemon logs visible with core stopped.
- [ ] P6 §15 + F01–F15 + size/theme/boundary/perf/screenshot matrix complete.
- [ ] `go build`, `go test`, `go test -race`, `go vet` pass.
- [ ] README/docs updated; no secrets; user files untouched.
