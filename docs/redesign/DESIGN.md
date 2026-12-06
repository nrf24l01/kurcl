# Kurcl TUI — authoritative design specification

Status: **authoritative visual/layout/interaction contract** for the TUI
redesign. Implementation must conform to this document and to
`docs/redesign/API-CONTRACT.md`. The companion
`docs/redesign/foundation-contract.md` (owned by the foundation worker) is the
low-level implementation note for theme/layout/components/keymap; where it
differs on semantics, **this document wins**. The plan is
`docs/superpowers/plans/2026-12-06-tui-redesign.md`.

Date: 2026-12-06
Client: `kurctctl tui` (the stale `curclctl` spelling in `TUI_SPEC.md` is not
used anywhere in the product or docs added here).
Terminal cell grid only. No pixels, no HTML, no custom renderer, no nested
Bubble Tea programs for ordinary dialogs.

---

## 1. Design intent

A calm infrastructure console for a long-lived proxy appliance:

- The user usually checks: is the proxy working, which node is active, and is
  failover healthy.
- The interface is keyboard-first, dense but composed, and honest about
  unavailable features.
- One shell, one focus system, one footer. Pages are regions inside the shell,
  never scrolling documents.
- Visual hierarchy comes from alignment, weight, spacing, and a restrained
  semantic palette — not from borders around every label or giant ASCII art.
- Every state is understandable **without color**: words and symbols carry the
  meaning; color is supplementary.
- Empty, error, stopped, blocked, unsupported, and disconnected states are
  visually and textually distinct. No generic “unknown” dump.

Reference quality bar: gh-dash, lazygit, superfile. Do not copy their branding.

---

## 2. Semantic palette and themes

All colors and styles live in `internal/tui/theme`. No screen-local ANSI
strings. Colors apply to bounded surfaces, not the whole terminal background.

### 2.1 Tokens

| Token | Dark truecolor | Light truecolor | Purpose |
|---|---|---|---|
| `surface` | `#11151C` | `#FFFFFF` | Optional panel background |
| `surfaceRaised` | `#1B2330` | `#F1F4F8` | Focused row, modal, active tab |
| `text` | `#E2E8F0` | `#172033` | Primary content |
| `muted` | `#94A3B8` | `#526278` | Secondary labels, timestamps |
| `border` | `#344155` | `#A6B2C2` | Quiet separators |
| `accent` | `#81B7FF` | `#245BB5` | Focus, active nav, interactive text |
| `success` | `#69D9A5` | `#18734B` | Verified healthy/connected |
| `warning` | `#F0C36B` | `#895900` | Degraded, stale, pending |
| `danger` | `#FF818B` | `#B42439` | Failure, unavailable, destructive |
| `info` | `#A5B4FC` | `#4549A4` | Neutral async information |

### 2.2 Theme modes and profiles

The implemented theme contract separates color mode from color profile:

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
    ProfileNone // no color, ASCII glyphs
)

type Options struct {
    Mode          Mode
    Profile       Profile
    ReducedMotion bool
}

func New(Options) Theme
func DarkTheme() / LightTheme() / ANSI256Theme(Mode) / ANSI16Theme(Mode) /
func NoColorTheme(Mode) / AllVariants() Theme
```

`ProfileNone` is the no-color/ASCII mode: no color SGRs, ASCII borders/markers,
status words/symbols. `ProfileANSI256`/`ProfileANSI16` use indexed fallbacks and
never assume truecolor. `ModeLight` is a real variant, not an inverted dark
theme; verify contrast independently.

Detection order:

1. Explicit user/config preference (`ui.theme: auto|dark|light|ansi|ascii`).
2. `tea.BackgroundColorMsg` / terminal background query when available.
3. `NO_COLOR` or `TERM=dumb` → `ModeLight`/`ModeDark` with `ProfileNone`.
4. `COLORTERM=truecolor|24bit` → truecolor; otherwise `ProfileANSI256` (or
   `ProfileANSI16` when only 16 colors are known).

`ReducedMotion` replaces spinners with a static marker and disables optional
transitions.

Huh forms do not get their own visual system. The page-owned form modal
(`internal/tui/forms`) builds a `huh.ThemeFunc` from the same `theme.Theme`
tokens (field title/text/error, focused border, help), so
light/dark/ANSI/no-color stay consistent. Do not use Huh's `ThemeCharm` default
in production. Huh owns only field content; panel, tabs, footer, buttons, focus
ring, status and modal chrome remain ours.

### 2.3 ANSI-16/256 fallback mapping

| Token | ANSI fallback |
|---|---|
| `surface` | terminal default |
| `surfaceRaised` | `236` dark / `254` light |
| `text` | `252` dark / `235` light |
| `muted` | `241` / `244` |
| `border` | `238` / `250` |
| `accent` | `69` / `25` |
| `success` | `42` / `28` |
| `warning` | `214` / `130` |
| `danger` | `203` / `124` |
| `info` | `111` / `61` |

### 2.4 ASCII / no-color rules

- Borders: `+ - |` instead of rounded box drawing.
- Focused row: `>` prefix plus uppercase/`[ ]` markers, not background alone.
- Active node: `* ACTIVE`; non-ASCII mode: `● ACTIVE`.
- Status pills: `[OK]`, `[DEGRADED]`, `[FAIL]`, `[UNKNOWN]`, `[INCOMPAT]`,
  `[DISABLED]`, `[STOPPED]`, `[BLOCKED]`, `[UNSUPPORTED]`, `[NOT RUN]`.
- Spinner: `|/-\` in ASCII; dots in Unicode.
- Sparkline: ` .:-=+*#%@` in ASCII; `▁▂▃▄▅▆▇█` in Unicode.
- Never use dim gray as the only signal for an available command.

### 2.5 Style rules

- Standard outer inset: 1 cell (`0` when width `<60`).
- Inter-panel gap: 1 cell (`2` at `>=120` only if it does not break minimums).
- Panel: `RoundedBorder` (Unicode) or `NormalBorder`/ASCII; border `border`
  inactive, `accent` focused; padding `0,1`; no nested frames around labels.
- Focused table row: full-row `surfaceRaised` + leading `›` (`>` ASCII).
- Active production node: independent `● ACTIVE` / `* ACTIVE`; focused row and
  active node are different concepts and must never be merged.
- Labels left, values aligned; latency/counts/rates right-aligned; units compact
  (`24 ms`, `1.2 MiB/s`, `2m ago`).
- Protocol labels ASCII: `VLESS/XHTTP`, `HY2`, `TROJAN`, `SS`, `TUIC`.
- No flag emoji as the only node identity; Unicode is optional, never required.
- One blank line between major groups, not between every row.
- Large empty datasets stay structurally visible; never fabricate rows.

### 2.6 Untrusted text

All external strings are sanitized before styling:

- strip CSI/OSC/DCS/APC, CR, bell, terminal hyperlinks, and control bytes;
- normalize single-line fields (node name, source, error summary) to one line;
- clip by grapheme/display-cell width (`charmbracelet/x/ansi` or equivalent),
  never by bytes or runes;
- full redacted errors and identifiers remain available in detail/diagnostics
  viewports; never truncate the only copy;
- no raw UUID/password/token/subscription URL in tables, logs, fixtures, or
  screenshots.

---

## 3. Application shell

The shell is present on every page and is not part of page scroll content.

### 3.1 Regions

```text
┌ header ───────────────────────────────────────────────────────────────┐
│ KURCL  1 Overview  2 Nodes  3 Subscriptions  4 Logs  5 Settings  RPC ●  PROXY ● │
├ separator ────────────────────────────────────────────────────────────┤
│ page header: title + page-specific summary/actions                    │
│ body: independently bounded regions                                   │
│                                                                       │
├ separator ────────────────────────────────────────────────────────────┤
│ notification line (transient) or selected-context summary             │
│ contextual key hints                              connection/version  │
└ footer ───────────────────────────────────────────────────────────────┘
```

- Header: brand, tabs, right-aligned RPC and proxy states. Current tab uses bold
  accent + selected surface/underline. Never repeat a long daemon enum in every
  corner.
- Footer: **reserved at the bottom of the terminal**, always rendered before
  body clipping. Two lines when `height >= 24`: notification/context line +
  key-hint/connection line. One line when `height < 24`. Safe mode always keeps
  one line.
- Page content owns its own bounded regions; tables/logs scroll inside them.
  The shell never scrolls as a document.
- Persistent error lives in page content; transient toast never replaces it.
- Separators are 1 cell, `border` color; do not draw a decorative frame around
  the whole screen plus frames around every label.

### 3.2 Geometry algorithm

`tea.WindowSizeMsg` is the sole size source after startup. Every resize
recomputes all visible widgets, including open dialogs.

```go
// Exact API: layout.Compute(w, h int) Layout
type Layout struct {
    Size   Size
    Mode   Mode
    Height HeightClass
    Inset  int
    Gap    int

    Header, Tabs, Divider, Content Rect
    Body, Main, Detail              Rect
    HasDetail, DetailFull           bool
    FooterSeparator, Footer         Rect
    Notification, Help              Rect
    ShowTabs, Minimal               bool
}
```

Rules:

```text
innerW  = max(1, W - 2*Inset)
bodyH   = max(1, H - headerH - separators - footerH)
footerY = H - footerH
```

- `bodyH` is computed from **reserved** header/separator/footer, never from
  measured help text. Expanded help is a modal, not an inline body consumer.
- If `bodyH < 1`, enter safe mode and render a resize notice; never panic.
- All panel child sizes account for border (2) and padding (2) before setting
  Bubbles widget dimensions: `contentW = panelW - 4`, `contentH = panelH - 2`
  (or `panelH - 1` if no bottom padding).
- `layout.Compute` returns a `Layout` that is validated: all rects non-negative,
  `Main`/`Detail` inside `Body`, `Footer` at the bottom, no overlap except gaps.
- `View()` is a pure function of `(model snapshot, layout, theme)`; it must not
  call `layoutComponents` again after `Update`.
- Use `lipgloss.Width/Height` or ANSI-aware cell measurement; never `len(s)`.

### 3.3 Breakpoint matrix

| Width | Mode | Behavior |
|---|---|---|
| `>=120` | Wide | Two-pane where useful; main ~65–72%, detail ~28–35%, detail cap 44; expanded dashboard; full columns; 2-cell inter-panel gap allowed |
| `96–119` | Standard | Compact split only if `main >= 48` and `detail >= 24`; otherwise full-width primary + detail replaces on `Enter`; drop source/age before core metadata |
| `72–95` | Compact | Single primary pane; abbreviated tabs (`1 Over`, `2 Nodes`, `3 Subs`, `4 Logs`, `5 Set`); fewer table columns; detail replaces primary; no charts |
| `60–71` | Narrow | List-based; essentials only; no charts/splits; shortened header; 2-line list rows allowed |
| `<60` or `H<18` | Safe | Minimal status + blocker + next action + one-line footer; no hidden modal trap; resize notice; all mandatory actions reachable via `?`/`q` |

Height modes:

| Height | Mode | Behavior |
|---|---|---|
| `>=36` | Tall | Expanded dashboard, recent activity, traffic chart, more table/log rows |
| `24–35` | Normal | Compact cards, fewer rows, one-line footer allowed |
| `18–23` | Short | Connection status + essential controls; checks compressed; activity hidden; footer 1 line |
| `<18` | Safe | Status + navigation + resize notice only; no split; no modal overlay (use full-screen dialog) |

Boundary tests are mandatory at `119→120` and `95→96`, plus resize while editing.

### 3.4 Column allocation

Do not use hardcoded 50/50. Use minimum, preferred, maximum:

```go
type ColumnSpec struct {
    Key       string
    Min, Pref, Max int
    Flexible  bool
    Align     Align // left/right
}
func AllocateColumns(innerW, gap int, specs []ColumnSpec) ([]int, error)
```

- Allocate required metadata first; distribute remaining space to the flexible
  name/message column.
- If minimums do not fit, drop optional columns in a documented order and put
  them in detail. Never render a column with negative/zero width.
- Table cells clip with ellipsis by display width; full text is in detail.

---

## 4. Page: Overview (default)

### 4.1 Wide connected layout (120×40 target)

```text
 KURCL  1 Overview  2 Nodes  3 Subscriptions  4 Logs  5 Settings     RPC ●  PROXY ●
 ────────────────────────────────────────────────────────────────────────────────
 Overview                                             c Connect   x Disconnect
 ╭─ Connection ───────────────────────────────╮ ╭─ Proxy pool ─────────────────╮
 │ ● CONNECTED                                │ │ 12 healthy   2 degraded      │
 │ Finland 3 · main                 24 ms     │ │ 3 failed     1 incompatible  │
 │ VLESS / XHTTP · TLS                        │ │ 18 nodes from 2 subscriptions│
 │ SOCKS5 127.0.0.1:1080              y Copy  │ │ Strategy Sticky lowest ping  │
 │ Connected 18m 42s · Mihomo v1.19.34        │ │ Next check in 7s             │
 ╰────────────────────────────────────────────╯ ╰──────────────────────────────╯
 ╭─ Live traffic ─────────────────────────────╮ ╭─ Active node checks ─────────╮
 │ ↓ 4.2 MiB/s             ↑ 260 KiB/s        │ │ VPN connect   PASS   24 ms   │
 │ ▂▂▄▃▅▆▃▂▁▃▅▆▅▄▃▇▅▅▃▂▁▃▄▆▇▅▄▂▃▅▆  60s       │ │ Fallback      NOT NEEDED     │
 │ Session ↓ 1.24 GiB      ↑ 84.2 MiB         │ │ Ping (median) 24 ms          │
 ╰────────────────────────────────────────────╯ │ Checked 3s ago               │
 ╭─ Recent activity ──────────────────────────────────────────────────────────╮
 │ 13:24:11 INFO Selected Finland 3 · main (24 ms)                            │
 │ 13:24:09 INFO Initial probe completed: 12 healthy / 18 nodes               │
 ╰────────────────────────────────────────────────────────────────────────────╯
 ────────────────────────────────────────────────────────────────────────────────
 Connected · automatic failover enabled                          kurcld v0.x.y
 1–5 Tabs  c Connect  x Disconnect  R Reconnect  y Copy SOCKS  ? Help  q Quit UI
```

Exact wide grid (`bodyH >= 30`):

- Row 1: Connection (left, 2/3) + Proxy pool (right, 1/3), height 7–8.
- Row 2: Live traffic (left) + Active node checks (right), height 7–8.
- Row 3: Recent activity full width, height `remaining`, min 4.
- One-cell gap between panels; 1-cell outer inset.
- At `bodyH < 30`, drop activity first, then traffic chart (keep rates), then
  pool details; connection hero always remains.

### 4.2 Content semantics

Connection panel (primary anchor):

- Verified daemon/proxy state, active node name, protocol/transport, security,
  latency, SOCKS5 address, connection duration, core version, mode.
- Never show `CONNECTED` merely because RPC or the core process is up. The state
  comes from daemon verification.
- If listener is configured but not verified/running: `Configured SOCKS5`, not
  an available endpoint.
- `y` copies only via an explicitly supported clipboard integration; otherwise
  shows the address for manual copy. Never copy secrets.

Pool panel:

- Counts with denominators from one snapshot: imported, eligible, loaded,
  tested/untested, healthy, degraded, failed, incompatible, disabled.
- Document overlap in help: health categories apply to tested/eligible nodes;
  incompatible/disabled are not failures.
- Policy text: `Sticky lowest latency`; help explains no automatic switch on
  latency change.

Checks panel:

- Active primary connectivity, fallback result, ping median.
- Distinct: `PASS`, `FAIL`, `NOT NEEDED`, `NOT TESTED`, `CHECKING`, `STALE`,
  `UNSUPPORTED`, `UNAVAILABLE`.
- Fallback not executed is **not** a failure. `Enter`/details opens complete
  diagnostics with timestamps, duration, target, redacted reason.

Traffic panel:

- Rates and session bytes only from real samples; fixed 60s history at ~1 Hz;
  missing samples are gaps, not zeros.
- Core stopped: `Traffic unavailable — core not running`.
- Genuinely unsupported: `Traffic metrics not supported by this core`.
- RPC reconnect: mark readings stale.
- No fake sparkline. Small terminals show two rate values only.
- Session bytes are derived from sample deltas over time, not by summing rates.

Activity panel:

- Last 4–8 meaningful state changes, consistent order, from structured daemon
  events. Do not flood with every successful probe. Full history is Logs.

### 4.3 Failure and empty variants

Each variant has a distinct title, blocker, and next action:

| Condition | Hero title | Body | Actions |
|---|---|---|---|
| Zero subscriptions | `FIRST RUN` | import flow explanation | `a Add subscription` |
| Subscriptions but empty | `NO NODES YET` | refresh/inspect | `r Refresh`, `3 Subscriptions` |
| Imported but ineligible | `NO USABLE NODES` | `4 imported · 0 eligible · 0 loaded`; typed reason counts | `2 Inspect nodes`, `5 Core diagnostics`, `R Retry` |
| Loaded but probes failed | `CONNECTED? NO — ALL CHECKS FAILED` | endpoint failures + next retry | `t Test all`, `4 Logs` |
| Core executable missing | `CORE NOT FOUND` | configured path + install hint | `5 Core diagnostics` |
| Version mismatch | `CORE VERSION BLOCKED` | installed vs required, version-check state | `5 Core diagnostics`, `R Retry` |
| Core stopped | `CORE STOPPED` | daemon alive; logs available; proxy unavailable | `C Restart core`, `4 Logs` |
| Manual disconnect | `DISCONNECTED (manual)` | desired state manual-off | `c Connect` |
| RPC unavailable | `DAEMON UNREACHABLE` | `systemctl --user status kurcld` hint, reconnect state | `R Retry` |

Never use one generic empty message for all cases. Never show four unexplained
`UNKNOWN` rows: ineligible nodes show `INCOMPAT`/`DISABLED` with a reason in
detail, and the hero shows the count breakdown.

Connecting/failover: real phase + true progress (`Testing 7 of 18 eligible
nodes`), spinner only for real work, no fabricated percent, next retry when
known. Preserve last known state with a stale marker on RPC loss.

---

## 5. Page: Nodes

### 5.1 Wide layout

```text
 Nodes (18)                         Filter: all · Sort: latency ↑ · / Search
 ╭─ Node pool ──────────────────────────────╮ ╭─ Node details ───────────────╮
 │   NAME              PROTOCOL     STATE   PING │ │ Finland 3 · main             │
 │ › Finland 3 · main  VLESS/XHTTP  HEALTHY 24ms │ │ ● Active production node     │
 │   Finland 3 · alt   VLESS/XHTTP  HEALTHY 30ms │ │ Source      Personal         │
 │   Netherlands 1     HY2          HEALTHY 41ms │ │ Endpoint    example.net:443  │
 │   Sweden 3          VLESS/XHTTP  DEGRADED 68ms│ │ Transport   XHTTP            │
 │   Finland 2         VLESS/XHTTP  INCOMPAT —   │ │ Security    TLS              │
 │   Germany 2         HY2          FAILED  —    │ │ Compatibility Supported      │
 │ 1–6 of 18                                     │ │ VPN PASS 24ms · Fallback ... │
 ╰──────────────────────────────────────────────╯ ╰──────────────────────────────╯
 ↑↓ Move  Enter Details  s Select  t Test  T Test all  / Search  f Filter  o Sort
```

- Main table ~68%, detail ~32% (cap 44), gap 1.
- Default columns: active marker 2, name flex 22–36, protocol 11–13, health
  10–13, ping 7–9; optional age 8 and source 12–18 only if space remains.
- Compact: name, health, ping, active mark; detail discloses the rest.
- Focused row: `›` + full-row `surfaceRaised`; active node: `● ACTIVE` in a
  separate marker, never the focus marker.
- `—` for absent latency; never `0 ms` for timeout.
- Pending probe shows an in-row indicator and true footer progress.

### 5.2 Interaction

- `Enter` opens details; `s` explicitly selects production (confirm if it
  replaces a healthy active node); `t` probes focused; `T` probes all eligible
  without changing production.
- Moving the cursor never connects. `Enter` never selects production.
- Unsupported/incompatible node actions are disabled **with a visible reason**;
  `t` on an incompatible node immediately explains why.
- Search `/` uses a Bubbles textinput, case-insensitive fuzzy/substring across
  name, source, protocol, sanitized endpoint. `Esc` cancels; `Enter` commits;
  clearing restores all.
- Filter menu: All, Healthy, Degraded, Failed, Unknown, Incompatible, Disabled,
  Active, per-subscription. Sort: latency, name, health, last checked,
  subscription. Missing latency sorts last; stable by node ID.
- Apply stable sort and restore cursor by stable node ID. If a node disappears,
  choose the nearest surviving row and notify.
- Show `N matching / M total`, a no-results state, and clear-filter action.
- No re-sorting while the user is moving/editing; batch live updates.

### 5.3 Detail/diagnostics

Fields: name, stable ID (copyable), all sources, endpoint, protocol/transport/
security, admin state, eligibility, core compatibility reason, load state,
primary/fallback/ping with timestamps/duration, most recent redacted error,
recovery cooldown, active/standby. Advanced sanitized transport options (mode,
path only if safe, TLS/SNI, ALPN) with secrets redacted. Scrollable viewport for
full errors. Never expose credentials or raw URI. Never imply a probe occurred
when the node was filtered before core startup.

---

## 6. Page: Subscriptions

```text
 Subscriptions (2)                         [a Add] [r Refresh] [R Refresh all]
 ╭─ Sources ───────────────────────────────╮ ╭─ Subscription ──────────────╮
 │   NAME        STATE     NODES  LAST OK  │ │ Personal                    │
 │ › Personal    ENABLED      12  4m ago   │ │ https://provider.example/…  │
 │   Backup      ENABLED       8  1h ago   │ │ Enabled         Yes         │
 │ 2 sources · 18 unique nodes             │ │ Unique/shared   12 / 2      │
 │                                         │ │ Last attempt    13:24:00    │
 │                                         │ │ Last success    13:20:00    │
 │                                         │ │ Next refresh    in 5h 56m   │
 │                                         │ │ Last error      None        │
 ╰─────────────────────────────────────────╯ ╰─────────────────────────────╯
 a Add  e Edit  r Refresh  R Refresh all  d Remove  Space Enable/disable  Enter Details
```

- Columns: name, state, node count, last successful refresh, error indicator.
  Detail shows safe origin, enabled, unique/shared counts, last attempt, last
  success, next refresh, error, and actions.
- Refresh states: idle, fetching, parsing/applying (if known), succeeded,
  failed. Failed refresh retains prior nodes and says `Refresh failed — using
  last valid snapshot`.
- Refresh all shows aggregate progress only from real counters.
- Removing a source must not imply removal of deduplicated nodes still used by
  another source; confirmation names the source and the possible active-node
  impact supplied by the daemon.
- `Space` enable/disable (confirm if disruptive); `d` remove with confirmation;
  `e` edit via the same typed form.

### 6.1 Add/edit modal

```text
 ╭─ Add subscription ───────────────────────────────────────────╮
 │ Display name (optional)                                     │
 │ [ Personal                                           ]     │
 │ Source URL                                                  │
 │ [ https://••••••••••••••••••••••••••••••••••••••••••• ]     │
 │ [x] Enabled       Refresh interval: [ 6h ]                  │
 │ Fetch mode: (•) Direct  ( ) Through active proxy             │
 │ Paste the full subscription URL. Credentials stay private.  │
 │                          [ Cancel ]  [ Add subscription ]   │
 ╰─────────────────────────────────────────────────────────────╯
```

- Use **Huh v2.0.3 embedded in the root modal** for this complex multi-field
  form (name, masked URL + reveal, enabled, interval, fetch mode). Use Bubbles
  `textinput` for search and other single-value inline fields (node filter, log
  search, URI add). Huh is wrapped by the page-owned form modal in
  `internal/tui/forms` (`pages.FormAdapter`; see
  `docs/redesign/PAGE-CONTRACT.md` §8); it is never a nested `tea.Program`.
- The root modal captures every key while open and blurs/disables the
  background page. `Esc`/`Ctrl+C` are intercepted by root; `Esc` cancels, `Tab`
  and `Shift+Tab` move fields inside Huh, `Enter` is field-local and never
  submits the daemon operation by itself. The panel's `Cancel`/`Add`/`Save`
  buttons are root-owned and keyboard-reachable.
- Masked URL with explicit reveal toggle. Reveal must re-fetch the current
  focused `*huh.Input` (`GetFocusedField`, key `url`), toggle `EchoMode`, and
  force a form rebuild with a benign `WindowSizeMsg`; field pointers are
  replaced on every update and must not be retained. Clearing the buffer closes
  the form and zeroes the draft; never keep a revealed secret after cancel or
  success.
- Huh's group help adds one row to the requested height. Use
  `Group.WithShowHelp(false)` (preferred) or reserve one row; the modal still
  clamps to its `Rect` and scrolls/fullscreens at narrow sizes.
- Edit mode: URL draft is **empty** by default; empty is valid and means “keep
  the existing server-side secret”. A replacement must be typed explicitly and
  validates HTTP(S). Never round-trip the full secret URL into the form.
- Draft state is separate from applied state; root-owned Apply/Cancel and
  unsaved marker; pending spinner in the modal footer; server validation error
  is rendered in a root-owned `ErrorBanner` above/below the Huh content so the
  draft and focus survive. Huh has no programmatic field error; do not attempt
  to mutate it. If editing must resume after a completed submit, rebuild the
  form from the pointer-bound draft.
- A stale revision shows a conflict, refetches and keeps the draft; it never
  overwrites. On success close the modal, clear the secret buffer, focus the
  new/edited source, show the imported/updated count, and let the daemon
  auto-connect.
- If the daemon does not support a field, render it read-only with a reason.
  No no-op buttons.

---

## 7. Page: Logs

```text
 Logs                    Source [All ▾]  Level [INFO+ ▾]  FOLLOW ●   128 retained
 Search: / filter messages
 ────────────────────────────────────────────────────────────────────────────────
 13:24:11.042  INFO   daemon   Selected node Finland 3 · main
 13:24:09.581  INFO   health   Initial probe completed: 12 healthy / 18
 13:23:59.003  WARN   core     Node compatibility check rejected 1 node
 ────────────────────────────────────────────────────────────────────────────────
 ↑↓ Scroll  PgUp/PgDn Page  End Follow  Space Pause  / Search  f Source  l Level
```

- Bubbles `viewport`, bounded ring buffer (2,000 entries or memory budget).
- **Daemon logs are independent of core availability.** They remain visible when
  the core is stopped, version-blocked, or crashed. Core logs are a separate
  source with their own availability state; never disable the whole view.
- Typed source filter: daemon, core, subscription, health, selector, all.
  Typed level filter: debug/info/warn/error. Search over redacted message +
  metadata.
- Follow mode scrolls only when at bottom; manual scroll pauses and shows
  `Paused · N new`; `End` resumes. Preserve position on new arrivals/resize.
- Long messages wrap with aligned continuation or toggle nowrap; full entry in
  a modal. Cap per-message size; disclose dropped/truncated entries.
- Reconnect banner with last received timestamp. If historical logs are
  unavailable: `Live logs from now`, not a claim of retained history.
- No invented logs, no shelling out to journald from the UI. Journal command is
  a fallback hint only.
- Resync uses a typed error/sentinel, never substring parsing.

---

## 8. Page: Settings and core diagnostics

### 8.1 Structure

```text
 Settings                                                    Changes: none
 ╭─ Categories ──────╮ ╭─ SOCKS5 listener ────────────────────────────────╮
 │   General         │ │ Listen address     127.0.0.1                     │
 │ › SOCKS5          │ │ Port               1080                          │
 │   Core            │ │ State              Listening / Configured only   │
 │   Selection       │ │ Direct fallback    Disabled (required)           │
 │   Health checks   │ │ UDP associate      Supported / Unsupported / Unknown │
 │   Subscriptions   │ │                                                  │
 │   Logging         │ │ [L Reload config]                                │
 │   Diagnostics     │ │ Read-only in TUI; edit the file and restart.     │
 │   Raw config      │ │                                                  │
 ╰───────────────────╯ ╰──────────────────────────────────────────────────╯
 Tab Focus  ↑↓ Navigate  Enter Open  L Reload config  ? Help
```

- Categories: General, SOCKS5, Core, Selection, Health checks, Subscriptions,
  Logging, Diagnostics, Raw config.
- One active detail page; no two-column duplicated YAML/status.
- General: auto-connect, desired vs observed, app/daemon version, uptime,
  config path, RPC status.
- SOCKS5: configured bind/port, actual listener/verification, UDP capability,
  fail-closed invariant; warn on non-loopback binds.
- Core: adapter, binary path, installed version, required version, process
  state, start/restart actions, capability summary, last validation/start error.
- Selection: sticky policy, cooldown, timeout, no auto-failback, active node;
  read-only invariants labeled.
- Health checks: intervals, concurrency, threshold, max age, three endpoints,
  expected status, timeout, samples, aggregation; scrollable form.
- Subscriptions: defaults, fetch mode, refresh interval, resource limits.
- Logging: level, format, retention if supported.
- Diagnostics: separate view with version check, validation, last start error,
  capability support+availability+reason, loaded/rejected counts, RPC stream
  states, last reload result; copy/export sanitized report if implemented.
- Raw config: scrollable redacted YAML viewport, explicitly read-only; external
  `kurctctl config edit` remains the editor workflow.

### 8.2 Editing policy (deliberate read-only)

Current daemon reload is restart-only and there is no typed config patch RPC.
Therefore in MVP:

- All configuration fields are **read-only** in the TUI, with a visible
  `Read-only` label and the real remediation (`edit <path>; restart kurcld`).
- `L` validates/reloads on-disk config and reports `restart required`; it never
  writes YAML or half-applies.
- Editable through supported RPCs: subscription name/URL/interval/enabled,
  node enable/disable/select, connection controls, core restart. Everything else
  is read-only.
- **No Apply/Edit/Save button may exist without a working typed RPC.** No
  no-op buttons. If a later phase adds `UpdateConfig`, it must use a revision
  and typed patch, then this section changes with evidence.

### 8.3 Core diagnostics example

```text
 Core diagnostics                                            [C Restart core]
 ╭─ Runtime ───────────────────────────────────────────────────────────────╮
 │ Adapter            mihomo                                               │
 │ Executable         /usr/bin/mihomo                                      │
 │ Installed version  v1.19.34                                             │
 │ Required version   v1.19.34                                             │
 │ Version check      PASS                                                 │
 │ Process            STOPPED                                              │
 │ Imported / eligible / loaded      4 / 0 / 0                             │
 ╰─────────────────────────────────────────────────────────────────────────╯
 ╭─ Capabilities ──────────────────────────────────────────────────────────╮
 │ FEATURE             SUPPORT    AVAILABILITY   REASON                    │
 │ Runtime selection   SUPPORTED  STOPPED        Core not running          │
 │ VLESS / XHTTP       SUPPORTED  STOPPED        Core not running          │
 │ Per-node probes     SUPPORTED  STOPPED        Core not running          │
 │ Traffic stream      SUPPORTED  STOPPED        Process stopped           │
 │ Daemon logs         SUPPORTED  READY          Independent of core       │
 ╰─────────────────────────────────────────────────────────────────────────╯
```

Reflect actual results. Never label a version mismatch as `UNSUPPORTED` without
adapter evidence; show `UNKNOWN` support + `BLOCKED` availability and the exact
version check.

---

## 9. Focus, modal, and key contract

### 9.1 Focus model

```go
type Focus int
const (
    FocusNav Focus = iota
    FocusPrimary   // table/list
    FocusDetail    // secondary pane
    FocusActions   // buttons/fields
    FocusText      // text input captures text
    FocusModal
)
```

- `Tab`/`Shift+Tab` move focus within the current page's focusables (primary →
  detail/actions → back), never switch top-level pages.
- `1`–`5` switch top-level tabs only when no text input/modal captures input.
- Focus is always visible: focused border accent; focused row marker + raised
  surface; key hints reflect the focused control.
- `Esc` closes the top layer (modal → detail → search), restores focus/cursor to
  the originating control.
- `q` quits only in Normal mode with no modal; `Ctrl+C` always cleanly quits.
- Text inputs consume all keys except `Esc`/`Ctrl+C`; global `q`, `c`, `R`,
  digits must not fire while typing.
- Disabled actions are shown with a reason when invoked; keys are not silently
  swallowed.

### 9.2 Central keymap

One typed `keymap.KeyMap` is the source of truth for behavior and generated
help. Context-sensitive; page-owned keys only.

| Key | Context | Action |
|---|---|---|
| `1`–`5` | Normal | Overview, Nodes, Subscriptions, Logs, Settings |
| `Tab`/`Shift+Tab` | Normal/modal | Next/previous focusable region/field |
| `↑`/`↓`, `k`/`j` | Focused list/table | Move selection |
| `PgUp`/`PgDn`, `g`/`G` | List/viewport | Page / boundaries |
| `Enter` | Table/category | Inspect/open; never implicitly select production |
| `Esc` | Modal/search/detail | Close top layer / cancel / return |
| `?` | Normal | Contextual full help overlay |
| `q` | Normal, no modal | Quit TUI only |
| `Ctrl+C` | All | Clean close; leave daemon/proxy alone |
| `c`/`x`/`R` | Overview | Connect / disconnect (confirm) / reconnect (confirm if disruptive) |
| `a` | Overview/Subscriptions | Add subscription |
| `s` | Nodes | Select focused node for production |
| `t`/`T` | Nodes | Test selected/all eligible |
| `/` | Nodes/Logs | Search mode |
| `f` | Nodes/Logs | Filter menu (source in Logs) |
| `o` | Nodes | Sort menu |
| `r`/`R` | Subscriptions | Refresh selected/all |
| `e`/`d` | Subscriptions | Edit/remove selected |
| `Space` | Subscriptions | Enable/disable (confirm if disruptive) |
| `Space`/`End` | Logs | Toggle pause / return to follow |
| `l` | Logs | Level filter |
| `e`/`L`/`C` | Settings category | Edit (only if typed RPC exists) / reload config / restart core |

Rules:

- Reconnect is never bound to refresh-all. `R` is page-owned.
- `?` opens a modal; it does not shrink the page.
- Help is generated from actual bindings and current focus; no long list of
  invalid actions.
- A visible action button always has a working keyboard route.

### 9.3 Modal stack

```go
type ModalKind int
const (
    ModalNone ModalKind = iota
    ModalConfirm
    ModalAddSubscription
    ModalEditSubscription
    ModalNodeDetail
    ModalHelp
    ModalTextDetail
    ModalFullScreenDialog // narrow fallback
)

type Modal struct {
    Kind ModalKind
    ReturnFocus Focus
    ReturnCursor string // stable ID
    // page-owned draft/pending state
}
```

- One root modal state (or a stack of at most 2: confirm over form).
- Centered overlay via Lip Gloss v2 layers at `W>=60 && H>=18`; otherwise a
  deterministic full-screen dialog (never concatenated below a full-height
  screen).
- Modal consumes all non-emergency keys; background selection does not move.
- When a complex form is open, the form content is an embedded Huh v2.0.3
  `*huh.Form` behind the page-owned form modal (`internal/tui/forms`,
  `pages.FormAdapter`; see `PAGE-CONTRACT.md` §8). It is **not** a nested
  Bubble Tea program. Root routes every key to the modal first; Huh handles
  field-local keys, while root owns `Esc`, `Ctrl+C`, global suppression, panel
  buttons, pending state and server errors. The background page renders
  blurred/disabled and receives no key events.
- Destructive confirmations: explicit `Cancel` default; `Enter` does not confirm
  a destructive action unless the default is visibly `Cancel`; `y` confirms only
  when shown.
- Busy operations remain cancellable when the RPC supports it; closing a modal
  does not claim the server canceled an accepted operation. Huh form completion
  is not operation success; root only closes on the typed RPC result.
- Focus restoration returns to the originating page control and stable row ID;
  the secret draft/URL buffer is zeroed on cancel and success.
- Modal fits: width `min(72, W-4)`, height `min(20, H-4)`; content scrolls if
  needed; never traps focus outside the terminal.

---

## 10. Shared components (mandatory)

All components are pure functions over explicit props, with width/height
constraints, theme from `theme.Theme`, sanitization, and test fixtures. No
screen-local ANSI strings.

| Component | Contract (conceptual) | Rules |
|---|---|---|
| `Panel` | title, body, width, height, focused, optional actions | Border + padding accounted; content clipped/scrolled by caller; focused border accent |
| `StatusPill` | status kind, label, optional detail | Textual status always; color supplementary; ASCII labels |
| `KeyHint` | bindings, compact | Generated from keymap; disabled reasons |
| `TabBar` | tabs, active, width | Abbreviated at `<72`; active surface/underline |
| `SectionHeader` | title, summary/actions | One line; right-aligned actions; truncates summary first |
| `Metric` | label, value, unit, align, tone | Right-align numbers; compact units |
| `EmptyState` | title, body, actions | Distinct per condition; no fabricated data |
| `ErrorBanner` | code, message, actions, expandable | Persistent; full detail route; sanitized |
| `Toast` | message, severity, ttl | Transient; never replaces persistent error; no animation loop |
| `ConfirmDialog` | title, body, confirm/cancel labels, destructive | Default Cancel; focus restore; modal stack |
| `DetailField` | label, value, copyable, sensitive | Two-column alignment; sensitive masked; full value in detail |
| `LoadingState` | phase, progress, cancelable | Spinner only real work; real counters |
| `DataTable` | columns, rows, selected ID, size, styles | Wraps Bubbles table navigation; stable-ID cursor; visible-row rendering; no nested viewport |
| `SplitPane` | main/detail, ratio, min/max, gap | Frame-aware; collapses to single pane at breakpoints |
| `Footer` | notification, hints, connection summary | Bottom-aligned; reserved height; truncates hints first |
| `TextDialog` | title, body, scroll, actions | Full text; modal; no fake log renderer |
| `Sparkline` | samples, width, height, unit, scale | Real samples only; gaps not zeros; ASCII/Unicode modes |
| `CommandPalette` (optional) | actions, filter | Only if it reuses the same keymap/actions; not required |

`DataTable` exception policy: if stock `bubbles/table` cannot render the
required focused-row marker/background or per-cell semantic styles, use a small
adapter or focused custom row renderer **while retaining Bubbles navigation
semantics**; document the exception. Prefer one navigation/scroll mechanism per
region. Do not nest a scrolling table inside another scrolling viewport.

**Complex forms are not a foundation component.** They live in
`internal/tui/forms` (subscriptions/forms worker) and implement
`pages.FormAdapter`/`pages.Modal`; root imports only `pages`, never Huh. The
exact adapter surface is binding in `docs/redesign/PAGE-CONTRACT.md` §8. The
form modal owns Huh field content, draft, validation, masked URL/reveal and
`Reset()`; root owns the frame, key capture, background blur, buttons, pending
state, server errors and typed submit action.

### 10.1 Public foundation contracts

Exact package signatures are owned by
`docs/redesign/foundation-contract.md` and implemented in
`internal/tui/{theme,layout,components,keymap}`. That contract is authoritative
for Go names/signatures; this document is authoritative for visual/layout/
interaction semantics. The key surface the root/pages must use:

```go
// internal/tui/theme
type Mode int                 // ModeDark, ModeLight
type Profile int              // ProfileTrueColor, ProfileANSI256, ProfileANSI16, ProfileNone
type Options struct { Mode Mode; Profile Profile; ReducedMotion bool }
type Theme struct { Mode Mode; Profile Profile; Palette Palette; Styles Styles; Symbols Symbols }
func New(Options) Theme
func DarkTheme() Theme
func LightTheme() Theme
func ANSI256Theme(Mode) Theme
func ANSI16Theme(Mode) Theme
func NoColorTheme(Mode) Theme
func AllVariants() []Theme
func (Theme) StatusStyle(Status) lipgloss.Style
func (Theme) ActiveLabel(bool) string
func (Theme) FocusMarker(bool) string
func (Theme) ActiveMarker(bool) string

// internal/tui/layout
type Rect struct{ X, Y, W, H int }
type Size struct{ W, H int }
type Mode int                 // ModeMinimal, ModeNarrow, ModeCompact, ModeStandard, ModeWide
type HeightClass int          // HeightTiny, HeightEssential, HeightCompact, HeightExpanded
type Layout struct {
    Size Size; Mode Mode; Height HeightClass
    Inset, Gap int
    Header, Tabs, Divider, Content Rect
    Body, Main, Detail Rect; HasDetail, DetailFull bool
    FooterSeparator, Footer, Notification, Help Rect
    ShowTabs, Minimal bool
}
func Compute(w, h int) Layout
func Center(termW, termH, contentW, contentH int) Rect
func OverlayRect(termW, termH, desiredW, desiredH, margin int) (Rect, bool)
type ColumnSpec struct { Key, Title string; Min, Preferred, Max int; Flexible bool; Priority int; Align Align }
func AllocateColumns(available int, specs []ColumnSpec, gap int) []Column
func NodeColumns() []ColumnSpec
func SubscriptionColumns() []ColumnSpec

// internal/tui/keymap
type Action string
type Scope string
type Binding struct { Action Action; Keys []string; KeyLabel, Desc string; Scope Scope }
type KeyMap struct{ /* ... */ }
func Default() KeyMap
func (KeyMap) MatchPage(tea.KeyPressMsg, Page) (Action, bool)
func (KeyMap) MatchModal(tea.KeyPressMsg) (Action, bool)
func (KeyMap) MatchText(tea.KeyPressMsg) (Action, bool)
func (KeyMap) HintsFor(Context, func(Action) bool) []key.Binding
func (KeyMap) FullHelpFor(Context, func(Action) bool) [][]key.Binding

// internal/tui/components
func BoundedPanel(theme.Theme, PanelSpec) string
func SectionHeader(theme.Theme, SectionHeaderSpec) string
func StatusPill(theme.Theme, StatusPillSpec) string
func KeyHint(theme.Theme, KeyHintSpec) string
func TabBar(theme.Theme, TabBarSpec) string
func Metric(theme.Theme, MetricSpec) string
func DetailField(theme.Theme, DetailFieldSpec) string
func Toast(theme.Theme, ToastSpec) string
func LoadingState(theme.Theme, LoadingStateSpec) string
func EmptyState(theme.Theme, EmptyStateSpec) string
func ErrorBanner(theme.Theme, ErrorBannerSpec) string
func Footer(theme.Theme, FooterSpec) string
func SplitPane(SplitPaneSpec) string
func ConfirmDialog(theme.Theme, ConfirmDialogSpec) Overlay
func TextDialog(theme.Theme, TextDialogSpec) Overlay
func RenderOverlay(background string, Overlay, termW, termH int) string
type DataTable struct{ /* wraps bubbles/table, visible-row renderer */ }
func NewDataTable([]layout.ColumnSpec, ...DataTableOption) DataTable
func (DataTable) SetRows([]TableRow)
func (DataTable) SelectedID() string
func (DataTable) Update(tea.Msg, keymap.KeyMap) (DataTable, tea.Cmd)
func (DataTable) View(theme.Theme) string
```

Complex forms (`internal/tui/forms`, `pages.FormAdapter`/`pages.Modal`) are
page-owned, not foundation components; see `PAGE-CONTRACT.md` §8. Root must not
import Huh.

`internal/tui/viewmodel` is a root/pages-owned projection layer (not part of the
foundation contract). It must expose immutable `Snapshot`/page view types and a
pure `Project(*kurclv1.GetSnapshotResponse, time.Time) Snapshot`; pages must not
render protobuf directly.

```go
type Snapshot struct {
    Revision uint64
    Status DaemonView
    Pool PoolView
    Nodes []NodeView
    Subs []SubscriptionView
    Checks ChecksView
    Traffic TrafficView
    Logs LogsView
    Config ConfigView
    Diagnostics DiagnosticsView
    Operations []OperationView
    Stale bool
    RPCOffline bool
    LastEventAt time.Time
}
func Project(resp *kurclv1.GetSnapshotResponse, now time.Time) Snapshot
```

Root model owns navigation, focus, modal stack, session lifecycle, and the
current immutable snapshot. Pages own cursor/scroll/filter/form drafts. View is
pure.

---

## 11. Operation projection and async behavior

Every long-running operation has a typed identity in the snapshot and in
`TestEvent`/`RefreshEvent`:

```text
Operation { id, kind, state, entity_ids, progress, accepted_at, started_at,
            completed_at, error{code,message} }
State = ACCEPTED | RUNNING | SUCCEEDED | FAILED | CANCELED
Kind  = TEST | REFRESH | CONNECT | DISCONNECT | RECONNECT | SELECT |
        RESTART_CORE | CONFIG_RELOAD
```

Short mutations (add/edit/remove subscription, add/enable/disable node) use a
local pending state keyed by entity ID and reconcile on the next snapshot
revision; they do not require a server operation ID in this release.

Rules:

- Every request carries an operation ID; responses/events echo it. Late results
  for an older operation/revision are ignored.
- Report acceptance separately from completion. A UI cancel cancels the request
  where supported; it does not assert the daemon stopped an accepted operation.
- Track pending operations independently: a subscription refresh must not freeze
  node browsing. Disable duplicate destructive actions while pending.
- Progress uses real `completed/total` only; no timer/synthetic percent.
- Spinner only while a real operation is pending; no perpetual animation.
- Snapshot revision + event sequence: one authoritative projection; gap/changed
  snapshot ID → resync; on RPC loss retain last-known values marked stale and
  disable live-only actions.
- One long-lived receiver per logical stream, not per page; bounded queues;
  overflow → stale + resync, never silent loss.
- `View` performs no RPC, disk access, goroutine creation, mutation, or timers.
- `Init` returns startup commands; `Update` handles messages serially; `tea.Cmd`
  performs I/O.

---

## 12. State and package boundaries

```text
internal/tui/
├── app.go            root tea.Model, navigation, focus, modal stack
├── messages.go       typed async envelopes
├── commands.go       context-aware RPC commands
├── session.go        stream lifecycle, reconnect, snapshot/resync
├── viewmodel.go      immutable projection from protobuf
├── layout/           breakpoints, rects, columns, overlay
├── theme/            palette, tokens, styles, detection
├── components/       shell, panel, status, table, dialog, error, sparkline
├── keymap/           typed bindings, actions, help
├── pages/            overview, nodes, subscriptions, logs, settings
├── fixtures/         deterministic sanitized fixtures (test/screenshot only)
└── testdata/golden/  expected render snapshots
```

- No page imports `internal/core/mihomo`, SQLite, daemon, supervisor, selector,
  healthcheck, subscription, or config implementation. Enforce with an import
  boundary test.
- No protobuf types in page `View`; pages consume `viewmodel` values.
- No global mutable theme/keymap/session; construct once at root and pass down.
- `cmd/kurctctl` remains the only production entry point; fixture/screenshot
  harness is a separate, clearly labeled binary/package and is never installed.

---

## 13. Fixtures, screenshots, and visual regression

- Fixtures use real projection types and deterministic timestamps, size, theme,
  and status. No network, no private tokens, no random data.
- Fixture package is imported only by tests and the screenshot harness; a
  boundary test forbids production imports. No env var in `kurctctl` enables fake
  data.
- Golden tests compare normalized plain text **and** semantic style assertions
  (focused row, active marker, status colors, ASCII mode). Do not strip ANSI in
  every test.
- Required fixtures `F01`–`F15` and sizes are tracked in
  `docs/redesign/progress.md`.
- Screenshots are captured from a real PTY/terminal emulator, not a web mock.
  The chosen toolchain is `scripts/tui_capture` (tooling-only): a real Linux PTY
  (`pty_session.py`), terminal emulation with `pyte`, cell-grid validation
  (`terminal.py`), sanitization/scanning (`sanitize.py`), and PNG/SVG rendering
  with a real monospace font (`render.py`; Pillow/fontTools). It never imports
  product packages and never synthesizes a screenshot. A pure-Go
  `tuios.dev/vt` + `tuios.dev/shot` pipeline is an acceptable alternative, but
  do not use `charmbracelet/freeze` as a full-screen emulator claim.
- Fixture captures use the fake client/projection and a deterministic clock;
  real-daemon captures use an isolated private daemon with sanitized config.
- At least one screenshot is from a real daemon session with private credentials
  and sanitized output; fixture captures are labeled “fixture”. The capture
  manifest records size, theme, frame/cell hashes, and sanitization results; a
  scanner asserts no URLs, hostnames, UUIDs, tokens, passwords, or pins remain.
- Screenshots required: connected overview, no-loadable-nodes, nodes, node
  detail, subscriptions, add form, logs, settings/diagnostics, compact mode,
  ASCII/no-color. Standard and wide sizes; 40×12 safe mode.

---

## 14. Performance and rendering rules

- Idle TUI does not poll at animation frame rate. Push streams preferred; if
  polling is unavoidable, document the reason and use a modest interval.
- Update clock/age labels ~1 Hz only when visible.
- Do not repaint for every log byte; coalesce per frame. Recompute sorts/filters
  only when inputs change; retain stable row identities.
- Support 5,000 imported nodes with bounded memory: visible-row rendering or a
  cached filtered index; avoid rebuilding every styled row per event.
- Bound traffic history and logs; cap per-message size; disclose drops.
- Throttle high-rate updates without losing state transitions.
- No decorative animation; spinner only for real work; progress only real
  counts; respect no-color/reduced motion.
- All rendered strings terminal-safe; redact before send and sanitize again in
  UI. No raw secrets in logs/screenshots/goldens.
- Handle resize, Unicode/combining/emoji/CJK, long URLs/errors, tiny sizes;
  avoid negative sizes, broken ANSI, split graphemes, accidental wrap.
- Linux terminal users need no mouse, patched font, clipboard utility, graphical
  session, or elevated privileges.

---

## 15. Acceptance mapping

The page-by-page acceptance checklist is `TUI_SPEC.md` §15, tracked item by item
in `docs/redesign/progress.md`, together with `F01`–`F15`, the size matrix
(60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12), boundary transitions
119→120 and 95→96, themes (dark/light/ANSI/ASCII), perf (5k nodes, busy logs),
and real-PTY screenshots. A border-heavy version of the old text dump fails; a
polished layout with fake data or no-op actions also fails.
