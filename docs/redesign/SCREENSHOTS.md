# Redesign screenshots and visual verification

Status: **toolchain implemented and tested; redesign UI captures not yet
available.** The only images currently in `docs/screenshots/redesign/` are
real PTY captures of a deliberately tiny Bubble Tea v2 **toolchain selftest**
fixture. They are labelled `TEST FIXTURE` and are **not** evidence about the
Kurcl redesign.

See `docs/redesign/capture-contract.md` for the UI owner contract.

## 1. Setup (no root, no display server)

```sh
cd /home/Technik12345/vscodeprojects/kurcl
scripts/tui-capture-setup
```

This creates `/tmp/opencode/tui-capture-venv` and installs the pinned tooling
dependencies:

| Package | Version | Role |
|---|---|---|
| `pyte` | 0.8.2 | VT parser / terminal emulator |
| `Pillow` | 13.0.0 | PNG renderer |
| `wcwidth` | 0.9.6 | display-cell width |
| `fonttools` | 4.59.2 | font coverage/hash provenance |
| `pytest` | 9.2.0 | Python test runner |

These are tooling-only; they are not Go dependencies and are not used by
`kurcld` or `kurctctl`. The environment is outside the repository and requires
no system package installation. Observed wheel SHA-256 values on CPython 3.14
Linux x86_64 (2026-12-06):

```text
pyte-0.8.2-py3-none-any.whl
  85db42a35798a5aafa96ac4d8da78b090b2c933248819157fc0e6f78876a0135
pillow-13.0.0-cp314-cp314-manylinux_2_27_x86_64.manylinux_2_28_x86_64.whl
  e91c2b1cbeae768c98752e67e717e283d68dae45717b41f2d91eaee648e37b7d
wcwidth-0.9.6-cp310-abi3-manylinux2014_x86_64.manylinux_2_17_x86_64.whl
  d71521ccee1bf117a6cc7d1fed8c8d926e908e5b8cda9bc6f84fef386be7233b
fonttools-4.59.2-cp314-cp314-manylinux1_x86_64.manylinux2014_x86_64.manylinux_2_17_x86_64.manylinux_2_5_x86_64.whl
  1647201af10993090120da2e66e9526c4e20e88859f3e34aa05b8c24ded2a564
pytest-9.2.0-py3-none-any.whl
  07acdcf88ec174f907dc01af70bf52d49b014bbab03faeeade31c96b18c2e588
```

The authoritative font file SHA-256 values are recorded per run in the
manifest. Recompute wheel hashes with `sha256sum` before relying on them for a
different host or Python version.

## 2. Run the tooling tests

```sh
/tmp/opencode/tui-capture-venv/bin/python -m pytest tests/visual -q
```

Expected: **44 passed**. The suite covers:

- pyte ANSI/truecolor/256-color/bold/italic/underline/reverse/wide/combining
  cells, resize, alternate screen, cursor bounds and control characters;
- the pyte `CSI > 4 m` underline regression;
- PTY child quit and termios restoration, resize delivery, alternate screen;
- PNG/SVG rendering, real font metrics, deterministic hashes, SVG escaping,
  missing-glyph reporting;
- UUID/proxy URI/URL/token/OSC sanitization and metadata path/env redaction;
- manifest validation/merge;
- an end-to-end capture of a real Bubble Tea v2 process in a real PTY with
  keys, focus, resize, multiple frames, themes, deterministic reproduction and
  sanitization failure with no raw artifacts.

## 3. Capture a screen

The real command after the UI exists:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture capture \
  --out docs/screenshots/redesign \
  --label F01-overview-120x40-dark \
  --width 120 --height 40 --theme dark \
  --fixture-id F01 --screen overview \
  --deterministic --require-text 'TEST FIXTURE' \
  --env-mode minimal \
  -- ./kurctctl tui
```

For a scripted multi-frame session use `--script`:

```json
{
  "schema": "tui-capture/script/v1",
  "version": 1,
  "steps": [
    {"action": "wait_stable", "timeout_ms": 20000},
    {"action": "screenshot", "name": "overview"},
    {"action": "key", "key": "2"},
    {"action": "screenshot", "name": "nodes"},
    {"action": "key", "key": "tab"},
    {"action": "screenshot", "name": "nodes-focus"},
    {"action": "resize", "width": 150, "height": 70},
    {"action": "screenshot", "name": "nodes-wide"},
    {"action": "quit"},
    {"action": "wait_exit", "timeout_ms": 10000}
  ]
}
```

Artifacts: `session.ansi`, per-frame `.ansi`, `.cells.json`, `.txt`, `.png`,
`.svg`, `run.json`, and a merged `manifest.json`. Validate with:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture validate \
  --manifest docs/screenshots/redesign/manifest.json --check-files
```

## 4. Matrix

Plan only:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture matrix \
  --out docs/screenshots/redesign \
  --dry-run --boundary \
  -- ./kurctctl tui
```

Run the representative set:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture matrix \
  --out docs/screenshots/redesign \
  --asset-policy representative \
  -- ./kurctctl tui
```

The plan covers F01–F15, six screens, sizes 60×18, 72×24, 80×24, 100×30,
120×40, 150×70, 40×12, optional 119/120 and 95/96 boundary widths, and themes
dark/light/ansi/none. The representative policy renders PNG/SVG only for:

- F01, F05, F06, F08, F09, F15 × six screens × 72×24, 120×40, 150×70 in dark;
- overview at 120×40 in light, ansi and none.

Every plan cell can still produce cells/text/hash for the machine manifest.
`--asset-policy all` renders everything and is intentionally expensive.

## 5. Toolchain selftest evidence (not redesign evidence)

`docs/screenshots/redesign/toolchain-selftest/` contains real captures of
`tests/visual/fixtures/bubbletea_selftest`, a tiny Bubble Tea v2 program that
exists only to exercise the capture tool. It renders the literal label
`TEST FIXTURE - TOOLCHAIN SELF-TEST - NOT PRODUCT UI`.

Included:

- `overview-80x24-dark.png/.svg/.txt/.cells.json/.ansi`
- `nodes-120x40-dark.png/.svg/.txt/.cells.json/.ansi`
- `nodes-80x24-light.png`, `nodes-80x24-ansi.png`, `nodes-80x24-none.png`
- `manifest.json`

The manifest records the source commit, font hashes, cell dimensions,
validation and deterministic frame hashes. These images prove the toolchain
records a real PTY process and renders actual cells/styles. They do **not**
prove any Kurcl redesign screen.

## 6. Required redesign matrix status

| Fixture | Scenario | Required screens | Status |
|---|---|---|---|
| F01 | Connected, 18 nodes, 2 subscriptions | overview, nodes, subscriptions, settings-diagnostics | pending UI |
| F02 | Initial connection, partial progress | overview | pending UI |
| F03 | Primary failed, fallback passed | overview, nodes | pending UI |
| F04 | Active fails both checks, failover | overview, nodes | pending UI |
| F05 | Four XHTTP nodes, none loadable | overview, nodes, settings-diagnostics | pending UI |
| F06 | Core stopped, daemon alive | overview, logs, settings-diagnostics | pending UI |
| F07 | Core missing/invalid version | overview, settings-diagnostics | pending UI |
| F08 | No subscriptions | overview, subscriptions, add-form | pending UI |
| F09 | Refresh failed, old snapshot valid | overview, subscriptions | pending UI |
| F10 | RPC disconnected then reconnects | overview, logs | pending UI |
| F11 | Long names/errors, Unicode | overview, nodes, logs | pending UI |
| F12 | Manual disconnect | overview | pending UI |
| F13 | Traffic not implemented | overview | pending UI |
| F14 | Node disappears while selected | nodes | pending UI |
| F15 | Add/edit form pending/validation error | add-form | pending UI |

Required sizes: 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12. Boundary
resize checks: 119→120 and 95→96 while editing. Required themes: dark, light,
ANSI-16, no-color/ASCII.

## 7. Limitations and honest status

- **No redesign screenshots yet.** The UI replacement is not implemented in
  this task; the matrix table is pending.
- **No real-daemon redesign capture yet.** A later task must run the actual
  `kurcld` and `kurctctl tui` with isolated private paths and no user secrets.
- The host has no CJK font. `界` is reported as a missing glyph in manifests.
  Use `--font` with coverage or keep fixture text to covered scripts;
  `--require-glyph-coverage` makes this fatal. JetBrains Mono Regular (unpatched)
  is the default; no Nerd Font is required.
- pyte 0.8.2 is the emulator. Alternate-screen switching is implemented by the
  wrapper; xterm modifyOtherKeys `CSI > …` sequences are filtered because pyte
  would misread them as underline. Sixel/Kitty graphics, mouse and terminal
  glyph shaping are out of scope.
- The capture grid clips naturally at terminal bounds. A valid screenshot does
  not replace UI tests that validate the Bubble Tea `View` is unclipped.
- PNG output depends on the host font file. Font family, path and SHA-256 are
  recorded in the manifest; use the same font for byte-identical images.
- `pyte`/`Pillow`/`fonttools` are Python tooling dependencies, not product
  dependencies. No root, display server, browser, `vhs`, `asciinema` or
  `generate_image` is used.
