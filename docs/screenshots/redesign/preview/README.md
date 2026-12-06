# DEVELOPMENT FIXTURE preview — real PTY captures of the new root UI

**Status: development preview, not final visual acceptance.** These are real
terminal captures of the actual redesigned Kurcl TUI root running against the
deterministic fixture client. They are labelled `DEVELOPMENT FIXTURE` here and
`TEST FIXTURE` on screen, and all data is fake.

They exist so the architecture owner can inspect the real layout, colors,
focus treatment and content density before the final 341-cell matrix. Do not
cite them as finished acceptance screenshots.

## Provenance

See `PROVENANCE.json` for the exact HEAD commit, the worktree dirty file list,
the fixture binary SHA-256, the pinned font SHA-256 values and every capture
hash. The renders correspond to fixture binary
`eec0d71d761a…` built with
`go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture`.

Runtime: real Linux PTY, `TERM=xterm-256color` (dark/light), `xterm` (ansi),
`dumb` (none), minimal environment, fixed clock `2026-01-01T00:00:00Z`, seed 0,
`TEST FIXTURE` banner required visible.

## Frames

| Capture | Fixture / screen | Size | Shows |
|---|---|---|---|
| `F01-overview-120x40-dark` | connected · overview | 120×40 | wide dashboard: connection hero, pool, checks/traffic, activity, footer |
| `F01-overview-100x30-dark` | connected · overview | 100×30 | standard dashboard layout |
| `F01-nodes-120x40-dark` | connected · nodes | 120×40 | two-pane node table + detail, active vs focus marker |
| `F01-nodes-60x18-dark` | connected · nodes | 60×18 | compact node table, abbreviated tabs |
| `F01-subscriptions-100x30-dark` | connected · subscriptions | 100×30 | sources table + redacted source detail |
| `F06-logs-120x40-dark` | core stopped · logs | 120×40 | daemon logs available while proxy stopped |
| `F07-settings-diagnostics-120x40-dark` | core missing · settings/diagnostics | 120×40 | typed diagnostics: binary not found, version check blocked |
| `F15-add-form-120x40-dark` | form validation · add form | 120×40 | add-subscription modal over subscriptions, masked URL, typed draft |

Each directory contains `01-*.png`, `01-*.svg`, `01-*.cells.json`, `01-*.txt`
and `01-*.ansi`, plus a merged `manifest.json`.

## Reproduce

```sh
scripts/tui-capture-setup
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts
go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture

TOOL=/tmp/opencode/tui-capture-venv/bin/python
$TOOL scripts/tui-capture capture \
  --out docs/screenshots/redesign/preview \
  --label F01-overview-120x40-dark \
  --width 120 --height 40 --theme dark \
  --fixture-id F01 --screen overview \
  --deterministic --evidence fixture \
  --require-text 'TEST FIXTURE' --env-mode minimal \
  --formats png,svg,cells,text,ansi \
  -- /tmp/opencode/kurcl-fixture
```

`F15-add-form` and `F07-settings-diagnostics` use the scripts in
`tests/visual/scripts/`. Validate with:

```sh
$TOOL scripts/tui-capture validate \
  --manifest docs/screenshots/redesign/preview/manifest.json --check-files
```

## Observed during this preview

- Build: `go build ./internal/tui/cmd/fixture` initially failed on an
  in-flight root edit (`app.go: m.modalOrigins undefined`); it built after the
  root worker finished that edit. No product file was edited here.
- Fixture smoke: 31/31 frozen scenario/screen pairs passed a real-PTY readiness
  capture at 80×24.
- Every frame: exit 0, alt-screen enter/exit, termios restored, no missing
  glyphs, real ANSI colors (5–9 distinct foreground colors), and
  `TEST FIXTURE` visible.
- Subscription origins are truncated by the panel width and stay inside the
  `.example` allowlist; no credentials, UUIDs or full URLs appear.
- F15 focus stays on the Display-name field for the contract input
  `key:a;type:not-a-url`, so the typed invalid URL lands in that field; the
  form, masked URL and draft retention are visible.

## Not included

- The full 341-cell matrix across F01–F15 × frozen screens × 11 sizes.
- Light, ANSI-16 and no-color variants of these frames.
- Any real-daemon capture.
