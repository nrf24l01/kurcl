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

## 3. Functional closure of the independent review

Reviewed commit: `6c9ea6c`. Functional closures landed in `4eac3a9`; visual
acceptance additions landed in `c6865be`; multiline-paste proof in `7e61c6c`;
scheme-less credential redaction in the hardening commit; the blocking
`applyNavigation` workaround was removed in the follow-up async-lifecycle commit
described in §3.2. Every row below is backed by a
production path in this worker's scope and a named regression test; none is
claimed from a render/screenshot alone.

| Finding | Sev | Status | Fix commit | Production path | Regression test(s) |
|---|---|---|---|---|---|
| P1-1 add refresh interval was rendered/validated but discarded | P1 | **Closed** | `4eac3a9` | `forms/modal.go` `addAction()` sets `pages.AddSubscription.RefreshInterval` from the parsed/validated field. Shared field + root RPC bridge are root-owned (`internal/tui/pages/actions.go`, `internal/tui/commands.go`, committed in `3e14268`; this worker does not claim them). | `TestAddActionCarriesRefreshInterval`, `TestInvalidURLDoesNotSubmit` |
| P1-2 conflict auto-adopted new revision, then stale draft overwrote newer fields | P1 | **Closed** | `4eac3a9` | Immutable edit baseline (`baseRevision/baseName/baseEnabled/baseFetch/baseInterval`). Snapshot drift while dirty only sets `serverChanged`; conflicts keep the old revision and block `Submit`. Baseline advances only in `applyLatest`, reached only after `Ctrl+L` + visible `y` confirmation (discards draft, clears URL/reveal). | `TestRevisionConflictKeepsOldBaselineAndBlocksOverwrite`, `TestSnapshotDriftWhileDirtyNeverRebases`, `TestExplicitReloadFromSnapshotRebuildsFocusForTyping` |
| P1-3 edit form never Huh-initialized; rebuilt form typing dead | P1 | **Closed** | `4eac3a9`; async-lifecycle commit | Page edit batches `m.Init()` with `pages.OpenModal`; `rebuildForm` returns `form.Init()` plus state-only focus restoration and is batched from error/conflict/no-op paths. `navigateField` validates with state-only Huh calls and returns Huh's navigation command to the host; completion arrives later as a routed message. **Update never executes a `tea.Cmd`**, so cursor blink (530 ms) cannot block root. | `TestEditFormInitializesFirstFieldImmediately`, `TestEditModalReturnedByPageIsHuhInitialized`, `TestRebuiltFormTypingWorksWithoutTabWorkaround`, `TestRebuiltFormPreservesURLFocusAfterError`, `TestTabAndEnterCompleteThroughReturnedCommands`, `TestUpdateNeverBlocksOnReturnedCommands`, `TestInvalidFieldBlocksTabAndShowsError` |
| P1-4 minimal 40x12 view leaked raw ESC/BEL | P1 | **Closed** | `4eac3a9` | Every minimal-view line is sanitized and clipped with the theme ellipsis before `FitBlock`. | `TestMinimalViewSanitizesUntrustedNames`, `TestMinimalViewSanitizesAllBranches` |
| P2-1 foreign mutation results produced subscription notices | P2 | **Closed** | `4eac3a9` | `onMutation` gates on `subscription.*` kind and matching entity; node/global results never touch page notices. | `TestForeignMutationResultsDoNotProduceSubscriptionNotices` |
| P2-2 add success emitted false "source disappeared" | P2 | **Closed** | `4eac3a9` | Disappearance warning only when no add-focus move occurred and the old ID is actually absent. | `TestAddSuccessFocusesNewSourceWithoutFalseDisappearance`, `TestAddMutationFocusesNewSubscriptionAfterReload` |
| P2-3 "Unique nodes" showed exclusive count | P2 | **Closed** | `4eac3a9` (labels fixed `c6865be`) | Detail uses `node_count` for Unique, shared subset for Shared, and a separate Exclusive row. | `TestDetailUniqueAndSharedCountsAreAccurate`, `TestMetadataLabelsAreNeverTruncated` |
| P2-4 no-op edit ran an RPC and faked "updated" | P2 | **Closed** | `4eac3a9` | `dirty()` compares to the baseline; unchanged edit returns nil, no action/RPC, notifies `No changes to save.` and stays editable. | `TestNoOpEditDoesNotEmitOrSubmit`, `TestEditKeepsServerSecretUnlessReplaced` |
| P2-multiline paste | P2 | **Closed** | `c6865be` (regression test) | Huh paste is sanitized to single-line; line breaks become spaces and the result fails URL validation instead of concatenating. | `TestMultilinePasteIsRejectedNotConcatenated`, `TestBracketedPastePreservesPercentAndPlus` |
| P3-1 age labels ignored Tick | P3 | **Closed** | `4eac3a9` | `Update` handles `pages.Tick` by reading `deps.Clock.Now()`; View stays pure. | `TestTickRefreshesAgeContext` |
| P3-2 hidden confirm keys / clipped irreversible warning | P3 | **Closed** | `4eac3a9` | Undiscoverable `y/h/l` shortcuts removed; footer advertises Tab/arrows/Enter/Esc; warning is pinned above a scrollable body and visible at 40x12. | `TestConfirmDestructiveDefaultsToCancelAndShowsIrreversibleWarning`, `TestConfirmRenderFitsEverySizeAndTheme`, `TestConfirmDesiredSizeRespectsDialogCap` |
| P3-3 scheme-less origin could expose path/query/token | P3 | **Closed** | `4eac3a9`, `c6865be`, hardening commit | `safeOrigin` returns only absolute http(s) scheme+host, else empty -> `origin unavailable`. Page **and** form error redaction strip scheme-less host/path tokens including `user:pass@host/path?query` (previous gap existed in the form's second line of defence). | `TestSchemeLessOriginNeverLeaksPathQueryToken`, `TestFullSafeOriginReachableViaInspectWithoutSecrets`, `TestServerErrorTextCannotLeakFullSubscriptionURL`, `TestSchemeLessErrorWithCredentialsIsRedacted` (page + forms), `TestServerErrorRedactsSchemeLessURLCredentials` |
| P3-4 offline form could submit; offline Hints advertised no-op Back | P3 | **Closed** | `4eac3a9` | `Submit` and Huh completion both block when `opts.Offline`; `Hints()` emits Back only when `canGoBack()` (detail/full-screen detail). | `TestOfflineFormCannotSubmit`, `TestOfflineHintsDoNotAdvertiseNoOpBack` |

Additional functional guarantees from the same scope (not review findings but
required for a complete workflow):

| Behavior | Proof |
|---|---|
| Local Huh completion never closes before the daemon result | `TestAddSubmitReturnsTypedActionAndDoesNotCloseLocally`, `TestFormRetainsUntilMatchingMutationResult` |
| Recoverable server error keeps draft + focus and retries | `TestServerErrorKeepsDraftAndCanRetry`, `TestRebuiltFormPreservesURLFocusAfterError` |
| Stored URL never round-trips; empty keeps secret | `TestEditKeepsServerSecretUnlessReplaced`, `TestEditFormNeverContainsStoredURLAndStartsWithEmptyField` |
| Masked URL, focused reveal, hide on blur, cleared on success/cancel | `TestAddFormMasksAndRevealsURLThroughCurrentFocusedField`, `TestRevealHidesWhenLeavingURLField`, `TestSuccessAndResetDestroyRenderedSecretBuffers`, `TestCancelClearsSecretBuffers` |
| Typing q/c/R/1 in a field never fires global actions | `TestTypingGlobalLettersStaysInTheForm`, `TestNoConnectDisconnectOrQuitFromPage` |
| Refresh targets selected/all; no-op navigation never disconnects | `TestRefreshActionsTargetSelectedAndAll`, `TestNoConnectDisconnectOrQuitFromPage` |
| Real refresh progress only | `TestRefreshOperationUsesRealProgressAndAggregate` |
| Cursor by stable ID; removal nearest survivor | `TestCursorPreservedByIDAndNearestSurvivor` |
| Edit unavailable without ExtendedAPI is visibly refused, never faked | `TestAddOpensRealFormAndEditRequiresExtendedAPI`, `TestPageHintsNeverAdvertiseUnsupportedEdit` |

### 3.1 Gate status at consolidation (current source)

Run from the working tree with all own changes applied:

```sh
go test ./internal/tui/forms ./internal/tui/pages/subscriptions -count=1   # ok
go test -race ./internal/tui/forms ./internal/tui/pages/subscriptions -count=1 # ok
go vet ./internal/tui/forms ./internal/tui/pages/subscriptions             # clean
go test ./internal/tui/... -count=1                                         # ok (~24s root, no hang)
```

`TestUpdateNeverBlocksOnReturnedCommands` and
`TestTabAndEnterCompleteThroughReturnedCommands` are the async-lifecycle gates;
no test now depends on a command being executed inside `Update`.

`TestServerErrorTextCannotLeakFullSubscriptionURL` reported by the API owner as
failing under their full run is **green here and root cause is identified**: the
assertion matched a contiguous phrase in the wrapped page render, so it was
wrap-sensitive rather than privacy-sensitive. The actual redaction was correct.
The assertion now runs on the detail pane text with whitespace collapsed
(`collapseSpace`), keeps every secret-absence check, and additionally asserts
the full rendered page at 150x40 plus exact bounds. No privacy assertion was
deleted or weakened, and the production redaction was strengthened rather than
relaxed (`redactText` now covers scheme-less `user:pass@host/path?query`).

Probe-file provenance: the untracked `zz_probe*_test.go` files listed by root
were **not** created by this worker (they referenced root fixtures/model
internals outside this worker's scope) and are not present in the working tree;
this worker's temporary probes were all named `*_tmp_test.go` and were removed
after use. Real bugs from probing were converted to the bounded named
regressions listed in §3, not deleted.

### 3.2 Async lifecycle fix (own scope, supersedes the earlier workaround)

**Blocker fixed:** an earlier hardening commit called `cmd()` inside
`applyNavigation`, so a Tab/Enter executed `cursor.Blink` (530 ms `tea.Tick`)
synchronously and froze root's `Update`. That violated TUI_SPEC §10.2/§11
(no blocking work in `Update`). It is removed entirely:

- `applyNavigation` and its recursive/animation filtering are deleted. No
  production `Update` path in this scope executes a `tea.Cmd` (verified by
  scanning non-test files for `cmd()`).
- `navigateField` only calls state-only Huh methods (`Blur`, `Error`, `Focus`,
  `NextField`, `PrevField`) and returns the command Huh produced. The runtime
  executes it; root (`83f3ced`, root-owned) routes the resulting non-key
  messages to the top modal, where `Form.Update` advances focus, changes group,
  or completes the form and `finishIfDone` emits exactly one typed action.
- Tests were corrected to the real Bubble Tea lifecycle: a bounded async runner
  executes returned commands and routes messages, dropping slow animation ticks
  instead of draining them. `TestUpdateNeverBlocksOnReturnedCommands` asserts a
  direct `Update(Tab)` returns in <50 ms (CI budget 100 ms),
  `TestTabAndEnterCompleteThroughReturnedCommands` proves async focus changes,
  typing and exactly one action, and `TestUpdateReturnsFastAcrossNavigationAndCompletion`
  bounds every path while confirming `q/c/R/1` stay field content.
- Unchanged and still covered: edit Init, server-error rebuild focus, immutable
  conflict baseline, and "modal closes only on the real mutation result".

### 3.3 Visual acceptance additions

- **F01 subscriptions metadata:** standard widths split 65/34 at 100 (detail
  min 34, main min 48) and 34 at 96; wide >=120 uses 36-44 detail; otherwise no
  split and `Enter` opens the full-width scrollable detail. Detail rows reserve
  a 12-cell label column and stack/wrap values rather than clipping labels;
  table metadata minimums protect `STATE/NODES/LAST REFRESH/ERROR` before the
  flexible name grows. Table shows compact ages; detail shows
  `age · full-time` plus full `Next at`. Safe origin (scheme/host only) wraps
  and is fully reachable via Enter; path/query/token remains removed.
  Proof: `TestMetadataLabelsAreNeverTruncated`,
  `TestTableHeadersAndMetadataColumnsAtStandardAndCompact`,
  `TestFullSafeOriginReachableViaInspectWithoutSecrets`,
  `TestTimestampFullValueInDetailNotClipped`.
- **F15 form dialog height:** `DesiredSize` is `min(72,W-4) x min(20,H-4)`
  (full-screen below 60x18), never 23 rows at 120x40. Title/footer stay fixed;
  Huh scrolls every field; validation errors remain visible. URL privacy
  guidance is a one-line field description. Proof:
  `TestDesiredSizeRespectsDesignCaps`,
  `TestExactHeight20KeepsEveryFocusedFieldAndFooterVisible`,
  `TestExactHeight20EditFieldsResizeAndFooter`,
  `TestResizeWhileEditingKeepsFocusedURLAndMaskedDraft`,
  `TestValidationErrorVisibleAtExactHeight20`.

## 4. Known limits and integration notes

- Root mutation delivery is expected to forward `pages.MutationResult` to the
  top modal in the same `Update`. The page also forwards results and snapshots
  to the form it created as a fallback, but immediate modal pop depends on root
  observing `Modal.Closed()`.
- An explicit conflict reload intentionally discards the draft. There is no
  three-way field merge yet; this is the safe minimum defined by the review.
- **Modal lifecycle ownership (root-owned):** root's `handleMutation` delivers
  `pages.MutationResult` to the top modal once (`internal/tui/session.go`), and
  `pushPages` delivers the latest snapshot to any `pages.SnapshotAware` modal
  (`internal/tui/app.go`). The subscriptions page therefore no longer keeps or
  forwards to the form it opened; it only updates its own row notices and the
  new-source focus. `*forms.SubscriptionModal` implements `pages.SnapshotAware`,
  so a conflict reload reaches the open form from root without page help. Unit
  tests use a `modalHost` fixture that performs root's delivery explicitly
  (`TestModalHostOwnsDeliveryAndPageDoesNotRedeliver`,
  `TestAddSuccessClosesViaHostAndNotifiesOnce`,
  `TestWrongOperationResultDoesNotCloseOrNotify`,
  `TestFormIsSnapshotAwareForRootConflictReload`).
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
- Interval bridge: `pages.AddSubscription.RefreshInterval` and the root command
  mapping are root/shared-owned (`3e14268` and the root's later wiring). This
  worker only emits the parsed field and tests it; root must keep that mapping
  when the shared action changes. Not claimed as this worker's implementation.
- Fixture F15's input script (`a;type:not-a-url`) is root/fixture-owned. With
  the field order unchanged (name first), the parent fixture must send
  Tab/Enter to the URL field before typing invalid text, then Enter to show
  validation. The form itself now renders a focused, editable first field
  without a Tab workaround; no field order was changed.
- The screenshot/fixture worker must use `TEST FIXTURE` fixtures. The form never
  contains the stored URL, and the page never renders a full source URL.
