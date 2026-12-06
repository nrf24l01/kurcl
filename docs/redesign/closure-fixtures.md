# C1 fixture/runtime-evidence closure

Status: **IMPLEMENTED — ready for independent review (C3).** This report covers
only the fixture/runtime-evidence scope of card C1 at baseline `6ef1acc`. The
capture matrix, screenshots, `scripts/tui-capture`, `tests/visual/` and
`docs/redesign/capture-contract.md` are owned by C2 and were not edited here.
No claim of final visual acceptance is made.

## 1. Scope actually changed

| Area | Paths | Result |
|---|---|---|
| F10/F14 phase machine and streams | `internal/tui/fixtures/scenarios.go`, `client.go`, `streams.go` | Phase-derived snapshots, typed events, bounded streams |
| Dedicated fixture signals | `internal/tui/cmd/fixture/main.go` | Live-only `SIGUSR1` handler, cancelled on exit |
| Headless transition | `internal/tui/render_once.go` | Explicit `AdvanceScenario()` + real resnapshot |
| Tiny fullscreen modal banner | `internal/tui/app.go` | One banner row, modal inset into remaining rows |
| F05 pool count fix | `internal/tui/fixtures/client.go`, fixtures tests, F05 goldens | Blocked version nodes no longer counted incompatible |
| Node detail reason styling | `internal/tui/pages/nodes/detail.go`, new focused test | Reason follows check outcome |
| Permanent review regressions | `internal/tui/detail_age_refresh_test.go`, `internal/tui/viewmodel/project_extended_test.go` | Inspected as valid and included in the scoped C1 commit |
| Contract/docs | `docs/redesign/FIXTURE-CONTRACT.md`, this file | Phase, signal, stream and tiny-banner contract |

The user-owned untracked `TUI_SPEC.md`, `docs/redesign/reviews/`, the root
`fixture` ELF binary, and C2's `scripts/**` / `tests/visual/**` changes were not
staged or modified by C1.

## 2. F10: real online → offline → recovered

`fixtures.Scenario` now declares `Phases []Phase`. F10 is
`online → offline → recovered`.

- `Client.Snapshot` derives its result from the **current phase**, not a
  snapshot-read counter:
  - `online`: normal connected snapshot;
  - `offline`: returns `fixtures.ErrDaemonUnreachable` on every read;
  - `recovered`: normal connected snapshot again.
- `WatchEvents` replays deterministic initial events and returns a live,
  context-cancellable stream. Signal 1 closes every open fixture event stream;
  the root observes EOF, runs its normal reconnect scheduling, then gets the
  real Snapshot error.
- Signal 2 clears the error. The root's existing reconnect/resnapshot path
  supplies the fresh snapshot; the fixture never mutates `viewmodel.Snapshot`,
  never forces a frame, and never disables the root reconnect loop.
- Further signals are no-ops. `AdvanceScenario` is guarded by the client mutex
  and covered by a concurrent `-race` test.
- The recovered snapshot cursor skips already-consumed fixture events (45), so a
  reconnected event stream does not replay old activity as new.

Visible assertions covered by tests/PTY smoke:
`CONNECTED` initially; `DAEMON UNREACHABLE`, `RPC ✕/x offline`, stale cached
state and disabled live actions offline; `CONNECTED` again after recovery.

## 3. F14: event-driven 18 → 17 removal

F14 is `initial → node-removed`.

- Signal 1 removes `n-fi-3-main` and emits a typed
  `kurclv1.Event_NodesChanged` on the live event stream.
- The real root event handler requests a resnapshot; `Snapshot` returns 17
  nodes with the active selection moved to `n-fi-3-alt`.
- The Nodes page restores the cursor by stable ID/nearest surviving row and
  renders `Nodes (17)`. The fixture never calls `SelectNode`; tests assert the
  call log contains no `SelectNode`.
- Signal 2 is idempotent: still 17 nodes, no second event or removal.

## 4. Tiny F15 fullscreen modal banner

`Model.View` now handles the fullscreen modal fallback explicitly:

- When `Options.Banner` is non-empty, exactly one terminal row at the top holds
  the sanitized fixture label.
- The modal is resized into the remaining rows (11 at 40×12).
- When `Options.Banner` is empty (ordinary production `kurctctl`), the old
  fullscreen modal path is unchanged.
- No capture check was relaxed. Tests assert 12 rendered rows, ≤40 cells per
  row, the banner in row 0, the form still showing `Source URL`, `***`,
  validation text and `Cancel`, Esc canceling the modal, and Ctrl+C quitting
  globally.

## 5. Architect-requested actual-source fixes

### 5.1 F05 pool counts

The fixture's pool aggregation counted `NODE_ELIGIBILITY_BLOCKED` as
`Incompatible`. It now counts only explicit
`NODE_ELIGIBILITY_INCOMPATIBLE`. F05 now reports:

`4 imported · 0 eligible · 0 loaded · 0 incompatible · 4 untested`

All four nodes remain `BLOCKED`/`NOT_LOADED` with typed
`VERSION_MISMATCH` reasons and `health=UNKNOWN`. The production daemon's
classification was not edited. F05 fixture and root goldens were updated only
for this corrected count and the matching activity wording.

### 5.2 Node-detail reason styling

`detailText` previously rendered every check failure reason with
`theme.StatusDanger`, including fallback `NOT_NEEDED` with
`PRIMARY_SUCCEEDED`. It now uses the existing `checkStatus(c.Outcome)` helper:
actual `FAIL` remains danger; `NOT_NEEDED`/`SKIPPED`/`NOT_RUN` are
neutral/muted. A focused test runs all theme variants, proves the
`PRIMARY_SUCCEEDED` reason is not danger-styled, keeps an actual failure
danger-styled, and asserts no-color output contains no ANSI.

## 6. Verification evidence

Run on the working tree with `TMPDIR=/tmp/opencode/k`:

| Check | Result |
|---|---|
| `go build ./cmd/kurctctl ./internal/tui/...` | PASS |
| `go test -count=1 -timeout 240s ./internal/tui/...` | PASS |
| `go vet ./internal/tui/...` | PASS |
| `go test -race -count=1 -timeout 300s ./internal/tui ./internal/tui/fixtures ./internal/tui/pages/nodes ./internal/tui/cmd/fixture` | PASS |
| `python -m pytest -q tests/visual/test_fixture_advance.py` (C2-owned test, not edited) | PASS, 23 tests |

Local PTY smoke with the freshly built fixture binary:

- F10: initial `CONNECTED`; after `SIGUSR1` #1 `DAEMON UNREACHABLE` + offline /
  disabled live actions; after `SIGUSR1` #2 `CONNECTED`; clean SIGTERM.
- F14: initial `Nodes (18)` with `Finland 3 · main`; after one `SIGUSR1`
  `Nodes (17)`, `Finland 3 · alt` active, notice that the selected node left the
  pool; clean SIGTERM.
- F15 `--render-once` at 40×12: `TEST FIXTURE` in row 0, 11-row form with
  masked URL, validation text and `Cancel`.

Headless checks:

- F10 `--render-once` shows `DAEMON UNREACHABLE` through the client error path.
- F14 `--render-once` shows `Nodes (17)` with the cursor on `Finland 3 · alt`.

## 7. Remaining limits / handoff

- C2 still owns the transition capture scripts, provenance checks and the full
  HEAD-exact size/theme matrix. This C1 report does not claim those captures
  were regenerated or visually inspected.
- The local PTY smoke is evidence of the live transition working; it is not a
  replacement for C2's capture manifest or C4's image review.
- Production fullscreen modal layout and production `kurctctl` signal handling
  are intentionally unchanged; only a non-empty fixture banner adds the extra
  row.
- Remote protocol/daemon interoperability is out of scope and unchanged.
- The permanent untracked regression tests were included in the C1 commit after
  inspection; `TUI_SPEC.md`, review artifacts, the fixture ELF and C2 paths were
  not staged.