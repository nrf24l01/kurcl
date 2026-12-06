# Root / Overview / Nodes review

**Scope:** `internal/tui` root (`app.go`, `session.go`, `commands.go`,
`messages.go`, `render_once.go`, `traffic.go`), `internal/tui/viewmodel`,
`pages/overview`, `pages/nodes`, `fixtures`, `cmd/fixture`, and the root commits
`3e14268`, `cd3dd60`, `4ede4f2`, `83f3ced`, `4ec4c39`.

**Verdict (final re-review at `6152e03`; TUI code unchanged since `a468956`):
prior P1-1…P1-7 and the mandatory P2 items are CLOSED at code level. Acceptance
is CONDITIONAL only on the still-running 341-capture PNG matrix, which this
review does not claim.** The original verdict at `2083287` was BLOCKED; the
closure evidence is in §9. Residual non-blocking items are listed in §9.6.

The old flat presentation really was replaced and the 120×40 / 100×30 connected
dashboard is substantially better. The earlier P1 interaction/layout defects and
the fixture-truth problems for F05/F07/F10/F11/F14/F15 are fixed and covered by
named regression tests (two of which this review converted from its own probes).

This is **not** a final visual acceptance claim. The full 341-capture matrix was
launched after the code stabilised but is still running; its PNGs are for the
parent/screenshot worker to inspect. This review verified real headless frames
from the current root model, the real PTY text/ANSI grids already captured at
100×30/120×40/150×70, geometry/corner counts and exact cell bounds. The model has
no image input, so PNG appearance is not asserted here. No product code was
edited; this review added two permanent regression tests and removed its own
temporary `zz_verify_test.go` probes.

---

## 1. Review snapshot

The tree moved during review (HEAD advanced `09e9a40 → b83b065 → c902b1d →
2083287`) and the TUI traffic/fixture/overview work was still uncommitted.
Findings below were re-verified at:

```text
HEAD 2083287f1df511b7a05924d5e8464de521282c0e
      fix(api): traffic pump EOF, totals session accounting, eligible test-all and remove impact
git diff | sha256  0e68f31576bc1cc3dc494be0f42c46ed353a12cb763293fb741d1b679c80b8aa
```

Dirty TUI paths at that snapshot:

```text
M internal/tui/app.go
M internal/tui/cmd/fixture/main.go
M internal/tui/fixtures/client.go
M internal/tui/fixtures/scenarios.go
M internal/tui/logs_integration_test.go
M internal/tui/pages/overview/model.go
M internal/tui/pages/overview/testdata/golden/*.txt
M internal/tui/render_once.go
M internal/tui/session.go
M internal/tui/testdata/golden/*.txt
M internal/tui/viewmodel/project.go
M internal/tui/viewmodel/types.go
?? internal/tui/input.go
?? internal/tui/traffic.go
?? internal/tui/form_timing_test.go
?? internal/tui/pages/overview/panel_closure_test.go
```

`app.go`, `session.go`, `pages/nodes` and `pages/overview` had **no committed
change** between `09e9a40` and `2083287`; the P1 root findings below therefore
apply to the committed root work as well as the dirty WIP. The dirty overview
and traffic changes are noted separately where they change an observation.

Scoped commands at the snapshot:

```text
go build ./...                         PASS
go test ./internal/tui/...             PASS (all packages)
go vet ./internal/tui/...              PASS
```

The tests pass because they do not exercise the failing behaviour; see §4.

---

## 2. What is genuinely good

- **Old presentation replaced, not wrapped.** `3e14268` removed the old
  `model/update/views/state/config/format/help/keymap/styles` files and built a
  new shell in `app.go`, typed async envelopes, session lifecycle and page
  constructors. There is no old text renderer behind the new frame.
- **One root, one snapshot.** Root owns `viewmodel.Snapshot`, navigation, modal
  stack, stream lifecycle and RPC commands; pages own cursor/scroll/search
  state. `pages` does not import daemon/core/storage.
- **Core key contract mostly holds.** `1`–`5` switch pages, `Tab`/`Shift+Tab`
  stay inside a page, `Enter` is inspect (not production select), `s` opens a
  Cancel-default confirm when replacing a healthy active node, `q`/`Ctrl+C`
  never send `Disconnect`. Typed resync (`client.IsResyncRequired`) is used, not
  substring matching.
- **120×40 and 100×30 connected dashboard.** Verified state, active node,
  right-aligned latency, SOCKS5 endpoint, uptime, core version, pool
  denominators, typed `PASS`/`NOT NEEDED` checks, real traffic samples and
  bounded activity are all present. No-color/ANSI/light variants render and
  no-color emits zero ANSI bytes.
- **Safety basics.** Secrets are cleared by the form `Reset()`, the form's
  masked URL is not round-tripped in edit mode, sanitization strips CSI/OSC/C0,
  and table cells use display-cell width. No raw UUID/URL/pin was observed in
  the reviewed frames.
- **Large-node path.** Benchmarks re-ran at ~7.1 ms for the 5k full rebuild and
  ~1.9 ms for a stable 5k event; logs busy ~143 µs. The 5k index is rebuilt on
  revision/filter/sort/search change, not per frame.

---

## 3. Compliance matrix

| Requirement | Status | Evidence |
|---|---|---|
| Old presentation replaced | PASS | `3e14268` deletions; `app.go`/`pages` new tree |
| Root owns keys/non-key commands/RPC | **FAIL** | Page-local Overview confirm and Nodes filter/sort bypass root (§4.1) |
| `MutationResult` only matching, close on success, focus restore, clear secrets | PARTIAL | Root form path passes; page-local confirm never reaches root; subscriptions page still double-forwards (form ignores) |
| Filter result forwarded to origin page | PASS | `app.go` `dispatchModalResult`; Logs source/level test |
| Config reload result forwarded to Settings | PASS | `handleReloadConfigResult` broadcasts typed `MutationResult` |
| Add form interval only from API fields | PASS | `commands.go` sets `RefreshInterval` only when >0; API field exists |
| One event/log/traffic receiver each, bounded, typed resync | PARTIAL | One each; log/traffic rings bounded; event ordering guard missing; log stale flag bug (§5.1) |
| Immutable projection, stale/out-of-order cannot overwrite | **FAIL** | Snapshot queue wedge (§4.2); older event payload still applied; detail cache never refreshed (§4.3) |
| Pending ops independent, accepted vs done truthful, no global lock | PARTIAL | No global lock and quit is safe; accepted ops are not projected; duplicate destructive actions are not disabled; EOF is reported as success (§5.2) |
| Overview essentials at required sizes | **FAIL** | 72×24 and 80×24 drop checks/traffic/activity and clip pool (§4.4); 60×18 is a resize notice (§5.4) |
| Real 60s traffic, no fake zeros | PARTIAL | Sparkline gaps are real; WIP preserves `RateValid`, but duplicate/out-of-order samples are still accepted (§4.5) |
| Session counter ignores duplicate/out-of-order | **FAIL** | `traffic.go` accepts an older sample and rewinds session bytes (§4.5) |
| Activity bounded ≤12, actual events, no giant box | PARTIAL | Root ring max 8, card fixed 7; fixture activity is scenario-independent (§6) |
| 100×30 panels not clipped, hide only facts | PARTIAL | Borders intact; check age is hidden; 72/80 hide whole panels (§4.4) |
| `fitPanelRows` not a cosmetic crop | PARTIAL | It still drops body rows from the middle if a panel is mis-sized (`overview/model.go:591`) |
| All proto extended fields consumed | **FAIL** | `GetSnapshotResponse.core_capabilities`, `Subscription.last_refresh`, `HealthCheckResult.samples/failure_reason` are ignored (§5.3); traffic fields are being added in WIP |
| No raw URL/pin/UUID, sanitized ANSI/graphemes | PARTIAL | Sanitizer tests pass; F11 never supplies Unicode/long data (§6) |
| 5k input/sort/filter cache, busy logs | PASS | Benchmarks above |
| Fixture only test launcher, no production fake path | PASS | AST boundary test; `cmd/kurctctl` does not import fixtures |
| Fixture activation contract (`KURCL_FIXTURE=1`, scenario, seed) | PARTIAL | Env is not enforced; defaults to F01 (§5.5) |
| F01–F15 shapes, typed unknown/supported/blocked | **FAIL** | F05 activity, F07 hero, F10 stale, F11 unicode, F14 disappearance, F15 field target (§6) |
| F15 invalid input in URL, not Name | **FAIL** | Actual headless frame puts `not-a-url` in Display name (§6) |

---

## 4. Blocking P1 findings

### 4.1 Page-local modals bypass the root modal host: invisible dialogs and key leaks

`pages/overview/model.go:148,151,175` store a `confirmdialog.Modal` in
`m.confirm` and return `nil`; `Overview.View` (`model.go:197`) never renders
`m.confirm`. `pages/nodes/model.go:396,406` store filter/sort menus in `m.menu`;
`Nodes.View` (`model.go:788`) never renders `m.menu`. Root only knows its own
`m.modals` stack (`app.go` `handleKey`), so while these page-local layers are
open:

- the dialog is not drawn (`x` appears to do nothing);
- `1`–`5`, `?`, `q` still fire before the page sees the key;
- switching pages leaves the hidden modal alive, and returning to the page
  routes every key into it until `Esc`/`y`/`n`.

Repro (temporary test, removed):

```text
x at 120x40:
  dialog text visible=false   rootModals=0
  page after digit while confirm open: Nodes
```

This directly violates "root owns all keys/non-key commands" and the mandatory
`x Disconnect` confirmation. The same bug makes the Nodes filter (`f`) and sort
(`o`) menus unusable: state changes, but nothing is rendered.

Separately, at narrow widths `Nodes.inspect()` (`model.go:452-466`) sets
`showDetail` but leaves focus on `FocusPrimary`; `handleKey` only handles `Esc`
when focus is `FocusDetail` (`model.go:367`). Repro: at 80×24, `Enter` opens the
detail, `Esc` leaves `showDetail=true` and the view unchanged — the user cannot
return to the table.

### 4.2 Snapshot refresh queue wedges permanently

`app.go:959-968` increments `snapshotGen` **before** checking
`snapshotInFlight`; when a reload arrives while one is in flight it sets
`snapshotQueued=true` and returns nil. `session.go:20-23` then drops the in-flight
response because its generation is older, without reissuing the queued request
or clearing the flag.

Repro (temporary test, removed):

```text
snapshotInFlight=true, gen=5, reload -> queued
stale gen=5 response arrives -> dropped
next reload -> cmd == nil
queued=true inflight=true
```

This is reachable from ordinary overlapping events (`status_changed` and
`selection_changed` both call `reloadSnapshotCmd`). Once hit, no snapshot is ever
refreshed again: the UI silently stops reconciling state. This is the most
serious root defect.

### 4.3 Active node detail/checks never refresh

`session.go:83-87` requests a detail only when the active ID is absent from
`m.details`; `app.go:970-974` returns nil when the ID is already cached. Nothing
refreshes a cached detail after a probe, failover back to a previous node, or a
new health revision.

Repro (temporary test, removed): with the active node detail already cached,
a fresh snapshot produces no additional `GetNode` call:

```text
GetNode calls for active n-fi-3-main: before=1 after=1
```

Consequence: Overview "Active node checks" and Nodes detail show the first
fetched check results forever ("Checked 3s ago" never ages). The fixture seeds a
detail, so screenshots look plausible while the live UI is stale.

### 4.4 Overview at 72×24 and 80×24 loses whole sections

`pages/overview/model.go:302-345` hard-codes the stacked plan as hero 7, pool 4,
then checks 6 and traffic 4, and `break`s as soon as the next section does not
fit. At terminal 72×24 / 80×24 the page body is 18 rows; after the header the
content is 17 rows: hero 7 + gap + pool 4 leaves 5 rows, so checks/traffic/
activity are dropped and the pool panel (5 compact lines) is clipped to one
body row.

Actual headless frames (current WIP overview model) at both sizes:

```text
72x24 and 80x24 F01:
  Connection panel
  Proxy pool
  Imported 18 Eligible 16        <- one row, no health/degraded/failed
  [blank to footer]
  no Live traffic, no Active node checks, no Recent activity
```

The tests do not catch this:

- `app_test.go:85` (`TestGeometryAllSizes`) only asserts line count, width,
  non-blank footer;
- `pages/overview/golden_test.go:31-33` calls `View(Rect{W:80,H:24})` directly,
  bypassing the shell; the committed `F01-80x24.txt` shows checks that the real
  80×24 shell never has room for;
- the new `panel_closure_test.go` checks balanced `╭/╰` corners only; a frame
  with two panels and ten blank rows is "balanced".

`fitPanelRows` (`model.go:591`) is a crop fallback that drops body rows from the
middle when a panel is over-height. It must not be used to paper over geometry;
here the geometry plan itself is wrong.

### 4.5 Traffic counter ordering (WIP)

The dirty `internal/tui/traffic.go` now consumes the new coherent fields
(`HasTotals`, totals, `CounterReset`, `CounterEpoch`), fixes the fabricated
first-point rate, and persists `RateValid` across snapshot merges
(`trafficRateValid` + `session.go:118`). The remaining defect is that it still
does not reject duplicate/out-of-order samples:

```go
// traffic.go:44-54
if s.SessionUp < m.sessionUp || s.SessionDown < m.sessionDown {
    m.trafficReset = true
}
...
m.sessionUp = s.SessionUp
m.sessionDown = s.SessionDown
...
m.trafficSamples = append(m.trafficSamples, s) // no At ordering check
```

Repro (temporary test, removed at current WIP):

```text
sample at t+11s session=1200
older sample at t+10s session=900
=> session=900, reset=true, samples appended twice
```

The daemon now supplies monotonic session counters and a `CounterEpoch`; an
older/duplicate sample must be ignored, not treated as a reset. This is
uncommitted WIP and may change; at this snapshot it is incomplete. (The earlier
`RateValid` loss I observed was fixed by the WIP during review; it is no longer
a finding.)

### 4.6 F07 core-missing hero is preempted by "NO NODES YET"

`overview/model.go:645` checks `len(Nodes)==0 && len(Subs)>0` before the core
version/detection branch at `model.go:659`. F07 has one subscription and zero
nodes, so the core-missing scenario renders:

```text
NO NODES YET
Subscriptions exist but no nodes are imported yet.
```

instead of `CORE NOT FOUND` / the binary path, installed version, detection
error, required version and version-check state required by F07. The Settings
diagnostics capture can show those fields, but the Overview route to them is
lost. Repro: `--fixture-id F07 --screen overview --width 100 --height 30`.

### 4.7 F15 headless script still types the invalid value into Display name

`fixtures/scenarios.go:84-93` now uses `a`, `tab`, `type not-a-url`, `enter`.
The real form navigation is asynchronous (`b83b065` removed synchronous command
execution), and `input.go` has no `wait` step. The modal is opened and the `tab`
step is applied before Huh's initial focus command has been applied, so the
text lands in the Name field. Actual current frame:

```text
Display name (optional)
> not-a-url
┃ Source URL
┃ > https://provider.example/subscription   <- placeholder, not the typed value
```

The PTY capture script (`tests/visual/scripts/F15-add-form-url-error.json`)
does include `wait_stable` after opening the form and produces the correct
masked-URL error; the deterministic fixture scenario used by `--render-once`
does not. `FIXTURE-CONTRACT.md` allows `wait:<ms>`; `internal/tui/input.go`
does not implement it. The headless F15 render also takes ~15 s because
`RenderOnce.drain` executes Huh blink ticks synchronously.

---

## 5. P2/P3 findings

### 5.1 Log staleness is unconditionally cleared

`session.go:101`:

```go
m.snap.Logs.Stale = m.trafficStale && false
```

`&& false` is always false. A log-stream failure sets `Logs.Stale=true`
(`session.go:321`), then the next snapshot's `mergeRootState` clears it even
though the log stream is still down. Repro (temporary test, removed):
`Logs.Stale` becomes false after `mergeRootState`.

### 5.2 Pending operations are not truthful or independent enough

- `startTest`/`startRefresh` (`app.go:979+`) store a root `pendingOp`, but no
  code merges `m.pending` into `m.snap.Operations`; Overview's `progressLine`
  reads only `m.snap.Operations`, so an accepted request can show no progress
  until a daemon snapshot happens to include it.
- `handleTestEvent`/`handleRefreshEvent` treat `io.EOF` as success
  (`session.go:441-443`, `490-492`) even if no `Done` event arrived. That is not
  "accepted vs done truthful".
- There is no duplicate-destructive-action guard; `t`/`T`/refresh can be
  started repeatedly. There is no global UI lock, and Quit/Ctrl+C correctly do
  not send Disconnect.

### 5.3 Projection drops extended fields

`viewmodel.Project` ignores `GetSnapshotResponse.core_capabilities`
(`daemon.proto:28`), `Subscription.last_refresh` (`common.proto:482`), and
`HealthCheckResult.samples`/`failure_reason` (`common.proto:395-396`). Settings
capability display and fallback error reasons therefore depend on
`core_diagnostics`/`failure_code` alone. The dirty WIP adds the traffic totals/
epoch fields to `TrafficSampleView`, which is the right direction; those fields
were missing at `09e9a40`.

### 5.4 Narrow / short dashboard semantics

- At exactly 60×18 the inner width is 58, so `View` (`model.go:209-215`) takes
  `viewPlain` and shows "Resize for full dashboard." at a size the design calls
  Narrow (60–71), not Minimal (<60). The page header still advertises
  `x Disconnect / R Reconnect / y Copy SOCKS` above that notice.
- At 100×30 the checks panel shows the three check rows but hides "Checked
  Ns ago" because the panel body is one row short; the empty-checks copy is
  clipped mid-word ("No check results for the active node ye"). `BoundedPanel`
  clips without an ellipsis/wrap.
- Table cells use `Clip` (`components/table.go:384`) rather than
  `ClipTail`/ellipsis; F11/F05 show `Finland 3 · mai`, `Eligibili`, `Load stat`.
- `DetailField` reduces the label column to `width/3` and clips labels without
  an ellipsis (`components/status.go:200-218`).

### 5.5 Fixture activation and scenario truth

- `cmd/fixture/main.go` never checks `KURCL_FIXTURE=1`, ignores
  `KURCL_FIXTURE_SCENARIO` and `KURCL_FIXTURE_SEED`, and defaults to F01. It is
  a separate test binary and cannot be reached from production, but it does not
  enforce the frozen activation contract.
- `SeedFrame` always seeds `ActivityViews` (`fixtures/client.go:1063`), which
  always says "Selected Finland 3 · main", "12 healthy / 18 nodes",
  "Refreshed Personal" (`client.go:1030`). Actual F05 (4 nodes), F07 (0 nodes),
  F08 (no subscriptions), F12 (6 nodes) all display that F01 activity, which
  contradicts their own pool/hero. This is a fixture that lies.
- F11 (`fixtures/client.go:351`) uses the ordinary connected dataset; it does
  not contain long names, CJK/emoji, or control-sequence errors, so the F11
  acceptance is not exercised.
- F10's `Stale` only affects the second `Snapshot` call (`client.go:82`).
  `RenderOnce` fetches once, so the F10 frame is fully online (`RPC ● online`,
  `CONNECTED`, no stale marker). It never demonstrates the disconnect→reconnect
  state required by F10.
- F14 returns the dropped-node snapshot only on the second `Snapshot`; the
  headless frame shows the first snapshot and never exercises cursor recovery.
- F05/F06/F07 footers show `c connect` twice because `Hints`
  (`overview/model.go:66-73`) appends `ActionConnect` in both branches.
  F06 also advertises `c Connect / R Reconnect` rather than the design's
  `C Restart core`; `ActionRestartCore` is not in `Hints` at all.
- F12 shows "Traffic unavailable — core not running" while the core is ready and
  only the proxy is manually disconnected; `trafficPanel` maps every
  `AvailabilityStopped` to "core not running" (`model.go:515-516`).
- Nodes `Hints` (`model.go:184-191`) advertises `a`/`Space`/`r`, which
  `foundation-contract.md` §Keymap explicitly excludes from Nodes help. The
  actions work, but the frozen help contract is not honoured.

### 5.6 Snapshot generation change does not clear details/activity

On a snapshot-ID change (`session.go:45-57`) root resets logs/traffic but not
`m.details` or `m.activity`. Stable node IDs after a daemon restart can leave
old check results/activity attached to the new generation. The generation guard
prevents rollback but not this stale carry-over.

---

## 6. Fixture matrix result (targeted)

| Fixture | Result at snapshot |
|---|---|
| F01 connected | 120×40/100×30 good; 72×24/80×24 lose checks/traffic/activity; 60×18 is a resize notice; 40×12 safe |
| F02 connecting | Phase + real 7/18 progress; check copy clipped; no false CONNECTED |
| F03 degraded | DEGRADED + VPN FAIL + Fallback PASS; no switch |
| F04 failover | FAILOVER + progress + retry; hero sentence clipped mid-word |
| F05 no-loadable XHTTP | Typed BLOCKED/UNKNOWN/version reason and 4/0/0 counts; hero actions fixed in WIP; activity contradicts the 4-node pool; footer `c connect` twice |
| F06 core stopped | CORE STOPPED + daemon logs; activity lies; duplicate connect; no visible C restart |
| F07 core missing | **Overview shows NO NODES YET**, not CORE NOT FOUND; diagnostics page itself has the typed fields |
| F08 first run | FIRST RUN + add affordance; activity invents 18 nodes/subscription |
| F09 refresh failed | Prior 4-node snapshot retained; overview does not surface the refresh failure (subscriptions page does) |
| F10 RPC reconnect | Headless frame is fully online; stale/reconnect not demonstrated |
| F11 unicode/long | Ordinary F01 data; no unicode/long/control payload exercised |
| F12 manual disconnect | DISCONNECTED (manual) + pool; activity lies; traffic says core not running |
| F13 traffic unsupported | Explicit unsupported message; other sections intact |
| F14 node disappears | Headless frame uses first snapshot; no cursor-recovery frame |
| F15 form validation | PTY script with waits is correct; deterministic scenario types `not-a-url` into Name |

---

## 7. Reproduction commands

```sh
# Build the real fixture launcher (test-only)
go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture

# Required-size dashboard frames (current WIP overview model)
for wh in 40x12 60x18 72x24 80x24 100x30 120x40 150x70; do
  w=${wh%x*}; h=${wh#*x}
  /tmp/opencode/kurcl-fixture --render-once --fixture-id F01 \
    --screen overview --theme dark --width "$w" --height "$h"
done

# Scenario frames
/tmp/opencode/kurcl-fixture --render-once --fixture-id F07 --screen overview \
  --theme dark --width 100 --height 30      # shows NO NODES YET
/tmp/opencode/kurcl-fixture --render-once --fixture-id F05 --screen overview \
  --theme dark --width 100 --height 30      # activity says 12 healthy / 18 nodes
/tmp/opencode/kurcl-fixture --render-once --fixture-id F10 --screen overview \
  --theme dark --width 100 --height 30      # RPC online, CONNECTED
/tmp/opencode/kurcl-fixture --render-once --fixture-id F15 --screen add-form \
  --theme dark --width 120 --height 40      # not-a-url in Display name

# Actual automated checks
go build ./...
go test ./internal/tui/...
go vet ./internal/tui/...
go test -run '^$' -bench . -benchtime=1x ./internal/tui ./internal/tui/pages/nodes
```

Temporary repro tests used during review (in `internal/tui` and
`internal/tui/pages/nodes`, all removed afterwards) proved: invisible Overview
confirm + page switch while open; invisible filter/sort menu; narrow detail
`Esc` no-op; snapshot queue wedge; cached detail no refetch; out-of-order traffic
rewind; `Logs.Stale` cleared; F07/F10/F05/F15 fixture frames. No product code was
changed.

---

## 8. Required fixes before re-review (historical — superseded by §9)

These were the fixes required at `2083287`. All are addressed; §9 records the
actual closure evidence at `6152e03`.

1. Route every page confirm/filter/sort/URI layer through the root modal stack
   (or render page-owned layers through the root overlay and make root consume
   their keys). Root must own `1`–`5`/`q`/`?` suppression while any layer is open.
2. Fix `reloadSnapshotCmd`/`handleSnapshot` so a stale in-flight response
   reissues the queued snapshot; add a regression test with two overlapping
   reloads.
3. Refresh cached active-node details on snapshot revision/test completion (or
   explicitly invalidate them), and add a test that a second snapshot updates
   the checks panel.
4. Make the stacked Overview layout allocate from the actual shell body:
   guarantee pool health, checks and traffic (or a documented subset) at 72×24
   and 80×24; remove the middle-row crop fallback; add shell-level content
   assertions, not just bounds/borders.
5. Make F07 hero precedence respect typed core diagnostics before the
   empty-pool state; add the F07 overview frame to the matrix.
6. Finish the traffic integration: ignore samples whose `At` is not newer than
   the last accepted sample (or whose epoch is older). `RateValid` persistence
   was fixed in the WIP during review.
7. Make the deterministic F15 scenario wait for Huh focus (implement `wait` in
   `input.go` or use a focus-stable step), and assert the invalid value is in
   the URL field, not Name.
8. Make fixture activity scenario-specific (or empty) and implement real
   F10/F11/F14 data/inputs; do not seed F01 activity into F05/F07/F08/F12.
9. Fix duplicate `c connect`, advertise `C Restart core` when stopped, and
   distinguish "core not running" from "proxy disconnected" in traffic.

No final visual/acceptance claim should be made until the 341-capture matrix and
the real-PTY frames at 72×24/80×24 are reviewed.

---

## 9. Final closure re-review (HEAD `6152e03`)

### 9.1 Snapshot and gates

TUI code is identical to `a468956`; the only later commit (`6152e03`) touches
API/daemon files. Verified at:

```text
HEAD 6152e03e580c75155f5109d7ed94aab66e79e96b
TUI commits under review: 3e14268 cd3dd60 4ede4f2 83f3ced 4ec4c39 8c09ec8
                          157192b 6a191f1 b440b81 15bc4f3 1556aef a468956
```

Scoped commands at this HEAD:

```text
gofmt -l internal/tui internal/tui/viewmodel            clean (no output)
go build ./...                                          PASS
go build ./internal/tui/... ./cmd/kurctctl              PASS
go test ./internal/tui/...                              PASS
go test -race ./internal/tui ./internal/tui/pages/overview
        ./internal/tui/pages/nodes ./internal/tui/fixtures
        ./internal/tui/viewmodel ./internal/tui/cmd/fixture   PASS
go vet ./internal/tui/...                               PASS
```

Actual headless `RenderOnce` timings with the current tree (real fixture
client, 120×40, dark):

```text
F01 overview   0.01 s   exit 0
F10 overview   0.01 s   exit 0
F15 add-form   1.21 s   exit 0
```

Two consecutive F01 renders (100×30) produced the identical SHA-256 frame
(`08392035…b77`), so the frame is deterministic. Activation gates were checked
by exit code and stderr:

```text
missing --fixture-id            exit 2  "required"
KURCL_FIXTURE=0                 exit 2  "must be 1 when set"
KURCL_FIXTURE_SEED=2            exit 2  "must be 0"
--seed 3                        exit 2  "must be 0"
```

`RenderOnce` failure returns an error and the launcher exits 1
(`cmd/fixture/main.go:112-115`); it never prints a partial/fake frame on error.

Forms async timing (`b83b065`) was re-inspected and is unchanged: no
`tea.Cmd` is executed inside `Update`, Huh navigation returns commands, and root
is the sole `MutationResult` deliverer. `TestRootRealFormAsyncFlow`,
`TestRootTabOnRealFormIsNonBlocking`, `TestUpdateNeverBlocksOnReturnedCommands`
and `TestUpdateReturnsFastAcrossNavigationAndCompletion` pass. The runtime
message path is correct.

### 9.2 P1 closure

| ID | Verdict | Actual evidence (this re-review) |
|---|---|---|
| P1-1 page-local modals | **CLOSED** | Overview `x` opens `pages.OpenModal`; root renders `Disconnect proxy?`, suppresses `2` while open, `Esc` closes. Nodes `f`/`o` menus render and apply. Narrow Nodes `Enter` then `Esc` closes the detail. `TestOverviewDisconnectConfirmRendersInRoot`, `TestOverviewConfirmEnterCancelDoesNotAct`, `TestNodesFilterMenuRendersAndApplies`, `TestNodesSortMenuRendersAndApplies`, `TestNarrowNodesDetailEscCloses` pass. |
| P1-2 snapshot wedge | **CLOSED** | Request-ID + connection epoch: a reload while in flight coalesces without invalidating the active request; the response releases the slot and launches the queued reload; a stale-epoch response cannot clobber the new pending request. `TestOverlappingReloadsDoNotWedge`, `TestStaleEpochResponseIgnoredAndResnapshot`, `TestSnapshotGenerationRejectsLateResponse` pass. |
| P1-3 active detail refresh | **CLOSED** (age path fixed at `a468956`) | Revision advance refreshes; older responses are discarded. The 15 s same-revision path was genuinely dead until `requestDetailOpt(force)` landed. Verified again with the converted permanent test `TestActiveDetailRefreshesWhenStaleByAge` (fresh+recent → no fetch; current revision but 16 s old → forced fetch; in-flight TTL dedupes <5 s and expires ≥5 s). |
| P1-4 72/80 layout | **CLOSED** | Real shell body at 72×24 and 80×24 now shows Connection + all pool categories + the three checks (and `Checked 3s ago` at 80). No whole section is dropped. `TestOverview72and80ShowPoolChecks` and shell-rect `TestOverviewBoundsAllSizes` pass; frames inspected below. |
| P1-5 F07/F08 precedence | **CLOSED** | F07 renders `CORE NOT FOUND` with `Binary /opt/kurcl/bin/mihomo`, installed/required, detection error and reason. F08 stays `FIRST RUN`. `TestF07ShowsCoreNotFound`, `TestF08ShowsFirstRun` pass; frames inspected. |
| P1-6 traffic ordering | **CLOSED** | Priming has no rate; an older/duplicate sample is ignored and cannot rewind session counters; real zero-delta with a real interval is a valid 0 rate; counter reset breaks history without underflow. `TestTrafficOlderSampleIgnoredNoRewind`, `TestTrafficPrimingHasNoRate`, `TestTrafficRealZeroRateIsValidAfterInterval`, `TestTrafficCounterResetBreaksHistoryNoUnderflow` pass. |
| P1-7 F15 URL vs Name | **CLOSED** | DSL now supports `wait`; F15 opens the form, waits, tabs to URL, types `not-a-url` and submits. Frame shows `Display name > Personal`, `Source URL > *********` and `enter a single-line http(s) URL with a host`; the invalid value never appears and submit is refused. `TestRenderOnceBounded/F15-add-form` and `TestFixtureF15ShowsMaskedURLValidation` pass. |

### 9.3 Mandatory P2 closure

| Item | Verdict | Evidence |
|---|---|---|
| Logs stale own state | **CLOSED** | `mergeRootState` copies `m.logStale`; no `&& false`. `TestLogsStaleSurvivesSnapshot` passes. |
| Pending ops / EOF / duplicates | **CLOSED** | `mergedOperations()` overlays ACCEPTED/RUNNING root ops; EOF without Done is `errStreamEndedEarly`, not success; duplicate test/refresh is refused with a visible reason and no global freeze. `TestPendingOperationProjected`, `TestTestEOFTreatedAsIncomplete`, `TestTestAllProgressIgnoresSkippedNodes`, `TestDuplicateTestRefusedWhilePending` pass. |
| Projection fields | **CLOSED (with a residual)** | `CoreCapabilities` (protocol/reload/stream/select/udp), `Subscription.last_refresh` and `HealthCheckResult.failure_reason` plus sample counts are projected. Converted permanent test `TestProjectExtendedFields` passes. Residual: the repeated per-sample `ProbeSample` rows are still not projected (see §9.6). |
| Snapshot-ID reset | **CLOSED** | New generation clears details, detail revisions/fetch times, queued markers, activity, traffic epoch/rate. `TestSnapshotIDChangeClearsDetails` passes. |
| Fixture truth F10/F11/F14/activity | **CLOSED** | F10 frame is `RPC ✗ offline`, `DAEMON UNREACHABLE`, stale actions disabled. F11 injects CJK/emoji/long names, safe clipping, no OSC leak. F14 renders 17 nodes after the disappearance with the surviving selection. Activity is scenario-specific (`ActivityFor`): F05 shows version-check/4-incompatible events, F06 core-stopped events, F12 manual-disconnect events, F08 no events. `TestAllScenariosLoad`, `TestScenarioIntent`, `TestDeterministicSnapshots`, `TestNoSecretsInFixtures` pass. |
| Footer dup / C restart / F12 | **CLOSED** | F05/F06/F07 footers show one `c connect` and `C restart core` when the core is stopped/errored; F12 traffic says `Traffic idle — proxy disconnected (manual)`. `TestF12ManualDisconnectTraffic` passes. |
| Activity bottom border | **CLOSED** | Fixed 6-slot card (`activityPanelRows = 9`, ≤12) never changes height, so the diff cannot leave a stale `╰`. Real PTY text grids: 100×30 5/5, 120×40 5/5, 150×70 5/5, exact 30/40/70 lines; two runs identical. |
| Fixture ENV gate | **CLOSED** | `KURCL_FIXTURE` must be `1`, seed must be `0`, and `--fixture-id`/`KURCL_FIXTURE_ID` is required with no silent default (exit 2 + message). |

### 9.4 Actual geometry / content frames

Real headless frames at all required sizes (F01 overview, dark) confirm:

```text
40×12  safe minimal: CONNECTED, node+latency, protocol, SOCKS5, resize notice
60×18  narrow (not minimal): hero facts + all pool categories (short labels)
72×24  hero + all pool categories + three checks + Checked age
80×24  hero + all pool categories + three checks + Checked age
100×30 two-pane: hero/pool + traffic/checks + activity (5 panels, balanced)
120×40 two-pane + activity + breathing space (5 panels, balanced)
150×70 same sections, bounded cards, no stretching (5 panels, balanced)
```

Corner counts in the single-frame `.txt` grids are exactly balanced
(`╭=╰`, `╮=╯`) at every size; the ANSI session frames for 100×30/150×70 also
carry 5/5 borders. The 100×30 activity card is present and bounded; no missing
bottom border was observed in text or ANSI.

### 9.5 Bounded headless helper (not production root)

`RenderOnce` is a test/tool-only path; production `Run`/`RunWithOptions` and the
root Update/View loop are unchanged by `1556aef`. The helper now has:

- 10 s whole-render context deadline (`renderOnceDeadline`);
- 1 s bound for explicitly passed root commands (`renderCmdTimeout`) with an
  explicit error on timeout;
- 100 ms grace for chained commands (`renderChainGrace`); a slow Huh blink or a
  blocking stream receive is abandoned as background work;
- `cursor.BlinkMsg`/`spinner.TickMsg` dropped so they cannot reschedule forever;
- no partial frame on error (RenderOnce returns `""`, `err`).

`TestRunCmdBoundedBlockingFailsExplicitly` (100 ms bound on a never-returning
command) and `TestRenderOnceBounded` (F01 no-color, F10, F15 real frames, 8 s
deadline) pass. The old one-hour hang was the synchronous stream `Recv` drain;
that code path is gone. The owner confirmed and stopped the stale job and its
orphaned children by exact PID/PGID; this review did not kill or restart the
currently running capture matrix (it is the screenshot worker's process).

### 9.6 Residual non-blocking items

None of these block the root/Overview/Nodes acceptance; they are follow-ups:

1. `HealthCheckResult.samples` (per-sample rows) is still not projected;
   `samples_total`, `samples_failed`, `failure_code` and `failure_reason` are.
   No current page needs per-sample rows (ping displays the median), but the
   original “all extended fields” wording is not literally satisfied.
2. `CoreCapabilities`, `Subscription.last_refresh` and `CheckView.FailureReason`
   are projected but not yet rendered by a page; diagnostics still reads
   `CoreDiagnostics`. This is additive UI work, not data loss.
3. Nodes `Hints()` still advertises `a`/`Space`/`r`, while
   `foundation-contract.md` says Nodes help contains only `Enter`, `s`, `t`,
   `T`, `/`, `f`, `o`, navigation. The actions work, so help is not lying, but
   the frozen help policy is not honoured.
4. Table/detail labels still clip without an ellipsis (`Finland 3 · mai`,
   `Eligibili`, `Load stat`); full text is available in the detail pane, and no
   secret/overflow occurs.
5. `fitPanelRows` remains as a bounded safety net. At the verified sizes the
   panels are correctly sized and no mandatory fact is dropped by it; it is not
   being used to paper over geometry now.
6. `pages/subscriptions` still re-forwards `MutationResult` into its own form
   (the form ignores duplicates). Behaviour is correct; the forms owner should
   remove the duplicate per `PAGE-CONTRACT.md` §7.1.

### 9.7 Converted tests and cleanup

Two real cases had no permanent named regression and were converted instead of
being deleted with the probes:

- `internal/tui/detail_age_refresh_test.go` —
  `TestActiveDetailRefreshesWhenStaleByAge` (proves the force path and the 5 s
  in-flight TTL; the same probe failed before `a468956`, where a 16 s-old detail
  at an unchanged revision returned no command).
- `internal/tui/viewmodel/project_extended_test.go` —
  `TestProjectExtendedFields` (capabilities, last_refresh, failure_reason).

Every other probe case maps to an existing permanent test (overlay routing,
menus, narrow Esc, snapshot queue/epoch, F07/F08, traffic ordering, log stale,
pending ops, duplicate refusal, snapshot-ID reset, bounded render). The
temporary `internal/tui/zz_verify_test.go` and
`internal/tui/viewmodel/zz_verify_test.go` were removed. No product code was
edited. The two new permanent tests are untracked and should be committed by
the root owner.

### 9.8 Final closure verdict

**All prior P1 and mandatory P2 findings are closed at code level at
`6152e03`. Acceptance is conditional only on the running 341-capture PNG
matrix; this review makes no PNG visual-acceptance claim.** The remaining items
in §9.6 are non-blocking polish/completeness follow-ups. Real frames at all
required sizes, balanced borders, bounded activity, deterministic hashes and the
scoped build/test/race/vet gates are evidence for the code-level closure.
