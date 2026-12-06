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

## Headless `--render-once` hang (tool fix)

A stale background job (`sh_24bca8a160011pOwgBAuk3ILfn`, process group
`1879713`) plus two orphaned `TestFixtureRendersRealModel` fixture children were
found still alive, stuck in `--render-once`. They were my own processes and were
stopped by exact PID/PGID only (no broad `pkill`); another worker's
`kurcl-fixture-final` smoke job was left untouched.

**Root cause (measured, not guessed):** the old `drain` executed every returned
`tea.Cmd` **synchronously** on the calling goroutine. When the old renderer
drained `ensureStreams(...)`, it ran `recvEventCmd`/`recvLogCmd`/`recvTrafficCmd`,
whose `stream.Recv()` blocks on the stream context until it is cancelled — which
cannot happen because `RenderOnce` is still inside `drain`. The iteration budget
only limited how many commands ran, not how long any single one could block, so
the process hung indefinitely.

**Fix (`internal/tui/render_once.go`):**

- `RenderOnce` bounds the whole render with a 10 s context deadline.
- Each command runs off the caller's goroutine and is awaited with a bounded
  `select` (1 s for explicit root commands, 100 ms grace for chained commands).
- A root command that does not complete is an explicit error (the tool exits 1),
  never a fabricated frame. A slow chained command (Huh's 530 ms cursor blink) is
  abandoned as background work, exactly as the real runtime runs timers off the
  loop; periodic `cursor.BlinkMsg`/`spinner.TickMsg` are dropped so they cannot
  reschedule forever.
- The fixture CLI prints the error and returns exit 1 on failure.

**Verification (bounded wall time, exit 0, real frame):**

```text
F01 overview 120x40 none    rc=0  ~6 ms    39 lines
F10 overview 100x30 dark    rc=0  ~6 ms    29 lines   (DAEMON UNREACHABLE)
F15 add-form 100x30 dark    rc=0  ~1.25 s  29 lines   (masked URL validation)
F01 logs 100x30 none        rc=0            critical lines present
```

Regression tests: `TestRunCmdBoundedBlockingFailsExplicitly` (a never-returning
command errors in <1 s) and `TestRenderOnceBounded` (F01 no-color, F10, F15
complete within the deadline, produce the expected frame, and no-color emits no
ANSI). `go test ./internal/tui/cmd/fixture` now finishes in ~4 s with no orphaned
children.

## Follow-up: active-detail age-stale path (reviewer verification)

The independent verification test `TestVerifyActiveDetailRefresh` found that the
15 s age-staleness refresh was unreachable: `requestDetail` returned early
whenever the cached revision was `>= rev`, even when the detail was stale by age
at the same revision.

Fix:

- `requestDetailOpt(id, rev, force)`: `force` bypasses the revision freshness
  check for the age-stale path; the normal path is unchanged.
- In-flight dedupe is now time-bounded (`detailInflightTTL = 5s`) so an
  abandoned/failed request cannot block refreshes forever; a forced refresh
  bypasses the in-flight guard and is rate-limited by the ~1 Hz tick plus a
  successful response updating `detailFetchedAt`.
- A successful response still records the revision and fetch time; a snapshot-ID
  change clears `detailQueuedAt` with the rest of the detail cache.

`TestVerifyActiveDetailRefresh` and `TestActiveDetailRefreshesOnNewSnapshotRevision`
both pass; the full `internal/tui` suite (including the reviewer's
`zz_verify_test.go`) passes.
