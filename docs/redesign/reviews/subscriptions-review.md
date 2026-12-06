# Subscriptions page and Huh add/edit forms — independent re-review

**Original reviewed commit:** `6c9ea6c` (`feat(tui): implement subscriptions page and Huh add/edit forms`).

**Re-reviewed final scope:** `b83b065` (`fix(tui): never execute modal commands
inside Update (async lifecycle)`) on top of `09e9a40` (host-independent
navigation and scheme-less redaction) and the earlier functional fixes:
`4eac3a9` (P1–P3 closure), `c6865be` (visual metadata/safe-origin), `7e61c6c`
(multiline-paste regression), `83f3ced` (root non-key modal routing, integration
evidence only), and the shared interval bridge committed in `3e14268`.

**Scope:** `internal/tui/pages/subscriptions/`, `internal/tui/forms/`,
`docs/redesign/subscriptions-contract.md`,
`docs/redesign/subscriptions-report.md`, `TUI_SPEC.md` (§6, §9, §10, §11),
`docs/redesign/PAGE-CONTRACT.md`, `docs/redesign/API-CONTRACT.md` §5. Root was
inspected read-only only where the page/forms contract crosses it
(`internal/tui/app.go` modal routing, `internal/tui/commands.go` add/edit
bridge, `internal/tui/pages/actions.go`). No broad root audit was performed.

**Method:** read-only. Temporary probes were created in an isolated
`git archive HEAD` copy under `/tmp/opencode/kurcl-final`, not in the product
tree, and were deleted. No product file was edited; the only file changed by
this re-review is this review document.

## Verdict

**All original P1, P2 and P3 findings are closed, and the follow-up P2 latency
defect is fixed.** The final async-lifecycle commit removes
`applyNavigation`/`isAnimationMessage` and all synchronous command execution:
no production `Update` path in `forms`/`pages/subscriptions` calls a `tea.Cmd`.
`navigateField` validates with state-only Huh methods and returns Huh's command;
the runtime executes it and root (`83f3ced`) routes the resulting non-key
messages to the top modal, where focus advances, the group changes or the form
completes and emits exactly one typed action.

Measured against `b83b065`: direct `Modal.Update(Tab)` **~1 ms** and
`Update(Enter)` **~5 ms**; root `Update(Tab)` **~4–8 ms** and `Update(Enter)`
**~6 ms**; async execution moves focus name→URL→fetch→interval→enabled and
emits exactly one `AddSubscription` with the typed URL. No 530 ms block remains.
The prior P3 comment/recursion mismatch is moot because the recursive helper is
deleted.

Functional acceptance of the page/forms is met. **No PNG/PTY visual acceptance
is claimed here; that remains for the capture phase with proven captures.**

## Evidence

Scoped commands run against the current tree (`b83b065` plus the uncommitted
non-owned changes noted in Limits). The TUI packages are green:

```sh
go test ./internal/tui/forms ./internal/tui/pages/subscriptions -count=1
# ok .../forms 2.34s   ok .../subscriptions 0.15s
go test -race ./internal/tui/forms ./internal/tui/pages/subscriptions -count=1
# ok .../forms 6.12s   ok .../subscriptions 2.33s
go vet ./internal/tui/forms ./internal/tui/pages/subscriptions
# clean
go test ./internal/tui -run 'Test[^Z]' -count=1
# ok .../tui 3.55s
go test ./internal/tui/... -count=1      # isolated clean checkout of b83b065
# all internal/tui packages ok (forms, subscriptions, overview, nodes, logs, ...)
```

The uncommitted working tree currently shows an unrelated `overview` golden
mismatch from non-owned edits; the clean `b83b065` checkout is green for the
whole `internal/tui/...` tree. This review's scope packages are green in both.

Deterministic probes in the isolated HEAD copy (removed afterwards) produced the
outputs quoted below. The async test runner (`runAsyncCollect`) executes returned
commands on a goroutine, routes messages back to the modal, and drops commands
slower than 60 ms (cursor blink) instead of draining them, matching the real
Bubble Tea lifecycle. It does not simulate focus inline.

## Prior finding closure

| Prior | Sev | Status | Concrete evidence (current code) |
|---|---|---|---|
| P1-1 add refresh interval rendered/validated but discarded | P1 | **Closed** | `forms/modal.go` `addAction()` sets `pages.AddSubscription.RefreshInterval`; root `commands.go` `addSubscriptionCmd` maps it to `durationpb`. End-to-end probe typed `7h` and the **actual** `AddSubscriptionRequest` carried `refresh_interval=7h0m0s` (URL correct). Committed `TestAddSubscriptionWiresFormInterval` (asserts 7 h) and `TestAddSubscriptionOmitsZeroInterval` pass. Shared field/RPC bridge is root-owned `3e14268`; not claimed by this worker. |
| P1-2 conflict auto-adopted revision, stale draft overwrote newer fields | P1 | **Closed** | Immutable baseline (`baseRevision/baseName/baseEnabled/baseFetch/baseInterval`). A newer snapshot while dirty only sets `serverChanged`; conflict keeps the old revision and blocks `Submit`. Baseline moves only in `applyLatest`, reached only after `Ctrl+L` + visible `y`. `TestRevisionConflictKeepsOldBaselineAndBlocksOverwrite` proves: conflict keeps revision 3 and draft; fresh revision-4 snapshot with `Name=New/Enabled=false/FetchMode=proxy` does **not** rebase; after reload `ExpectedRevision=4`, untouched `Enabled/FetchMode/RefreshInterval/ReplaceURL` are nil, only the edited name is sent. Root probe: conflict emitted **no** edit request. |
| P1-3 edit form never Huh-initialized; rebuilt typing dead | P1 | **Closed** | Page edit batches `m.Init()` with `OpenModal`; `rebuildForm` returns `form.Init()` + state-only focus restore. `navigateField` validates with state-only Huh calls and returns Huh's navigation command; the runtime executes it and root routes the result back. Root probe: typing `X` immediately after opening edit reached the name (`PersonalX`) in ~48 ms; Shift+Tab moved back; Enter submitted exactly one edit with `replace_url=false`, `ExpectedRevision=2`, `URL=nil`. `TestEditFormInitializesFirstFieldImmediately`, `TestEditModalReturnedByPageIsHuhInitialized`, `TestRebuiltFormTypingWorksWithoutTabWorkaround`, `TestTabAndEnterCompleteThroughReturnedCommands`, `TestUpdateNeverBlocksOnReturnedCommands`, `TestInvalidFieldBlocksTabAndShowsError` pass. |
| P1-4 minimal 40×12 view leaked raw ESC/BEL | P1 | **Closed** | Every minimal-view line is sanitized and clipped before `FitBlock`. `TestMinimalViewSanitizesUntrustedNames`, `TestMinimalViewSanitizesAllBranches` pass (empty/offline/OSC cases). |
| P2-1 foreign mutation results produced subscription notices | P2 | **Closed** | `onMutation` gates on `subscription.*` + matching entity. `TestForeignMutationResultsDoNotProduceSubscriptionNotices` passes; root probe with `node.add`/`node.disable` left the page notice empty. |
| P2-2 add success emitted false “source disappeared” | P2 | **Closed** | Disappearance warning only when no add-focus move and the old ID is truly absent. `TestAddSuccessFocusesNewSourceWithoutFalseDisappearance` passes; probe notice `Subscription added · imported 3 nodes`, selected new source. |
| P2-3 “Unique nodes” showed exclusive count | P2 | **Closed** | Detail shows `Unique nodes` = `node_count`, `Shared nodes`, and a separate `Exclusive` row. `TestDetailUniqueAndSharedCountsAreAccurate`; probe `10 / 2 / 8`. Labels fixed in `c6865be`. |
| P2-4 no-op edit ran an RPC and faked “updated” | P2 | **Closed** | `dirty()` compares to baseline; unchanged edit returns nil, no action/RPC, notifies `No changes to save.`, stays open. `TestNoOpEditDoesNotEmitOrSubmit` passes. |
| P2-multiline paste concatenated | P2 | **Closed** | Paste is sanitized to one line; line breaks become spaces and fail URL validation. `TestMultilinePasteIsRejectedNotConcatenated` (added `7e61c6c`) and `TestBracketedPastePreservesPercentAndPlus` pass. |
| P3-1 age labels ignored Tick | P3 | **Closed** | `Update` handles `pages.Tick` via `deps.Clock.Now()`. `TestTickRefreshesAgeContext`; probe clock advanced 12:00:02→12:00:03. |
| P3-2 hidden confirm keys / clipped irreversible warning | P3 | **Closed** | `y/h/l` shortcuts removed; footer advertises Tab/arrows/Enter/Esc; warning pinned above scrollable body. Probe at 40×12 contains `cannot be undone`; `y`/`l` inert. `TestConfirmDestructiveDefaultsToCancelAndShowsIrreversibleWarning`, `TestConfirmDesiredSizeRespectsDialogCap` pass. |
| P3-3 scheme-less origin could expose path/query/token | P3 | **Closed (strengthened)** | `safeOrigin` returns only absolute http(s) scheme+host else empty. Page **and** form `redactText` now also strip scheme-less host/path tokens **including `user:pass@` userinfo**. `TestSchemeLessOriginNeverLeaksPathQueryToken`, `TestSchemeLessErrorWithCredentialsIsRedacted` (page), `TestServerErrorRedactsSchemeLessURLCredentials` and `TestSchemeLessErrorWithCredentialsIsRedacted` (forms) pass. The earlier “privacy test failure” was a wrap-sensitive contiguous-phrase assertion: the test now collapses whitespace on the detail text, **retains every secret-absence assertion** (`pass@`, `private`, `token=abc`, `user:`) and adds full-page + exact-bounds checks. No assertion was removed or weakened. |
| P3-4 offline form could submit; offline Hints no-op Back | P3 | **Closed** | `Submit` and Huh completion block when `opts.Offline`; `Hints()` emits Back only when `canGoBack()`. `TestOfflineFormCannotSubmit`, `TestOfflineHintsDoNotAdvertiseNoOpBack` pass. |

## Visual / interaction acceptance additions (`c6865be`)

- **Standard 100×30 split:** page-local rect gives 65/34 (detail min 34, main
  min 48, 1-cell gap); the shell body (98 cells) renders 63/34, detail still 34.
  The committed development-fixture capture (`d59693a`)
  `docs/screenshots/redesign/preview-v2/F01-subscriptions-100x30-dark/01-frame.txt`
  shows the detail pane at columns 64–97 (34 wide) and full labels. **No PNG
  acceptance is claimed.**
- **Full labels / no clipping:** `TestMetadataLabelsAreNeverTruncated` and
  `TestTableHeadersAndMetadataColumnsAtStandardAndCompact` pass at 100/96/72/60;
  table headers `NAME/STATE/NODES/LAST REFRESH/ERROR` intact; table shows only
  compact ages.
- **Full time and Next at:** detail shows `age · HH:MM:SS` and a full
  `Next at` timestamp. `TestTimestampFullValueInDetailNotClipped` passes.
- **Safe origin reachable:** `TestFullSafeOriginReachableViaInspectWithoutSecrets`
  passes; origin wraps in the scrollable detail, is fully reachable after
  `Enter`, and path/query/token are absent.
- **Form dialog 72×20 centered:** `TestDesiredSizeRespectsDesignCaps` passes for
  all seven sizes; root probe placed it at (24,10) at 120×40 and (39,25) at
  150×70. `TestExactHeight20KeepsEveryFocusedFieldAndFooterVisible`,
  `TestExactHeight20EditFieldsResizeAndFooter`,
  `TestResizeWhileEditingKeepsFocusedURLAndMaskedDraft` pass: every focused
  field stays visible while the Huh group scrolls, and the footer stays fixed.
  The committed fixture capture (`d59693a`) shows the modal top border at columns
  24–95 (72 wide) and rows 10–29 (20 tall).

## Follow-up P2 (introduced after the first re-review) — fixed in `b83b065`

An intermediate hardening commit (`09e9a40`) executed Huh's returned navigation
command synchronously inside `Update` (`applyNavigation` → `cmd()`), so Tab into
a text input ran `cursor.Blink` (530 ms `tea.Tick`) and froze root. That commit
and its `isAnimationMessage` filter are **deleted** in `b83b065`; the P3
comment/recursion mismatch from that helper is therefore moot.

Current production state:

- `navigateField` (`internal/tui/forms/modal.go:342`) only calls state-only Huh
  methods (`Blur`, `Error`, `Focus`, `NextField`, `PrevField`) and returns the
  command Huh produced. No `cmd()` call exists in any non-test file in
  `forms`/`pages/subscriptions`.
- Root (`83f3ced`) routes every non-key modal command message back to the top
  modal, so Huh's `nextField`/group/completion messages advance focus or
  complete the form there; `finishIfDone` then emits exactly one typed action.
- `Submit` (`modal.go:216`) refuses to re-emit while `pending`/`submitted`, and
  `finishIfDone` has the same guard (`modal.go:374`).

Measured against `b83b065` in the isolated copy:

```text
direct modal:
  Update(Tab)    1.0 ms   (focus -> url; command returned, not executed)
  Update(Enter)  5.1 ms   (async completion; exactly 1 AddSubscription)

root (real modal host):
  Update(Tab)    3.7-7.6 ms   (async focus -> Source URL)
  Update(Enter)  5.9-6.2 ms   (async completion; AddSubscription URL correct,
                               exactly 1 RPC)
```

Async test gates (new names in `forms_test.go`):
`TestUpdateNeverBlocksOnReturnedCommands` (<50 ms budget),
`TestTabAndEnterCompleteThroughReturnedCommands` (async focus/typing + exactly
one action), and `TestUpdateReturnsFastAcrossNavigationAndCompletion` (<100 ms
per path; `q/c/R/1` remain field content). The runner executes returned commands
on a goroutine and drops commands slower than 60 ms instead of draining them, so
it mirrors Bubble Tea and never fakes focus inline.

The static `pages.Modal`/`FormModal`/`FormAdapter` interfaces are unchanged; the
only `pages/actions.go` additions since `6c9ea6c` are `Tick` and
`AddSubscription.RefreshInterval` (additive).

## Integration verification (read-only, root-owned)

- **`83f3ced` non-key modal routing:** `Model.Update` delivers every non-key,
  non-action message to the top modal while one is open; `mutationMsg` is still
  handled before that block, and `handleActionMsg` runs first.
  `TestOpenModalOwnsNonKeyCommandMessages` passes; `TestMutationResultClosesTopModalWithoutKeypress`,
  `TestUnrelatedMutationDoesNotCloseModal`, `TestRootOwnsSingleMutationDelivery`
  pass. This is root-owned and not counted as a subscriptions finding.
- **`3e14268` interval bridge:** `pages.AddSubscription.RefreshInterval`
  (`internal/tui/pages/actions.go`) → `addSubscriptionCmd`
  (`internal/tui/commands.go`) → `AddSubscriptionRequest.RefreshInterval`.
  `TestAddSubscriptionWiresFormInterval` (7 h) and
  `TestAddSubscriptionOmitsZeroInterval` pass; the end-to-end probe confirmed
  7 h on the real request. Root/shared-owned; the forms worker only emits the
  field.

## Compliance / quality summary

| Area | Assessment |
|---|---|
| Huh v2 embedding | **Pass.** `charm.land/huh/v2 v2.0.3` once; no nested `tea.Program`; `Update` result adapted back to `*huh.Form`. |
| Navigation / completion | **Pass.** Exactly one field per Tab, Shift+Tab back, one completion per final Enter, validation blocks advance. No command execution in `Update`; direct Tab 1.0 ms / Enter 5.1 ms, root Tab 7.6 ms / Enter 6.2 ms. |
| Add fields | **Pass.** Name/enabled/fetch/interval wired; interval reaches the real request. |
| Edit CAS / secret retention | **Pass.** Immutable baseline; conflict cannot overwrite newer fields; empty URL + `replace_url=false`; reload adopts fresh revision; untouched metadata nil. |
| Huh completion vs RPC | **Pass.** Local completion never closes; waits for matching `MutationResult`; duplicate submit ignored. |
| Page actions / targets | **Pass.** Add/edit/refresh/refresh-all/remove/enable/disable correct; no Connect/Disconnect/Quit. |
| Cursor stability | **Pass.** Stable-ID restore, nearest survivor, add focuses new source without false disappearance. |
| Table / detail data | **Pass.** Real counts, attempt/success/next, shared/exclusive, full labels and timestamps, full safe origin reachable. |
| Refresh state / progress | **Pass.** Real operations only; QUEUED/REFRESHING; progress only when `Total>0`; failed refresh retains rows. |
| Offline / stale | **Pass.** Rows retained, live actions disabled, offline submit blocked, Hints truthful. |
| Redaction / terminal safety | **Pass (strengthened).** Minimal view sanitized; scheme-less + userinfo redaction in page and form; table/detail/form sanitized. |
| Confirmations | **Pass.** Cancel default; Enter on Cancel cancels; visible focus required; irreversible warning visible at 40×12; no hidden shortcuts. |
| Global keys | **Pass.** Typing `q/c/R/1` in fields does not fire global actions; modal owns keys. |
| Geometry / themes | **Pass.** All seven sizes, boundaries, resize-while-editing, all theme variants, no-color ANSI absence. |
| Performance | **Pass.** 5,000 subscriptions bounded; visible-window rendering; input latency now bounded (no command execution in `Update`). |
| Test evidence | **Pass.** Scoped test/race/vet and root non-Z green; async lifecycle gates assert Update latency and one action. |

## Remaining blocker

**None for page/forms functional acceptance.** All original P1/P2/P3 findings
and the follow-up P2 latency defect are closed with named regressions.

Residual: final PNG/PTY visual acceptance is still pending and must be based on
freshly proven captures (the existing text capture is consistent with the
geometry tests but is not a visual acceptance claim). No product blocker remains
in this scope.

## Not reviewed / limits

- No broad root, daemon, protobuf, viewmodel, fixture or screenshot-tooling
  audit. Root was read only for modal routing and the interval bridge.
- The working tree contains **uncommitted, non-owned** changes across API,
  daemon, storage, RPC, overview and fixture/tooling files (for example
  `internal/tui/input.go`, `Options.AutoInput`, F15 `Step` script, fixture
  launcher, `docs/redesign/api-progress.md`). They are not in `b83b065` and were
  not reviewed as product; the F15 input script is root/fixture-owned.
- No `go test ./...` or `go build ./...` was run (whole-tree build is known to
  be blocked by an unrelated daemon/API WIP per the root report). `go test
  ./internal/tui/...` is green on a clean `b83b065` checkout; the uncommitted
  working tree additionally has a non-owned `overview` golden mismatch.
- No new PNG/PTY capture was produced or accepted here. The committed
  development-fixture preview under `docs/screenshots/redesign/preview-v2/`
  (added in `d59693a`) is consistent with the geometry tests, but this review
  makes **no visual acceptance claim** from it; that remains for the capture
  phase with proven captures.
- Temporary probes lived only in `/tmp/opencode/kurcl-final` and were removed.
  No `zz_*` probe file exists in the product tree or in any commit.
- No real endpoint or secret is reproduced here; the `provider.example` strings
  are fixtures.
