# Toolchain selftest captures — NOT redesign evidence

These images were produced by `scripts/tui-capture` from a real Bubble Tea v2
process running in a real Linux PTY. The process is
`tests/visual/fixtures/bubbletea_selftest`, a tiny fixture whose every screen
says:

```text
TEST FIXTURE - TOOLCHAIN SELF-TEST - NOT PRODUCT UI
```

They prove that the capture tool records genuine terminal cells, styles,
dimensions, resize, focus backgrounds and color modes. They are **not**
screenshots of Kurcl, do not show any redesign screen, and must not be cited as
visual acceptance evidence.

## Contents

| Label | Size | Theme | Purpose |
|---|---|---|---|
| `overview-80x24-dark` | 80×24 | dark | basic truecolor render |
| `nodes-120x40-dark` | 120×40 | dark | wide layout + focus row background |
| `nodes-80x24-light` | 80×24 | light | light truecolor palette |
| `nodes-80x24-ansi` | 80×24 | ansi | ANSI-16 fallback colors |
| `nodes-80x24-none` | 80×24 | none | no-color/ASCII mode (bold + marker only) |

Each directory contains the raw ANSI transcript, per-frame ANSI slice,
canonical `.cells.json`, plain text, PNG and SVG. `manifest.json` is the
machine index with hashes, cell validation, font provenance and terminal
lifecycle.

## Reproduce

```sh
scripts/tui-capture-setup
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
  --deterministic --require-text 'TEST FIXTURE' --env-mode minimal -- "$BIN"
```

Validate:

```sh
$TOOL scripts/tui-capture validate --manifest "$OUT/manifest.json" --check-files
```

The source commit and exact tool/font versions are recorded in
`manifest.json`. The manifest was generated from tooling commit
`0eff23b4b0bbcca0ae9744b391dcb3eb040599ea` with unrelated UI-worker changes
still present in the working tree, hence `source_dirty: true`.
