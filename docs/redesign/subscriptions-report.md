# Subscriptions page and complex forms — implementation report

Status: **implemented, tested and committed** for the Subscriptions page and the
Huh-based add/edit subscription forms.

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
# ok .../forms         0.83s
# ok .../subscriptions  0.21s

GOFLAGS=-mod=mod go test -race ./internal/tui/forms ./internal/tui/pages/subscriptions -count=1
# ok .../forms         4.23s
# ok .../subscriptions  2.13s

GOFLAGS=-mod=mod go vet ./internal/tui/forms ./internal/tui/pages/subscriptions
# no output

GOFLAGS=-mod=mod go test ./internal/tui/... -count=1
# all internal/tui packages pass, including the root shell and other pages
# (root package 23.8s; unaffected by this worker's packages)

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

## 3. Known limits and integration notes

- Root currently forwards `pages.MutationResult` to pages but not yet to the
  open modal. The page forwards the result and every snapshot to the form it
  created, so form state, revision-conflict refresh and secret buffers are
  correct today. Root should also forward `MutationResult` to the top modal so
  `Modal.Closed()` can pop the layer immediately; otherwise the closed modal is
  removed on the next key event.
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
- The form intentionally renders recoverable server errors inside its own panel
  above the footer (so the Huh draft/focus stay untouched). Root does not need a
  second error widget for this dialog.
- No clipboard integration or traffic chart was added; both are outside this
  page's contract.
- The screenshot/fixture worker must use `TEST FIXTURE` fixtures. The form never
  contains the stored URL, and the page never renders a full source URL.
