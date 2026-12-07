# Kurcl TUI redesign — audit and root-cause report

Status: audit/design only. **No product code, proto, generated binding, test, or
existing report was modified by this task.** The only files added are the five
new documents listed in §12.

Date: 2026-12-06
Repository: a local checkout of this project
HEAD inspected: `1c671d9` (`docs: final delivery, acceptance closeout and review artifacts`)
Branch: `master`
Go toolchain: `go1.27.4-X:nodwarf5 linux/amd64`
Pinned Charm stack: `charm.land/bubbletea/v2 v2.2.0`,
`charm.land/bubbles/v2 v2.2.2`, `charm.land/lipgloss/v2 v2.1.1`
Client binary name: **`kurctctl`**. `TUI_SPEC.md` still says `curclctl` in places;
that spelling is stale and must not be reintroduced. The user-owned untracked
`TUI_SPEC.md` and `docs/reports/remote-interoperability.md` were read, not
staged, edited, or committed.

---

## 0. Verdict

The current TUI is a **diagnostic text dump with a tab strip**, not the
keyboard-first infrastructure console required by `TUI_SPEC.md`. The user's
rejection is justified. The defects are structural, not cosmetic:

1. **No application shell or geometry engine.** Content is appended line by
   line, then clipped from the bottom. The footer is not bottom-aligned and is
   the first thing lost at small heights.
2. **Focus is invisible without color and tab navigation is incomplete.** Digits
   `1`–`5` are dead; focused rows have no marker or raised row surface; several
   keys collide across pages.
3. **One 90-field god model owns everything.** `internal/tui/update.go` is 1,874
   lines; pages, streams, forms, logs, traffic, config, and navigation share one
   `Update` switch and mutate protobuf snapshots in place.
4. **Capability booleans conflate “unsupported” with “unavailable”.** A stopped
   or version-rejected core zeroes all stream booleans; the UI then says
   “unsupported by core”. Daemon logs are incorrectly gated on core capability.
5. **The core version gate is not diagnosable.** On mismatch the API exposes an
   empty core version, an empty core error, an `Unimplemented` version RPC, and
   per-protocol false booleans. The installed and required versions are not
   available to the UI, and four rejected nodes appear as unexplained
   `UNKNOWN` rows.
6. **The API lacks typed projection fields.** Node eligibility/load/support/
   availability, pool counts, subscription attempt/success/next/revision,
   operation IDs, typed log source/retention, typed config read-only metadata,
   and daemon-vs-core stream availability are absent.
7. **Visual-regression, focus, theme, modal, perf, and screenshot coverage is
   missing.** The only render test asserts “non-empty”; the resize test checks
   bounds but not footer reachability. There are no benchmarks, golden files,
   theme tests, PTY screenshots, or fixtures with the required scenarios.

The daemon architecture, RPC transport, stream resync, cancellation, sanitizer,
bounded log buffer, and fail-closed daemon behavior are worth preserving. The
**presentation layer and the projection contract must be replaced**, not
re-skinned.

---

## 1. Evidence collected

### 1.1 Real PTY captures of the current binary

Built from the inspected tree and run against a live daemon (read-only; the
TUI sends no disconnect). Node/subscription identifiers in this excerpt are
replaced with placeholders:

```sh
go build -trimpath -o /tmp/opencode/auditbin/kurctctl ./cmd/kurctctl
go build -trimpath -o /tmp/opencode/auditbin/kurcld   ./cmd/kurcld
tmux -L audit120 new-session -d -s s120 -x 120 -y 40 \
  'TERM=xterm-256color /tmp/opencode/auditbin/kurctctl --socket /run/user/1000/kurcl/daemon.sock tui'
tmux -L audit120 capture-pane -p -t s120
```

Observed daemon during capture: `DAEMON_STATE_CONNECTED`, core
`mihomo v1.19.34 (READY)`, SOCKS5 `127.0.0.1:1080`, 4 nodes, 1 subscription.

#### Dashboard at 120×40 (verbatim excerpt)

```text
Kurcl                                      RPC CONNECTED  CONNECTED
 [Dashboard]  Nodes  Subscriptions  Logs  Settings
Daemon
state: CONNECTED   desired: AUTO   uptime: 2h 41m 54s
core: mihomo v1.19.34 (READY)
socks5: 127.0.0.1:1080
app version: 1c671d9

Active node
name: Example node
id: 0000000000000000000000000000000000000000000000000000000000000000
protocol/transport: VLESS/XHTTP   security: TLS
health: OK   latency: 436 ms   last check: 2026-12-06 16:28:33
server: 203.0.113.10:443
vpn: OK  latency —  status 0  at 2026-12-06 16:28:33
fallback: UNKNOWN  latency —  status 0  at 2026-12-06 16:28:33
  error: not_run: primary connectivity succeeded
ping: OK  latency 436 ms  status 0  at 2026-12-06 16:28:37

Traffic
total up: 1.9 KiB   down: 8.0 KiB   active connections: 0   (since this TUI started watching)
throughput: up 0 B/s   down 0 B/s

Streams / diagnostics
events: CONNECTED
logs: connected
traffic: connected
config: ~/.config/kurcl/config.yaml
rpc connected  •  CONNECTED
c connect • x disconnect • R reconnect • r refresh • tab next view • ? help • q quit TUI
```

Then **10 blank rows**. The footer sits on row 30 of 40, not at the bottom.
There is no connection hero, no pool counts, no checks card, no activity panel,
and no visual hierarchy.

#### Dashboard at 60×18

The same line stack is cut at row 18 **mid-content**; the status line and all
key hints are gone. There is no compact mode, no abbreviated tabs, no resize
notice, and no way to discover keys.

#### Nodes at 120×40

```text
 Name                                            Source        Protocol      Health     Ping     Last        Active
 Example node                                    provider…     VLESS/XHTTP   OK         278 ms   4s ago      ACTIVE
 Example node 2                                  provider…     VLESS/XHTTP   FAIL       —        50s ago
 Example node 3                                  provider…     VLESS/XHTTP   OK         330 ms   1m ago
 Example node 4                                  provider…     VLESS/XHTTP   OK         983 ms   1m ago
```

Then 20+ blank rows. No detail pane at 120 columns (it appears only after
`Enter`). The focused row has **no visible marker** in plain text. ANSI capture
shows only bold + accent foreground on the row, no full-row raised background
and no `›` marker:

```text
^[[1m^[[38;5;69m ^[[38;5;252mFinland 3 · alt ... ^[[0m
```

#### Nodes with detail at 120×40 — column/field mismatch

After `Enter`, the table narrows but the rows are **not rebuilt** with the new
column set. The header says `Name | Protocol | Health | Ping | Active`, while the
row still carries the wide field order, so source appears under Protocol,
protocol under Health, and health under Ping:

```text
 Name                Protocol    Health     Ping     Active      Node detail  [Esc/i close]
 Example node        provider…   VLESS/XH…  OK       303 ms      Example node 2
 Example node 2      provider…   VLESS/XH…  FAIL     —           id: 1111111111111111111111111111111111111111111111111111111111111111
```

Root cause: `layoutComponents()` changes `nodeTable.SetColumns(...)` when
`showDetail` changes the table width, but `handleNodesKey` returns without
`rebuildNodeRows()`, so `table.Rows` still has the previous field layout.
`View()` calls `layoutComponents()` again, masking the inconsistency.

#### Logs at 120×40

Raw core log lines with 64-character proxy names truncated mid-token, no
continuation, no source/level chips, no retained count, no follow/pause badge
beyond plain text. Header itself is clipped at 60 columns:

```text
logs  follow  level:ALL  source:ALL  search:—  [stream conne
16:28:47 INFO  mihomo       [TCP] 127.0.0.1:37420 --> www.
```

#### Settings at 120×40

Exactly the failure mode called out in `TUI_SPEC.md` §0.2: two columns of
duplicated status + raw YAML, clipped mid-word (`fail`, `Miho`, `config.y`), no
categories, no read-only labels, no diagnostics subview. The YAML column owns
the full height; the bottom footer is displaced by content.

#### Tab keys 1–5

With the Dashboard focused, keys `2`, `3`, `4`, `5` were sent one at a time.
The screen stayed on Dashboard for every key. `handleKey` has no digit binding;
only `Tab`/`Shift+Tab` cycle views. `TUI_SPEC.md` §9 and the wireframe header
(`1 Overview 2 Nodes ...`) are therefore unimplemented.

### 1.2 Version-gate failure reproduced in isolation

The user's screenshot failure was reproduced without touching the user daemon:
an isolated private `HOME`/XDG tree, a private socket, and a test executable that
prints `Mihomo Meta v1.19.3` for `-v`. Four real VLESS/XHTTP URIs were added.

```sh
# isolated daemon; binary is a test script returning v1.19.3
kurcld --config /tmp/opencode/vergate-audit/cfg/config.yaml \
       --socket /tmp/opencode/vergate-audit/run/daemon.sock
kurctctl --socket ... nodes add 'vless://...@example1.net:443?...type=xhttp...'
```

Observed `status --json`:

```json
{
  "state": "DAEMON_STATE_NO_AVAILABLE_NODES",
  "core": {
    "id": "mihomo",
    "version": "",
    "state": "CORE_LIFECYCLE_STATE_STOPPED",
    "lastError": ""
  },
  "lastError": "no nodes are loadable by the configured core"
}
```

Observed `core version --json`:

```text
error: CoreService.Version: Unimplemented: mihomo.VersionCheck: unsupported:
requires Mihomo v1.19.34 (pinned/verified); detected v1.19.3
```

Observed node projection (all four identical in shape):

```json
{
  "name": "XHTTP Node 1",
  "health": "HEALTH_STATE_UNKNOWN",
  "lastChecked": null,
  "warnings": [
    "requires Mihomo v1.19.34 (pinned/verified); detected v1.19.3"
  ]
}
```

Observed TUI against that daemon at 120×40:

```text
state: NO_AVAILABLE_NODES   desired: AUTO   uptime: 0m 09s
core: mihomo — (STOPPED)
daemon error: no nodes are loadable by the configured core

Active node
selected: none

Traffic
live throughput unsupported by core

Streams / diagnostics
events: CONNECTED
logs: unsupported
traffic: unsupported
```

Nodes page: four `UNKNOWN` rows, no reason, no detail hint. Logs page:

```text
logs ... [stream unsupported by core]
Log stream is not supported by the selected core.
```

**This is exactly the user's reported screenshot state**, and it is still
reachable whenever the configured binary is not the pinned version.

Observed `logs` CLI against the same live daemon (capabilities false):

```text
error: MonitorService.WatchLogs: Unimplemented:
contract: unsupported: log stream is not supported by the current core/daemon
```

The daemon was alive and had its own log hub; the daemon log stream was
nevertheless disabled because `MonitorCapabilities` derives every stream from
`core.Capabilities`. This is a backend/domain defect, not only a UI defect.

### 1.3 Installed binary vs pinned binary (actual, current)

| Artifact | SHA-256 | `-v` output |
|---|---|---|
| `/usr/bin/mihomo` (current) | `e83ef06d2977dc92b4e388c36d72bd58111278da0c1d909b8d58080218359d3b` | `Mihomo Meta v1.19.34 linux amd64 with go1.26.11 ...` |
| `/tmp/opencode/kurcl-stage2/mihomo` (verified pin) | `0a68807c7c93963bb66d07717fe0f3ac3945b422b525f8a1e19438d278d7ae11` | `Mihomo Meta v1.19.34 linux amd64 with go1.26.11 ...` |
| `/tmp/opencode/kurcl-stage2/mihomo.gz` (release archive) | `223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc` | (known pin) |

Historical evidence in `docs/reports/final-verification.md` recorded
`/usr/bin/mihomo` as **v1.19.3** (`sha256 = 1ed9568…`) at an earlier checkpoint.
The system binary has since been replaced with a **different build of
v1.19.34**, not the verified archive. The adapter compares only the normalized
version string (`version.go`: `detected != required`), so this different build
passes the gate. This is not a bypass: it is the documented version-only policy.
It does mean the UI cannot currently show *which* binary was verified, and a
same-version rebuild with different behavior is accepted.

Current daemon (user instance) is healthy on `/usr/bin/mihomo v1.19.34`, but the
failure mode remains and the diagnostics gap remains.

### 1.4 Build/test baseline

Baseline at `1c671d9` before the concurrent redesign workers began editing:

```text
go build ./cmd/kurcld ./cmd/kurctctl        PASS
go test ./internal/tui/...                  PASS (4.0s)
go vet ./internal/tui/...                   PASS
go test -bench . ./internal/tui             PASS, but no benchmarks exist
```

The passing suite does **not** validate the redesign requirements. See §7.
The current tree also contains the API/foundation workers' in-progress additions;
this audit does not claim their phase gates pass. Their actual wire/package
surface is recorded in `API-CONTRACT.md` and `foundation-contract.md`.

---

## 2. Root cause A — presentation is a text stack, not a shell

`View()` concatenates `header`, `tabs`, optional input, `body`, `busy`, `status`,
`help`, then `fitLines(content, width, height)`. `fitLines` truncates from the
bottom. Consequences:

- The footer is whatever remains, not a reserved region. Any extra body line
  pushes it off-screen.
- Dashboard body is a fixed `[]string`; it cannot use tall terminals and cannot
  scroll short ones. At 120×40 it uses ~22 rows and leaves 18 blank.
- Settings/Logs have different footer behavior because their body consumes all
  remaining height; the shell is not consistent across pages.
- There is no panel composition, no SplitPane, no overlay, no `RoundedBorder`
  use beyond a style that is never applied to a composed panel.
- `View()` recomputes layout after `Update()` already did, and
  `layoutComponents()` depends on `lipglossHeight(m.renderHelp())`; help height
  feeds back into body height, so layout is not a pure function of terminal
  size + mode.

Severity: **blocking**. This cannot be fixed by adding borders.

---

## 3. Root cause B — geometry and responsive breakpoints

Current breakpoints are hardcoded and do not match the spec:

| Location | Current | Required |
|---|---|---|
| `layoutComponents` detail split | `width >= 110` | `>= 120` wide; `96–119` conditional |
| `nodeColumnLayout` | `>=100`, `>=80`, `>=60` | `>=120`, `96–119`, `72–95`, `60–71`, `<60` |
| `subscriptionColumnLayout` | `>=100`, `>=80`, `>=50` | same matrix |
| Height modes | none | `>=36`, `24–35`, `18–23`, `<18` |
| Compact/safe mode | none | `<72`, `<60 or h<18` |
| Tab labels | always full | abbreviated at `<72` |
| Detail at wide | only after Enter | two-pane at `>=120` |

Additional geometry defects:

- `tableWidth = width*55/100 - 3` and `detailWidth = width - tableWidth - 5`
  are not frame-aware and do not enforce minimum/preferred/maximum columns.
  Detail can exceed the 44-column cap.
- Table columns are set from `nodeColumns(tableWidth)` but rows are built from
  `nodeColumnLayout(m.nodeTable.Width())` at a different time. Width changes
  (resize, detail toggle) produce header/row field mismatch (reproduced in
  §1.1).
- `fitLine` uses `MaxWidth` and silently clips; identifiers and errors are cut
  with no ellipsis or detail route in the table. `trimForWidth` uses rune count,
  not display-cell width, so CJK/emoji/combining marks can overflow.
- `formatTimestamp` prints full `2006-01-02 15:04:05` in dense rows; the spec
  asks for compact ages (`2m ago`) and right-aligned latency.
- Dashboard uses `strings.Join` with no wrapping and no scroll region; long
  daemon errors can push content and the footer.
- `layoutComponents` clamps `body` to at least 3 even when the terminal is
  smaller, then `fitLines` truncates; this can produce a frame that is valid by
  accident but hides mandatory controls.

Severity: **blocking** for acceptance sizes and 40×12.

---

## 4. Root cause C — focus, keymap, modal architecture

### 4.1 Missing keys and collisions

- No `1`–`5` bindings at all (verified by sending them; no page change).
- `Tab`/`Shift+Tab` cycle **views**, not focusable regions within a page. There
  is no page focus model (table → detail → actions).
- `R` is both `Reconnect` (Dashboard/Settings) and `RefreshAll`
  (Subscriptions). The spec explicitly forbids global reconnect sharing a key
  with refresh-all.
- `f` is `Follow` in Logs, while the spec assigns `f` to the filter menu.
- `e` is enable/disable in Nodes and Subscriptions, while the spec assigns `e`
  to edit subscription.
- `o` is source filter in Logs, while the spec assigns `o` to node sort; node
  sort is `S` instead.
- Pause is `p`; the spec uses `Space`.
- `Details` is `Enter` **or** `i`; `Enter` in a table must never imply selecting
  production, which it does not, but the extra `i` is undocumented in the
  wireframe footer.
- `?` toggles `help.ShowAll`, which expands inline and **shrinks the body**,
  rather than opening a modal overlay.
- `Esc` closes detail or cancels a busy operation globally; there is no modal
  stack and no focus restoration to the originating control.

### 4.2 Focus is color-only

`theme.Table.Selected` is `Foreground(accent)`; the selected row has no
background, no leading marker, and no distinct treatment in ASCII/no-color mode.
The active node marker is a separate `Active` column at wide widths, but at
60 columns it becomes a `*` prefix in the name (inconsistent semantics). A
focused row and the active production node are not reliably distinguishable
without color, violating `TUI_SPEC.md` §2.1/§5.

### 4.3 No modal architecture

Confirmation is rendered by replacing the body (`renderConfirm`), not as a
centered overlay; it has no width/height computation, no scroll fallback, no
default-cancel button semantics beyond a text hint, and no focus restoration.
The add-subscription “form” is two inline text inputs rendered above the body;
there is no field validation, no masked URL with reveal, no pending state, no
error retention contract, and no destructive default. `Enter` on the URL field
moves to name; `Enter` on name submits. `Esc` discards without an explicit
cancel button. This does not satisfy §6.1/§8.2.

Severity: **blocking** for interaction acceptance.

---

## 5. Root cause D — the god model and missing projection

`Model` in `internal/tui/model.go` has ~90 fields spanning:

- navigation and input mode;
- raw protobuf snapshot, nodes, subscriptions, details, connectivity;
- three Bubbles widgets plus five text inputs plus help/spinner/progress;
- logs buffer, filters, pause/follow, seen-sequence set;
- traffic samples, totals, rates;
- three stream lifecycles with independent reconnect counters;
- operation ID/label/cancel/progress and two operation streams;
- confirmation state, status/error strings, detail/config state.

`update.go` is 1,874 lines with one `Update` switch and per-page key handlers in
the same package. `model.go` is 681 lines; `views.go` is 466. There is no
immutable view model, no page package, no pure projection, and no stable
page-local state boundary.

Concrete consequences:

- `syncActiveFlags()` mutates the protobuf `NodeSummary.Active` field of the
  cached snapshot in place. Rendering and state now share mutable protobuf
  objects; a late stream message or snapshot can observe partially mutated
  state.
- `rebuildNodeRows()` calls `filteredNodes()` which re-filters and re-sorts the
  entire pool on every snapshot, status event, selection event, test result, and
  resize. At 5,000 nodes this is O(n log n) per event plus allocation of every
  table row and every display string.
- `appendLog()` calls `rebuildLogs()` for **every log entry while the Logs page
  is visible and not paused**. `rebuildLogs()` filters and styles up to 2,000
  entries and calls `viewport.SetContent` each time. This is O(n) work per log
  line, not per frame.
- `rebuildNodeRows()` restores the cursor by ID when the node survives, but when
  a node disappears it clamps to `len-1`, not the nearest surviving row; it does
  not notify the user.
- There is no operation ID in the wire protocol; the model correlates late
  results with a local `opID`. It works only within one TUI process and cannot
  represent accepted-vs-running-vs-completed server state.
- Page state is not isolatable: a subscription refresh test must construct the
  whole `Model` and drive unrelated stream messages.

Severity: **blocking** for maintainability, 5k-node perf, and independent page
testing.

---

## 6. Root cause E — capability false vs unavailable, version diagnostics

### 6.1 Current model

`CoreCapabilities` is a set of booleans: `select`, `reject.supported`,
`probe.supported`, `streams.traffic/logs/lifecycle`, per-protocol
`supported`, `reload.supported`, `udp_associate`. There is no support axis, no
availability axis, and no reason code for streams. `ProtocolCapability` carries
a reason string; the top-level stream booleans carry none.

`mihomo.unsupportedCapabilities()` is used for **version mismatch** and returns
all-false capabilities. `Capabilities()` also returns this shape when
`ensureVersion` fails. The daemon then reports `MonitorCapabilities` by copying
`caps.Streams` (`internal/daemon/test.go`), so a version mismatch or stopped
core makes **daemon logs** look unsupported. `WatchLogs` rejects with
`contract.ErrUnsupported`. This was reproduced in §1.2.

The TUI compounds it:

- `markLogsUnsupported()` and `markTrafficUnsupported()` **mutate the capability
  snapshot** (`m.capabilities.Streams.Logs = false`) when a stream returns
  `Unimplemented`. A transient or daemon-side condition is recorded as a
  permanent capability claim.
- `renderLogs()` chooses “stream unsupported by core” whenever the boolean is
  false; it never distinguishes stopped, blocked, error, reconnecting, or
  daemon-vs-core.
- `streamStatusFor()` has only `unsupported` / `connected` / `reconnecting`;
  `stopped`, `blocked`, `error`, and `unknown` are not representable.
- `isLogResyncError()` classifies resync by **substring matching** the message
  (`strings.Contains(..., "resync")`). This violates the “no substring parsing”
  requirement and breaks if the message changes or is localized.
- The version gate is mapped to gRPC `Unimplemented`; a diagnostic read becomes
  an “unimplemented API” error. `CoreStatus.Version` is empty when the gate
  fails, `CoreStatus.LastError` is empty, and `core version` returns an error,
  so the UI cannot show installed vs required.
- The four rejected nodes are `HEALTH_STATE_UNKNOWN` with the only reason in
  `warnings[]`. The table does not render warnings; the user sees four
  unexplained `UNKNOWN` rows. This is not “unhealthy”; it is ineligible/
  incompatible, and must be typed as such.
- Fallback not executed is emitted as `UNKNOWN` plus
  `error: not_run: primary connectivity succeeded`. The UI renders it under
  “error:”, conflating “not needed” with failure. There is no `NOT_RUN` /
  `NOT_NEEDED` outcome in the health DTO.

### 6.2 Required semantic axes

Every optional feature and every node must expose two independent axes:

```text
support      = SUPPORTED | UNSUPPORTED | UNKNOWN
availability = READY | STOPPED | BLOCKED | ERROR | UNKNOWN
```

Plus a stable `reason_code` and a redacted human reason. Examples:

| Situation | support | availability | UI text |
|---|---|---|---|
| Pinned version verified, core ready | SUPPORTED | READY | available |
| Pinned version verified, core stopped | SUPPORTED | STOPPED | unavailable — core stopped |
| Version mismatch, adapter cannot verify semantics | UNKNOWN | BLOCKED | blocked — version check failed |
| Feature absent by design (UDP) | UNSUPPORTED | UNKNOWN | unsupported |
| Core process crashed | SUPPORTED | ERROR | error — see diagnostics |
| Daemon log hub (independent) | SUPPORTED | READY | available |
| Core log stream while core stopped | SUPPORTED | STOPPED | unavailable — core stopped |

`UNKNOWN` must not be used as a synonym for `UNSUPPORTED`. `STOPPED` must not be
rendered as `UNSUPPORTED`. `INCOMPATIBLE` is a node eligibility outcome, not a
health failure.

### 6.3 Version gate policy

Current `ensureVersion` requires exact normalized equality with `1.19.34` and
caches the mismatch. This is intentionally strict (the adapter’s YAML/API
semantics are verified only for the pin) and must not be bypassed. The redesign
keeps the gate but makes it diagnosable:

- Expose `installed_version`, `required_version`, `version_check`
  (`PASS | MISMATCH | NOT_FOUND | EXEC_ERROR | UNPARSEABLE | TIMEOUT |
  NOT_CHECKED`), `checked_at`, `binary_path`, and a redacted reason.
- Return this diagnostic from `CoreService.Version` and
  `CoreService.Status` **without** an `Unimplemented` error, even when the gate
  fails or the core is stopped.
- Capabilities report `support=UNKNOWN, availability=BLOCKED` on mismatch, with
  `reason_code=VERSION_MISMATCH`; do not claim `UNSUPPORTED` for every protocol
  without adapter evidence.
- Keep the daemon alive and the daemon log stream available.
- Consider an optional binary hash pin in a later security change; this audit
  only records that the current policy is version-string-only and that the
  system binary differs from the verified archive while reporting the same
  version.

Severity: **blocking** for the exact user-reported failure and for trustworthy
diagnostics.

---

## 7. Root cause F — test, fixture, screenshot, and performance coverage

### 7.1 What exists

- `internal/tui/model_test.go` (1,389 lines): behavior of streams, operations,
  filters, sanitization, resync, cancellation. Useful and worth preserving.
- `review_regression_test.go`, `final_audit_test.go`: specific regressions.
- `render_test.go`: for widths 120/80/60/40 at height 30, asserts only that each
  view is non-empty.
- `TestResizeNarrowTerminalKeepsFrameBounded`: asserts line count ≤ height and
  line width ≤ width, and that the table is sized. It does **not** assert footer
  reachability, no clipped mandatory content, focus visibility, theme output,
  or exact dimensions.
- No golden files, no theme tests, no ANSI/ASCII assertions, no modal tests, no
  screenshot harness, no 5k-node benchmark, no busy-log benchmark, no
  `F01..F15` fixtures, no size matrix, no 119→120 / 95→96 boundary tests.
- No benchmarks at all in `internal/tui` (`go test -bench .` runs zero).

### 7.2 Performance evidence from code paths

- 5k nodes: every `rebuildNodeRows()` filters, sorts, allocates all rows and all
  cells. Triggered by every snapshot (15s background), status/selection event,
  test result, resize, and sort/filter change.
- Busy logs: every entry while Logs is visible triggers a full 2,000-line
  filter + style + `SetContent`. At 50–100 entries/s this is tens of thousands
  of styled lines per second and repeated full-buffer copies.
- Idle: `refreshTickCmd` polls every 15s even with a live event stream; the spec
  permits bounded polling only with a documented reason. It is not a busy spin,
  but it is redundant when events are flowing.
- `logsDirty` exists but is bypassed when the Logs page is visible; there is no
  coalescing per frame.

### 7.3 Screenshot/tooling gap

No screenshots exist. `docs/reports/pty-smoke.md` proves a real PTY smoke, but
it captures no images and does not validate visual requirements. There is no
ANSI→PNG pipeline, no deterministic clock/fixture mode, and no screenshot
scrubbing contract.

Severity: **blocking** for “definition of done”; **high** for perf claims.

---

## 8. Root cause G — API projection gaps (baseline)

Current proto/domain **at the audit baseline** has these gaps relative to
`TUI_SPEC.md` §10.4. The API worker has since implemented most of them; the
exact implemented names and UI mapping are in `docs/redesign/API-CONTRACT.md`.
This section records why the redesign needs them; it is not a second field
proposal. Names below are conceptual; the actual implemented wire names and UI
mapping are in `docs/redesign/API-CONTRACT.md` and
`docs/redesign/API-IMPLEMENTATION-CONTRACT.md`. The audit list at baseline:

| Projection | Missing at baseline | Consequence |
|---|---|---|
| Daemon | typed blocker/reason, retry phase/at/attempt, revision | Error hero cannot explain `NO_AVAILABLE_NODES` vs `CORE_ERROR` vs `IDLE` |
| Core | installed/required version, version-check state, binary path, last start/validation error, capability support+availability+reason, loaded/rejected counts | Cannot diagnose version gate or stopped/blocked |
| SOCKS5 | actual listener verification result is present only as `ListenerStatus`; no distinct “configured only” vs “verified” state in status | Dashboard can imply availability incorrectly |
| Pool | imported/eligible/loaded/tested/healthy/degraded/failed/incompatible/disabled counts | No denominators; no “4 imported / 0 eligible” explanation |
| Node | eligibility, ineligibility code/reason, load state, support, availability, compatibility code, cooldown | Four `UNKNOWN` rows; no actionable rejection |
| Check | typed outcome `PASS/FAIL/NOT_RUN/NOT_NEEDED/UNSUPPORTED/UNAVAILABLE/IN_PROGRESS`; outcome reason | Fallback not-run rendered as error; in-progress vs completed conflated |
| Subscription | last attempt, last success, next refresh, refresh state, refresh error code, shared/unique counts, revision | Cannot show freshness or safe edit conflict |
| Operation | operation ID/kind/state/entity IDs/progress/error/cancelable | Late results, accepted-vs-completed, duplicate actions not representable |
| Logs | typed source, daemon-vs-core availability, retention/drop metadata, typed resync error | “stream unsupported” when only core stopped; substring resync parsing |
| Traffic | availability reason, reset/interval semantics metadata | “unsupported” when core stopped; no reason |
| Config | typed values, read-only metadata, revision, restart-required list | Settings must parse raw YAML or show fake edit buttons |
| Errors | typed `RESYNC_REQUIRED`, `REVISION_CONFLICT`; version mismatch not `Unimplemented` | UI parses messages; wrong remediation |

Current error behavior verified:

- `CoreService.Version` → `codes.Unimplemented` on version mismatch.
- `MonitorService.WatchLogs` → `codes.Unimplemented` when core capabilities are
  false, even though the daemon is alive.
- TUI log resync → substring `"resync"`.

---

## 9. Root cause H — dependency decisions

### 9.1 Huh v2 (accepted for complex forms)

**Directive:** the user explicitly requires Huh for complex forms. That
overrides the `TUI_SPEC.md` “SHOULD” default and the earlier audit
recommendation. Use `charm.land/huh/v2 v2.0.3` for the add/edit subscription
forms. Keep Bubbles `textinput` for search and other single-value fields.

Compatibility is verified, not assumed:

```text
charm.land/huh/v2 v2.0.3 (2026-03-10) requires:
  charm.land/bubbles/v2 v2.0.0
  charm.land/bubbletea/v2 v2.0.2
  charm.land/lipgloss/v2 v2.0.1
  go 1.25.8
```

The pinned `v2.2.x` modules satisfy those minimums via MVS, and a throwaway
module importing `huh`, `bubbles/textinput`, `bubbletea` and `lipgloss`
compiled and ran tests. Huh adds `xpty`, `conpty`, `catppuccin/go`,
`hashstructure`, `x/exp`, `x/errors` and `go-osc52` transitively; the repository
targets `go 1.26.0`, so the Go directive is satisfied. Accept that dependency
cost for the complex forms.

**Decision:** pin `charm.land/huh/v2 v2.0.3` and use it for the add/edit
subscription multi-field forms, embedded in the root modal behind
`internal/tui/forms`/`pages.FormAdapter`. Keep Bubbles `textinput` for node
search, log search, URI add and other single-value inline inputs. Destructive
confirmations stay root-owned `ConfirmDialog` unless a Huh confirmation clearly
improves the workflow.

#### The `tea.Model` signature is an adapter problem, not a blocker

`*huh.Form` implements `huh.Model`:

```text
Update(tea.Msg) (huh.Model, tea.Cmd)
```

It does **not** implement `tea.Model` directly:

```text
cannot use (*huh.Form)(nil) as tea.Model value:
*huh.Form does not implement tea.Model (wrong type for method Update)
    have Update(tea.Msg) (huh.Model, tea.Cmd)
    want Update(tea.Msg) (tea.Model, tea.Cmd)
```

This is a three-method adapter, verified in a spike:

```go
type formAdapter struct{ form *huh.Form }
func (a *formAdapter) Init() tea.Cmd { return a.form.Init() }
func (a *formAdapter) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
    m, cmd := a.form.Update(msg)
    a.form = m.(*huh.Form)
    return a, cmd
}
func (a *formAdapter) View() tea.View { return tea.NewView(a.form.View()) }
```

The form stays **inside the root modal**; it is never run as a nested
`tea.Program`. Root owns the modal stack, key capture, background blur, panel
chrome, buttons, pending state, server errors and cancellation. Huh renders the
field content and its own field focus.

#### Concrete API findings the adapter must encode (verified in spike)

1. **Masked URL works.** `huh.NewInput().EchoMode(huh.EchoModePassword)` masks
   the value; the rendered form does not contain the secret. The mask character
   is `*` (`textinput.Model.EchoCharacter`, default `'*'`). There is no exported
   `textinput.DefaultEchoCharacter` constant; use the field or the literal.
2. **Reveal works only through the current focused field.** `Input.EchoMode`
   mutates the underlying textinput, but the group caches its rendered viewport.
   A direct mutation is invisible until the form rebuilds. Also, `Form.Update`
   replaces its field values with copies, so a saved `*huh.Input` pointer becomes
   stale after any update. Correct path:
   - confirm the focused field is the URL:
     `in, ok := form.GetFocusedField().(*huh.Input); ok && in.GetKey()=="url"`;
   - call `in.EchoMode(huh.EchoModeNormal)`;
   - force a rebuild by sending a benign
     `form.Update(tea.WindowSizeMsg{Width: currentW, Height: currentH})`;
   - re-fetch the field on every toggle; never retain the pointer.
   This preserves focus (`url` stays focused) and works for hide as well.
   Verified round-trip: mask → reveal (`SECRET` visible) → hide (masked).
3. **Height is `requested+1` when group help is shown.** `Form.View()` with the
   default group help adds a separator/footer line. Verified: request 10→11,
   12→13, 18→19, 24→25. Either call `Group.WithShowHelp(false)` (verified exact
   height) or reserve one extra row in the modal; the root must still clamp the
   final output to its `Rect`.
4. **Validation blocks progression and keeps the draft.** `Input.Validate`
   errors prevent group advance, set `Form.Errors()`, and render the message.
   Verified with an invalid URL: state stays `StateNormal`, draft unchanged,
   error visible. Validation text must never echo the secret value.
5. **Keep-secret is representable.** For edit, bind the URL to an initially
   empty draft string and make empty valid; a non-empty value must be HTTP(S).
   Submitting empty means “retain server-side secret”; the form never receives
   the stored URL. Verified empty URL passes validation.
6. **No programmatic field error.** Huh has no `SetError` on `Input`. Render
   server/validation errors in a root-owned `ErrorBanner` inside the modal,
   outside the Huh form, so the draft and field focus are untouched. If the
   user must edit after a completed submit, rebuild the form from the draft
   (pointer-bound values persist); do not attempt to un-complete the old form.
   `Form.State` is exported, but there is no exported reset of the internal
   `quitting` flag.
7. **Cancel is root-owned.** Huh's default `Quit` is `ctrl+c`; `Esc` is not a
   cancel binding. Root intercepts `Esc`/`Ctrl+C` before Huh, closes the modal,
   zeroes the draft/URL buffer and drops the form. `Ctrl+C` still exits the TUI
   cleanly per the global contract.
8. **Theme maps to our tokens.** Pass a `huh.ThemeFunc` built from
   `theme.Theme` (semantic tokens, light/dark), not Huh's `ThemeCharm` default.
   Huh's styles cover field/title/error/help only; panel, tabs, footer, buttons,
   focus ring and status remain ours.
9. **Paste and text safety.** `Group.Update` routes `tea.PasteMsg` to the
   focused field. Reject multiline URLs and strip control characters in
   validation/sanitization; bracketed paste is supported by the host terminal
   and Bubbles textinput underneath.
10. **Pending state is root-owned.** Huh has no disabled/read-only form. When an
    operation is pending, root keeps the modal open, renders the spinner/status
    in its own footer, ignores duplicate submit keys, and only closes on the
    typed operation result. Huh completion alone is not success.

#### Division of responsibility

| Concern | Owner |
|---|---|
| Add/edit subscription fields, per-field focus/validation, masked input | Huh v2.0.3 via the page-owned `internal/tui/forms` adapter (`pages.FormAdapter`) |
| Node search, log search, URI add, single-value inline inputs | Bubbles `textinput` |
| Modal frame, title, buttons, pending, server error, cancel, focus restore | Root modal + `internal/tui/forms` |
| Key capture, background blur, global key suppression | Root modal |
| Secret buffer clearing on cancel/success | Form modal `Reset()` + root |
| Theme translation to Huh styles | `internal/tui/forms` using `theme.Theme` |

`internal/tui/forms` is owned by the subscriptions/forms worker; root does not
import Huh and sees only `pages.Modal` (see `docs/redesign/PAGE-CONTRACT.md`
§8). `go.mod`/`go.sum` are **not** changed by this docs task. The forms worker
adds `charm.land/huh/v2 v2.0.3` **exactly once** (or root adds it once before
hand-off), records resolved transitive versions, and avoids competing
`go mod tidy` runs. Do not let Huh own the root model, page navigation, RPC,
streams or theme.

### 9.2 ntcharts

`github.com/NimbleMarkets/ntcharts v0.5.2` (latest) requires:

```text
github.com/charmbracelet/bubbles v0.20.0
github.com/charmbracelet/bubbletea v1.2.2
github.com/charmbracelet/lipgloss v1.0.0
```

This is the **v1** Charm stack. Its models are v1 `tea.Model` types and cannot be
embedded in a v2 root without an adapter and duplicate model types. Mixing v1
and v2 is explicitly forbidden by `TASK.md` §2/`TUI_SPEC.md` §1.

Decision: **reject ntcharts for MVP.** Implement a small Lip Gloss sparkline
component over real traffic samples (block glyphs, plain units, fixed 60s
history, missing samples not zero-filled). Revisit only if a v2-compatible
release appears and a compile check proves it.

### 9.3 Other libraries

- `charmbracelet/x/ansi` is already an indirect dependency (`v0.12.0`); promote
  it to direct for safe truncation/wrapping/cell width.
- `bubbles/table`, `viewport`, `textinput`, `spinner`, `progress`, `help`,
  `key`, `list` are already direct and genuinely used; keep them.
- `harmonica` is indirect; do not add animation for MVP.
- `bubblezone` is not needed; keyboard is sufficient.
- `glamour` is not needed for ordinary UI text.

---

## 10. What must be preserved

- `kurcld`/`kurctctl` naming and the daemon architecture.
- `internal/tui` as a pure RPC client: no SQLite, daemon, core, supervisor,
  selector, health-check, subscription, or Mihomo imports.
- Shared `pkg/client` transport, stream shape, cancellation, reconnect/backoff,
  snapshot cursor + event resync, log replay dedupe, sanitization, bounded log
  buffer, operation cancellation semantics.
- Fail-closed daemon behavior and the pinned Mihomo version gate (do not bypass).
- Existing regression tests’ intent; they can be adapted to the new model but
  their behaviors must remain tested.
- User-owned untracked files and the Hysteria2 pin fix owned by another worker
  (`internal/node`, `internal/subscription/parser`, `internal/core/mihomo`).
  This audit does not edit them.

---

## 11. Severity summary and required work order

| ID | Finding | Severity | Owner phase |
|---|---|---|---|
| A | Text-stack presentation; no shell/panels | Blocking | Foundation |
| B | Geometry/breakpoints/footer/clipping | Blocking | Foundation |
| C | Focus/keymap/modal architecture | Blocking | Foundation |
| D | God model; no projection/pages | Blocking | Foundation + Pages |
| E | Capability axes; logs independence; version diagnostics | Blocking | API + Adapter/daemon |
| F | Tests/fixtures/screenshots/perf | Blocking | Verification |
| G | Typed projection fields/endpoints | Blocking | API |
| H | Huh v2.0.3 adapter for complex forms; ntcharts v1 rejected | High | Subscriptions/forms (P4) |
| I | Version pin hash vs version-string policy | Medium | API/security note |

Suggested order:

1. **Contracts** (this task): AUDIT/DESIGN/API-CONTRACT/plan/ledger.
2. **Foundation** (parallel with API): theme tokens, layout engine, shell,
   components, keymap/help, viewmodel, fixture harness, geometry tests.
3. **API** (parallel with foundation): additive proto/domain/daemon/app/rpc/
   client/storage fields; typed diagnostics; logs independence; subscription
   edit; regenerate bindings; compatibility tests.
4. **Overview + Nodes** against the new foundation and API.
5. **Subscriptions** (typed edit, keep-secret, revision).
6. **Logs + Settings/Diagnostics** (daemon-independent logs, typed config).
7. **Verification**: F01–F15, size matrix, themes, boundaries, 5k/busy-log
   benchmarks, real PTY screenshots, docs.

---

## 12. Files added by this audit task

```text
docs/redesign/AUDIT.md
docs/redesign/DESIGN.md
docs/redesign/API-CONTRACT.md
docs/redesign/progress.md
docs/superpowers/plans/2026-12-06-tui-redesign.md
```

No product file, proto, generated binding, existing report, or user untracked
file was modified. The commit contains only these five new documents.

## 13. Reproduction commands (sanitized)

```sh
# Build current binaries
go build -trimpath -o /tmp/opencode/auditbin/kurctctl ./cmd/kurctctl
go build -trimpath -o /tmp/opencode/auditbin/kurcld   ./cmd/kurcld

# Real PTY capture (read-only; no disconnect)
tmux -L audit120 new-session -d -s s120 -x 120 -y 40 \
  'TERM=xterm-256color /tmp/opencode/auditbin/kurctctl --socket "$XDG_RUNTIME_DIR/kurcl/daemon.sock" tui'
tmux -L audit120 capture-pane -p -t s120

# Version-gate reproduction: isolated HOME/XDG + private socket + test -v script
# (see §1.2; no user daemon or system binary was modified)
```

The isolated reproduction used only `/tmp/opencode/vergate-audit` and private
loopback ports; it was stopped after capture. No credentials, provider URLs, or
raw node URIs were written to the repository or this report.
