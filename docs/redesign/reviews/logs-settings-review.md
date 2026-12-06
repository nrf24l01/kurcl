# Logs + Settings/Diagnostics review

**Reviewed:** `aa7090f` (implementation), `6419d8e` (lifecycle/redaction
remediation), and `94810fd` (`fix(tui): diagnostics hierarchy, full report
action and redaction parity`). HEAD `b9375f2` is a docs-only commit; the page
files are byte-identical to `94810fd`. Scope is only
`internal/tui/pages/logs/`, `internal/tui/pages/settings/`,
`docs/redesign/logs-settings-contract.md` and
`docs/reports/logs-settings-report.md`. Root I1/I2 were checked by code
inspection only. No product file was edited by this review.

**Verdict: page-owned closure is reached.** Every prior P1/P2/P3 finding is
closed and re-verified at `94810fd`, including P2-R1. The requested settings
visual refinement (Runtime-first hierarchy, concise labels, narrow stacking,
Enter → full scrollable report) is implemented and exercised through the real
`Update` path at all seven required sizes. One concrete, non-blocking
documentation/predicate asymmetry remains (N1). **Visual PNG final acceptance is
NOT claimed:** no new captures have been rendered or read; this review is
code/behaviour level only.

## Verification run (actual)

```sh
$ go test ./internal/tui/pages/logs ./internal/tui/pages/settings -count=1
ok  .../internal/tui/pages/logs
ok  .../internal/tui/pages/settings

$ go test ./internal/tui/pages/settings -count=1 -v   # 30 PASS
$ go test ./internal/tui/pages/logs     -count=1 -v   # 28 PASS

$ go test -race ./internal/tui/pages/logs ./internal/tui/pages/settings -count=1
ok  .../internal/tui/pages/logs       6.278s
ok  .../internal/tui/pages/settings  17.432s

$ go vet ./internal/tui/pages/logs ./internal/tui/pages/settings
(no output, exit 0)
```

Test counts match the refreshed report (logs 28, settings 30). Targeted closure
probes below were run through Go `-overlay` against the current tree, so no
probe file entered the repository. The existing package suite and its required
size/theme matrix are unchanged and green.

## Prior findings — explicit disposition

| ID | Prior finding | Status at `94810fd` |
|---|---|---|
| P1-1 | Logs panic on ring shrink/clear | **Closed** — anchor is captured before `absorb`; every cached index is bounds-checked (`logs/model.go:223-259`, `logs/cache.go:291-322`). Re-probed clear, 120→5 shrink, oldest-20 index-shift eviction and visible-entry eviction: exact bounds, no panic, nearest-survivor fallback. |
| P1-2 | Stale/RPC banner invisible after sizing | **Closed** — `SetSnapshot` relayouts and re-applies scroll (`logs/model.go:246-259`). Stale+RPC, availability-only ERROR and recovery all show/clear the banner with no blank row. |
| P1-3 | Hostile source bypassed sanitization | **Closed** — `normalizeSource` uses `cleanLine`; rows, header, filter options and detail use the cleaned value (`logs/cache.go:156-166`, `logs/update.go:259-266`). OSC/token source stays out of view/options/detail. |
| P1-4 | JSON/URL credentials unredacted | **Closed** — quoted JSON keys, values, Bearer, URL userinfo (`logs/cache.go:465-500`). Re-probed JSON, `Authorization: Bearer`, `https://user:pass@`. |
| P2-5 | Height-only resize broke follow/anchor | **Closed** — anchor always captured; width-only rebuild; follow bottom/paused anchor preserved (`logs/view.go:18-35`, `logs/cache.go:254-272`). Re-probed 50→30 follow and 30→50 paused. |
| P2-6 | General omitted typed auto-connect | **Closed** — one `Auto connect (configured)` row from typed fields (`settings/content.go:260-271`). |
| P2-7 | Diagnostics omitted rejected count | **Closed** — `Rejected / incompatible` from `PoolView.Incompatible` (`settings/content.go:606`). |
| P2-8 | Diagnostics claimed APPLIED with restart required | **Closed** — shared `applyState` renders `NOT APPLIED — restart required` in General and Diagnostics (`settings/content.go:87-100`, `:592-620`). |
| P2-9 | Offline Raw footer advertised L/C | **Closed** — offline wording retained for Raw; `Hints()` omits both (`settings/view.go:111-119`, `settings/update.go:211-226`). |
| P2-10 | Wildcard bind not warned | **Closed** — `:1080`, `0.0.0.0`, `[::]` warn; loopback safe (`settings/content.go:850-863`). |
| P2-11 | Confirm restored wrong focus / ignored Shift+Tab | **Closed** — origin focus captured/returned; Shift+Tab reverses (`settings/update.go:179-187`, `settings/modal.go:71`, `:164-171`). Probed Primary/Detail/Actions. |
| P2-12 | Structured `Fields` dropped | **Closed** — fields sanitized/redacted, bounded, searched, rendered (`logs/cache.go:101-137`, `:197-216`, `logs/modal.go:290-297`). |
| P3 | Esc swallowed, Live-from-now, stale last-received, Shift+Tab | **Closed** — `clearLayer` explains/clears (`logs/update.go:109-135`); `Live logs from now` in offline/no-history (`logs/view.go:183-233`); `lastReceivedAt` uses real times and clears (`logs/model.go:262-280`). |

## P2-R1 — closed

`secretKey`/`secretAssign` now extend the freeform grammar to at least the
credential names recognised by structured `sensitiveKey`, plus generic
dotted/underscored/dashed suffixes. `secretAssign` keeps a leading `\b` and
`sensitiveKey` keeps whole-value masking (`logs/cache.go:474-500`). Actual
re-probe:

- Masked: `db_key`, `signing_key`, `encryption_key`, `DB_KEY`, `Signing_Key`,
  `api.token`, `my.app.token`, `db.access-key`, multi-value
  `token=…;password=…`, quoted JSON pairs, `Authorization: Bearer …`,
  `Authorization: …`, URL userinfo, `refresh_token`/`access-token`.
- Not over-redacted: `monkey=…`, `supersecret=…`, `keynote=…`, `hockey=…`,
  `turkey=…`, `security_key_note=…`, `the tokenizer ran`, `secretary arrived`.
- End to end: no masked value reaches stored entries, structured field values,
  the viewport or the entry-detail modal; non-sensitive `monkey=visible` still
  renders.

This closes the P2-R1 regression from the previous re-review.

## Settings visual refinement — verified behaviour

- **Hierarchy:** Core and Diagnostics begin with `Runtime` → `Adapter` →
  version/process → `Gate reason` → `Last validation` → `Last start error` →
  pool/capabilities/last reload. No config-editing/read-only paragraph precedes
  those facts. General and Raw keep one concise read-only hint at the bottom
  only (`settings/content.go:183-257`).
- **Labels:** `Gate reason` and `Last validation` are the rendered labels at
  60×18, 72×24, 80×24, 95×24, 96×24, 100×30, 119×30, 120×40, 150×70 and
  40×12. No `Gate reaso…`/`Last validation er…` fragment is produced. Below 48
  content cells `detailBuilder.field` stacks the full label above a wrapped
  value (`settings/content.go:45-68`); the 40×12 probe confirms exact stacked
  label lines.
- **Enter → report:** `Enter` on a category opens it; `Enter` on the detail
  pane emits `pages.OpenModal` with a page-owned `reportModal` (Bubbles
  `viewport`) built from the same full redacted category
  (`settings/update.go:64-87, 169-178`, `settings/report.go`). The compact table
  marks shortened reasons with `…` and says Enter opens the full report
  (`settings/content.go:620-633`). A unique long suffix embedded in both the
  validation error and a capability reason was reachable in the modal content
  and in scrolled frames at all seven required sizes; report output is exact
  width/height at each size and scrolls when content exceeds the viewport.
- **Safety:** `Esc` closes the report; `ReturnFocus` is `FocusDetail`; opening
  the report never mutates `ConfigView`. Confirm dialogs remain
  Cancel-default, `Esc` cancels, `Enter` with Cancel focused does not confirm,
  origin focus (`Primary`/`Detail`/`Actions`) is restored, and no config
  mutation occurs before an RPC.

## N1 — concrete, non-blocking: structured predicate is narrower than the new freeform grammar

`internal/tui/pages/logs/cache.go:479-493` vs `:474-475`

Freeform text now redacts dotted and dashed generic keys; the structured
predicate still only recognises exact names plus `_token`/`_secret`/
`_password`/`_key`/`-token`/`-secret` suffixes. Actual probe:

```text
key="db_key"       freeform="db_key=[redacted]"       structuredMasked=true
key="db.key"       freeform="db.key=[redacted]"       structuredMasked=false
key="my.app.token" freeform="my.app.token=[redacted]" structuredMasked=false
key="signing-key"  freeform="signing-key=[redacted]"  structuredMasked=false
key="DB_KEY"       freeform="DB_KEY=[redacted]"       structuredMasked=true
```

Consequently the report’s phrase “freeform grammar now matches the structured
`sensitiveKey` predicate” is imprecise: freeform is a **superset**. This is not
a P2-R1 regression (freeform covers everything the predicate masks), and the
daemon still redacts before projection, so it is not a release blocker. Options
for a later pass: extend `sensitiveKey` with dot separators and `-key`/
`-password` suffixes, or narrow that report sentence to “freeform is at least
as strict as the structured predicate”.

## Root I1/I2 — implemented, no missing bridge bug

Code inspection of the current root confirms both paths; no page change is
needed:

- I1: `closeTopModal` pops with the origin page, restores focus, and calls
  `dispatchModalResult`; an unhandled modal result (the Logs private
  `setSourceMsg`/`setLevelMsg`) is delivered once to the origin page and the
  returned page is stored (`internal/tui/app.go:749-781`).
- I2: `handleReloadConfigResult` builds
  `pages.MutationResult{Kind:"config.reload", Message, Err}` and sends it to
  the pages before refetching the config (`internal/tui/app.go:1033-1057`);
  `settings.Update` already consumes `config`/`config.reload`/`config.apply`.

The contract §5.1 now labels both as implemented by root, matching the code.

## Documentation accuracy

`docs/reports/logs-settings-report.md` and
`docs/redesign/logs-settings-contract.md` now record fields support, the
Runtime-first hierarchy, labels/report, P2-R1 and tests 28/30; those claims
match the tree. The only wording issue is N1 (“matches” vs superset).
`viewmodel.LogEntryView.Fields` is no longer listed as an unsupported gap.

## Remaining blockers / acceptance

1. No page-owned functional blocker remains.
2. N1 is a documentation/predicate-symmetry note, not a P2-R1 reopen.
3. Root I1/I2 are implemented; no missing bridge.
4. **Visual PNG final acceptance is not claimed** until new fixture captures
   are rendered through the real root model and reviewed; none were produced or
   read for this closure.
