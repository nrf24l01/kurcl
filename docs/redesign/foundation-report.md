# Kurcl TUI foundation — implementation report

Status: **working foundation implemented**. Owner: foundation subagent.
Scope: `internal/tui/theme`, `internal/tui/layout`, `internal/tui/components`,
`internal/tui/keymap`, `docs/redesign/foundation-contract.md`, this report.

The foundation is independent of the daemon, protobuf, SQLite, `internal/core`,
`internal/core/mihomo`, `pkg/client` and page/root code. It is pure view models,
pure geometry, typed key bindings and pure render functions. No daemon, proto,
`go.mod`, `TUI_SPEC.md`, existing flat `internal/tui` file or other worker's
document was edited.

## 1. Delivered

| Area | Delivered |
|---|---|
| Theme | Exact dark/light TUI_SPEC §2.1 palette; truecolor, ANSI-256, ANSI-16 and no-color/ASCII profiles; centralized `Styles`; semantic `Status`; active/focus markers; `Detect` helper |
| Layout | Pure `Compute(w,h)`; exact 120/96/72/60 width and 36/24/18 height classes; inset/gap/frame accounting; wide 65–72% main + detail cap 44; standard conditional split; compact/narrow single pane; safe mode; bottom footer; centered/fullscreen overlay rectangles; adaptive column allocation |
| Components | `BoundedPanel`/`Panel`, `SectionHeader`, `StatusPill`, `KeyHint`, `TabBar`, `Metric`, `DetailField`, `Toast`, `LoadingState`, `EmptyState`, `ErrorBanner`, `Footer`, `SplitPane`, `ConfirmDialog`, `TextDialog`, `Overlay`/`RenderOverlay`, `DataTable`, `Sparkline`, text sanitization/clipping/wrapping |
| Keymap | Typed semantic actions; page-owned key resolution; 1–5 page keys; Tab/Shift+Tab focus only; Enter inspect; `s` select; modal/text matching; contextual help from actual enabled bindings; customizable overrides; Bubbles table/viewport key maps |
| Tests | Geometry matrix and 95→96/119→120 boundaries; render bounds/heights/all themes/no ANSI in no-color; focus vs active row; multiline error wrapping/scroll; reduced motion; sanitization/CJK/combining/emoji; keymap context; 5k-row visibility/benchmarks |

### Design alignment decisions

The foundation was checked against the lead's `DESIGN.md` after it appeared and
adjusted where DESIGN is authoritative:

- ANSI-256 fallback indices now match DESIGN §2.3 exactly
  (`236/254` raised, `252/235` text, `241/244` muted, `238/250` border,
  `69/25` accent, `42/28` success, `214/130` warning, `203/124` danger,
  `111/61` info).
- `ProfileNone` uses ASCII borders and emits **no ANSI bytes at all** (no
  colour, bold, underline or reverse). Focus is shown with `>`/`*`/brackets.
- Footer is two lines at `height >= 24`, one line below that, and safe mode
  always keeps one line.
- Focus and modal enums expose DESIGN names: `FocusActions`, `FocusText`,
  `ModalKind`, `ModalAddSubscription`, `ModalEditSubscription`,
  `ModalNodeDetail`, `ModalFullScreenDialog`, etc. Compatibility aliases
  `FocusInput` and `ModalText` are retained.
- Inter-panel gap is 2 cells only at `>=120` columns; 1 elsewhere.
- `SectionHeader` truncates the summary/detail before right-aligned actions.
- `Sparkline` uses real samples, gaps for missing samples, ASCII glyphs in
  no-color/ASCII mode, and never zero-fills missing data.

## 2. Public contract

The exact Go surface is published in
`docs/redesign/foundation-contract.md`. Key signatures:

```go
theme.New(theme.Options{Mode, Profile, ReducedMotion}) theme.Theme
theme.DarkTheme / LightTheme / ANSI256Theme / ANSI16Theme / NoColorTheme / AllVariants
theme.Detect(theme.DetectInput) theme.Options
theme.Theme.StatusStyle(theme.Status) lipgloss.Style
theme.Theme.ActiveLabel(bool) / FocusMarker(bool) / ActiveMarker(bool)

layout.Compute(w, h int) layout.Layout
layout.OverlayRect(termW, termH, desiredW, desiredH, margin int) (layout.Rect, bool)
layout.AllocateColumns(available int, []layout.ColumnSpec, gap int) []layout.Column
layout.NodeColumns() / SubscriptionColumns()

keymap.Default() keymap.KeyMap
keymap.KeyMap.MatchPage(tea.KeyPressMsg, keymap.Page) (keymap.Action, bool)
keymap.KeyMap.MatchModal(tea.KeyPressMsg) (keymap.Action, bool)
keymap.KeyMap.MatchText(tea.KeyPressMsg) (keymap.Action, bool)
keymap.KeyMap.HintsFor(keymap.Context, func(keymap.Action) bool) []key.Binding
keymap.KeyMap.FullHelpFor(keymap.Context, func(keymap.Action) bool) [][]key.Binding

components.BoundedPanel(theme.Theme, components.PanelSpec) string
components.SectionHeader / StatusPill / KeyHint / TabBar / Metric /
components.DetailField / Toast / LoadingState / EmptyState / ErrorBanner /
components.Footer / Sparkline
components.SplitPane(components.SplitPaneSpec) string
components.ConfirmDialog(theme.Theme, components.ConfirmDialogSpec) components.Overlay
components.TextDialog(theme.Theme, components.TextDialogSpec) components.Overlay
components.RenderOverlay(background string, components.Overlay, termW, termH int) string
components.NewDataTable([]layout.ColumnSpec, ...components.DataTableOption) components.DataTable
components.DataTable.SetRows([]components.TableRow) / SelectedID / Update / View
```

`DataTable` uses a Bubbles `table.Model` for navigation semantics but renders its
own visible window: a 2-cell leading marker column (`›` focus, `●` active),
full-row raised surface for focus, stable-ID cursor across `SetRows`, and no
nested viewport. This is the documented adapter exception from TUI_SPEC §1.1.

## 3. Verification

### Foundation tests

```sh
go test -count=1 ./internal/tui/theme ./internal/tui/layout \
  ./internal/tui/keymap ./internal/tui/components
```

Result: **PASS** (all four packages).

```sh
go test -race -count=1 ./internal/tui/theme ./internal/tui/layout \
  ./internal/tui/keymap ./internal/tui/components
```

Result: **PASS** (all four packages; no races).

```sh
go vet ./internal/tui/theme ./internal/tui/layout \
  ./internal/tui/keymap ./internal/tui/components
```

Result: **PASS** (no diagnostics).

```sh
go test ./internal/tui/...
```

Result: **PASS** at final verification (existing flat TUI package, foundation
packages, and the concurrently added `pages`/`viewmodel` packages all build;
`pages`/`viewmodel` currently have no tests). The foundation itself is additive
and did not modify the flat package.

### Benchmarks

```sh
go test -run '^$' -bench 'BenchmarkDataTable' -benchmem ./internal/tui/components
```

Recorded on this machine (`i3-12100F`, linux/amd64):

```text
BenchmarkDataTableView5k-8      1350    880385 ns/op   134808 B/op   3008 allocs/op
BenchmarkDataTableSetRows5k-8  31422     51688 ns/op   168772 B/op    100 allocs/op
```

`View` renders only the visible 40-row window regardless of 5,000 rows;
`SetRows` reuses its Bubbles navigation row slice and performs no per-row
allocation after the first capacity growth. The 5k test also asserts that
off-window rows are absent.

### External blockers (not foundation)

At final verification the shared tree is still being edited concurrently by the
API worker. `go build ./...` fails outside the foundation:

```text
go build ./...:
  internal/rpc/subscription_service.go: unknown field ActiveNodeAffected /
    ActiveNodeId in kurclv1.RemoveSubscriptionResponse
  internal/daemon/status.go: undefined: time
  internal/daemon/reconcile.go: undefined: core.ReasonNoAvailable
```

These failures are in files owned by other workers and were not modified by the
foundation. `go test ./internal/tui/...`, `go test -race ./internal/tui/...`
and `go vet ./internal/tui/...` pass; the four foundation packages also pass
independently with `-count=1`.

## 4. Tests added

- `theme`: exact TUI_SPEC palette, ANSI-256 mapping, all variants, no ANSI in
  no-color, ASCII borders, status semantics, light/dark distinctness, detection.
- `layout`: all required sizes (`60×18`, `72×24`, `80×24`, `100×30`, `120×40`,
  `150×70`, `40×12`), 95→96 and 119→120, wide ratio/detail cap, compact/narrow
  single pane, safe mode, footer line breakpoints, overlay fit/fullscreen,
  scroll helpers, adaptive column allocation and tiny widths.
- `keymap`: Tab focus (not page), 1–5 pages, Enter inspect, `s` select,
  page-owned `R`/`f`/`Space`/`End`, navigation resolution, modal/text key
  ownership, force quit, contextual help, disabled hints, overrides.
- `components`: sanitization (CSI/OSC/DCS/C0/C1/bidi/invalid UTF-8/CRLF),
  grapheme clipping (CJK/combining/emoji), exact panel/table/footer/dialog
  dimensions, all-theme render bounds, no ANSI in no-color, focus vs active
  row colors/markers, multiline error wrapping and scroll, reduced motion,
  real progress counts, sparkline gaps, 5k visible-only rendering.

## 5. Known limitations / notes

- This phase intentionally does **not** implement root, pages, viewmodel,
  protobuf projection, daemon RPC, fixtures or real screenshots; those belong to
  the root/pages/verification workers. Foundation-only screenshots were not
  produced.
- `components.TextDialog` is a pure view model: root owns the Bubbles
  `textinput`, validation, masking/reveal and secret-buffer clearing.
- `DataTable` exposes the active dot independently; pages should also render
  `theme.ActiveLabel(true)` (`● ACTIVE`/`* ACTIVE`) in detail/state cells where
  the word is required.
- At 196 columns the 44-column detail cap intentionally wins over a 72% main
  ratio; this follows DESIGN's explicit cap. At 120–150 the main ratio is
  within 65–73%.
- `github.com/charmbracelet/x/ansi` is imported directly although `go.mod`
  currently marks it indirect. No `go.mod` edit was made; the pinned module is
  already in the graph and builds/tests pass.
- ANSI-16 mapping is a basic-colour approximation; DESIGN specifies exact
  ANSI-256 fallbacks, which are implemented and tested.
