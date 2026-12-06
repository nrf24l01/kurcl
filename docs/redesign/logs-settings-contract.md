# Logs + Settings/Diagnostics page contract

Status: **published for root integration.** Owner: Logs/Settings page worker.
Scope: `internal/tui/pages/logs/`, `internal/tui/pages/settings/`, this
document and `docs/reports/logs-settings-report.md`. Root owns the snapshot,
log ring, stream lifecycle, modal host, RPC execution and operation tracking;
these packages render `viewmodel` projections only. They never open a stream,
parse YAML for runtime values, shell out to journald, or import a daemon,
backend, storage, selector, health-check, supervisor, subscription or RPC
implementation.

Date: 2026-12-06

## 1. Constructors and optional interfaces

```go
package logs // internal/tui/pages/logs

func New(deps pages.Deps) pages.Page
```

```go
package settings // internal/tui/pages/settings

func New(deps pages.Deps) pages.Page

// The concrete *Model also implements pages.CategoryOpener.
func (m *settings.Model) OpenCategory(name string)
```

`settings.New(deps)` returns a value that can be asserted without another
constructor:

```go
page := settings.New(deps)
if opener, ok := page.(pages.CategoryOpener); ok {
    opener.OpenCategory(settings.CategoryDiagnostics)
}
```

Exported category names:

```go
settings.CategoryGeneral       = "General"
settings.CategorySOCKS5        = "SOCKS5"
settings.CategoryCore          = "Core"
settings.CategorySelection     = "Selection"
settings.CategoryHealth        = "Health checks"
settings.CategorySubscriptions = "Subscriptions"
settings.CategoryLogging       = "Logging"
settings.CategoryDiagnostics   = "Diagnostics"
settings.CategoryRaw           = "Raw config"
```

`OpenCategory` also accepts tolerant aliases: `health`, `healthcheck(s)`,
`raw`, `rawyaml`, `yaml`, `config`, `corediagnostics`, `corediag`,
`diagnostics`.

Neither page owns a `tea.Program`, a receiver goroutine or a network call.
`Init` returns `nil`; root fetches snapshots/config. `Resize` is the only place
page-owned Bubbles widgets receive dimensions. `View` is pure and makes no RPC,
disk, timer or mutation call.

## 2. Snapshot inputs root must supply

Root should keep one authoritative `viewmodel.Snapshot` and call
`SetSnapshot` on every page after projection/stream changes.

Logs page reads only:

```text
Snapshot.Status.Core.State
Snapshot.Status.LogStream
Snapshot.Status.LogHistory
Snapshot.Status.LogSources
Snapshot.Logs.{Stream,History,Sources,Entries,Stale,LastAt}
Snapshot.Stale, Snapshot.RPCOffline
```

Settings page reads only:

```text
Snapshot.Revision
Snapshot.Status.{State,Desired,AppVersion,ConfigPath,LastError,Uptime}
Snapshot.Status.{Core,SOCKS5,SOCKS5Address,Selection,TrafficStream,LogStream,LogSources}
Snapshot.Pool
Snapshot.Checks
Snapshot.Config
Snapshot.Diagnostics
Snapshot.Subs
Snapshot.ActiveNode()
Snapshot.Stale, Snapshot.RPCOffline
```

`Snapshot.Config` and `Snapshot.Diagnostics` must come from the typed,
redacted daemon projection (`viewmodel.ProjectConfig`,
`viewmodel.Project(resp)`), never from YAML parsing in a page.

`LogStream` is expected to remain available when the core is stopped or
blocked. The Logs page does not disable the whole view based on
`Status.Core.State`; core log availability is read from `LogSources`.

## 3. Logs page behavior

### 3.1 Layout and key surface

```text
Logs   Source [All]   Level [INFO+]   FOLLOW           128 retained
Search: / filter messages
[viewport: timestamp level source message]
```

- Header: source filter, minimum level, follow/pause state with new-entry
  count, retained count.
- Search line: Bubbles `textinput` while searching, otherwise a hint showing
  the committed query.
- Body: Bubbles `viewport` with a 2-cell focused-entry gutter.
- The viewport is bounded by the page rect after reserving header, banner and
  search rows. No nested scrolling viewport/table exists.

Page key routing uses `keymap.MatchPage(msg, keymap.PageLogs)`:

| Key | Action |
|---|---|
| `/` | open Bubbles `textinput` search; `Enter` commit, `Esc` restore |
| `f` | source chooser opened as `pages.OpenModal` with a Bubbles `list` |
| `l` | level chooser opened as `pages.OpenModal` with a Bubbles `list` |
| `Space` | pause / resume follow |
| `End` | follow bottom immediately |
| `Enter` | open the full redacted entry modal |
| `↑`/`↓`, `PgUp`/`PgDn`, `g`/`G` | real viewport navigation |

While search is focused, printable keys (including `q`, `c`, `R`, digits) go to
the text input. `Esc` cancels and restores the previous committed query;
`Enter` commits it. The page sets `Focus()==keymap.FocusText` while searching.

Manual scroll pauses follow and shows `PAUSED · N NEW`. New entries are counted
against the pause sequence. `End` resumes follow and jumps to the bottom.
Incoming entries and terminal resizes preserve the visible entry anchor while
paused; they do not jump the viewport.

### 3.2 Bounds and caching

```go
logs.MaxEntries      = 2000
logs.MaxMessageBytes = 8 * 1024
logs.MaxTotalBytes   = 1 << 20
```

- Entries older than the newest 2,000 are dropped by the page even if a future
  root supplies more.
- Each message is sanitized and credential-redacted once on `SetSnapshot`;
  a message over the per-message cap is UTF-8-boundary truncated and marked
  `Truncated by this view`.
- Total retained message bytes are evicted oldest-first to stay under 1 MiB.
- `entriesKey` is a cheap shape/boundary detector: an unchanged snapshot does
  not rebuild the filtered line cache; `View` never rebuilds or filters.
- Source/level/search changes and width changes rebuild only the filtered line
  cache, not the whole buffer.

### 3.3 Availability, retention and resync

The page distinguishes, from typed fields only:

- unsupported stream (`Support==UNSUPPORTED`),
- stopped/blocked/error/unknown stream availability,
- stale snapshot (`Snapshot.Stale`/`Logs.Stale`),
- RPC offline (`Snapshot.RPCOffline`),
- no retained history vs `Live logs from now`,
- sequence gaps and dropped-entry metadata from `LogHistory`.

The banner shows `RPC reconnecting`, `log stream stale`, typed availability,
the daemon reason code/message, `last received HH:MM:SS`, gap count and dropped
count. It never parses error text to decide resync; root uses
`client.IsResyncRequired` before restarting streams.

If the selected source is unavailable but the daemon log source is available,
the empty-state explains that daemon logs are independent and offers the real
source chooser hint. If history is unavailable, the empty state says
`Live logs from now` and does not claim retained history.

The fallback hint is shown only in the empty/error panel:
`journalctl --user -u kurcld.service -f`. The page never executes it.

### 3.4 Entry detail and truncation

`Enter` opens a modal with the full sanitized/redacted entry: time, level,
source, sequence, dropped-before metadata, truncation reason, original byte
count when the view truncated, and the complete message in a scrollable
Bubbles `viewport` (`esc` closes; `↑/↓`, `PgUp/PgDn`, `g/G` scroll).

Truncation labels are honest:

- source truncation: `Truncated by the source before delivery`;
- page cap: `Truncated by this view at the display byte cap`;
- both: reports both and states the original bytes are not available from the
  daemon.

No page can restore bytes the source did not send; the modal says so instead of
implying the full text is recoverable.

## 4. Settings page behavior

### 4.1 Layout and focus

- `>= 96` terminal columns (page body `>= 94` after the shell inset): Bubbles
  `list` category sidebar plus independently bounded detail `viewport`.
- `< 96`: one pane. `Enter` opens the selected category detail; `Esc` returns
  to the category list.
- `Tab`/`Shift+Tab` focus category/detail/actions is driven by root; the page
  accepts `FocusPrimary`, `FocusDetail` and `FocusActions`. Focus changes are
  visible through panel borders and the list marker.
- Detail content is rebuilt in `Update`/`Resize`/`SetSnapshot`/`SetTheme`; it is
  never rebuilt or resized in `View`.
- `1`–`5`, `q` and modal input remain root-owned.

Categories are exactly: General, SOCKS5, Core, Selection, Health checks,
Subscriptions, Logging, Diagnostics, Raw config.

### 4.2 Typed values only

- SOCKS5: configured address, `ListenerState` label
  (`CONFIGURED ONLY`, `LISTENING (unverified)`, `VERIFIED`, `STOPPED`,
  `ERROR`), verified timestamp, last verification outcome, typed reason.
  Non-loopback binds produce a warning.
- SOCKS5 capabilities: UDP associate from `Diagnostics.Capabilities` or a
  typed config field, never inferred from a bool; direct fallback and fail
  closed come from declared config fields, or are shown as required invariants
  only when the field is genuinely absent.
- Core/Diagnostics lead with the `Runtime` block: actual adapter ID, binary
  path, installed version or detection error, adapter-declared required
  version, process state, version check support/availability/`Gate reason`,
  `Last validation`, `Last start error`, core last error, then pool counts
  (imported/eligible/loaded/tested/healthy/degraded/failed plus
  `Rejected / incompatible`). No configuration-editing paragraph is placed
  above these facts.
- `Enter` on a category opens that category (`Enter` on the detail pane opens
  the full scrollable redacted report via a page `pages.OpenModal`). This makes
  every capability reason and long error reachable in full; the compact
  capability table marks shortened reasons with `…` and states that Enter
  opens the complete report. No diagnostic value is available only as a
  permanently clipped copy.
- Capability rows show `SUPPORT` and `AVAILABILITY` as separate columns/fields
  plus a separate `REASON`; `UNKNOWN` is never rendered as `UNSUPPORTED` and a
  stopped/blocked core does not change the support axis.
- Selection: built-in sticky policy, configured strategy/timeout/cooldowns
  from typed fields, no-failback invariant, active node identity.
- Health checks: applied scheduling values (active/standby interval,
  concurrency, failure threshold, max result age), three targets/expected
  statuses/timeouts, samples/aggregation, median latency and per-check outcome
  including `NOT NEEDED`. Missing fields render `Not reported by daemon`;
  no default constant is fabricated.
- Subscriptions and Logging: applied defaults/limits and stream/source
  capability state; the full registered-source count remains on the
  Subscriptions page.
- Raw config: secondary, last category, read-only viewport showing redacted
  YAML verbatim; the page never parses it.

### 4.3 Editing policy and confirmations

There is no typed config write RPC in this release. Therefore:

- The concise read-only hint (`Read-only in the TUI — edit <path>, then run
  "kurctctl config reload"`) appears at the **bottom** of General and Raw config
  only. It never precedes the runtime/version facts of Core or Diagnostics. A
  fuller explanation is used only for the `e` notification. It never suggests
  `kurctctl config edit`, which does not exist.
- No Apply/Edit/Save button is rendered. Pressing `e` opens a transient
  notification explaining the read-only policy; it is not advertised in
  `Hints`.
- `L` opens a Cancel-default confirmation and, only after confirmation, emits
  `pages.ReloadConfig{}`. `C` opens a Cancel-default destructive confirmation
  and emits `pages.RestartCore{}`. Root executes the RPC; the page never calls
  the client for these actions.
- Confirmation defaults to Cancel. `Enter` confirms only when focus was moved
  to Confirm; `y` also confirms when shown; `Esc`/`n` cancel.
- If RPC is offline, `L`/`C` are removed from `Hints` and invoking them emits a
  notification explaining that a live connection is required.
- Applied configuration is never mutated before an RPC result. `SetSnapshot`
  replaces the page projection wholesale; reload result notifications only
  update `lastReload`/`lastReloadErr`.
- `ConfigView.Applied`/`RestartRequired` are never overridden by the page. If
  the daemon reports `APPLIED` while `restart_required` is non-empty, the UI
  shows `Applied: No — restart required` and `Restart required: ...`.

`settings.Draft`/`ValidateDraft` document a future typed patch guard:
a mismatched revision returns `ErrRevisionConflict` before the read-only check;
the current write path returns `ErrReadOnlyConfig`. The page exposes no UI for
this while `WriteSupported()==false`.

## 5. Root integration checklist

1. Construct both pages once with `pages.Deps`, keep the values behind
   `pages.Page`, and call `SetTheme`/`SetSnapshot` on every projection change.
2. Call `Resize` with the page body rect before every `View`; do not resize
   widgets in `View`.
3. Route `f`/`l`/`Space`/`End`/`Enter` to the Logs page and
   `Enter`/`Esc`/`L`/`C`/`e` to Settings; root keeps `1`–`5`, `?`, `q`,
   `Ctrl+C`, `Tab` and modal keys.
4. Push `pages.OpenModal{Modal}` returned by both pages; for settings confirm
   modals execute `Result()` (`pages.ReloadConfig`/`pages.RestartCore`) after
   the modal closes.
5. Publish `Snapshot.Logs.Entries` from the bounded root ring, preserving
   `Sequence`, `Truncated`, `DroppedBefore` and `Logs.LastAt`.
6. Keep `Status.LogStream` available independently of the core; set core log
   availability in `LogSources`.
7. Set `Snapshot.Stale`/`RPCOffline` on stream loss and clear them only after a
   fresh snapshot; the pages use these flags for banners and disabled live
   actions.
8. Keep `Snapshot.Config`/`Diagnostics` typed and redacted. Do not add a
   `ConfigView` write path without `pages` action + `MutationResult` and a
   revision contract.

### 5.1 Root routing (I1/I2 — implemented by root)

Both integration paths were root-owned; root now implements them. The pages
accept and test the messages exactly as below.

**I1 — filter chooser result.** The Logs source/level modals are page-private
and return page-private messages:

```go
package logs // unexported; root must not reference these types

type setSourceMsg struct{ source string }
type setLevelMsg  struct{ level viewmodel.LogLevel }
```

`filterModal.Result()` returns one of those values (or nil). Root implements
the forwarding in `closeTopModal` (dispatchModalResult):

```go
if res := top.Result(); res != nil {
    if handled, cmd := m.handleActionMsg(res); handled {
        return cmd
    }
    // Not a root action: hand it back to the page that opened the modal.
    if p := m.activePage(); p != nil {
        next, cmd := p.Update(res)
        m.pages[m.page] = next
        return cmd
    }
}
```

No `pages.PageMessage` marker type is required for this: the originating page
already type-switches on its own private result in `logs.Model.Update`. Do not
export the result types or add them to `pages/actions.go`; blind forwarding to
the origin page is the contract. A modal that opens from a page other than the
active one is out of scope (modals block page switching).

**I2 — reload result.** After `pages.ReloadConfig` completes, root sends the
originating Settings page a correlated mutation result (reloadMutationResult):

```go
pages.MutationResult{
    Kind:    "config.reload",       // settings.Update matches config/config.reload/config.apply
    Message: "Configuration reloaded; restart required: core.binary", // sanitized display text
    Err:     err,                   // nil on success
}
```

The page then updates `Last reload` / `Last reload error` and rebuilds the
detail viewport. Independently of that message, General and Diagnostics derive
apply truth from the typed `ConfigView` (`Apply state`, `Restart required`), so
the view is never blank while root wiring is pending. Root must not invent an
`APPLIED` result; it forwards the daemon's `ConfigApplyState`/`restart_required`.

## 6. Tests and limits

Run:

```sh
go test ./internal/tui/pages/logs ./internal/tui/pages/settings
go test -race ./internal/tui/pages/logs ./internal/tui/pages/settings
go vet ./internal/tui/pages/logs ./internal/tui/pages/settings
```

Coverage in this package:

- F06 daemon logs visible while core stopped; core source typed unavailable.
- F10 RPC offline/stale banner, last-received time, `Live logs from now` (no
  retained fiction).
- F07 missing/wrong version: detection error, required version, support vs
  availability, reason code.
- F13 unsupported traffic distinct from unknown capability.
- Follow/pause/count-new, anchor preservation on incoming entries and resize,
  `Space`/`End`, `g`/`G`, `PgUp`/`PgDn`.
- Source/level/search filters through the real textinput, including `q` not
  quitting while typing.
- 2,500-entry / oversized-message / malicious CSI+OSC+credential cache bounds;
  no ANSI or secret reaches `View`.
- Entry-detail truncation reasons and scroll; filter modal uses Bubbles `list`.
- Settings no mutation before RPC; Cancel-default confirmation; restart action.
- Read-only `e` explanation without a nonexistent CLI command.
- Mismatched draft revision error; read-only error.
- Typed config precedence over YAML; secret field masking.
- Applied/restart-required truthfulness; missing health fields not fabricated.
- Category opener aliases; 96-column split boundary; 95/119 compact behavior;
  tiny 40×12 geometry; all theme variants and required sizes; pure repeated
  `View`; focus style distinctness; import-boundary tests.
- Diagnostics leads with Runtime, no config-editing paragraph above it; full
  `Gate reason`/`Last validation` labels at 120×40, 100×30, 80×24; stacked
  labels below 48 content cells.
- Enter on a category opens it; Enter on the detail pane opens the full
  scrollable redacted report, and a unique long reason suffix is reachable via
  that real `Update` path (not a raw build helper); report fits/scrolls at
  40×12, 60×18, 72×24 and 100×30; `Enter` hint present at every mode.
- Freeform credential-key parity with structured `sensitiveKey`: one shared
  vocabulary; dots/dashes/spaces normalized to underscores before exact/suffix
  matching, so `db.key`, `my.app.token` and `signing-key` are masked like the
  underscore forms, case-insensitively, in quoted JSON and multi-value lines.
  Matching stays whole-name/suffix; unrelated words (`monkey`, `supersecret`,
  `keynote`, `security_key_note`) are not over-redacted.
- Structured-field tests assert raw values are absent from stored entries,
  search and detail for dotted/dashed/case variants, while non-secret fields
  remain visible.

Known limits / explicit non-goals:

- `viewmodel.LogEntryView.Fields` is consumed: sanitized/redacted fields are
  searched and rendered in the entry modal. Sensitive field keys
  (`*_key`/`*_token`/password/authorization/...) mask their value. Freeform
  message/source text uses the same credential-key grammar.
- Raw config is a redacted viewport only; there is no write or apply path.
- `journalctl` is a fallback hint, not an executed command.
- No screenshot/golden files are owned by this worker; root/fixture capture
  workers render these pages through the real root model.
