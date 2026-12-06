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
logs:      29 tests PASS
settings: 34 tests PASS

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
before RPC. The review remediation below adds ring shrink/clear, banner
relayout after resize, source/JSON/URL redaction, height-only resize, structured
fields, last-received clearing, Live-from-now, wildcard binds, ReturnFocus,
Shift+Tab and offline Raw footer regressions.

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

- `viewmodel.LogEntryView.Fields` is supported: sanitized/redacted fields are
  included in search and rendered in the entry modal, and sensitive field keys
  mask their value.
- The daemon has no typed config write RPC in this release; Settings is
  intentionally read-only. A future `UpdateConfig` must add a revision-checked
  root action and replace `WriteSupported()==false`.
- No screenshot/golden assets are owned here; fixture/capture workers render
  these pages through the real root model.

## Review remediation (review at `docs/redesign/reviews/logs-settings-review.md`)

All page-owned findings from the review are fixed in this package set. Root
integration items I1/I2 remain root-owned and are specified in
`docs/redesign/logs-settings-contract.md` §5.1.

| ID | Fix |
|---|---|
| P1-1 | `SetSnapshot` captures the visible-entry anchor before `absorb`; `captureAnchor` bounds-checks every cached index against current slices. Ring shrink, clear and daemon-restart generations are covered by tests and never panic. |
| P1-2 | `SetSnapshot` recomputes header/banner/search rects via `layout()` and re-applies scroll when banner visibility changes. Stale/RPC/stream-availability transitions are visible after a prior `Resize`; a cleared banner restores body height with no blank row. |
| P1-3 | Source text is sanitized and redacted at ingest (`normalizeSource`) and the cleaned value is used by rows, header, source options, filter labels and the entry modal. Tests cover CSI/OSC + token in a source. |
| P1-4 | `redactSecrets` handles JSON quoted keys, quoted values, Bearer tokens, bare `key=value` and URL userinfo (`scheme://user:pass@`). Structured fields whose key is sensitive are masked wholesale. Regression tests cover JSON and URL credentials. |
| P2-5 | `Resize` always captures the anchor before `layout`; height-only changes restore the paused anchor and `GotoBottom` in follow mode. Only width changes rebuild the line cache. Tests cover 50→30 follow and 30→50 paused. |
| P2-6 | General renders `Auto connect (configured)` from the typed `general`/`daemon` config field alongside the runtime desired connectivity, plus remaining general fields. |
| P2-7 | Diagnostics renders `Rejected / incompatible` from `PoolView.Incompatible`. |
| P2-8 | General and Diagnostics share `applyState`; `APPLIED` plus `restart_required` renders `NOT APPLIED — restart required` and never prefixes APPLIED. |
| P2-9 | Raw-config footer keeps the RPC-offline wording and never re-advertises `L`/`C` while offline; Hints and footer agree. |
| P2-10 | `:1080`, `0.0.0.0:port` and `[::]:port` warn as non-loopback; `localhost` and loopback IPs stay safe. |
| P2-11 | Confirm modals capture the originating `keymap.Focus` (primary/detail/actions) and return it; tests cover all three. |
| P2-12 | Structured `LogEntryView.Fields` are sanitized/redacted, included in the search haystack and rendered in the entry modal; sensitive field keys mask their values. |
| P3 | Shift+Tab reverses confirm focus; normal-mode Esc in Logs clears search then filters and otherwise explains, never silently swallowing; `Live logs from now` appears in offline/no-history; `lastReceived` derives from real `LastAt`/entry time and clears on an empty snapshot. |

### Root integration asks (not edited by this worker)

- **I1 (implemented by root):** root’s `closeTopModal` dispatches an
  unhandled `Modal.Result()` to the originating page and stores the returned
  page. The Logs modal results are private `logs.setSourceMsg{source string}`
  and `logs.setLevelMsg{level viewmodel.LogLevel}`;
  `TestFilterModalResultAppliedByPage` exercises the page side.
- **I2 (implemented by root):** root’s `reloadMutationResult` sends the Settings
  page `pages.MutationResult{Kind: "config.reload", Message: ..., Err: ...}`.
  `settings.Update` consumes `config`, `config.reload` and `config.apply` kinds.
- No `pages.PageMessage` type or shared `pages` edit was required; both use the
  existing frozen types.

### Verification after remediation

```text
go test ./internal/tui/pages/logs ./internal/tui/pages/settings -count=1
ok  logs      29 tests PASS
ok  settings  34 tests PASS

go test -race ./internal/tui/pages/logs ./internal/tui/pages/settings -count=1
ok  logs      6.469s
ok  settings 17.943s

go vet ./internal/tui/pages/logs ./internal/tui/pages/settings
exit 0
```

The previously overstated claims are corrected: the redactor now covers source,
JSON and URL userinfo; resize behavior is tested height-only; Diagnostics shows
the rejected count and truthful apply state; and the filter chooser result is
explicitly documented as requiring root forwarding, with a page-level test that
applies the modal result.

## Visual refinement (preview F07 diagnostics 120x40) and P2-R1

Own files only: `internal/tui/pages/settings/*`, `internal/tui/pages/logs/*`,
the two docs. No backend, fixture, node or root changes.

- **Hierarchy:** Core/Diagnostics lead with `Runtime` (adapter, executable,
  installed version or detection error, required version, process, version
  check + `Gate reason`, `Last validation`, `Last start error`) and then pool,
  capabilities and last reload. The read-only architecture paragraph is a
  single concise line at the bottom of General and Raw config only; it no
  longer occupies the top of Diagnostics.
- **Labels:** `Version check reas…`/`Last validation er…` are replaced by
  `Gate reason`/`Last validation`; below 48 content cells `DetailField` is
  replaced by stacked label-above-value blocks so no label is clipped.
- **No only-copy truncation:** the compact capability table marks shortened
  reasons with `…` and states that Enter opens the full report. `Enter` on a
  category opens it; `Enter` on the detail pane opens a page-owned
  `pages.OpenModal` report with a Bubbles `viewport` containing the complete
  redacted category (all capability reasons and long errors). Tests drive the
  real `Update` path and assert a unique long reason suffix is reachable after
  scrolling, not merely present in a raw build helper.
- **P2-R1 redaction parity:** freeform and structured redaction now share one
  credential vocabulary (`sensitiveWords` in `logs/cache.go`). `sensitiveKey`
  normalizes `.`/`-`/space to `_` before exact/suffix matching, so `db.key`,
  `my.app.token` and `signing-key` are masked exactly like `db_key`,
  `my_app_token` and `signing_key`, including case variants.
- **N1 defense-in-depth:** the structured predicate covers dotted, dashed and
  mixed-case keys, while remaining whole-name/suffix based: `monkey`,
  `supersecret`, `keynote` and `security_key_note` are not over-masked.
  Structured-field tests assert the raw value is absent from stored entries,
  search results and the entry detail, and that non-secret fields still render
  (`visible-abc`). Freeform tests cover case variants, quoted JSON and
  multi-value lines.

Counts after this refinement: logs 29 tests, settings 34 tests (race+vet clean).

## Diagnostics PNG refinement (preview-v2 F07 120x40)

Small own-settings visual fix; no backend/proto/data changes.

- **Gate reason once:** the version gate is rendered exactly once in Runtime as
  `Gate reason`, styled by typed severity (`BINARY_NOT_FOUND`,
  `BINARY_NOT_EXECUTABLE`, `VERSION_DETECTION_FAILED`, `VERSION_MISMATCH`,
  validation/start failures → danger; `VERSION_UNVERIFIED`/unknown/diagnostics
  unavailable → warning; supported+ready+none → success). It is no longer
  duplicated as a capability row. `Installed version` shows `Unknown` when
  detection failed; the detection message itself prints once. When the gate
  reason and detection error differ, both print once each (no information loss).
- **No clipped labels:** `Healthy / degraded / failed` became the complete
  compact `Health counts` with value labels (`healthy 7 · degraded 2 ·
  failed 1`); `Rejected / incompatible` remains complete. `detailBuilder.field`
  now stacks any label longer than its column above the value instead of
  truncating the label only.
- Tests: exact occurrence count of the reason code and detection message in
  Runtime/whole report (== 1), severity style assertions, distinct-message
  retention, and complete-label assertions at 120×40, 100×30 and 60×18. The
  full report on Enter and the typed source reason remain unchanged.
