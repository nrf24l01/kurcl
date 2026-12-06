# Toolchain selftest captures — NOT redesign evidence

These images were produced by `scripts/tui-capture` from a real Bubble Tea v2
process running in a real Linux PTY. The process is
`tests/visual/fixtures/bubbletea_selftest`, a tiny tooling fixture whose every
screen says:

```text
TEST FIXTURE - TOOLCHAIN SELF-TEST - NOT PRODUCT UI
```

Each capture caption also says `NOT REDESIGN EVIDENCE`, and the manifest
records `evidence_class: "toolchain-selftest"`.

They prove that the capture tool records genuine terminal cells, styles,
dimensions, resize, focus backgrounds, color modes and Unicode glyph fallback.
They are **not** screenshots of Kurcl, do not show any redesign screen, and
must not be cited as visual acceptance evidence. The root worker's
`internal/tui/cmd/fixture` is a separate binary and is not used here.

## Contents

| Label | Size | Theme | Purpose |
|---|---|---|---|
| `overview-80x24-dark` | 80×24 | dark | basic truecolor render |
| `nodes-120x40-dark` | 120×40 | dark | wide layout + focus row background |
| `nodes-80x24-light` | 80×24 | light | light truecolor palette |
| `nodes-80x24-ansi` | 80×24 | ansi | ANSI-16 fallback colors |
| `nodes-80x24-none` | 80×24 | none | no-color mode; `TERM=dumb` suppresses color and bold, ASCII `>` marker |
| `unicode-120x40-dark` | 120×40 | dark | renderer Unicode probe: Latin/Greek/Cyrillic, box, blocks, arrows, geometric, math, CJK, emoji, combining |

Each directory contains the raw ANSI transcript, per-frame ANSI slice,
canonical `.cells.json`, plain text, PNG and SVG. `manifest.json` is the
machine index with hashes, cell validation, font provenance, terminal
lifecycle, `evidence_class` and the frozen fixture-contract reference.

The `unicode-120x40-dark` capture uses `--require-unicode` and records
`glyph_sources` proving CJK and emoji came from the pinned Noto fonts rather
than the primary monospace face. It is still tooling evidence, not product UI.

## Reproduce

```sh
scripts/tui-capture-setup
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts
GOCACHE=/tmp/opencode/tui-capture-build/cache \
GOTMPDIR=/tmp/opencode/tui-capture-build/tmp \
GOFLAGS=-mod=readonly \
  go build -trimpath -o /tmp/opencode/tui-capture-build/bubbletea_selftest \
  ./tests/visual/fixtures/bubbletea_selftest

TOOL=/tmp/opencode/tui-capture-venv/bin/python
BIN=/tmp/opencode/tui-capture-build/bubbletea_selftest
OUT=docs/screenshots/redesign/toolchain-selftest

$TOOL scripts/tui-capture capture --out "$OUT" --label nodes-120x40-dark \
  --width 120 --height 40 --theme dark --fixture-id F01 --screen nodes \
  --deterministic --evidence toolchain-selftest \
  --require-text 'TEST FIXTURE' --env-mode minimal -- "$BIN"

$TOOL scripts/tui-capture capture --out "$OUT" --label unicode-120x40-dark \
  --width 120 --height 40 --theme dark --screen unicode \
  --deterministic --evidence toolchain-selftest \
  --require-text 'TEST FIXTURE' --require-unicode \
  --env-mode minimal -- "$BIN"
```

Validate:

```sh
$TOOL scripts/tui-capture validate --manifest "$OUT/manifest.json" --check-files
```

The source commit and exact tool/font versions are recorded in
`manifest.json`. The manifest was generated with unrelated UI-worker changes
present in the working tree, so `source_dirty` may be true.
