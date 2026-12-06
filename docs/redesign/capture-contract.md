# Kurcl TUI capture contract

Status: **toolchain ready; UI implementation and real redesign captures pending.**

This document is the interface between the UI replacement work and the visual
verification tooling. It defines how a deterministic fixture TUI is launched,
what it must render, how a real PTY capture is recorded, and what the capture
tool owns. It does **not** claim that any redesign screen has been rendered or
visually verified yet.

- Tooling owner: `scripts/tui-capture*`, `tests/visual/`,
  `docs/redesign/SCREENSHOTS.md`, `docs/screenshots/redesign/`.
- UI owner: `internal/tui/`, fixture client/state, API/protobuf changes,
  theme implementation and product tests.
- No UI product code, protobuf, `go.mod`, or daemon behavior is changed by the
  capture tool.

## 1. Fixture launcher contract

The UI must provide a fixture mode that is selected by environment variables.
The capture tool sets these variables; the UI must not require a daemon, a
network, SQLite, a user config directory, or a real subscription.

| Variable | Required | Meaning |
|---|---|---|
| `KURCL_FIXTURE=1` | yes | Enter deterministic fixture mode. |
| `KURCL_FIXTURE_ID` | yes | `F01` … `F15` from `TUI_SPEC.md` §12. |
| `KURCL_FIXTURE_SCENARIO` | yes | Stable scenario name; may equal the fixture ID. |
| `KURCL_FIXTURE_SCREEN` | yes | One of `overview`, `nodes`, `subscriptions`, `add-form`, `logs`, `settings-diagnostics`. |
| `KURCL_FIXTURE_SEED=0` | yes | No randomness; all values are fixed. |
| `KURCL_FIXTURE_CLOCK=2026-01-01T00:00:00Z` | yes | All timestamps, ages, uptimes and “next check” values derive from this fixed clock. |
| `KURCL_FIXTURE_BANNER=TEST FIXTURE` | yes | Every screen must display this visible label. |
| `KURCL_THEME` | yes | `dark`, `light`, `ansi`, or `none`. |
| `NO_COLOR=1` | for `none` | No color; ASCII/text status labels remain. |
| `TERM=xterm-256color` / `xterm` | tool-set | Terminal capability; `ansi` uses `xterm`. |

The UI may also accept equivalent flags (`--fixture`, `--screen`, `--theme`) for
manual use, but environment support is mandatory because the matrix runner uses
it. The command line is passed without a shell; arguments are never
interpolated.

### 1.1 Command, flags and dimensions

Preferred fixture command:

```sh
kurctctl tui --fixture F01 --screen overview --theme dark
```

- `--fixture <F01…F15>` selects scenario data. If omitted but
  `KURCL_FIXTURE_ID` is set, the environment wins.
- `--screen <overview|nodes|subscriptions|add-form|logs|settings-diagnostics>`
  selects the initial screen. `KURCL_FIXTURE_SCREEN` is the matrix equivalent.
- `--theme <dark|light|ansi|none>` selects the theme. `KURCL_THEME` is the
  matrix equivalent.
- **Do not add required `--width`/`--height` flags.** The capture tool owns the
  real PTY and changes its cell size with `TIOCSWINSZ`; the UI must render from
  the actual `tea.WindowSizeMsg`. Optional debug flags may exist but must not
  override the PTY size.
- The fixed clock (`KURCL_FIXTURE_CLOCK`), seed (`KURCL_FIXTURE_SEED`), visible
  banner (`KURCL_FIXTURE_BANNER`) and reduced motion are environment inputs,
  not interactive options.
- The only permitted smoke before the UI exists is the selftest fixture
  (`tests/visual/fixtures/bubbletea_selftest`). Do not produce screenshots of
  an unimplemented screen or describe a wireframe as verified.

### 1.2 Fixture mode requirements

1. **Real Bubble Tea v2 process.** Fixture mode runs the actual root model,
   `Update`, `View`, Bubbles components and Lip Gloss theme. It is not a
   separate renderer, HTML page or static image generator.
2. **No production data.** Use in-memory fake projection types. Never read or
   write the real XDG config, SQLite, runtime socket, journal, subscriptions or
   credentials. Never call a real daemon, Mihomo, network endpoint or clipboard.
3. **Visible label.** Every screen must include the literal text
   `TEST FIXTURE` (the capture tool passes `--require-text 'TEST FIXTURE'`).
   The label must be visible at 60×18 and 40×12, not only in a hidden footer.
4. **Determinism.** Fixed clock, fixed seed, no wall-clock text, no random
   traffic, no spinner phase dependence. If an animation is inherent, fixture
   mode must support reduced motion or a deterministic first frame. A stable
   capture is required; the tool waits for a quiet terminal and repeated equal
   grids.
5. **Navigation.** `1`–`5` switch top-level screens; `a` opens the add form;
   `Esc` closes a modal; `q` quits the TUI only. `Ctrl+C` exits cleanly and
   restores the terminal. Resize must recompute layout from
   `tea.WindowSizeMsg`.
6. **Screen selection.** `KURCL_FIXTURE_SCREEN` selects the initial screen so
   the matrix can capture one screen per process without relying on a
   particular startup key sequence.
7. **Safe content.** Fake names, fake origins, no UUIDs, no proxy URIs, no
   credentials, no full subscription URLs. Subscription origins must be
   `https://provider.example/…` or another `.example` host. See §4.
8. **Terminal restoration.** Alt-screen enter/exit, cursor show/hide and
   termios must be restored on `q`, `Ctrl+C`, error and SIGTERM.
9. **No hidden state.** Fixture mode must not leave files, sockets or child
   processes behind.

### 1.3 Fixture scenarios

The UI owner supplies the fixture data and interactions. The capture tool only
records them. Required scenarios from `TUI_SPEC.md`:

| ID | Scenario | Screens the matrix must capture |
|---|---|---|
| F01 | Connected, 18 nodes, 2 subscriptions | overview, nodes, subscriptions, settings-diagnostics |
| F02 | Initial connection, partial test progress | overview |
| F03 | Primary failed, fallback passed (degraded) | overview, nodes |
| F04 | Active node fails both checks (failover) | overview, nodes |
| F05 | Four VLESS/XHTTP nodes imported, none loadable | overview, nodes, settings-diagnostics |
| F06 | Core stopped, daemon alive | overview, logs, settings-diagnostics |
| F07 | Core missing/invalid version | overview, settings-diagnostics |
| F08 | No subscriptions (first run) | overview, subscriptions, add-form |
| F09 | Refresh failed, old snapshot valid | overview, subscriptions |
| F10 | RPC disconnected then reconnects | overview, logs |
| F11 | Long names/errors, Unicode | overview, nodes, logs |
| F12 | Manual disconnect | overview |
| F13 | Traffic not implemented by adapter | overview |
| F14 | Node disappears while selected | nodes |
| F15 | Add/edit form pending or validation error | add-form |

All six screen names are mandatory for the representative PNG set:
`overview`, `nodes`, `subscriptions`, `add-form`, `logs`,
`settings-diagnostics`.

## 2. Capture CLI contract

The tool is `scripts/tui-capture`. It is run with the isolated Python
environment created by `scripts/tui-capture-setup`:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture capture ...
```

### 2.1 Single capture

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture capture \
  --out docs/screenshots/redesign \
  --label F01-overview-120x40-dark \
  --width 120 --height 40 --theme dark \
  --fixture-id F01 --screen overview \
  --deterministic --require-text 'TEST FIXTURE' \
  --env-mode minimal \
  -- /path/to/kurctctl tui
```

- `--out DIR`: artifact root. The manifest defaults to `DIR/manifest.json`.
- `--label NAME`: safe artifact directory and run ID.
- `--width`/`--height`: real PTY cell dimensions, never pixels.
- `--theme dark|light|ansi|none`: sets `KURCL_THEME`, `NO_COLOR` and the
  renderer palette.
- `--fixture-id`, `--screen`: set fixture environment and metadata.
- `--deterministic`: fixed clock/seed and zeroed wall-clock manifest fields.
- `--require-text`: fail if the text is not visible in every screenshot.
- `--env-mode minimal|inherit`: minimal is recommended for fixtures; inherit is
  for an actual daemon session where XDG variables are supplied explicitly.
- `--env KEY=VALUE`: repeatable; values are never recorded if the key looks
  secret.
- `--` separates the capture options from the command. No shell is used.
- `--command "..."` is an alternative; it is split with `shlex`, not a shell.

### 2.2 Scripted keys, resizes and multiple frames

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
    {"action": "resize", "width": 120, "height": 40},
    {"action": "screenshot", "name": "nodes-wide"},
    {"action": "quit"},
    {"action": "wait_exit", "timeout_ms": 10000}
  ]
}
```

Supported actions: `wait`/`sleep`, `wait_stable`, `screenshot`, `key`, `type`,
`resize`, `wait_for_text`, `assert_text`, `quit`, `wait_exit`. A screenshot
waits for fresh output after a key/resize and then for a quiet terminal with
repeated equal grids. `stable: false` on a screenshot is available for an
explicitly dynamic frame, but deterministic fixtures should not need it.

### 2.3 Matrix planning and running

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture matrix \
  --out docs/screenshots/redesign \
  --dry-run --boundary \
  -- /path/to/kurctctl tui
```

The plan covers F01–F15, six screens, the seven required sizes
`60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12`, optional boundary sizes
`119×30, 120×30, 95×30, 96×30`, and themes `dark, light, ansi, none`.

`--asset-policy representative` (default) writes PNG/SVG only for the
representative set below; every plan cell can still be run for cells/text/hash.
`--asset-policy all` renders PNG/SVG for every cell and is intentionally
expensive.

Representative PNG set:

- F01, F05, F06, F08, F09, F15 × all six screens × `72×24`, `120×40`, `150×70`
  in dark;
- overview at `120×40` in light, ansi and none.

This keeps the artifact payload bounded while still showing connected,
no-loadable-nodes, core-stopped, no-subscriptions, refresh-failed and form-error
states at compact, standard and wide sizes, plus the required color modes.

## 3. Artifacts and manifest

For each run `LABEL`, the tool writes:

```text
<out>/<LABEL>/session.ansi                 raw PTY transcript (original bytes)
<out>/<LABEL>/NN-<name>.ansi               per-frame byte slice
<out>/<LABEL>/NN-<name>.cells.json         canonical cell grid + styles + cursor
<out>/<LABEL>/NN-<name>.txt                plain text grid (trailing spaces trimmed)
<out>/<LABEL>/NN-<name>.png                Pillow render with a real font
<out>/<LABEL>/NN-<name>.svg                vector render
<out>/<LABEL>/run.json                     standalone run metadata
<out>/manifest.json                        merged machine index
```

The manifest schema is `tui-capture/manifest/v1`. Each capture records:

- fixture ID, scenario, screen, theme, columns, rows, cursor, title, alt-screen;
- SHA-256 of the ANSI slice, cells JSON, text, PNG, SVG and canonical frame;
- grid validation: exact row count/width, display-cell widths, clipped wide
  cells, control characters, cursor bounds;
- style statistics: distinct foreground/background colors, bold, italic,
  underline, reverse, non-default cells;
- font family, size, cell width/height, font file hashes, missing glyphs;
- terminal exit: code/signal, termios before/after and restoration, alt-screen
  enter/exit, cursor show/hide;
- sanitization status and rules.

`tui-capture validate --manifest <file> --check-files` validates the index and
artifact presence. `tui-capture validate --cells <file>` validates one grid.

## 4. Sanitization rules

Artifacts are scanned before they are written. A violation aborts the run and
writes only `<out>/<LABEL>/FAILED.json` with rule names and redacted previews;
no raw ANSI, cells, text or images are published.

Forbidden in captured terminal content, metadata, fixtures and screenshots:

- UUIDs in any form;
- `vless://`, `vmess://`, `ss://`, `ssr://`, `trojan://`, `hysteria2://`,
  `hy2://`, `tuic://` proxy URIs;
- non-allowlisted `http(s)://` hosts (default safe: `.example`, `.test`,
  `.invalid`, `.localhost`, `localhost`, `127.0.0.1`, `::1`,
  `www.gstatic.com`, `cp.cloudflare.com`, `example.com/net/org`);
- URL userinfo, sensitive query keys (`token`, `secret`, `password`, `uuid`,
  `key`, …), bearer/JWT tokens, private keys, long non-hex base64;
- `key=value`/`key: value` assignments for password/token/secret/UUID-like
  fields;
- OSC 52 clipboard sequences and unsafe OSC 8 hyperlinks.

Metadata environment recording is allowlisted; keys containing
`TOKEN`, `SECRET`, `PASSWORD`, `PASSWD`, `API_KEY` or `PRIVATE` are dropped.
Home and temporary path prefixes are replaced with `$HOME` and `$TMP`.

The UI must still redact in the daemon and in the UI. This scanner is a second
line of defence, not a licence to display secrets.

## 5. Bounds, fonts and fidelity

- The emulator grid is exactly `columns × rows`. Every row must have exactly
  `columns` display cells; a row wider than the terminal fails the capture.
- A wide glyph in the final column is clipped to one cell and counted in
  `clipped_wide_cells`; it never produces an over-wide row.
- A screenshot being valid does **not** prove the Bubble Tea `View` was
  unclipped. UI tests must additionally validate the `View` output and its
  measured cell bounds. The capture grid clips naturally, as a terminal does.
- The renderer uses an unpatched monospace font, JetBrains Mono Regular at
  15 px by default. Font family, file paths and SHA-256 are recorded. No Nerd
  Font or patched glyph is required.
- Missing glyphs are recorded per capture. This host has no CJK font, so `界`
  is reported as missing. Use `--font` with a font that covers the fixture text,
  or keep fixtures to covered scripts; `--require-glyph-coverage` turns a
  missing glyph into a hard failure.
- pyte 0.8.2 handles SGR, 256-color, truecolor, wide characters, combining
  marks and cursor movement. The tool implements 47/1047/1049 alternate-screen
  save/restore and filters xterm modifyOtherKeys `CSI > …` sequences that pyte
  would misread as underline. The raw transcript keeps the original bytes.
- Not supported: Sixel/Kitty graphics, mouse hit-testing, and terminal-specific
  glyph shaping. The UI must not depend on them.

## 6. Actual daemon capture (later, after UI exists)

The same CLI accepts the real binary:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture capture \
  --out docs/screenshots/redesign/daemon \
  --label real-idle-120x40 \
  --width 120 --height 40 --theme dark \
  --env-mode minimal \
  --env HOME=/tmp/opencode/... \
  --env XDG_RUNTIME_DIR=/tmp/opencode/... \
  -- /path/to/kurctctl --socket /tmp/opencode/.../daemon.sock tui
```

Requirements for that capture:

- start the actual `kurcld` binary with isolated private XDG paths;
- use an idle/core-stopped or compatibility-blocked scenario, or a real
  provider subscription only when the user explicitly supplies it;
- never publish private user links, UUIDs or credentials;
- state clearly which runtime integration was unavailable.

This is a later capture task. No real daemon screenshot exists yet.

## 7. Readiness and non-claims

Ready now:

- real Linux PTY driver with keys, resize, multiple frames and terminal
  restoration checks;
- pyte cell/ANSI recording, PNG/SVG rendering, deterministic hashes;
- sanitization before artifact writes, manifest merge/validation, matrix
  planning;
- 44 Python unit/integration tests, including a real Bubble Tea v2 selftest
  process;
- toolchain selftest evidence clearly labelled as **not** redesign UI evidence.

Pending:

- the redesign UI and its fixture client;
- F01–F15 fixture data and screen implementations;
- representative and full-matrix redesign captures;
- a real-daemon capture.

Do not treat the selftest fixture images as evidence that a redesign screen is
correct. Do not claim a wireframe is visually verified before the UI renders it
through this tool.
