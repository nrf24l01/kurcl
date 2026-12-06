# Kurcl TUI foundation contract

Status: **published for root/pages integration**. Owner: foundation subagent.
Scope: `internal/tui/theme`, `internal/tui/layout`, `internal/tui/components`,
`internal/tui/keymap`, plus this contract and the foundation report.

This package set is independent of the daemon, protobuf, `internal/core`,
SQLite and `internal/core/mihomo`. It contains only pure view models, pure
geometry and pure render functions. Root/pages may import these packages; they
must not import the old flat `internal/tui` presentation files into the new UI.

## Import paths

```go
import (
    "github.com/Technik12345/kurcl/internal/tui/theme"
    "github.com/Technik12345/kurcl/internal/tui/layout"
    "github.com/Technik12345/kurcl/internal/tui/components"
    "github.com/Technik12345/kurcl/internal/tui/keymap"
)
```

The pinned stack is used directly: `charm.land/bubbletea/v2`,
`charm.land/bubbles/v2`, `charm.land/lipgloss/v2` and
`github.com/charmbracelet/x/ansi`.

## Theme (`internal/tui/theme`)

```go
type Mode int
const (
    ModeDark Mode = iota
    ModeLight
)

type Profile int
const (
    ProfileTrueColor Profile = iota
    ProfileANSI256
    ProfileANSI16
    ProfileNone
)

type Status int
const (
    StatusNeutral Status = iota
    StatusInfo
    StatusSuccess
    StatusWarning
    StatusDanger
    StatusMuted
)

type Options struct {
    Mode          Mode
    Profile       Profile
    ReducedMotion bool
}

type Theme struct {
    Mode          Mode
    Profile       Profile
    ReducedMotion bool
    Palette       Palette
    Styles        Styles
    Symbols       Symbols
}

func New(opts Options) Theme
func DefaultOptions() Options
func DarkTheme() Theme
func LightTheme() Theme
func ANSI256Theme(mode Mode) Theme
func ANSI16Theme(mode Mode) Theme
func NoColorTheme(mode Mode) Theme
func AllVariants() []Theme

type DetectInput struct {
    Preference string
    BackgroundDark *bool
    NoColor bool
    Term, ColorTerm string
    ANSI256, ANSI16 bool
}
func Detect(DetectInput) Options

func (t Theme) IsNoColor() bool
func (t Theme) StatusStyle(s Status) lipgloss.Style
func (t Theme) StatusSymbol(s Status) string
func (t Theme) ActiveLabel(active bool) string   // "● ACTIVE" / "* ACTIVE" / ""
func (t Theme) FocusMarker(focused bool) string  // "›" / ">" / " "
func (t Theme) ActiveMarker(active bool) string  // "●" / "*" / " "
```

`theme.DarkHex` and `theme.LightHex` expose the exact TUI_SPEC §2.1 values.
`Theme.Palette` is resolved for the requested profile; `Surface` stays
terminal-native in the styles (the UI does not paint the whole terminal).
`Theme.Styles` is the only source of colour-bearing Lip Gloss styles. Screens
may add dimensions/alignment to those styles but must not create their own
colours or hardcode ANSI.

Key style fields: `Title`, `Section`, `Label`, `Value`, `Muted`, `Accent`,
`Success`, `Warning`, `Danger`, `Info`, `Panel`, `PanelFocused`, `PanelTitle`,
`TabActive`, `TabInactive`, `TableHeader`, `TableRow`, `RowFocused`,
`FocusMarker`, `ActiveMark`, `Footer`, `FooterNotification`, `FooterKey`,
`FooterDesc`, `Dialog`, `Button*`, `Toast`, `ErrorBanner`, `FieldLabel`,
`FieldValue`, `Spinner`, `Progress`, `ProgressEmpty`, `ScrollHint`.

`ProfileNone` uses ASCII borders/symbols and emits no ANSI bytes at all
(no colour, bold, underline or reverse); hierarchy comes from words, brackets
and markers. `ProfileANSI256` uses the exact indexed fallback mapping in
`DESIGN.md` §2.3. `ProfileANSI16` is a high-contrast basic-colour approximation
(DESIGN specifies no exact ANSI-16 table): dark uses raised `4`, text `15`,
muted `7`; light uses raised `15`, text `0`, muted `8`. Muted and raised are
never the same index, and muted-on-raised contrast is >= 3:1. Light and dark
variants are both supported.

## Layout (`internal/tui/layout`)

`layout.Compute(w, h)` is the only geometry entry point. Root must pass
`tea.WindowSizeMsg.Width/Height` (or the current authoritative size) on every
resize. Layout is pure and deterministic.

```go
type Rect struct { X, Y, W, H int }
func (r Rect) Right() int
func (r Rect) Bottom() int
func (r Rect) Empty() bool
func (r Rect) Inset(top, right, bottom, left int) Rect
func (r Rect) Clamp(w, h int) Rect

type Size struct { W, H int }

type Mode int
const (
    ModeMinimal Mode = iota // <60 columns or <18 rows
    ModeNarrow              // 60-71
    ModeCompact             // 72-95
    ModeStandard            // 96-119
    ModeWide                // >=120
)

type HeightClass int
const (
    HeightTiny HeightClass = iota // <18
    HeightEssential               // 18-23
    HeightCompact                 // 24-35
    HeightExpanded                // >=36
)

type Layout struct {
    Size Size
    Mode Mode
    Height HeightClass

    Inset int
    Gap   int

    Header Rect
    Tabs   Rect
    Divider Rect
    Content Rect

    Body Rect
    Main Rect
    Detail Rect
    HasDetail bool
    DetailFull bool

    FooterSeparator Rect
    Footer Rect
    Notification Rect
    Help Rect

    ShowTabs bool
    Minimal  bool
}

func Compute(w, h int) Layout
func Center(termW, termH, contentW, contentH int) Rect
func OverlayRect(termW, termH, desiredW, desiredH, margin int) (Rect, bool)
func VisibleRows(rectH, headerH int) int
func ClampScroll(offset, total, visible int) int
func EnsureVisible(offset, selected, total, visible int) int
func Ratio(part, total int) int
```

Breakpoints are exactly `120`, `96`, `72`, `60`; height classes at `36`,
`24`, `18`. Wide splits are 30% detail clamped to 28–44 columns (main gets the
remainder; the detail cap wins on very wide terminals). Standard splits only
when `MinMain=48` and `MinDetail=24` fit. Compact/narrow use one pane and set
`DetailFull=true`; below 60 columns or 18 rows `Minimal=true`, tabs are hidden
and the footer is one line. Footer is always bottom-aligned: two lines at
`height >= 24`, one line below that, and the shell never renders below `h`.

Column allocation:

```go
type Align int
const (AlignLeft Align = iota; AlignRight; AlignCenter)

type ColumnSpec struct {
    Key, Title string
    Min, Preferred, Max int
    Flexible bool
    Priority int // lower = more important; highest is dropped first
    Align Align
}
type Column struct { ColumnSpec; Width int; Visible bool }

func AllocateColumns(available int, specs []ColumnSpec, gap int) []Column
func NodeColumns() []ColumnSpec
func NodeColumnsCompact() []ColumnSpec // 72-95: name, health, ping only
func SubscriptionColumns() []ColumnSpec
```

## Keymap (`internal/tui/keymap`)

`keymap.Default()` is the single typed binding source. `Action` values are
semantic; pages route keys with `MatchPage`, modals with `MatchModal`, text
fields with `MatchText` **after** the Bubbles textinput has had printable keys.

```go
type Action string
type Scope string
type Binding struct {
    Action Action
    Keys []string
    KeyLabel string
    Desc string
    Scope Scope
}

type KeyMap struct{ /* ... */ }
func Default() KeyMap

func (k KeyMap) Binding(a Action) key.Binding
func (k KeyMap) Has(a Action) bool
func (k KeyMap) Matches(msg tea.KeyPressMsg, a Action) bool
func (k KeyMap) Match(msg tea.KeyPressMsg) (Action, bool)
func (k KeyMap) MatchPage(msg tea.KeyPressMsg, page Page) (Action, bool)
func (k KeyMap) MatchModal(msg tea.KeyPressMsg) (Action, bool)
func (k KeyMap) MatchText(msg tea.KeyPressMsg) (Action, bool)

func (k KeyMap) TableKeyMap() table.KeyMap
func (k KeyMap) ViewportKeyMap() viewport.KeyMap

func (k KeyMap) WithOverrides(overrides map[Action][]string) KeyMap
func (k KeyMap) WithBindings(bs ...Binding) KeyMap
func (k KeyMap) WithDisabled(actions ...Action) KeyMap

func (k KeyMap) Hints(actions []Action) []key.Binding
func (k KeyMap) HintsEnabled(actions []Action, enabled func(Action) bool) []key.Binding
func (k KeyMap) FullHelp(groups [][]Action) [][]key.Binding

type Page int
const (
    PageOverview Page = iota
    PageNodes
    PageSubscriptions
    PageLogs
    PageSettings
)
func (p Page) String() string
func (p Page) Action() Action

type Focus int
const (
    FocusNone Focus = iota
    FocusNav
    FocusPrimary
    FocusDetail
    FocusActions
    FocusText
    FocusModal
)
const FocusInput = FocusText // compatibility alias

type ModalKind int
const (
    ModalNone ModalKind = iota
    ModalConfirm
    ModalAddSubscription
    ModalEditSubscription
    ModalNodeDetail
    ModalHelp
    ModalTextDetail
    ModalFullScreenDialog
)
type Modal = ModalKind
const ModalText = ModalTextDetail // compatibility alias

type Context struct {
    Page Page
    Focus Focus
    Modal ModalKind
    TextInput bool
}

func (k KeyMap) HintsFor(ctx Context, enabled func(Action) bool) []key.Binding
func (k KeyMap) FullHelpFor(ctx Context, enabled func(Action) bool) [][]key.Binding
```

Contract rules encoded by the defaults:

- `1`–`5` switch pages; `Tab`/`Shift+Tab` move focus; **Tab never switches
  pages**.
- `Enter` is `ActionInspect`; it never selects a production node.
- `s` is `ActionSelectNode` on the Nodes page.
- `R` is reconnect on Overview and refresh-all on Subscriptions; `r` is
  refresh on Subscriptions. `MatchPage` resolves page ownership first.
- `q` quits only when no modal/text input owns the keyboard. `Ctrl+C` is
  always available to root as force-quit.
- Modal confirm owns `y`/`enter` and `n`/`esc`; text modal owns
  `enter`/`tab`/`esc`. Root must route all non-emergency keys to the modal.
- `HintsFor` omits invalid actions and disabled bindings; it never produces a
  long global list of actions that do nothing on the current page.
- Help is focus-aware: `FocusDetail` shows scrolling/back instead of table
  actions, `FocusActions` shows action/field navigation, and modal branches own
  their keys. `FullHelpFor` applies the same `enabled` predicate to modal
  groups, so disabled/pending confirm actions never appear.
- Primary/default and detail help advertise both `Tab` (focus next) and
  `Shift+Tab` (focus previous); normal footer help may truncate them by width,
  expanded help always includes both.
- On Logs, `End` is owned by `ActionFollow`; the help groups omit
  `ActionBottom` so they never advertise a second, invalid `End` meaning. `G`
  still reaches bottom through `MatchPage`.
- Settings help does not advertise `e edit` (settings are deliberately
  read-only in this release; DESIGN §8.2). Nodes help contains only the
  contract keys (`Enter`, `s`, `t`, `T`, `/`, `f`, `o`, navigation), not
  `a`/`Space`/`r`.
- A help overlay advertises `esc` and `?` to close, and `MatchModal` returns
  `ActionHelp` for `?`, so the advertised route is actually deliverable.
- Navigation keys (`j/k`, arrows, PgUp/PgDn, g/G) resolve through
  `MatchPage`; page-owned actions win first (for example `End` follows logs).

## Components (`internal/tui/components`)

All components are pure functions/structs. `Rect`/`Width`/`Height` are
authoritative; every renderer returns at most the requested cell bounds and
normalises external text. Composed ANSI (for example styled buttons in a panel
footer) must be marked trusted (`FooterRaw`) or passed as `Body`; raw external
text must be sanitized first.

### Text safety and clipping

```go
func SanitizeLine(s string) string
func SanitizeMultiline(s string) string
func SanitizeLines(lines []string) []string
func CellWidth(s string) int
func Clip(s string, width int) string
func ClipTail(s string, width int, tail string) string
func Pad(s string, width int) string
func FitLine(s string, width int) string
func FitBlock(s string, width, height int) string
func Wrap(s string, width int) string
func WrapBlock(s string, width, height, offset int) string // ASCII "..." tail
func WrapBlockTail(s string, width, height, offset int, tail string) string
func ScrollBlock(s string, width, height, offset int) string
func TruncateMiddle(s string, width int) string // ASCII "..." tail
func TruncateMiddleTail(s string, width int, tail string) string
func TruncateMiddleTheme(t theme.Theme, s string, width int) string // Theme.Symbols.Ellipsis
func Lines(s string) int
```

Sanitization strips CSI/OSC/DCS/C1/C0, invalid UTF-8, bidi/zero-width
overrides, normalises CR/CRLF, and expands tabs in multiline text. Clipping is
grapheme/display-cell aware (`x/ansi`) and never uses byte length. CJK,
combining marks and emoji are not split.

Unparameterized `WrapBlock`/`TruncateMiddle` use the ASCII `...` tail so a
`ProfileNone` page cannot leak a generated Unicode ellipsis. Theme-aware callers
pass `Theme.Symbols.Ellipsis` explicitly to `WrapBlockTail`/
`TruncateMiddleTail` or call `TruncateMiddleTheme(t, ...)`; components already
do this. There is no global mutable theme.

### Shared components

```go
type PanelSpec struct {
    Rect layout.Rect
    Title, Subtitle, Body, Footer string
    Focused bool
    NoBorder bool
    Status theme.Status
    PaddingH, PaddingV int // 0 = default 1/0; negative = 0
    WrapBody bool
    Scroll int
    FooterRaw bool
}
func BoundedPanel(t theme.Theme, spec PanelSpec) string
func Panel(t theme.Theme, spec PanelSpec) string // alias
func PanelInner(rect layout.Rect, paddingH, paddingV int, noBorder bool) layout.Rect

type SectionHeaderSpec struct { Width int; Title, Detail, Right string; Focused bool }
func SectionHeader(t theme.Theme, spec SectionHeaderSpec) string

type StatusPillSpec struct { Label string; Status theme.Status; Active bool; Width int; Brackets, Focused bool }
func StatusPill(t theme.Theme, spec StatusPillSpec) string

type KeyHintSpec struct { Keys, Description string; Enabled bool; Width int }
func KeyHint(t theme.Theme, spec KeyHintSpec) string

type Tab struct { ID, Label, ShortLabel string; Number int; Disabled bool; Badge string }
type TabBarSpec struct { Width int; Tabs []Tab; Active int; Compact, Focused bool }
func TabBar(t theme.Theme, spec TabBarSpec) string

type MetricSpec struct { Label, Value, Unit string; Status theme.Status; Width int; Focused bool }
func Metric(t theme.Theme, spec MetricSpec) string

type DetailFieldSpec struct {
    Label, Value string
    Width, LabelWidth int
    Status theme.Status
    Wrap bool
}
func DetailField(t theme.Theme, spec DetailFieldSpec) string

type ToastSpec struct { Width int; Message, Detail string; Status theme.Status; Visible bool }
func Toast(t theme.Theme, spec ToastSpec) string

type LoadingStateSpec struct {
    Rect layout.Rect
    Message, Detail string
    Pending bool
    SpinnerView string
    ReducedMotion bool
    Progress *Progress
}
type Progress struct { Completed, Total, Width int; Label string }
func LoadingState(t theme.Theme, spec LoadingStateSpec) string

type ActionKind int
const (ActionSecondary ActionKind = iota; ActionPrimary; ActionDanger)
type Action struct {
    ID, Label string
    Kind ActionKind
    Enabled bool
    DisabledReason string
}

type EmptyStateSpec struct {
    Rect layout.Rect
    Title, Message string
    Status theme.Status
    Actions []Action
    Focus int
    Scroll int // caller-owned body offset; action row is always reserved
}
func EmptyState(t theme.Theme, spec EmptyStateSpec) string

type ErrorBannerSpec struct {
    Rect layout.Rect
    Title, Message, Detail string
    Status theme.Status
    Actions []Action
    Focus int
    Scroll int
}
func ErrorBanner(t theme.Theme, spec ErrorBannerSpec) string

type FooterSpec struct {
    Rect layout.Rect
    Notification string
    NotificationStatus theme.Status
    Hints []key.Binding // pass km.Hints(...) or km.HintsFor(...)
    Right string
    Compact bool
}
func Footer(t theme.Theme, spec FooterSpec) string

type SplitPaneSpec struct {
    Rect, MainRect, DetailRect layout.Rect
    Main, Detail string
    Gap int
}
func SplitPane(spec SplitPaneSpec) string
func SplitRects(rect layout.Rect, detailW, gap int) (main, detail layout.Rect)

type SparklineSpec struct {
    Width, Height int
    Samples []float64
    Missing []bool
    Max float64
    ASCII bool
}
func Sparkline(t theme.Theme, spec SparklineSpec) string
```

### DataTable adapter

```go
type TableColumn = layout.ColumnSpec
type TableCell struct { Text string; Status theme.Status; Align layout.Align; Muted bool }
type TableRow struct {
    ID string
    Cells []TableCell
    Active, Disabled bool
    Pending bool // static in-row marker; no animation
}

type DataTableOption func(*DataTable)
func WithTableEmpty(text string) DataTableOption
func WithTableHeader(show bool) DataTableOption
func WithTableFocused(focused bool) DataTableOption

func NewDataTable(cols []TableColumn, opts ...DataTableOption) DataTable
func (d DataTable) WithRows(rows []TableRow) DataTable
func (d *DataTable) SetRows(rows []TableRow)
func (d DataTable) WithRect(r layout.Rect) DataTable
func (d DataTable) WithFocused(focused bool) DataTable
func (d DataTable) Focus() DataTable
func (d DataTable) Blur() DataTable
func (d DataTable) Focused() bool
func (d DataTable) Width() int
func (d DataTable) Height() int
func (d DataTable) Cursor() int
func (d DataTable) SelectedID() string
func (d DataTable) SelectedRow() (TableRow, bool)
func (d DataTable) Rows() []TableRow
func (d DataTable) Columns() []TableColumn
func (d *DataTable) SetCursor(n int)
func (d DataTable) Update(msg tea.Msg, km keymap.KeyMap) (DataTable, tea.Cmd)
func (d DataTable) View(t theme.Theme) string
```

The adapter uses a Bubbles `table.Model` for navigation semantics, but renders
its own visible window (header + `height-1` rows). It reserves a 2-cell leading
marker column: focus `›`/`>` and independent active `●`/`*`. The focused row
receives a full-row raised background; in no-color mode it is distinguished by
the leading `>` marker only (no ANSI, bold or underline). Semantic cell
status/muted/disabled foregrounds apply to every row, focused or not, and are
combined with the raised background for the focused row. Active color remains
visible independently. Cursor is restored by stable `ID` across `SetRows`; a
missing ID falls back to the nearest surviving index. One scroll mechanism (the
adapter's top offset) serves the table; do not nest it in another viewport.

`SetRows` only updates the Bubbles navigation model when the row count changes
or the cursor actually moves. A steady-state snapshot with the same row count,
same selected ID **and same index** allocates nothing (benchmarked 0 B/op); it
still restores the cursor with an O(n) stable-ID scan. A same-count reorder that
moves the selected ID to a new index calls Bubbles `SetCursor` and allocates its
navigation window (~70 allocs/update at 5k rows,
`BenchmarkDataTableSetRows5kReorder`). Changing the row count costs Bubbles'
transient O(n) navigation re-render (`BenchmarkDataTableSetRows5kResize`). None
of these are claimed as universal O(1).

### Dialogs / overlays

```go
type Overlay struct {
    Content string
    Rect layout.Rect
    Fullscreen bool
}
func RenderOverlay(background string, ov Overlay, termW, termH int) string

type DialogFocus int
const (DialogFocusCancel DialogFocus = iota; DialogFocusConfirm)

type ConfirmDialogSpec struct {
    TermW, TermH int
    Title, Message, Detail string
    ConfirmLabel, CancelLabel string
    Destructive bool
    Focus DialogFocus
    Pending bool
    ReducedMotion bool
    SpinnerView string
    Scroll int
}
func ConfirmDialog(t theme.Theme, spec ConfirmDialogSpec) Overlay

type TextDialogSpec struct {
    TermW, TermH int
    Title, Label, InputView, Placeholder, Help, Error string
    Masked bool
    ConfirmLabel, CancelLabel string
    Focus DialogFocus
    Pending bool
    ReducedMotion bool
    SpinnerView string
    Scroll int
}
func TextDialog(t theme.Theme, spec TextDialogSpec) Overlay
```

Dialogs are centred with Lip Gloss v2 `Layer`/`Compositor` and
`RenderOverlay`. Their geometry follows DESIGN §9.3: width is capped at 72
cells and height at 20 cells (`min(72, W-4)` / `min(20, H-4)`); the body scrolls
inside via `Scroll`. A long message at 120×40 therefore produces a centred,
scrolling ≤20-line dialog, not a full-screen overlay. Only `<60` columns or
`<18` rows use the deterministic full-screen fallback. Dialogs are never
concatenated below a full-height screen. Cancel is the default focus and is
visually distinct from the destructive action. The component renders the actual
focus passed by root; it never invents an action or auto-confirms. Pending
disables the confirm action and keeps Cancel available; `ReducedMotion`
replaces the spinner with a static marker. The text-input box uses the central
theme border, so `ProfileNone` renders ASCII `+ - |`, not Unicode box drawing.

`TextDialog` takes the root-owned Bubbles `textinput` view as `InputView`; it
never edits or stores text itself. Masking/validation/submission remain root
responsibilities. On cancel/success the root must clear sensitive buffers.

## Root integration checklist

- Build one `theme.Theme` from `tea.BackgroundColorMsg`/profile detection and
  keep it in root state. Pass it to every pure renderer.
- On `tea.WindowSizeMsg`, call `layout.Compute(msg.Width, msg.Height)` and hand
  `Body`/`Main`/`Detail` to pages and components. Resize Bubbles widgets
  (textinput/viewport/table) from those rectangles, not from strings.
- Render `Header`/`Tabs`/`Divider`/`Body`/`FooterSeparator`/`Footer` in that
  order and assert the final block is exactly `w x h`.
- Route keys: modal first (`MatchModal`), text input first for printable keys
  then `MatchText`, otherwise `MatchPage`. Do not dispatch global actions while
  a modal/text input owns input.
- Keep scroll state in root/pages and pass offsets into `WrapBlock`,
  `EmptyStateSpec.Scroll`, `ErrorBanner.Scroll`, dialogs, and Bubbles
  viewports. Components never own timers, goroutines, RPC or animation.
- Help is a modal layer: route all non-emergency keys to `MatchModal`, where
  `?` returns `ActionHelp` and `Esc` returns `ActionDeny`; the root closes the
  help overlay on either. Do not let `?` shrink the page body.
- Never derive proxy health from RPC connectivity, never fabricate rows,
  progress, traffic or test results, and never put credentials/URLs in UI
  fixtures.
