# Fonts and Unicode coverage for capture rendering

Status: **implemented and verified on this host.** This covers only the
screenshot renderer. The UI itself must still avoid depending on a patched font
and must label status with text, not color or glyphs alone.

Related: `docs/redesign/capture-contract.md` §5,
`docs/redesign/SCREENSHOTS.md`, `docs/redesign/FIXTURE-CONTRACT.md` (F11).

## 1. Why this exists

F11 requires long names, errors and Unicode (including CJK/emoji) to render
without overflow and with intact graphemes. The host has no CJK monospace font:
JetBrains Mono and DejaVu have no CJK glyphs, so `界` was previously reported as
a missing glyph and could not be visually accepted.

The renderer therefore has two layers:

1. an unpatched monospace **primary** face (JetBrains Mono Regular, 15 px);
2. a **per-cell fallback chain** to any font whose cmap actually covers the
   character.

No patched Nerd Font is required or used.

## 2. Coverage is decided by the font cmap, not by pixels

For each character the renderer asks, in order, whether a face's cmap contains
the codepoint and whether the glyph name is not `.notdef`. A tofu box paints
pixels, so "did it draw something" is never used as proof of coverage.

A character no face covers is:

- reported in `render.missing_glyphs` and `font.missing_glyphs`;
- left blank (background only), never drawn as a tofu box;
- a hard failure when `--require-unicode` or `--require-glyph-coverage` is set.

## 3. Optional pinned fonts

`scripts/tui-capture-fonts` downloads two official Noto fonts into a private
cache. They are **data files**, not executables, and are never installed
system-wide or into the system font path.

| File | Upstream | Revision | License | SHA-256 |
|---|---|---|---|---|
| `NotoSansCJKsc-Regular.otf` | `github.com/googlefonts/noto-cjk` | `Sans2.004` | SIL OFL 1.1 | `2c76254f6fc379fddfce0a7e84fb5385bb135d3e399294f6eeb6680d0365b74b` |
| `NotoColorEmoji.ttf` | `github.com/googlefonts/noto-emoji` | `v2026-09-24-unicode18_0` | SIL OFL 1.1 | `15671215ab769fdc7162a045d56fd7d7e477c51b04e6b3c761d914d8fdd6cc44` |

License texts are fetched alongside and pinned by SHA-256:

| File | SHA-256 |
|---|---|
| `licenses/noto-cjk-LICENSE` | `6a73f9541c2de74158c0e7cf6b0a58ef774f5a780bf191f2d7ec9cc53efe2bf2` |
| `licenses/noto-emoji-LICENSE` | `500bb1ccf43df7bbb522112f9133a52b16e1c35e809632f5d8609b179152de5b` |

Download URLs (pinned by tag/revision, served by jsDelivr or raw GitHub):

```text
https://cdn.jsdelivr.net/gh/googlefonts/noto-cjk@Sans2.004/Sans/OTF/SimplifiedChinese/NotoSansCJKsc-Regular.otf
https://raw.githubusercontent.com/googlefonts/noto-emoji/v2026-09-24-unicode18_0/2D/fonts/NotoColorEmoji.ttf
```

Commands:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts --check
```

Default cache: `/tmp/opencode/tui-capture-fonts` (override with
`TUI_CAPTURE_FONT_DIR` or `--cache`). The cache contains `metadata.json` with
the upstream URL, revision, license, expected/actual SHA-256, byte size,
`data_only: true` and `installed_system_wide: false`.

A pinned font is only used when its SHA-256 matches the pin; a mismatch is
ignored and recorded.

## 4. Fallback order

1. pinned Noto Sans CJK SC (CJK/`fullwidth`);
2. pinned Noto Color Emoji (emoji/flags);
3. the primary monospace face;
4. curated system fonts (`Noto Sans`, `NanumGothic`, `Noto Sans Symbols`, …);
5. `fc-match` for `sans:lang=zh-cn`, `sans:lang=ja`, `emoji`;
6. any other system font whose cmap covers CJK or emoji (last resort on a
   minimal install).

Each face in the chain is recorded in the manifest with its path, family,
SHA-256, license, revision and whether it is pinned.

## 5. Rendering rules

- Every glyph is rasterised into a tile exactly the size of its cell box
  (`cell_width × cell_height`, doubled for width-2 cells) and pasted at the
  cell origin. Painted pixels therefore cannot leave the recorded bounds.
- Wide characters use the pyte-recorded width (2 cells) and the following
  continuation cell is skipped, so a wide glyph never overflows its two cells.
- Combining marks are merged by pyte into one base cell; the renderer draws the
  single combined grapheme in that one cell.
- Color emoji come from the font's bitmap strike, are cropped, downscaled into
  the cell box and alpha-composited. Regional-indicator flags may appear as two
  separate width-2 cells because pyte reports each indicator that way; this is
  recorded as a limitation, not hidden.
- SVG output uses the chosen fallback family per text element.

## 6. Doctor and gating

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture doctor --require-unicode
```

Reports primary font, fallback chain, per-category coverage, missing
characters, pinned-font verification and limitations. Exits non-zero if a
required category is missing.

Categories checked: `ascii`, `box-drawing`, `block-elements`, `arrows`,
`geometric`, `cjk`, `emoji`, `combining` (plus `latin-ext`, `greek`,
`cyrillic`, `fullwidth`, `flags`, `math` for reporting).

A capture with `--require-unicode` fails if any required category or any glyph
actually present in the captured text is uncovered. It writes only
`FAILED.json`; it never publishes a screenshot that would imply F11 Unicode is
complete.

## 7. Observed status on this host

`doctor --require-unicode` → `status: pass`, all 14 categories fully covered,
fallback chain:
`Noto Sans CJK SC (pinned)`, `Noto Color Emoji (pinned)`, `JetBrains Mono`,
`Noto Color Emoji`, `DejaVu Sans`, `Noto Sans`, `NanumGothic`, `NanumSquare`,
`Noto Sans Symbols`, `Noto Sans Symbols 2`.

Verified in tests: `界`/`😀` render with ink inside their exact cell boxes,
combining marks stay one cell, missing glyphs stay blank, and pinned fonts are
non-executable with matching SHA-256.

## 8. Remaining limitations

- Coverage depends on the pinned cache or host fonts; without it, CJK/emoji are
  reported missing and `--require-unicode` fails.
- Color emoji rendering is host-font dependent and downscaled from a bitmap
  strike; it is not pixel-identical across hosts.
- Flags may occupy two cells; terminal emulators differ.
- Fonts are recorded per capture, so byte-identical PNGs require the same font
  files (SHA-256 in the manifest).
