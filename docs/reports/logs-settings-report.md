# Logs + Settings/Diagnostics implementation report

Date: 2026-12-06
Owner: Logs/Settings page worker
Contract: `docs/redesign/logs-settings-contract.md`

## Delivered files

```text
internal/tui/pages/logs/model.go       page state, snapshot copy, cache limits
internal/tui/pages/logs/cache.go       sanitize/redact, entry bounds, filter/index cache
internal/tui/pages/logs/render.go      log-line formatting and wrapping
internal/tui/pages/logs/view.go        pure bounded view, banner/empty states
internal/tui/pages/logs/update.go      key routing, follow/pause/search/filter
internal/tui/pages/logs/modal.go       Bubbles list source/level pickers, entry modal
internal/tui/pages/logs/logs_test.go
internal/tui/pages/logs/imports_test.go

internal/tui/pages/settings/model.go       page state, applied projection, CategoryOpener
internal/tui/pages/settings/categories.go  category model, field lookup, typed formatting
internal/tui/pages/settings/content.go     per-category detail builders and bounds
internal/tui/pages/settings/view.go        list/detail layout and pure view
internal/tui/pages/settings/update.go      focus, reload/restart confirms, navigation
internal/tui/pages/settings/modal.go       Cancel-default confirm modal
internal/tui/pages/settings/draft.go       future typed-patch revision guard (read-only now)
internal/tui/pages/settings/settings_test.go
internal/tui/pages/settings/imports_test.go

docs/redesign/logs-settings-contract.md
docs/reports/logs-settings-report.md
```

## Implemented behavior

### Logs

- Public constructor: `logs.New(pages.Deps) pages.Page`.
- Root-owned bounded ring is consumed as `viewmodel.LogsView`; the page keeps
  its own hard caps: 2,000 entries, 8 KiB per message, 1 MiB total message
  bytes. Oversized messages are UTF-8-boundary truncated and disclose the
  truncation; all text is sanitized and credential-redacted before styling.
- Actual Bubbles widgets: `viewport` for the stream and entry detail,
  `textinput` for search, `list` for source and level choosers.
- Header: source filter, minimum level, `FOLLOW`/`PAUSED · N NEW`, retained
  count. Banner: RPC/stale status, typed stream support/availability, reason
  code/message, last received time, gaps and dropped metadata.
- Follow only at bottom; manual scroll/PgUp/PgDn/g pause; `End` resumes;
  `Space` toggles; incoming entries and resize preserve the visible entry
  anchor while paused. `G` jumps to the bottom.
- Source filters: all/daemon/core/subscription/health/selector plus any source
  name reported by the daemon. Level filter: DEBUG/INFO/WARN/ERROR.
- Search runs through the real Bubbles textinput and restores the previous
  query on `Esc`. `q`/`c`/`R`/digits typed into the search field do not trigger
  page or root actions.
- Daemon logs remain rendered when the core is stopped; filtering to core shows
  a typed `CORE_STOPPED` explanation instead of disabling the page.
- `Enter` opens the full redacted entry, exposing source truncation vs view-cap
  truncation, original byte count when applicable, sequence, dropped-before and
  a scrollable message. No claim is made that unsent bytes can be restored.
- No journald execution; `journalctl --user -u kurcld.service -f` appears only
  as an empty/error-panel fallback hint.

### Settings / Diagnostics

- Public constructor: `settings.New(pages.Deps) pages.Page`.
- The concrete page implements `pages.CategoryOpener.OpenCategory(name)` with
  exported category constants (`settings.CategoryDiagnostics`, etc.) and
  aliases, so root can jump to Core Diagnostics without a second constructor.
- Bubbles `list` category sidebar and detail `viewport`; split at `>=96`
  terminal columns (page body `>=94` after shell inset), compact list with
  `Enter`/`Esc` otherwise.
- Categories: General, SOCKS5, Core, Selection, Health checks, Subscriptions,
  Logging, Diagnostics, Raw config. Every value comes from typed viewmodel
  fields; the redacted YAML is display-only and never parsed for runtime data.
- Diagnostics show actual adapter/binary/installed version or detection error,
  adapter-declared required version, process state, version-check
  support/availability/reason code, last validation/start errors, imported/
  eligible/loaded/tested/healthy/degraded/failed counts. Capability support and
  runtime availability remain separate axes with separate reasons.
- Health checks show applied scheduling values and real target/expected status/
  timeout/samples/aggregation from config plus real check outcomes, including
  `NOT NEEDED`; absent fields render `Not reported by daemon`, never invented
  defaults.
- SOCKS5 listener state distinguishes configured/listening/verified/stopped/
  error; non-loopback binds warn. UDP capability is not inferred from a bool;
  direct fallback/fail-closed come from declared fields or explicit invariants.
- Read-only policy is explicit. No Apply/Edit/Save control exists. `e` explains
  the read-only mode with the real config path, external-editor workflow and
  existing `kurctctl config reload` / `config show` commands; it never suggests
  nonexistent `kurctctl config edit`.
- `L` and `C` open Cancel-default confirmations and only then emit
  `pages.ReloadConfig{}` / `pages.RestartCore{}`. Applied configuration is not
  mutated before the RPC. `APPLIED` plus a non-empty `restart_required` is
  rendered as `Applied: No — restart required`.
- `Draft`/`ValidateDraft` enforce a mismatched-revision error and the current
  read-only error for any future typed write path.

## Verification (actual results)

```text
$ go test ./internal/tui/pages/logs ./internal/tui/pages/settings -count=1 -v
logs:      15 tests PASS
settings: 17 tests PASS

$ go test -race ./internal/tui/pages/logs ./internal/tui/pages/settings -count=1
ok  .../internal/tui/pages/logs      3.755s
ok  .../internal/tui/pages/settings 19.008s

$ go vet ./internal/tui/pages/logs ./internal/tui/pages/settings
(no output, exit 0)
```

The package tests cover fixture scenarios F06, F07, F10 and F13, required
sizes (60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12, 95→96, 119→120),
all eight theme variants, pure repeated `View`, follow/pause/anchor, bounded
cache with 2,500 entries and oversized malicious CSI/OSC/credential text,
typed-config precedence over YAML, read-only/revision guards, and no mutation
before RPC.

`go test ./internal/tui/pages/...` currently also reports an unrelated failure
in `internal/tui/pages/nodes` (`TestIncompatibleNodeExplainsReason`) from a
different worker's in-progress code; this package set is unaffected.

## Dependency note

`charm.land/bubbles/v2/list` (required for the Settings sidebar and the Logs
filter pickers) imports `github.com/sahilm/fuzzy`, which Bubbles already lists
as a dependency. Go required its `go.mod`/`go.sum` entry, so
`github.com/sahilm/fuzzy v0.1.3 // indirect` was added. No new direct module,
renderer or framework was introduced. The shared `go.mod` also contains other
workers' concurrent Huh/colorprofile/ansi moves; those are not from this
change.

## Known limits / contract gaps

- `viewmodel.LogEntryView` has no structured `fields` map yet. Search therefore
  covers sanitized message, source, level and timestamp. If root adds sanitized
  fields, extend the haystack and entry modal in the same contract change.
- The daemon has no typed config write RPC in this release; Settings is
  intentionally read-only. A future `UpdateConfig` must add a revision-checked
  root action and replace `WriteSupported()==false`.
- No screenshot/golden assets are owned here; fixture/capture workers render
  these pages through the real root model.
