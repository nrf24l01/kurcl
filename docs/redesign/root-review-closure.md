# Root review closure (P1/P2)

Date: 2026-12-06
Review: `docs/redesign/reviews/root-review.md` (verdict BLOCKED at `2083287`).
Owner: root/pages worker. Scope: root (`app.go`, `session.go`, `commands.go`,
`messages.go`, `render_once.go`, `traffic.go`, `input.go`), `viewmodel`,
`pages/overview`, `pages/nodes`, `fixtures`, `cmd/fixture`, and the root docs.

## P1 closure

| ID | Finding | Fix | Tests |
|---|---|---|---|
| P1-1 | Page-local Overview confirm and Nodes filter/sort/uri bypass root: invisible, key leaks; narrow detail Esc no-op | Overview and Nodes now emit `pages.OpenModal`; root hosts and renders them, captures all keys, and routes `Result()` to the origin page. Nodes `inspect()` focuses the detail pane so Esc closes it at narrow sizes | `TestOverviewDisconnectConfirmRendersInRoot`, `TestOverviewConfirmEnterCancelDoesNotAct`, `TestNodesFilterMenuRendersAndApplies`, `TestNodesSortMenuRendersAndApplies`, `TestNarrowNodesDetailEscCloses` |
| P1-2 | Snapshot queue wedge: gen bumped before in-flight check; stale response dropped leaving queued+inflight forever | Request-ID + connection epoch. A reload while in flight coalesces without invalidating the active request; the response releases the slot and launches the queued reload. A reconnect bumps the epoch; a stale-epoch response is ignored and cannot clobber the new pending request | `TestOverlappingReloadsDoNotWedge`, `TestStaleEpochResponseIgnoredAndResnapshot`, `TestSnapshotGenerationRejectsLateResponse` |
| P1-3 | Cached active-node detail never refreshed ("Checked 3s ago" forever) | Detail requests carry snapshot revision + epoch; deduped by ID+revision; refreshed when the revision advances or the fetch is older than 15s (tick), only for the active node (never the pool). Older responses discarded | `TestActiveDetailRefreshesOnNewSnapshotRevision`, `TestSnapshotIDChangeClearsDetails` |
| P1-4 | 72×24/80×24 drop checks/traffic/activity and clip pool; tests render a page rect the shell never supplies | Height-aware stacked layout with exact 2-body-row compact cards (hero keeps node/endpoint/uptime; pool packs all counts; checks pack the three outcomes); traffic rates one line only when room; activity optional. Page tests now render through `layout.Compute` + the real `Body` rect | `TestOverview72and80ShowPoolChecks`, `TestOverviewBoundsAllSizes` (via `renderShell`), `TestEveryOverviewPanelClosedAllSizesThemes` |
| P1-5 | F07 core-missing preempted by NO NODES YET | Failure precedence: FIRST RUN (no config) → manual disconnect → core version/missing → core stopped → NO NODES YET → NO USABLE NODES. F07 shows CORE NOT FOUND with binary path, installed/required, detection error and reason | `TestF07ShowsCoreNotFound`, `TestF08ShowsFirstRun` |
| P1-6 | Traffic accepts duplicate/out-of-order samples and rewinds session counters | Reject a sample whose source `At` is not newer than the last accepted (unless a counter reset); epoch-aware; priming has no rate; session totals come from the daemon; gaps are Missing, not zeros | `TestTrafficOlderSampleIgnoredNoRewind`, `TestTrafficPrimingHasNoRate`, `TestTrafficRealZeroRateIsValidAfterInterval`, `TestTrafficCounterResetBreaksHistoryNoUnderflow` |
| P1-7 | Deterministic F15 types into Name because Huh focus is async; no `wait` step | `input.go` supports `wait:<ms>`; steps are ordered so a step's own commands run first. F15 = `key:a;wait:60;key:tab;wait:30;text:not-a-url;key:enter;key:enter`; the value lands in the masked URL field and submit is refused | `TestFixtureF15ShowsMaskedURLValidation` |

## Mandatory P2 closure

| Item | Fix | Tests |
|---|---|---|
| Logs.Stale `&& false` | Real `logStale` field; snapshot merge no longer clears it | `TestLogsStaleSurvivesSnapshot` |
| Pending ops not projected / EOF success | `mergedOperations()` overlays accepted/running root ops onto the snapshot; EOF without terminal Done is reported incomplete | `TestPendingOperationProjected`, `TestTestEOFTreatedAsIncomplete`, `TestTestAllProgressIgnoresSkippedNodes` |
| Duplicate destructive actions | Test/refresh refuse a second request while one of the same kind runs, with a visible reason (no global freeze) | `TestDuplicateTestRefusedWhilePending` |
| Projection drops fields | `viewmodel` now projects `CoreCapabilities` (protocol/reload/stream/select/udp), `Subscription.last_refresh`, `HealthCheckResult.failure_reason` (and samples count) | viewmodel builds/tests |
| Snapshot ID change stale carry-over | New generation clears details, detail revisions, activity, traffic epoch/rate | `TestSnapshotIDChangeClearsDetails` |
| Fixture truthfulness | F10 errors on Snapshot (DAEMON UNREACHABLE); F11 injects long/CJK/emoji/zero-width/OSC names; F14 applies the second snapshot (node disappears); activity is scenario-specific via `ActivityFor`; `KURCL_FIXTURE`/seed/id enforced with no silent default | `TestFixtureF15ShowsMaskedURLValidation`, fixtures matrix, live PTY captures |
| Duplicate `c connect`; C Restart; F12 traffic | `Hints()` dedupes and advertises `C Restart core` when the core is stopped/errored; F12 traffic says `proxy disconnected (manual)`, not `core not running` | `TestOverview72and80ShowPoolChecks`, `TestF12ManualDisconnectTraffic` |
| Activity bottom border (v2) | Root cause: the card changed height as events arrived, leaving the moved border stale in the terminal diff. Fixed height (6 slots) so the border row never moves; blank space below is intentional | `TestActivityPanelHeightIsStable`, `TestEveryOverviewPanelClosedAllSizesThemes`; live PTY 100×30/120×40/150×70 show 5/5 borders, stable across runs |

## Commands and results

```text
go build ./...                                                       PASS
go build ./internal/tui/... ./cmd/kurctctl                           PASS
go test ./internal/tui -run 'Test[^Z]'                               PASS
go test ./internal/tui/pages/overview ./internal/tui/pages/nodes
        ./internal/tui/fixtures ./internal/tui/viewmodel
        ./internal/tui/cmd/fixture                                   PASS
go vet ./internal/tui/...                                            PASS
go test -race ./internal/tui ./internal/tui/pages/overview
        ./internal/tui/pages/nodes ./internal/tui/fixtures
        ./internal/tui/viewmodel                                     PASS
```

Live-PTY matrix (fixture, sanitized, `TEST FIXTURE` visible, balanced borders)
for F01/F05/F07/F10/F12 at 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12:
all frames have `╭` == `╰` and exact height. F11 nodes render CJK/emoji/long
names with no OSC52 leak; F14 renders 17 nodes after the disappearance; F10
renders DAEMON UNREACHABLE.

## Notes / not changed

- `pages/subscriptions` still re-forwards `MutationResult` into its own form; the
  form ignores duplicates, so behaviour is correct, but the forms/subscriptions
  worker should drop it per `PAGE-CONTRACT.md` §7.1.
- No proto/daemon/API file was edited in this closure; all changes are additive
  on the UI side and consume the committed typed fields.
- The 341-capture matrix and PNG visual review remain for the screenshot worker;
  this report does not claim final visual acceptance.
