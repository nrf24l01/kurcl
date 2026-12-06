# Subscriptions page + complex forms contract (published early)

Status: **published for root integration; implementation complete**. Owner: subscriptions/forms worker.
Scope: `internal/tui/pages/subscriptions/`, `internal/tui/forms/`, this
document, `docs/redesign/subscriptions-report.md`, and the one-time
`charm.land/huh/v2 v2.0.3` dependency. Root owns the modal host, RPC execution,
snapshot lifecycle and operation tracking; this package never hosts its own
`tea.Program` and never imports a daemon/backend/storage package.

Date: 2026-12-06
API status: the API worker has committed `SubscriptionService.Edit`,
`EditSubscriptionRequest`/`EditSubscriptionResponse`, typed last-attempt/success/
next-refresh/shared-count fields and `CoreService.GetDiagnostics`. The page uses
them through `pages.ExtendedAPI`; no edit field is faked when the daemon lacks
that interface.

## 1. Constructor

```go
package subscriptions // internal/tui/pages/subscriptions

func New(deps pages.Deps) pages.Page
```

`New` returns a page that satisfies the frozen `pages.Page` contract and also
implements the optional opener:

```go
func (p *page) OpenAddForm() (pages.Modal, tea.Cmd) // pages.AddFormOpener
```

Root uses `OpenAddForm` for `pages.OpenAddSubscription` (Overview first-run).
The returned command is the Huh form startup command; root pushes the returned
modal and batches the command into the program.

## 2. Forms API

```go
package forms // internal/tui/forms

type SubscriptionOptions struct {
    ProxyAvailable  bool          // include "Through active proxy" only when true
    Offline         bool          // daemon unreachable; keep the form open but explain
    DefaultInterval time.Duration // zero means the TUI default of 6h
}

func NewAddSubscription(deps pages.Deps, opts SubscriptionOptions) *SubscriptionModal
func NewEditSubscription(deps pages.Deps, sub viewmodel.SubscriptionView, opts SubscriptionOptions) *SubscriptionModal

func (m *SubscriptionModal) SetSnapshot(snapshot viewmodel.Snapshot) // optional
```

`*SubscriptionModal` implements `pages.FormModal` (`pages.Modal` +
`Form() pages.FormAdapter` + `Submit() tea.Msg`). It embeds a real
`*huh.Form`; Huh's `Update` result is adapted back to the concrete type inside
the modal. No nested `tea.Program` exists. Root only sees `pages.Modal` /
`pages.FormModal`.

`DesiredSize` follows DESIGN.md §9.3 exactly: `min(72, W-4) x min(20, H-4)`,
or a full-screen deterministic dialog below 60 columns / 18 rows. The dialog
never exceeds 20 rows on a large terminal. Public results:

| Terminal | DesiredSize | Centered rect with margin 1 |
|---|---|---|
| 120×40 | 72×20 | x=24, y=10 |
| 150×70 | 72×20 | x=39, y=25 |
| 100×30 | 72×20 | x=14, y=5 |
| 80×24 | 72×20 | x=4, y=2 |
| 72×24 | 68×20 | x=2, y=2 |
| 60×18 | 56×14 | x=2, y=2 |
| 40×12 | 40×12 full-screen | x=0, y=0 |

Root's overlay placement must use `DesiredSize` as the authority (already the
`pages.Modal` contract); no page-side concatenation below the screen. The modal title and Cancel/Submit
footer are fixed; the embedded Huh group scrolls the focused field
(`WithShowHelp(false)`), so every field stays reachable and the focused input
or a validation error is never clipped. URL privacy guidance is a one-line
field description on the URL input (`Full URL; credentials stay private and
are never shown.`, or the keep/replace hint in edit), not several rows above
the form. Only the offline warning, current-origin line and actionable
conflict/reveal hints appear above the fields, and those wrap/scroll as needed.

`NewAddSubscription`/`NewEditSubscription` are exported for tests and for a
future root-owned "edit from anywhere" action. The page itself opens edit with
`pages.OpenModal`.

Confirmation modal (owned by this worker, not Huh; destructive actions default
to Cancel):

```go
type ConfirmOptions struct {
    Title, Message, Detail string
    ConfirmLabel, CancelLabel string
    Destructive bool
    Irreversible bool       // extra "cannot be undone" warning (remove)
    Action tea.Msg          // emitted once on confirm
    ReturnFocus keymap.Focus
}
func NewConfirm(deps pages.Deps, opts ConfirmOptions) *ConfirmModal
```

`ConfirmOptions.Irreversible` adds the explicit "cannot be undone" warning for
removal; disabling a source is disruptive but reversible and sets it false.
`ConfirmModal.Result()` emits `pages.RemoveSubscription` /
`pages.SetSubscriptionEnabled` only after the visible confirm action is focused
and activated.

`*ConfirmModal` implements `pages.Modal`. Cancel is the default focus; `Esc`
and `n` cancel, `Tab`/`Shift+Tab`/left/right move between Cancel and the
confirm action, and `Enter` confirms only after focus is visibly on Confirm.
There is no hidden `y` shortcut: every confirm route is advertised. The
irreversible warning is pinned above a scrollable body and remains visible at
40×12.

## 3. Mutation correlation (root must do this)

A Huh form **must not close when its local form state becomes complete**. It
returns the typed action below and stays open pending the server result:

```go
pages.AddSubscription{URL, Name, Enabled, FetchMode, RefreshInterval time.Duration}
pages.EditSubscription{ID, ExpectedRevision, Name, URL, ReplaceURL, Enabled,
                        RefreshInterval, FetchMode}
```

Root executes the RPC in its own `tea.Cmd`, then forwards the
`pages.MutationResult` to the open modal (as well as to pages) while the modal
is still on the stack, then reloads the snapshot.

Exact mutation kinds (same strings as `internal/tui/commands.go`):

```text
subscription.add
subscription.edit
subscription.remove
subscription.enable
subscription.disable
```

`MutationResult.EntityID` should be the subscription ID when known. The form
accepts its result by kind (and, for edit, by entity ID); root does not need to
invent a form-only correlation key. On `Err != nil` the form stays open, keeps
the non-secret draft, rebuilds its editable Huh form with the same values, and
shows the recoverable error. On success it clears sensitive buffers and closes.
If root closes the modal before the mutation result, the form cannot prove
success; root must not synthesize success.

For revision conflicts (`ERROR_CODE_REVISION_CONFLICT`), the form shows a
recoverable conflict message and emits `pages.ReloadSnapshot{}`. It never
overwrites the server value with a stale draft. The page forwards every snapshot to the form it created, so after the reload
`SetSnapshot` updates `ExpectedRevision` from the fresh subscription and the
user can retry without losing field text. Root may also call the optional
`SetSnapshot` on the open modal.

Short remove/toggle confirmations emit `pages.RemoveSubscription` /
`pages.SetSubscriptionEnabled` from `ConfirmModal.Result()` when root closes
the layer. The page never mutates the snapshot itself.

## 4. Page actions and hints

| Page action | Emitted message |
|---|---|
| `a` Add | `pages.OpenModal` with the real add form |
| `e` Edit | `pages.OpenModal` with the real edit form when `pages.AsExtended` is true; otherwise a visible explanation (no fake fields) |
| `r` Refresh selected | `pages.RefreshSubscriptions{IDs: []string{id}}` |
| `R` Refresh all | `pages.RefreshSubscriptions{All: true}` |
| `d` Remove | `pages.OpenModal` confirm → `pages.RemoveSubscription{ID}` |
| `Space` enable | `pages.SetSubscriptionEnabled{ID, Enabled: true}` |
| `Space` disable | confirm → `pages.SetSubscriptionEnabled{ID, Enabled: false}` |
| `Enter` inspect / `Esc` back | page-local detail state only |
| arrows/`j`/`k`/PgUp/PgDn/Home/End | page-local table/detail scrolling only |

Forward these messages to the page's `Update`. The page emits no
`Connect`, `Disconnect` or `Quit`; navigating or closing the TUI never changes
connectivity.

## 4a. Subscription page geometry and detail content

- Wide (`>=120`): main/detail split with detail 36–44 columns (30%, capped).
- Standard (`96–119`): split only when detail `>=34` and main `>=48`; at 100
  columns this is 65/34 with a one-cell gap.
- Compact/narrow (`<96` or height too small): no split; `Enter` replaces the
  list with the full-width scrollable detail and `Esc` returns.
- Table columns are page-local but match the shared subscription policy with
  raised metadata minimums: `STATE` 8, `NODES` 5, `LAST REFRESH` 12,
  `ERROR` 6, flexible `NAME` 12–40. Metadata is allocated before the name grows;
  the `LAST REFRESH` header and compact age are never truncated.
- Detail labels are never clipped. Wide detail uses a 12-cell aligned label
  column; when the value does not fit or wrapping is required, the value is
  stacked under its complete label. The safe origin wraps in the detail
  viewport; path/query/token text is never shown. Ages are compact in the
  table and `age · full-time` in detail, with a separate full `Next at` row.

## 5. What root must provide

Current root status (integration note): `internal/tui/app.go` forwards
`MutationResult` to every page but not yet to the open modal. The page also
forwards the result to the form it created, so form state/secret buffers are
correct today. Root should still forward `MutationResult` to the top modal so
it can observe `Modal.Closed()` and pop the layer immediately; until then the
closed modal is removed on the next key event, not lost.

- One authoritative `viewmodel.Snapshot`; call `SetSnapshot` on the page after
  every projection and on resize-induced relayout.
- A real `pages.Deps` with `Client`, `Clock`, `Theme`, `Keys`.
- `pages.AsExtended(client)` must distinguish a daemon with the edit RPC from
  one without it. When false, editing is visibly read-only/unsupported.
- `MutationResult` delivery to the open modal (see §3). The page also forwards
  results and snapshots to the form it created, so form state is correct even
  before root adds modal forwarding.
- Snapshot reload after every mutation; the page preserves its cursor by
  subscription ID and reports removals inline.
- No root action handling for subscription keys on this page except page
  navigation and the modal stack. `R` means refresh-all here, never reconnect.

## 6. Refresh state semantics

Observed `REFRESH` operations render only their real state: `ACCEPTED` shows
`QUEUED`, `RUNNING` shows `REFRESHING`; completed/total is shown only when
`Total > 0`. Aggregate progress is the sum of real running-operation counters.
There is no timer-based parsing/applying phase and no synthetic percentage.

The page derives refresh display only from real data:

- active `REFRESH` operations in `Snapshot.Operations` (or page-local
  `OpBegin`/`OpProgress`/`OpEnd` if root forwards them);
- `LastAttempt`, `LastSuccess`, `LastError` and typed `LastErrorDetail`;
- operation `Completed/Total` only when `Total > 0` (never a synthetic percent).

No timer-driven phase, fake count or fake last-success value is rendered.
Failed refreshes keep the previous node count and show
`Refresh failed — using last valid snapshot`.

## 7. Security

- The edit form never receives the stored URL. Its URL field starts empty;
  empty + `ReplaceURL=false` retains the server-side secret.
- Add/edit URL input is masked by default; `Ctrl+R` explicitly reveals while
  editing. The only visible URL hints are one-line field descriptions:
  add — `Full URL; credentials stay private and are never shown.`;
  edit — `Leave empty to keep the stored URL; type only to replace it.`
  Placeholder text (`https://provider.example/subscription`) is a fake,
  documented example and never a real endpoint.
  Reset hides and clears the URL on cancel/success.
- `Ctrl+L` in edit mode requests an explicit reload when the daemon reported a
  newer revision. A small in-dialog confirmation warns that it discards the
  draft and clears the URL; `y` confirms, `n`/`Esc` keeps the draft.
- Rendered source text is reduced to scheme/host origin only; no path, query,
  token, UUID or password is shown in the table, detail or form. A value
  without an absolute scheme is treated as `origin unavailable`, never passed
  through raw.
- Bracketed paste is forwarded to Huh/Bubbles with terminal control sequences
  sanitized first; percent escapes, `+` and query strings are not normalized.
- All external text is sanitized by `components` before rendering.

## 8. Implemented files

```text
internal/tui/pages/subscriptions/page.go      pages.Page + AddFormOpener
internal/tui/pages/subscriptions/view.go      pure wireframe rendering
internal/tui/forms/modal.go                   Huh v2 add/edit adapter
internal/tui/forms/theme.go                   semantic theme -> Huh styles
internal/tui/forms/confirm.go                 root-style confirm modal
internal/tui/pages/subscriptions/*_test.go    actions, geometry, redaction
internal/tui/forms/*_test.go                  mask/reveal, paste, conflict, pending
docs/redesign/subscriptions-report.md         verification and limits
```

Dependency: `charm.land/huh/v2 v2.0.3` was added exactly once to
`go.mod`/`go.sum`, together with its real transitive modules
(`catppuccin/go v0.2.0`, `x/exp/ordered v0.1.0`, `x/exp/strings
v0.0.0-20240722160745-212f7b056ed0`, `hashstructure/v2 v2.0.2`). No competing
`go mod tidy` was run by this worker.
