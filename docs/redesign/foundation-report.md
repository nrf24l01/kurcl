# Kurcl TUI foundation — implementation report

Status: **working foundation implemented; independent review P1/P2 and P3
closure applied**. Owner: foundation subagent.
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
| Tests | Geometry matrix and 95→96/119→120 boundaries; render bounds/heights/all themes/no ANSI in no-color; semantic unfocused cell styles and focused contrast; ANSI-16 contrast/tokens; focus vs active row; no-color ASCII dialogs; EmptyState action reservation/scroll; focus-aware keymap help; dialog height cap; tiny-panel sanitization; multiline error wrapping/scroll; reduced motion; sanitization/CJK/combining/emoji; keymap context; 5k-row visibility/benchmarks |

### Design alignment decisions

The foundation was checked against the lead's `DESIGN.md` after it appeared and
adjusted where DESIGN is authoritative:

- ANSI-256 fallback indices match DESIGN §2.3 exactly
  (`236/254` raised, `252/235` text, `241/244` muted, `238/250` border,
  `69/25` accent, `42/28` success, `214/130` warning, `203/124` danger,
  `111/61` info). DESIGN has no exact ANSI-16 table; ANSI-16 uses a
  high-contrast basic-colour approximation: dark raised `4`, text `15`, muted
  `7`; light raised `15`, text `0`, muted `8`. Muted and raised are never the
  same index (fixes the former dark 8/8 1:1 contrast bug).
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
- Independent-review fixes: unfocused table rows keep semantic status/muted
  styles; ANSI-16 contrast is legible; no-color dialogs use the central ASCII
  border; `EmptyState` always reserves its action row and accepts `Scroll`;
  help is focus-aware and modal full help respects `enabled`; Settings no
  longer advertises edit and Nodes only advertises contract keys; dialogs are
  capped at 72×20 with internal scrolling; tiny-panel fallback sanitizes;
  steady-state `SetRows` allocates nothing; no-color active pills render
  `* ACTIVE`; `NodeColumnsCompact()` provides the compact policy.
- P3 closure: Logs help no longer advertises a duplicate/invalid `End` (the
  bottom action is omitted because `End` is page-owned by follow); primary,
  default and detail help advertise both `Tab` and `Shift+Tab` (normal help may
  truncate by width, expanded help always includes both); unparameterized
  `WrapBlock`/`TruncateMiddle` default to ASCII `...`, with additive
  `TruncateMiddleTail`/`TruncateMiddleTheme` for explicit
  `Theme.Symbols.Ellipsis`; the `SetRows`
  benchmark wording now distinguishes same-count/same-index (0 allocs) from a
  same-count reorder (~70 allocs/update).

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
layout.NodeColumns() / NodeColumnsCompact() / SubscriptionColumns()

keymap.Default() keymap.KeyMap
keymap.KeyMap.MatchPage(tea.KeyPressMsg, keymap.Page) (keymap.Action, bool)
keymap.KeyMap.MatchModal(tea.KeyPressMsg) (keymap.Action, bool)
keymap.KeyMap.MatchText(tea.KeyPressMsg) (keymap.Action, bool)
keymap.KeyMap.HintsFor(keymap.Context, func(keymap.Action) bool) []key.Binding
keymap.KeyMap.FullHelpFor(keymap.Context, func(keymap.Action) bool) [][]key.Binding

components.BoundedPanel(theme.Theme, components.PanelSpec) string
components.SectionHeader / StatusPill / KeyHint / TabBar / Metric /
components.DetailField / Toast / LoadingState / EmptyState (with Scroll) / ErrorBanner /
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
nested viewport. Semantic cell status/muted/disabled styles apply to unfocused
rows too. This is the documented adapter exception from TUI_SPEC §1.1.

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
go test -count=5 ./internal/tui/theme ./internal/tui/layout \
  ./internal/tui/keymap ./internal/tui/components
```

Result: **PASS** (stable across five runs). The foundation is additive and did
not modify the flat/root package. Whole-tree status is recorded below because
concurrent root work is outside this scope.

### Benchmarks

```sh
go test -run '^$' -bench 'BenchmarkDataTable' -benchmem -count=3 ./internal/tui/components
```

Recorded on this machine (`i3-12100F`, linux/amd64), three runs after the
review fixes:

```text
BenchmarkDataTableView5k-8            956-1004   1074493-1165174 ns/op
                                          138456-138461 B/op   3236 allocs/op
BenchmarkDataTableSetRows5k-8      314910-346952   3986-4750 ns/op
                                          0 B/op   0 allocs/op
BenchmarkDataTableSetRows5kReorder   37005-43068   27732-31050 ns/op
                                      85908 B/op   70 allocs/op
BenchmarkDataTableSetRows5kResize   26055-27958   43918-49331 ns/op
                                     207264 B/op   51 allocs/op
```

`View` renders only the visible 40-row window regardless of 5,000 rows; the 5k
test asserts off-window rows are absent. `SetRows` in steady state (same count,
same selected stable ID **and same index**) performs no Bubbles navigation
update and allocates nothing; it still scans rows to restore the selected ID
(O(n) time, no allocation). A same-count reorder that moves the selected ID to a
new index calls Bubbles `SetCursor` and allocates ~86 KB/70 allocs per update
(`BenchmarkDataTableSetRows5kReorder`). Changing the row count costs Bubbles'
transient O(n) navigation re-render
(`BenchmarkDataTableSetRows5kResize`). The report claims only the measured
cases, not universal O(1).

### Whole-tree status (not foundation)

At final verification:

```text
go test ./internal/tui/...            PASS
go test -race ./internal/tui/...      PASS
go vet ./internal/tui/...             PASS
go build ./internal/tui/...           PASS
go build ./...                        FAILS only in internal/daemon
```

`go build ./...` is currently blocked by a concurrently edited daemon file
outside this scope (`internal/daemon/ops.go` calls `buildNodeWithSelection`
with the wrong arity). No daemon/root/page/proto/`go.mod` file was edited by the
foundation worker; only foundation-owned paths are committed here.

## 4. Tests added

- `theme`: exact TUI_SPEC palette, ANSI-256 mapping, ANSI-16 exact tokens and
  distinct muted/raised foregrounds, all variants, no ANSI in no-color, ASCII
  borders, status semantics, light/dark distinctness, detection.
- `layout`: all required sizes (`60×18`, `72×24`, `80×24`, `100×30`, `120×40`,
  `150×70`, `40×12`), 95→96 and 119→120, wide ratio/detail cap, compact/narrow
  single pane, safe mode, footer line breakpoints, overlay fit/fullscreen,
  scroll helpers, adaptive column allocation, tiny widths and the compact
  `NodeColumnsCompact` policy.
- `keymap`: Tab focus (not page), 1–5 pages, Enter inspect, `s` select,
  page-owned `R`/`f`/`Space`/`End`, navigation resolution, modal/text key
  ownership, force quit, contextual help, disabled hints, overrides.
- `components`: sanitization (CSI/OSC/DCS/C0/C1/bidi/invalid UTF-8/CRLF),
  grapheme clipping (CJK/combining/emoji), exact panel/table/footer/dialog
  dimensions, all-theme render bounds, no ANSI in no-color, focus vs active
  row colors/markers, multiline error wrapping and scroll, reduced motion,
  real progress counts, sparkline gaps, 5k visible-only rendering.
- `components/review_fixes_test.go` reproduces and locks every independent
  review finding: unfocused semantic table styles, focused muted contrast,
  ANSI-16 exact tokens/contrast, no-color ASCII text dialog, EmptyState
  reserved actions and scroll, focus-aware/read-only keymap help and help-close
  routing, 72×20 dialog cap and 40×12 fallback, tiny-panel sanitization,
  steady-state `SetRows` allocations, no-color `* ACTIVE`, and compact node
  columns.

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
- `EmptyStateSpec.Scroll` is additive. Root/pages must own the offset and route
  scroll keys; the component always reserves the action row but cannot know
  which key the root uses to change `Scroll`.
- `TruncateMiddle` now defaults to ASCII `...` so no-color pages cannot leak a
  generated Unicode ellipsis. Pages that want the theme glyph must call the
  additive `TruncateMiddleTail(s, width, t.Symbols.Ellipsis)` or
  `TruncateMiddleTheme(t, s, width)`; no global theme is used. `WrapBlock`
  likewise defaults to ASCII; theme-aware components already call
  `WrapBlockTail` with `t.Symbols.Ellipsis`.
- `NodeColumnsCompact()` is additive; the default `NodeColumns()` remains the
  wide policy and pages choose compact specs at the 72–95 breakpoint.
- Dialog bodies are capped at 20 lines. Callers that need to reveal more must
  pass an increasing `Scroll`; the component does not own key routing.
- At 196 columns the 44-column detail cap intentionally wins over a 72% main
  ratio; this follows DESIGN's explicit cap. At 120–150 the main ratio is
  within 65–73%.
- `github.com/charmbracelet/x/ansi` is imported directly although `go.mod`
  currently marks it indirect. No `go.mod` edit was made; the pinned module is
  already in the graph and builds/tests pass.
- ANSI-16 mapping is a high-contrast basic-colour approximation; DESIGN
  specifies exact ANSI-256 fallbacks, which are implemented and tested. ANSI-16
  muted-on-raised is >=3:1 in both modes; ANSI-256 keeps DESIGN's exact mapping
  (~2.2:1 muted-on-raised) by design.
