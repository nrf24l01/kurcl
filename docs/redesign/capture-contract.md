# Kurcl TUI capture contract

Status: **toolchain aligned to the frozen fixture/page contracts; restricted
live-transition capture (`fixture_advance`) and F15 40×12 are required. The
previous final artifacts remain historical until the parent regenerates them
from one clean committed revision (C4).**

`docs/redesign/FIXTURE-CONTRACT.md` is authoritative for fixture activation,
flags, the fixture binary and the scenario matrix. `docs/redesign/PAGE-CONTRACT.md`
is authoritative for the page/root interface. This document only describes how
the capture tool consumes that contract. It does **not** claim that any redesign
screen has been rendered or visually verified yet.

- Tooling owner: `scripts/tui-capture*`, `tests/visual/`,
  `docs/redesign/SCREENSHOTS.md`, `docs/screenshots/redesign/`.
- Root/fixture owner: `internal/tui/`, `internal/tui/fixtures`,
  `internal/tui/cmd/fixture`, fixture data and the real root model.
- No UI product code, protobuf, `go.mod`, or daemon behavior is changed by the
  capture tool. The tool does not implement a second fixture.

## 1. Fixture launcher contract

The capture tool drives the root worker's separate binary:

```text
internal/tui/cmd/fixture     # built independently, never installed
```

It is built with `go build ./internal/tui/cmd/fixture`; it is not imported by
`cmd/kurctctl` and is not part of the release/install target. The capture tool
never builds or patches it silently.

### 1.1 Environment (authoritative for the matrix)

| Variable | Required | Exact meaning |
|---|---|---|
| `KURCL_FIXTURE=1` | yes | Enter deterministic fixture mode. Must be `1`. |
| `KURCL_FIXTURE_ID` | yes | `F01` … `F15`. Unknown ID is a startup error. |
| `KURCL_FIXTURE_SCENARIO` | yes | Stable scenario name; may equal the ID. |
| `KURCL_FIXTURE_SCREEN` | yes | `overview`, `nodes`, `subscriptions`, `add-form`, `logs`, `settings-diagnostics`. |
| `KURCL_FIXTURE_SEED=0` | yes | No randomness. Any other seed is a startup error. |
| `KURCL_FIXTURE_CLOCK=2026-01-01T00:00:00Z` | yes | RFC3339 UTC; all ages, uptimes and next-check values derive from it. |
| `KURCL_FIXTURE_BANNER=TEST FIXTURE` | yes | Visible label on every screen, including 60×18 and 40×12. |
| `KURCL_THEME` | yes | `dark`, `light`, `ansi`, `none`. |
| `NO_COLOR=1` | for `none` | No color; ASCII markers/labels remain. |
| `TERM` | tool-set | `xterm-256color` for dark/light truecolor, `xterm` for `ansi`, `dumb` for `none`. |

`TERM=dumb` suppresses bold as well as color in the real Lip Gloss/Bubble Tea
color profile. No-color mode must therefore be understandable from text and
ASCII markers alone; the capture tool does not fake bold back in.

### 1.2 CLI flags and precedence

The fixture binary must accept the frozen equivalent flags:

```text
--fixture-id F01
--screen overview
--theme dark
--seed 0
--clock 2026-01-01T00:00:00Z
--banner "TEST FIXTURE"
--width 120 --height 40      # headless fallback only; real PTY wins for captures
--input "key:2;key:tab;resize:150x70"
```

Precedence: CLI flag overrides environment; environment overrides the scenario
default. Missing required values are a startup error; never guess.

The capture tool uses the environment form and **never passes width/height**:
it owns the real PTY and changes the cell size with `TIOCSWINSZ`. The UI must
render from the actual `tea.WindowSizeMsg`. `--width/--height` exist only for Go
unit tests without a PTY. The capture tool also does not pass `--input`; it
sends keys itself through the PTY so routing is exercised end to end.

### 1.3 Fixture mode requirements

1. **Real root and pages.** Fixture mode runs the real root model, pages,
   `Update`/`View`, Bubbles widgets, Lip Gloss theme and `viewmodel.Project`.
   It is not a second renderer, HTML mock or image generator.
2. **Test-only imports.** `internal/tui` must not import the fixtures package;
   only `_test.go` files and `internal/tui/cmd/fixture` may import it.
3. **No production data.** In-memory fake `pages.Client`/`ExtendedAPI` only.
   Never read/write real XDG config, SQLite, runtime socket, subscriptions,
   journal or credentials, and never call a daemon, Mihomo, network or clipboard.
4. **Visible label.** Every screen must show the literal `TEST FIXTURE` at all
   required sizes (capture passes `--require-text 'TEST FIXTURE'`).
5. **Determinism.** Fixed clock, seed `0`, no wall-clock text, no random
   traffic, no animation-dependent output, stable sorting. Spinners render
   static under reduced motion.
6. **Navigation and lifecycle.** `1`–`5`, `Tab`/`Shift+Tab`, `a`, `Esc`, `q`,
   `Ctrl+C` follow `PAGE-CONTRACT.md`; terminal and termios are restored.
7. **Screen selection.** `KURCL_FIXTURE_SCREEN` sets the initial page so the
   matrix captures one screen per process without depending on a startup key
   sequence.
8. **Safe content.** No UUIDs, proxy URIs, credentials, tokens, private keys or
   full subscription URLs. Origins use `.example`; endpoints use documentation
   ranges or `example.net`. See §4.
9. **No hidden state.** No leftover files, sockets or child processes.

### 1.4 Fixture scenarios

The root worker owns the data and interaction so the capture tool only records
them. The capture tool mirrors the frozen screen list in
`scripts/tui_capture/fixture_contract.py` so it cannot plan a screen that the contract
does not define. Required scenarios:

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

Only the screens listed for a fixture are captured for it. The matrix must not
invent extra screens for a scenario; an unlisted screen is a hard error. The
representative PNG set still covers all six screen names across F01/F05/F06/
F08/F09/F15.

The scenario's `DefaultTheme` is fixture data owned by the root worker and is
not exposed to the capture tool. The matrix therefore uses an explicit base
theme (`--themes`, default `dark`). The UI owner can pass
`--scenario-themes themes.json` mapping each fixture to its frozen default
theme, for example `{"F01":"dark","F11":"dark"}`. The representative set always
adds overview at 120×40 in light, ansi and none.

## 2. Capture CLI contract

The tool is `scripts/tui-capture`. It is run with the isolated Python
environment created by `scripts/tui-capture-setup`:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture capture ...
```

### 2.1 Single capture

```sh
go build -o /tmp/opencode/kurcl-fixture ./internal/tui/cmd/fixture

/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture capture \
  --out docs/screenshots/redesign \
  --label F01-overview-120x40-dark \
  --width 120 --height 40 --theme dark \
  --fixture-id F01 --screen overview \
  --deterministic --evidence fixture \
  --require-text 'TEST FIXTURE' \
  --env-mode minimal \
  -- /tmp/opencode/kurcl-fixture
```

- `--out DIR`: artifact root. The manifest defaults to `DIR/manifest.json`.
- `--label NAME`: safe artifact directory and run ID.
- `--width`/`--height`: real PTY cell dimensions, never pixels.
- `--theme dark|light|ansi|none`: sets `KURCL_THEME`, `NO_COLOR`, `TERM` and
  the renderer palette using the frozen mapping.
- `--fixture-id`, `--screen`: set fixture environment and metadata. The tool
  rejects an unknown fixture or a screen the fixture does not define.
- `--deterministic`: fixed clock/seed and zeroed wall-clock manifest fields.
- `--evidence fixture|toolchain-selftest|real-daemon`: recorded in the manifest
  and in the default caption. Use `toolchain-selftest` only for the capture
  tool's own fixture.
- `--require-text`: fail if the text is not visible in every screenshot.
- `--env-mode minimal|inherit`: minimal is recommended for fixtures; inherit is
  for an actual daemon session where XDG variables are supplied explicitly.
- `--env KEY=VALUE`: repeatable; values are never recorded if the key looks
  secret. An override that contradicts the frozen fixture activation (ID, seed,
  banner, clock, theme) is rejected.
- `--` separates the capture options from the command. No shell is used.
- `--command "..."` is an alternative; it is split with `shlex`, not a shell.

### 2.2 Fixture readiness smoke

Before the full matrix, one cheap capture per frozen scenario/screen verifies
that the root worker's binary starts, renders the label, exits cleanly and
produces a valid grid/manifest:

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture smoke-fixtures \
  --out /tmp/opencode/kurcl-fixture-smoke \
  --size 80x24 \
  -- /tmp/opencode/kurcl-fixture
```

It writes `smoke-report.json` with per-cell pass/fail and a merged manifest. It
writes no PNG by default. This is a tooling check, not fixture implementation.

### 2.3 Scripted keys, resizes and multiple frames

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
`resize`, `wait_for_text`, `assert_text`, `fixture_advance`, `quit`,
`wait_exit`. A screenshot waits for fresh output after a key/resize and then for
a quiet terminal with repeated equal grids. `stable: false` on a screenshot is
available for an explicitly dynamic frame, but deterministic fixtures should
not need it. A screenshot may carry `phase` (a stable frame name),
`require_text`/`require_regex` and `forbid_text`; the manifest records the phase
and the assertion result. `fixture_advance` is the only signal-shaped action and
is restricted as follows.

#### 2.3.1 Restricted `fixture_advance`

The dedicated fixture launcher (`internal/tui/cmd/fixture`) is the only code
that handles `SIGUSR1`. The capture tool never accepts a signal name, PID or
target from a script, environment variable or command line.

```json
{"action": "fixture_advance", "phase": "offline"}
```

Rules:

1. **Evidence class.** Allowed only when the capture run is
   `--evidence fixture` (or a fixture ID implies it). `real-daemon` and
   `toolchain-selftest` scripts are rejected before the PTY starts.
2. **Fixture IDs.** Allowed only for `F10` and `F14`. The child environment must
   contain `KURCL_FIXTURE=1` and the matching `KURCL_FIXTURE_ID`; the capture
   environment builder supplies both. Any other fixture is a hard error.
3. **Exact process.** The action sends `SIGUSR1` to `PtySession.process.pid`,
   the exact child spawned for this capture run. It does not signal a process
   group, the parent shell, the daemon or any user-supplied PID. If the child
   has exited, the action fails instead of risking a reused PID.
4. **No arbitrary fields.** The step accepts only `action` and optional
   `phase`; `signal`, `pid`, `target` and similar keys are rejected.
5. **F10 — exactly two signals.** One PTY child is advanced in place:
   initial online -> first signal offline/stale with the last known state
   preserved -> second signal recovered online. A transition script must
   contain exactly two advances and screenshots labelled `initial`, `offline`
   and `recovered` in order.
6. **F14 — exactly one signal.** One PTY child is advanced in place: initial
   18-node pool -> first signal applies the typed `NodeRemoved` event and
   resnapshots 17 nodes, with the cursor moved to the nearest surviving row and
   production selection unchanged. A second removal is not produced by a
   subsequent signal. A transition script must contain exactly one advance and
   screenshots labelled `before` and `after` in order.
7. **Same evidence conversation.** Every phase of a transition is captured in
   one run and one manifest. The run records `transition.signal=SIGUSR1`,
   `transition.fixture_advance_signals`, `transition.same_process=true`,
   `transition.pid` and the ordered phases. Two unrelated static processes are
   not acceptable evidence.
8. **Wait on actual screens.** Transition scripts use `wait_for_text` on text
   that the real screen displays (for example the offline banner, the recovered
   connection state, or the reduced node count), not on metadata or a synthetic
   fixture-only string. Compact sizes must not require text the UI deliberately
   abbreviates.

Shipped transition scripts:

```text
tests/visual/scripts/F10-overview-transition.json
tests/visual/scripts/F10-logs-transition.json
tests/visual/scripts/F14-nodes-transition.json
```

### 2.4 Matrix planning and running

```sh
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture matrix \
  --out docs/screenshots/redesign \
  --dry-run --boundary \
  -- /tmp/opencode/kurcl-fixture
```

The plan covers exactly the frozen scenario/screen pairs for F01–F15, the seven
required sizes `60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12`, optional
boundary sizes `119×30, 120×30, 95×30, 96×30`, and the base theme from
`--themes` (default `dark`) or `--scenario-themes`. Passing
`--themes dark,light,ansi,none` runs every cell in all four modes.

**Required coverage is all frozen scenario/screen pairs × seven required sizes ×
four themes** (31 × 7 × 4 = 868 cell captures). The dark-only and theme-at-120×40
blocks in the historical matrix are no longer sufficient. Boundary sizes are
additional checks, not a substitute for the 868 required cells.
`aggregate_final.py` records `coverage_requirements` with the exact required
keys and fails when any are missing.

`--asset-policy representative` (default) writes PNG/SVG only for the
representative set below; every plan cell can still be run for cells/text/hash.
`--asset-policy all` renders PNG/SVG for every cell and is intentionally
expensive.

Signal-transition frames are additional runs in one process each, at compact
`72×24`, standard `120×40` and wide `150×70`: F10 overview and logs
(`initial`, `offline`, `recovered`) and F14 nodes (`before`, `after`). They are
not substitutes for the matrix cells; they prove the live state transition.
At compact sizes, assertions use the text the compact layout actually shows;
the scripts must not require a long message that the layout abbreviates.

Representative PNG set:

- F01, F05, F06, F08, F09, F15 × their frozen screens × `72×24`, `120×40`,
  `150×70` in the base theme;
- overview at `120×40` in light, ansi and none.

The bare `matrix --themes dark --boundary` plan is 341 cells (31 frozen
scenario/screen pairs × 11 sizes). The closure plan is the 868-cell required
coverage plus 9 signal-transition runs (3 groups × 3 sizes) and the
representative PNG set. The historic 507-capture artifacts remain unchanged
until the parent's C4 regeneration.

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

The manifest schema is `tui-capture/manifest/v1`. Each run records
`evidence_class`, `fixture_contract`, the frozen scenario contract (screens and
initial input) and the exact fixture environment. Each capture records:

- fixture ID, scenario, screen, theme, columns, rows, cursor, title, alt-screen;
- frame `phase` and the exact `require_text` / `require_regex` / `forbid_text`
  assertions that passed for that frame;
- run `transition` metadata for `fixture_advance` runs: signal, count, single
  process, owned PID and ordered phases;
- run `code_revision` (HEAD, tracked tree hash, dirty/untracked classification)
  and the command binary path/SHA-256;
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
- **Per-cell fallback.** Any character the primary face does not cover is drawn
  with the first font whose cmap actually contains it (and whose glyph name is
  not `.notdef`). Coverage is never inferred from painted pixels, so a tofu box
  is not mistaken for a real glyph. The fallback chain is recorded in the
  manifest (`fonts.fallback_chain`) with each face's SHA-256.
- **Optional pinned Unicode fonts.** `scripts/tui-capture-fonts` fetches Noto
  Sans CJK SC and Noto Color Emoji into a private cache
  (`/tmp/opencode/tui-capture-fonts` by default). They are data files, never
  installed system-wide, never executable, and only used when their SHA-256
  matches the pin. Upstream URL, revision, license, expected/actual SHA-256 and
  byte size are recorded in the cache `metadata.json` and in every capture
  manifest. See `docs/redesign/FONTS.md`.
- **Unicode gate.** `--require-unicode` (and `--require-category`) makes a
  capture fail if any required category — ASCII, box drawing, block elements,
  arrows, geometric shapes, CJK, emoji, combining marks — or any glyph actually
  present in the captured text is uncovered. A failing capture writes only
  `FAILED.json` and does not claim visual Unicode completeness.
- `tui-capture doctor --require-unicode` reports coverage, the fallback chain
  and pinned-font verification. It exits non-zero when a required category is
  missing.
- Color emoji are rasterised from the font's bitmap strike and downscaled into
  the cell box; regional-indicator flags may occupy two cells because pyte
  reports each regional indicator as width 2.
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

This is a later capture task. A historical real-daemon capture exists in
`docs/screenshots/redesign/final/`; it is not current evidence and must not be
relabelled or reused as a new capture.

## 7. Readiness and non-claims

Ready now:

- real Linux PTY driver with keys, resize, multiple frames and terminal
  restoration checks;
- pyte cell/ANSI recording, PNG/SVG rendering, deterministic hashes;
- sanitization before artifact writes, manifest merge/validation, matrix
  planning and required-coverage reporting;
- fixture-contract guard: unknown fixture IDs, screens a fixture does not
  define, and conflicting `KURCL_FIXTURE_*` overrides are hard errors;
- restricted `fixture_advance` with evidence/fixture/provenance checks and
  exact-owned-PID signaling;
- F10 two-signal and F14 one-signal transition scripts with phase-labelled
  before/after frames in one manifest;
- F15 40×12 is a required cell; the tiny fixture banner must remain visible
  inside the modal, and the URL-validation text is required like every other
  size. There is no skip or documented-defect exception;
- `smoke-fixtures` readiness command for the root worker's binary;
- 117 Python unit/integration tests (current collection), including a real
  Bubble Tea v2 selftest process and deterministic test-child SIGUSR1 tests;
- toolchain selftest evidence clearly labelled as **not** redesign UI evidence.

Pending (owned outside this tooling change):

- C1 live F10/F14 fixture behavior and the tiny F15 banner are documented in
  `FIXTURE-CONTRACT.md` §2.1/§6.1; the shipped scripts use those actual visible
  states;
- one clean-committed-revision fixture binary built by C4;
- required 868-cell matrix, representative PNGs, transition frames and a fresh
  real-daemon capture;
- independent review and human visual acceptance.

Do not treat the selftest fixture images as evidence that a redesign screen is
correct. Do not claim a wireframe is visually verified before the UI renders it
through this tool.

## 8. Matrix revision and provenance

Build **one** fixture binary from a clean committed revision. The builder never
compiles in the live worktree: it exports the exact recorded HEAD with
`git archive` into a private temporary directory under `/tmp/opencode`, safely
extracts that trusted archive, and runs `go build` with that export as the
working directory. Ignored/untracked source and `go.work` in the worktree
therefore cannot enter the binary. Do not rebuild halfway through a matrix.

```sh
TOOL=/tmp/opencode/tui-capture-venv/bin/python

# 1. Inspect the worktree. User-owned untracked files such as TUI_SPEC.md,
#    docs/reports/**, docs/redesign/reviews/** and the local `fixture` binary
#    are reported separately and are allowed. Dirty or untracked source files
#    block the build.
$TOOL scripts/tui-capture revision --repo .

# 2. Build once and write revision.json (HEAD, tracked tree hash, binary SHA-256,
#    worktree classification and build isolation). This command refuses dirty
#    source and exports the recorded HEAD with `git archive`; it does not
#    checkout/reset or build in the live worktree.
$TOOL tests/visual/scripts/build_fixture_revision.py \
  --repo . --binary /tmp/opencode/kurcl-fixture-c4 --out /tmp/opencode/c4 \
  --tmp-root /tmp/opencode

# 3. Every capture run records its own code_revision and binary hash in the
#    manifest, so a mixed-run matrix is detectable.

# 4. Required coverage: every frozen scenario/screen pair at the seven required
#    sizes in all four themes. Boundary sizes are additional.
$TOOL scripts/tui-capture matrix --out "$OUT" --boundary \
  --themes dark,light,ansi,none --jobs 3 \
  --cell-formats text,ansi --png-formats text \
  --evidence fixture -- "$BINARY"

# 5. Representative PNGs plus the signal-transition frames.
$TOOL tests/visual/scripts/run_final_pngs.py --binary "$BINARY" --out "$OUT" --jobs 3

# 6. Aggregate/validate. Pass the build record, not the current HEAD: the
#    documented command is
#      aggregate_final.py --out "$OUT" --binary "$BINARY" \
#        --build-record /tmp/opencode/c4/revision.json
#    (--head <recorded-head> is the fallback when no record exists).
#    aggregate_final.py writes coverage_requirements, transition coverage,
#    semantics and provenance; it fails on any missing required cell,
#    transition frame, failing plan item, or inconsistent run/build
#    HEAD/tree/binary provenance.
$TOOL tests/visual/scripts/aggregate_final.py --out "$OUT" --binary "$BINARY" \
  --build-record /tmp/opencode/c4/revision.json
$TOOL scripts/tui-capture validate --manifest "$OUT/manifest.json" --check-files
```

Build isolation and hermetic environment:

- `build_isolation.method` is `git-archive`; it records the archived `head`,
  `tree`, `archive_sha256`, `archive_bytes`, `members` and
  `source_worktree_used=false`;
- the build and `go version` both run with `cwd` set to the private export, not
  the live repository;
- `GOWORK=off`, `GOENV=off`, `GO111MODULE=on`, `CGO_ENABLED=0`,
  `SOURCE_DATE_EPOCH=0` and an explicit `GOFLAGS=-mod=readonly` are set. An
  inherited `GOFLAGS` (including `-overlay`/`-modfile`/`-mod=mod`) is replaced,
  not extended. Approved cache/toolchain variables such as `GOCACHE`,
  `GOMODCACHE`, `GOROOT`, `GOTOOLCHAIN`, `GOPATH` and `GOTMPDIR` are preserved;
- the private export is removed after success or failure;
- the output binary path is resolved absolute before changing `cwd`.

Provenance rules:

- `code_revision.head` and `code_revision.tree` identify the committed source;
- `binary.sha256` identifies the exact fixture executable used by every run;
- `tracked_dirty_source` and `untracked_source` must be empty for a C4 build;
- `tracked_dirty_other`, `untracked_user`, `untracked_generated` and
  `untracked_other` are reported separately; only user-owned untracked material
  and generated Python bytecode (`__pycache__/`, `*.pyc`) are acceptable;
- every run must agree on one HEAD, tree and binary SHA-256. `aggregate_final.py`
  cross-checks all runs against the build record and the actual `--binary`; a
  mixed or mismatched matrix is a failure, not a warning;
- old `docs/screenshots/redesign/final/` artifacts stay untouched until C4
  regenerates them. Never crop, relabel or present an old frame as new
  evidence.
