# scripts/tui-capture

Real-PTY screenshot tooling for Kurcl's Bubble Tea TUI. It is **tooling only**:
it does not import product packages, does not synthesize screenshots, and is not
used by `kurcld` or `kurctctl` at runtime.

## What it does

1. Opens a real Linux PTY, sets its cell dimensions, and spawns a command with
   the PTY as stdin/stdout/stderr and controlling terminal.
2. Reads raw bytes into an ANSI transcript and feeds them to a pyte terminal
   emulator.
3. Waits for a quiet terminal and repeated equal grids, optionally sends keys,
   resizes the PTY, and takes multiple named frames.
4. Sanitizes the transcript and cell text before writing anything. UUIDs,
   proxy URIs, real subscription URLs, tokens, private keys and unsafe OSC
   sequences abort the capture.
5. Renders the exact cell grid to PNG/SVG with a real monospace font (Pillow),
   validates every row's display-cell width, and writes a machine manifest with
   hashes, styles, font provenance and terminal lifecycle.

No shell is used. No `generate_image`, HTML mockup, browser, VHS or asciinema is
involved.

## Setup

```sh
scripts/tui-capture-setup
```

Creates `/tmp/opencode/tui-capture-venv` with pinned `pyte`, `Pillow`,
`wcwidth`, `fonttools` and `pytest`. No root or display server is required.

## Commands

```sh
TOOL=/tmp/opencode/tui-capture-venv/bin/python
go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture

$TOOL scripts/tui-capture capture --out OUT --label LABEL \
  --width 120 --height 40 --theme dark \
  --fixture-id F01 --screen overview \
  --deterministic --evidence fixture --require-text 'TEST FIXTURE' \
  --env-mode minimal -- /tmp/opencode/kurcl-fixture

$TOOL scripts/tui-capture smoke-fixtures --out /tmp/opencode/kurcl-fixture-smoke \
  --size 80x24 -- /tmp/opencode/kurcl-fixture
$TOOL scripts/tui-capture render --cells frame.cells.json --out frame.png --svg frame.svg
$TOOL scripts/tui-capture validate --cells frame.cells.json
$TOOL scripts/tui-capture validate --manifest OUT/manifest.json --check-files
$TOOL scripts/tui-capture matrix --out OUT --dry-run -- /tmp/opencode/kurcl-fixture
$TOOL scripts/tui-capture revision --repo . --binary /tmp/opencode/kurcl-fixture
$TOOL tests/visual/scripts/build_fixture_revision.py \
  --repo . --binary /tmp/opencode/kurcl-fixture --out /tmp/opencode/build
```

The tool supplies the frozen `KURCL_FIXTURE_*`/`KURCL_THEME`/`TERM` environment
and never passes `--width/--height` to the fixture; the real PTY size wins. Unknown
fixture IDs, screens a fixture does not define, and conflicting overrides are
rejected. `smoke-fixtures` is the readiness check for the root worker's binary.
Use `--script script.json` for keys, resizes, waits and multiple frames. The
only signal-shaped action is `fixture_advance`: it sends `SIGUSR1` to the exact
owned PTY child, only for `--evidence fixture` with fixture ID `F10` or `F14`
and `KURCL_FIXTURE=1` provenance. It accepts no signal/PID/target input. See
`docs/redesign/FIXTURE-CONTRACT.md` and `docs/redesign/capture-contract.md`
§2.3.1.

`revision` and `tests/visual/scripts/build_fixture_revision.py` record HEAD, the
tracked tree hash, the binary SHA-256 and a worktree classification. The build
script refuses dirty/untracked source files but allows user-owned untracked
`TUI_SPEC.md`, reports and the local `fixture` binary.

The build itself never runs in the live worktree. It exports the recorded HEAD
with `git archive` into a private temporary directory under `--tmp-root`
(default `/tmp/opencode`), safely extracts that trusted archive, and builds
there with `GOWORK=off`, `GOENV=off` and an explicit `GOFLAGS=-mod=readonly`
(inherited `-overlay`/`-modfile`/`-mod=mod` is replaced). Approved cache and
toolchain variables are preserved. Ignored/untracked source and `go.work` in
the worktree therefore cannot enter the binary. `revision.json` records
`build_isolation` (`method`, archived head/tree, archive SHA-256, member count,
`source_worktree_used=false`), and `aggregate_final.py --build-record <file>`
cross-checks every run against that record instead of using the current HEAD.

## Tests

```sh
$TOOL -m pytest tests/visual -q
```

117 tests cover terminal emulation, PTY lifecycle/termios restoration, resize,
alternate screen, colors/themes, wide/combining cells, PNG/SVG determinism,
sanitization, manifest validation, the frozen fixture matrix/contract guards,
fixture readiness smoke, restricted `fixture_advance` validation and exact-PID
`SIGUSR1` against a deterministic test child, revision classification and an
end-to-end real Bubble Tea v2 capture.

## Files

```text
scripts/tui-capture                     executable CLI
scripts/tui-capture-setup               isolated venv setup
scripts/tui-capture-fonts               optional pinned Noto CJK/emoji fetch
scripts/tui-capture-requirements.txt    pinned Python tooling deps
scripts/tui_capture/pty_session.py      real PTY driver
scripts/tui_capture/terminal.py         pyte wrapper, cell grid, validation
scripts/tui_capture/render.py           Pillow/SVG renderer, font provenance
scripts/tui_capture/fonts.py            font chain, coverage, pinned pins
scripts/tui_capture/sanitize.py         secret/OSC scanner
scripts/tui_capture/manifest.py         manifest schema, merge, validate
scripts/tui_capture/script.py           capture script schema (restricted fixture_advance)
scripts/tui_capture/fixture_contract.py frozen scenario/screen table (metadata only)
scripts/tui_capture/revision.py         HEAD/tree/binary provenance and worktree classification
scripts/tui_capture/cli.py              CLI, matrix planner/runner, smoke, revision
tests/visual/                           unit, PTY, render, manifest, E2E tests
```

## Known limits

- pyte 0.8.2 is the emulator. The wrapper implements 47/1047/1049 alternate
  screen save/restore and filters xterm `CSI > …` modifyOtherKeys sequences
  that pyte would misread as underline.
- Sixel/Kitty graphics, mouse and terminal-specific glyph shaping are out of
  scope.
- CJK/emoji coverage needs the pinned font cache
  (`scripts/tui-capture-fonts`). Without it those cells are reported missing and
  `--require-unicode` fails. Coverage is cmap-based, so tofu is never counted as
  a glyph. See `docs/redesign/FONTS.md`.
- CJK/emoji glyph coverage depends on the host font. Missing glyphs are
  recorded; use `--font` with coverage or `--require-glyph-coverage`.
- PNG bytes depend on the font file; the manifest records its SHA-256.
- A valid screenshot does not prove the Bubble Tea `View` is unclipped. The
  grid clips naturally at terminal bounds; UI tests must validate `View` too.
