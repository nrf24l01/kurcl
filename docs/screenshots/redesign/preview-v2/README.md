# DEVELOPMENT FIXTURE preview v2 — real PTY captures of the new root UI

**Status: development preview, not final visual acceptance.** Real terminal
captures of the actual redesigned root against the deterministic fixture client,
taken to verify the manager's nine-PNG defect list and the subscriptions /
settings / forms fixes. All data is fake and every frame shows `TEST FIXTURE`.

Not the full 341-cell matrix. Older `../preview/` provenance is preserved and
untouched.

## Provenance

`PROVENANCE.json` records the build-time HEAD, the files that were dirty at
build time, the fixture binary SHA-256, pinned font hashes, the capture input
overrides and every frame hash.

- Build-time HEAD: `4ec4c39`, with `internal/tui/forms/modal.go` and
  `internal/tui/forms/forms_test.go` uncommitted in the worktree.
- Those exact files were committed during the run as
  `09e9a40 fix(tui): host-independent form navigation and scheme-less credential redaction`.
  The binary already contained them.
- `09e9a40` also changed `internal/tui/pages/subscriptions/page.go` (redaction
  regex only, no layout effect); that one-line delta is not in the binary.
- Fixture binary: `/tmp/opencode/kurcl-fixture-v2`,
  sha256 `ece25ec0808f…`, built once, first attempt, no product edits.
- Fixture readiness smoke: 31/31 frozen scenario/screen pairs passed at 80×24.
- Fonts: JetBrains Mono Regular 15 px primary plus pinned Noto Sans CJK SC and
  Noto Color Emoji; `tui-capture doctor --require-unicode` → `pass`, no missing
  categories. No frame has missing glyphs.

## Frames

| Capture | Fixture / screen | Size | Purpose |
|---|---|---|---|
| `F01-overview-120x40-dark` | connected · overview | 120×40 | wide dashboard |
| `F01-overview-100x30-dark` | connected · overview | 100×30 | claimed border/endpoint/uptime fix |
| `F01-overview-150x70-dark` | connected · overview | 150×70 | tall dashboard, breathing room |
| `F01-nodes-120x40-dark` | connected · nodes | 120×40 | two-pane table + detail |
| `F01-nodes-80x24-dark` | connected · nodes | 80×24 | compact table |
| `F01-nodes-60x18-dark` | connected · nodes | 60×18 | essentials-only table |
| `F01-subscriptions-100x30-dark` | connected · subscriptions | 100×30 | full metadata labels, wrapped origin |
| `F06-logs-120x40-dark` | core stopped · logs | 120×40 | daemon logs with proxy stopped |
| `F07-settings-diagnostics-120x40-dark` | core missing · settings/diagnostics | 120×40 | Runtime-first diagnostics |
| `F15-add-form-120x40-dark` | form validation · add form | 120×40 + 72×20 | real URL field validation, masked input |

Each directory contains `NN-*.png`, `.svg`, `.cells.json`, `.txt`, `.ansi`;
`manifest.json` indexes all runs and frames.

## Input overrides (recorded, not faked)

- `F15`: `tests/visual/scripts/F15-add-form-url-error.json`, equivalent to
  `key:a; key:enter; type:not-a-url; key:enter`. The first Enter moves focus
  from Display name to Source URL, the typed value goes into the URL field, and
  the second Enter triggers validation. Both screenshots require the real field
  error text `enter a single-line http(s) URL with a host`; the capture fails if
  it is absent.
- `F07`: `tests/visual/scripts/settings-diagnostics.json`, seven Down keys to
  open Diagnostics in the real UI.

## Verified pass

- `TEST FIXTURE` visible in every frame.
- `SOCKS5 127.0.0.1:1080`, `up 18m 42s`, `mihomo 1.19.34` visible on Overview.
- Nodes at 60×18: NAME / STATE / PING only, no PROTOCOL, AGE or SOURCE columns.
- Subscriptions at 100×30: full labels `Unique nodes`, `Shared nodes`,
  `Exclusive`, `Last attempt`, `Last success`, `Next refresh`, `Next at`; the
  origin wraps as `Source` / `https://provider.example` instead of clipping
  mid-host.
- Diagnostics: `Runtime` is the first section; the old top read-only config
  paragraph is gone.
- Form at 72×20: modal fits, masked URL, real field error visible.
- Exit 0, alt-screen enter/exit, termios restored, no missing glyphs on all
  10 runs / 11 frames.

## Defects still visible (root/pages owner)

1. **Activity panel bottom border missing on Overview at 100×30 and 150×70.**
   The panel opens with `╭` but never closes with `╰`; only 120×40 closes it.
   At 150×70 the unclosed panel appears to stretch into the empty space, so
   "empty Activity not stretched" is not satisfied there.
2. **Diagnostics duplicates the `Gate reason` row** at 120×40: the same
   `BINARY_NOT_FOUND: core executable not found` line is printed twice.
3. **Overview 100×30 pool counts run together**: `1 failed·1 incompat·1 disabled`
   lacks spaces around the middle dot (the 120×40 layout is fine).
4. Minor: `Healthy / degraded / faile` label is clipped at 120×40 in the
   Diagnostics pool block.

## Reproduce

```sh
scripts/tui-capture-setup
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts
go build -o /tmp/opencode/kurcl-fixture-v2 ./internal/tui/cmd/fixture

TOOL=/tmp/opencode/tui-capture-venv/bin/python
$TOOL scripts/tui-capture capture \
  --out docs/screenshots/redesign/preview-v2 \
  --label F01-overview-100x30-dark \
  --width 100 --height 30 --theme dark \
  --fixture-id F01 --screen overview \
  --deterministic --evidence fixture \
  --require-text 'TEST FIXTURE' --env-mode minimal \
  --formats png,svg,cells,text,ansi \
  -- /tmp/opencode/kurcl-fixture-v2
```

Validate: `$TOOL scripts/tui-capture validate --manifest
docs/screenshots/redesign/preview-v2/manifest.json --check-files`.
