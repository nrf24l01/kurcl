# Foundation review — theme/layout/components/keymap

**Reviewed:** `c28796e` (foundation), `ddc5fef` (ASCII wrapped-block tail).
**Re-reviewed:** `ef0fdbe` (P1/P2 fixes), `437d2cf` (SetRows benchmark),
`973cd91` (report status), `ba28659` (P3 R1–R4 closure). Scope only:
`internal/tui/{theme,layout,components,keymap}`, `foundation-contract.md` and
`foundation-report.md`. Root, pages, viewmodel, protobuf, daemon, fixture-boundary
and WIP API code were not reviewed.

**Final verdict: prior P1, P2 and P3 findings are closed in the scoped
foundation. No open foundation blocker remains.** The foundation is suitable for
page integration. This is not a PNG/PTY visual acceptance claim; visual
acceptance remains for the later verification phase.

## Evidence at `ba28659`

Scoped commands only; no root/fixture/self-assignment checks were run as
findings (those remain WIP/unrelated per the review instruction).

```sh
go test -count=5 ./internal/tui/theme ./internal/tui/layout \
  ./internal/tui/keymap ./internal/tui/components
# PASS (all four packages)

go test -race -count=1 ./internal/tui/theme ./internal/tui/layout \
  ./internal/tui/keymap ./internal/tui/components
# PASS (all four packages)

go vet ./internal/tui/theme ./internal/tui/layout \
  ./internal/tui/keymap ./internal/tui/components
# PASS (no diagnostics)

go test -race -count=1 ./internal/tui/...
# PASS (all TUI packages, including root/pages/fixtures/forms/viewmodel)
```

Benchmarks at `ba28659` (`i3-12100F`, linux/amd64):

```text
BenchmarkDataTableView5k-8             1074    987833 ns/op   138456 B/op   3236 allocs/op
BenchmarkDataTableSetRows5k-8        324320      4240 ns/op        0 B/op      0 allocs/op
BenchmarkDataTableSetRows5kReorder    50596     24074 ns/op    85908 B/op     70 allocs/op
BenchmarkDataTableSetRows5kResize     33969     35192 ns/op   207264 B/op     51 allocs/op
```

Temporary scoped probes (removed after review; no implementation edits) also
confirmed: Logs `End` advertised once as follow and `G` still routes to
`nav.bottom`; Shift+Tab appears in default and primary hints; ASCII tails are the
unparameterized default; `TruncateMiddleTheme` returns `...` for `ProfileNone`
and `…` for truecolor at exact width; same-count reorder keeps the selected ID
and moves/restores the cursor.

API surface: `ef0fdbe..ba28659` removes no exported declarations. Additions are
`TruncateMiddleTail` and `TruncateMiddleTheme`; `WrapBlock`/`TruncateMiddle`
defaults changed from Unicode to ASCII. No layout or theme files changed in
`ba28659`, and no root-owned file was edited by the foundation change.

## Prior findings — final disposition

| Prior | Status at `ba28659` | Evidence |
|---|---|---|
| P1-1 unfocused table rows lost semantic styles | **Closed** | `components/table.go:349-358` applies semantic foreground to every row; focused rows combine it with `RowFocused` raised background. `TestReviewTableUnfocusedSemanticStyles`, `TestReviewFocusedRowKeepsSemanticContrast`. |
| P1-2 ANSI-16 muted/raised 1:1 contrast | **Closed** | `theme/palette.go:179-205`: dark raised `4`/muted `7`/text `15`; light raised `15`/muted `8`. `TestANSI16FallbackTokensAreDistinct`, `TestReviewANSI16ContrastAndTokens`; all status tokens on raised ≥3:1 (dark danger 4.00, light muted 3.95). |
| P2-3 no-color TextDialog Unicode border | **Closed** | `components/dialog.go:162` uses the theme panel border; `ProfileNone` renders ASCII `+ - \|`. `TestReviewNoColorTextDialogASCIIBorder`. |
| P2-4 EmptyState clipped mandatory actions | **Closed** | `components/feedback.go:104-130` reserves the action row and scrolls the body via `WrapBlockTail`; `EmptyStateSpec.Scroll` added. `TestReviewEmptyStateReservesActions`; actions survive offsets 0/1/5/99 and a `30×2` region. |
| P2-5 help not focus-aware / invalid actions / edit / `?` route | **Closed** | `keymap/bindings.go:536-613`: focus branches, enabled predicate applied to modal groups, help modal advertises routable `esc`/`?`, Settings no `e edit`, Nodes only contract keys, dedupe. `TestReviewKeymapFocusAwareAndReadOnly`, `TestHintsAreContextual`. |
| P2-6 dialogs ignored 20-line cap | **Closed** | `components/dialog.go:23-41,87-99,155-185`: max `72×20`, clamp to `W-4`/`H-4`, centred via `OverlayRect`; fullscreen only below `60×18`. Verified `120×40` long content → `{X:24 Y:10 W:72 H:20}`, not fullscreen; `60×18` centred; `59×18`/`60×17` fullscreen; both dialogs scroll. |
| P2-7 tiny panel bypassed sanitization | **Closed** | `components/panel.go:83-89` sanitizes title/body before the fallback `FitBlock`. `TestReviewTinyPanelSanitizes`. |
| P2-8 SetRows O(n) allocation claim | **Closed** | `components/table.go:95-128` updates Bubbles only on count change or real cursor move; stable-ID scan remains O(n). Steady state is measured `0 B/op, 0 allocs/op` with same count/ID/index. |
| P3-9 no-color active pill lost `*` | **Closed** | `components/status.go:38-45` renders `* ACTIVE`. `TestReviewStatusPillNoColorActive`. |
| P3-10 no compact node column policy | **Closed** | `layout/columns.go:218-226` adds `NodeColumnsCompact()` (name/state/ping); verified at 40/60/72/95. `TestNodeColumnsCompactPolicy`, `TestReviewNodeColumnsCompact`. |
| P3-11 contract/report wording | **Closed** | Contract no longer duplicates `FullHelpFor`, documents focus-aware help, ASCII helpers, `EmptyState.Scroll`, compact columns and the same-index benchmark caveat. |

## P3 R1–R4 closure detail

### R1 — Logs duplicate `End` hint — closed

`internal/tui/keymap/bindings.go:525-534,536-555,594-613`
and `TestLogsHelpDoesNotDuplicateEnd` (`keymap_test.go:172`).

`navigationForPage(PageLogs)` omits `ActionBottom`, so help advertises `end` once
as `follow`; `MatchPage(End, Logs)` still resolves to `ActionFollow`, and `G`
still resolves to `ActionBottom` on Logs. Probe at `ba28659`: default, nav,
primary and actions focus each advertise exactly one `End`/follow; `G` routes to
`nav.bottom`. `End` is not advertised in detail focus (detail help is
navigation/back only), which is consistent with page ownership. `G` is no longer
listed in Logs help because the same action binds `End`; this is an intentional
tradeoff, not an invalid hint.

### R2 — SetRows 0-allocation wording and reorder benchmark — closed

`internal/tui/components/table.go:95-128`,
`table_bench_test.go:45-120`, `TestDataTableReorderKeepsSelectedIDAndMovesCursor`,
`BenchmarkDataTableSetRows5kReorder`; wording updated in the contract/report.

The steady-state claim is now scoped to same row count, same selected ID **and
same index**: measured `0 B/op, 0 allocs/op` with a ~4.2 µs O(n) ID scan.
A same-count reorder that moves the selected ID to a new index is measured
honestly at `85908 B/op, 70 allocs/op`; the cursor follows the ID and restores
correctly when the order returns. Changing row count remains
`207264 B/op, 51 allocs/op`. No universal O(1) claim remains.

### R3 — Shift+Tab advertised — closed

`internal/tui/keymap/bindings.go:536-613` and
`TestPrimaryHelpAdvertisesBothFocusDirections` (`keymap_test.go:205`).

Default, primary and detail groups include `ActionFocusPrev`; normal hints may be
width-truncated by the footer, expanded help always contains both. Probe at
`ba28659`: Nodes default and primary hints each contain `tab` and `shift+tab`;
the test asserts this for all five pages in both hint and full-help form.

### R4 — ASCII helper defaults and additive theme helper — closed

`internal/tui/components/text.go:282-360`,
`TestReviewHelpersASCIIByDefault`, `TestReviewTruncateMiddleThemeExplicit`.

Unparameterized `WrapBlock`/`TruncateMiddle` use `...`; `WrapBlockTail`'s empty
tail is `...`. `TruncateMiddleTheme(t, ...)` and `TruncateMiddleTail(..., tail)`
are additive, use `Theme.Symbols.Ellipsis` only when the caller passes a theme,
and keep exact display width. No global mutable theme was introduced; `text.go`
imports the theme type and holds no package-level theme value. Probe:
`TruncateMiddle(...,10)` → `abc...wxyz`; `TruncateMiddleTheme(NoColor)` →
`abc...wxyz`; `TruncateMiddleTheme(Dark)` → `abcd…vwxyz`; both width 10.

## Compliance / quality summary (final, scoped)

| Area | Assessment |
|---|---|
| Theme tokens | **Pass.** Exact TUI_SPEC dark/light values, exact DESIGN ANSI-256 indices, eight variants, detection for preference/background/NO_COLOR/dumb/ANSI. |
| Theme contrast | **Pass.** ANSI-16 muted/raised distinct; all status-on-raised ≥3:1. Dark ANSI-16 shares `14` for accent/info but words carry semantics. |
| Layout | **Pass, unchanged at `ba28659`.** Seven-size matrix, 95→96/119→120, micro sizes, footer bottom alignment, split minimums/cap and compact columns all verified. |
| Component geometry | **Pass.** Exact bounds; dialogs `72×20` max, centred; border/padding accounting does not overflow. |
| Text safety | **Pass.** CSI/OSC/DCS/C0/C1/bidi/invalid UTF-8 stripped; grapheme-aware clipping; tiny-panel fallback sanitized; generated helper tails ASCII by default. |
| DataTable | **Pass.** Semantic styling on all rows, focused raised background, independent `●` active marker, Bubbles navigation, stable-ID cursor, nearest-survivor fallback, visible-window rendering, honest allocation benchmark. |
| Dialogs/overlays | **Pass.** Cap/centring/threshold-only fullscreen/internal scroll, ASCII no-color input border, Cancel default, pending disables confirm, no append-below-screen. |
| Keymap/help | **Pass.** `1–5`, Tab/Shift+Tab focus, Enter inspect, `s` select, page-owned keys, modal/text ownership, `?` help route, Settings read-only, Nodes contract keys, no duplicate Logs `End`, `G` still routes. |
| API compatibility | **Pass.** No exported removals in the reviewed range; only additive helpers and scoped behavior changes. |
| Architecture boundary | **Pass.** Foundation imports only Charm plus stdlib; no daemon/core/proto/SQLite/viewmodel dependency, no hardcoded ANSI output. |
| Performance | **Pass.** `View` 5k ≈0.99 ms and visible-row only; steady-state `SetRows` 0 B/op/0 allocs; reorder 70 allocs; resize 51 allocs. All claims scoped to measured cases. |
| Test evidence | **Sufficient for foundation integration.** Scoped `-count=5`, `-race`, `vet` and all-TUI race pass; regression tests cover every prior finding and P3 residual. |

No root/page, API, daemon, fixture-boundary or missing-spec-page findings are
included. No PNG/PTY screenshots were produced or claimed; visual acceptance is
not asserted.
