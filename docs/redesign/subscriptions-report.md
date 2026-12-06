# Subscriptions page and complex forms — implementation report

Status: **implemented, review-fixed, tested and committed** for the Subscriptions
page and the Huh-based add/edit subscription forms.

Date: 2026-12-06
Owner paths: `internal/tui/pages/subscriptions/`, `internal/tui/forms/`,
`docs/redesign/subscriptions-contract.md`, this report, and the one-time
`charm.land/huh/v2 v2.0.3` dependency change.

## 1. What was built

### Page (`internal/tui/pages/subscriptions`)

- `New(deps pages.Deps) pages.Page`, plus `OpenAddForm()` implementing
  `pages.AddFormOpener` for the Overview first-run action.
- Real `components.DataTable`-backed source list with name/state/nodes/last
  successful refresh/error columns. Metadata columns are prioritised before the
  flexible name column; cells clip by display width.
- Wide split ~70/30 capped at 44 detail columns; standard split only when the
  minimum widths fit; compact/narrow detail replaces the list and `Esc` returns.
- Detail pane shows source origin only (scheme/host; credentials, path, query
  and tokens removed), enabled state, unique and shared node counts, refresh
  interval, fetch mode, last attempt, last success, next refresh, typed error,
  and read-only edit explanation when the daemon lacks `ExtendedAPI`.
- Actions: `a` add, `e` edit (only with `ExtendedAPI`), `r` refresh selected,
  `R` refresh all, `d` remove confirmation, `Space` enable (direct) / disable
  (confirmation), `Enter` detail, `Esc` back. The page never emits Connect,
  Disconnect, Reconnect or Quit.
- Cursor is preserved by stable subscription ID; a disappeared selection moves
  to the nearest survivor and shows an inline notice.
- Refresh state uses only real snapshot/operation data: `QUEUED` for accepted,
  `REFRESHING` for running, completed/total only when `Total > 0`, aggregate
  progress only from real running operations. No timer/synthetic percentages.
- Removed-source impact names the exact observed active node association when
  the snapshot supplies it; otherwise it says the active node is not associated.
  It never invents backend impact counts.
- Empty, offline/stale, refresh-failed and narrow states have distinct copy.

### Forms (`internal/tui/forms`)

- Real `charm.land/huh/v2` `*huh.Form` embedded behind `pages.FormModal` and
  `pages.FormAdapter`; no nested `tea.Program`. Huh's `Update` result is adapted
  back to `*huh.Form` inside the modal.
- Add fields: optional name, masked source URL, fetch mode (Direct; Through
  active proxy only when the snapshot shows a verified active proxy), refresh
  interval (6h default, `30m`/`1d`/`6h` accepted, 1m–720h), Enabled (true).
- Edit fields: name/enabled/interval/fetch mode from the real subscription.
  The URL field starts **empty** and the stored URL is never bound or rendered.
  Empty + `ReplaceURL=false` retains the server secret; typing a replacement
  sets `ReplaceURL=true`.
- URL validation: one HTTP(S) URL, nonempty host, no multiline/space/control
  characters. Interval validation is field-specific and keeps the draft.
- `Ctrl+R` reveals/hides only the focused URL. It re-fetches
  `form.GetFocusedField().(*huh.Input)` by key on every toggle because Huh
  replaces field pointers each update, then forces a benign `WindowSizeMsg`
  rebuild. Focus is preserved.
- Paste is forwarded unchanged after control/CSI/OSC sanitization; `%2B`,
  `+`, `%20` and query strings are not normalized.
- Local completion **never closes the modal**. It emits `pages.AddSubscription`
  or `pages.EditSubscription` and waits for a matching `pages.MutationResult`.
  Duplicate submission while pending is ignored.
- Recoverable server error: form stays open, draft preserved, error rendered,
  form rebuilt in `StateNormal`, user can retry. Revision conflict: form stays
  open, shows the conflict, emits `pages.ReloadSnapshot{}`, updates
  `ExpectedRevision` through optional `SetSnapshot`, and never overwrites the
  server value.
- Cancel (`Esc`) and success clear URL/name buffers and destroy the embedded
  Huh form/last rendered view, so a revealed secret is not renderable after
  close; `Reset()` is idempotent.
- Confirmation modal: Cancel default, `Tab`/`Shift+Tab` move, Enter only
  confirms with visible Confirm focus, irreversible removal shows the extra
  warning, disable is disruptive but not irreversible.
- Semantic theme adapter maps `theme.Theme` styles to Huh; `ThemeCharm` is not
  used. No-color produces no ANSI.

### Dependency

Added exactly once:

```text
charm.land/huh/v2 v2.0.3
github.com/catppuccin/go v0.2.0                                indirect
github.com/charmbracelet/x/exp/ordered v0.1.0                  indirect
github.com/charmbracelet/x/exp/strings v0.0.0-20240722160745-212f7b056ed0 indirect
github.com/mitchellh/hashstructure/v2 v2.0.2                   indirect
```

Other direct/indirect versions (bubbletea v2.2.0, bubbles v2.2.2, lipgloss
v2.1.1, x/ansi v0.12.0, grpc, protobuf, sqlite, cobra) were preserved. The repo
already required Go 1.26.0, satisfying Huh's Go 1.25.8 directive. No competing
`go mod tidy` was run by this worker; concurrent additions in the shared
`go.mod` (for example the logs list/fuzzy and root colorprofile imports) were
left intact.

## 2. Verification

Executed in the repository:

```sh
GOFLAGS=-mod=mod go test ./internal/tui/forms ./internal/tui/pages/subscriptions -count=1
# ok .../forms         1.56s
# ok .../subscriptions  0.11s

GOFLAGS=-mod=mod go test -race ./internal/tui/forms ./internal/tui/pages/subscriptions -count=1
# ok .../forms         5.03s
# ok .../subscriptions  2.02s

GOFLAGS=-mod=mod go vet ./internal/tui/forms ./internal/tui/pages/subscriptions
# no output

GOFLAGS=-mod=mod go test ./internal/tui/... -count=1
# all internal/tui packages pass, including the root shell and other pages
# (root package ~28s; unaffected by this worker's packages)

GOFLAGS=-mod=mod go test ./internal/tui/pages/subscriptions -run '^$' \
  -bench BenchmarkSetSnapshot5000 -benchtime=3x
# BenchmarkSetSnapshot5000Subscriptions-8  3  5,582,033 ns/op
```

Test coverage highlights:

- Typed action targets for refresh selected/all, add, edit, remove, enable,
  disable; navigation never emits Connect/Disconnect/Quit.
- Add form mask/reveal, raw bracketed paste (`%`/`+` preserved), paste
  sanitization, invalid URL rejection, multiline/space rejection.
- Edit keeps the server secret unless replaced; stored URL never appears in the
  form; expected revision is carried.
- Huh completion + pending state: no close before RPC result; unrelated
  mutation result ignored; matching success closes and clears buffers.
- Recoverable server error preserves draft and retry; revision conflict emits
  `ReloadSnapshot`, preserves draft, refreshes revision, and can resubmit.
- Destructive confirmation defaults to Cancel; explicit confirm emits the
  typed remove action; non-destructive `y` works.
- Page cursor preservation by ID, nearest survivor, add-mutation focus, offline
  live-action suppression with retained rows, redacted source origin.
- Geometry at `40×12, 60×18, 72×24, 80×24, 100×30, 120×40, 150×70`,
  boundaries `119→120`/`95→96`, edit resize, all theme variants, and semantic
  focus styling (ANSI + ASCII/no-color).
- 5,000 subscriptions: `SetSnapshot` + full `View` in ~5.6 ms/op on this host.

## 3. Review fixes (independent subscriptions review)

- **P1-1 interval no-op:** add form now emits the validated
  `pages.AddSubscription.RefreshInterval` (`time.Duration`); root's command maps
  it to `refresh_interval`. A test sets `1h30m` and asserts the typed action.
- **P1-2 conflict overwrite:** edit diffs run against an immutable baseline
  (name/enabled/fetch/interval/revision). A newer snapshot while dirty never
  moves `ExpectedRevision` or the baseline. Conflict keeps the draft and old
  revision, blocks submit, and requires an explicit `Ctrl+L` confirmation that
  discards the draft, clears the URL, and reloads latest values. Tests prove a
  newer server `Name/Enabled/FetchMode` is not overwritten by untouched draft
  fields.
- **P1-3 form initialization:** edit now returns `m.Init()` with `OpenModal`;
  rebuilds call `form.Init()` and restore focus synchronously, so typing works
  immediately after opening and after a recoverable error. Tests type real
  `tea.KeyPressMsg` values without a Tab workaround.
- **P1-4 minimal sanitization:** all minimal-view lines (selected name included)
  are sanitized before `FitBlock`; an ESC/BEL probe at 40×12 is clean.
- **P2-1 foreign mutations:** only `subscription.*` results with a matching
  entity reach page notices. `node.add`/`node.disable` no longer produce false
  subscription success/failure copy.
- **P2-2 add focus:** add success selects the new ID when it appears and does not
  emit a false "selected source disappeared" warning.
- **P2-3 counts:** `Unique nodes` now shows `node_count`; `Shared nodes` the
  shared subset; `Exclusive` the derived difference.
- **P2-4 no-op edit:** untouched edit returns nil, emits no `EditSubscription`
  RPC, shows `No changes to save.` and stays editable; no fake success notice.
- **P3-1 Tick:** `pages.Tick` refreshes the page clock so age/next-refresh text
  redraws from the deterministic `deps.Clock`.
- **P3-2 confirm:** removed undiscoverable `y/h/l` shortcuts, advertised
  `Tab/←→ select · Enter run · Esc cancel`, and pinned the irreversible warning
  above a scrollable body so it remains visible at 40×12.
- **P3-3 origins:** scheme-less values return no origin (`origin unavailable`);
  error redaction also removes scheme-less host/path tokens.
- **P3-4 offline:** offline form submission is blocked in `Submit` and on Huh
  completion; offline Hints only advertise Back when it actually returns from a
  detail view.
- **Visual acceptance (capture F01):** standard widths now guarantee full
  metadata labels. At 100×30 the page splits 65/34 (detail minimum 34, main
  minimum 48, one-cell gap); at 96 the detail is 34. Wide ≥120 uses a 36–44
  detail. If the minimum detail + main do not fit, the page does not split and
  `Enter` opens the full-width scrollable detail.
  Detail rows use a 12-cell label column and wrap values; a value that cannot
  fit the inline value column is stacked under its complete label instead of
  clipping. Table metadata columns reserve real minimums
  (`STATE` 8, `NODES` 5, `LAST REFRESH` 12, `ERROR` 6) before the flexible name
  grows; the `LAST REFRESH` header and compact age are never truncated.
  The table shows only compact ages (`4m ago`); detail shows
  `4m ago · 11:56:00` plus a full `Next at` timestamp, never a clipped clock.
  The safe source origin (scheme/host) wraps in the scrollable detail and is
  fully reachable after `Enter`; path/query/token text is still removed.
  At `<60` columns the minimal view clips with an ellipsis.
  Tests assert literal full labels (not fragments), table headers, cell bounds,
  exact 100/96/72/60 renders, and the full origin in detail without secrets.

- **Dialog geometry (capture F15):** `DesiredSize` is now capped at
  `min(72, W-4) x min(20, H-4)` instead of 24/25 rows. At 120×40 the dialog is
  exactly 72×20 centered. The title and Cancel/Submit footer are fixed; the Huh
  group scrolls each focused field and keeps its validation error visible. The
  previous multi-line body copy was replaced by a one-line URL field
  description, so the default add form no longer consumes 3 rows before the
  fields. Tests iterate real Huh focus across every field at exact 72×20 and
  resize while editing (72×20, 56×14, 44×12) without losing the focused URL or
  footer. Target capture `F15-add-form-120x40-dark` should now show a centered
  72×20 dialog at rect (24,10) (150×70 → 72×20 at (39,25); 72×24 → 68×20 at
  (2,2)), with title, all reachable fields, Cancel and Add visible and no 23rd
  line.

## 4. Known limits and integration notes

- Root mutation delivery is expected to forward `pages.MutationResult` to the
  top modal in the same `Update`. The page also forwards results and snapshots
  to the form it created as a fallback, but immediate modal pop depends on root
  observing `Modal.Closed()`.
- An explicit conflict reload intentionally discards the draft. There is no
  three-way field merge yet; this is the safe minimum defined by the review.
- Refresh display distinguishes accepted/running from administrative
  enabled/disabled and typed last error. There is no separate parsing/applying
  phase because the operation contract does not expose one; no such phase is
  faked.
- "Through active proxy" is offered only when the snapshot reports
  `CONNECTED` and `SOCKS5 VERIFIED`. An existing proxy-mode subscription keeps
  its current value even if the option is not offered, rather than silently
  rewriting it.
- Removal/disable copy relies on `node_count`, `shared_node_count` and the
  active node's source associations from the snapshot. It avoids promising
  counts the daemon did not supply.
- The form intentionally renders recoverable server errors and the conflict
  reload prompt inside its own panel above the footer (so the Huh draft/focus
  stay untouched). Root does not need a second error widget for this dialog.
- No clipboard integration or traffic chart was added; both are outside this
  page's contract.
- Fixture F15's input script (`a;type:not-a-url`) is root/fixture-owned. With
  the field order unchanged (name first), the parent fixture must send
  Tab/Enter to the URL field before typing invalid text, then Enter to show
  validation. The form itself now renders a focused, editable first field
  without a Tab workaround; no field order was changed.
- The screenshot/fixture worker must use `TEST FIXTURE` fixtures. The form never
  contains the stored URL, and the page never renders a full source URL.
