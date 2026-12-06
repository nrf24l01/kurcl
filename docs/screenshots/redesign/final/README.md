# FINAL VISUAL MATRIX — development fixture + real daemon

**Verdict: `PASS_WITH_DOCUMENTED_DEFECT`.** 507 captures, 0 manifest issues,
0 missing glyphs, one documented contract failure (F15 add-form at 40×12) and
two explicit fixture limitations (F10 reconnect phase, F14 row-disappearance
transition). This is not a claim of full acceptance: the failing cell and the
limitations are listed below and in `index.json`.

Parent must read the PNGs listed in §4 before accepting.

## 1. Provenance

See `PROVENANCE.json`. Summary:

| Item | Value |
|---|---|
| Build-time HEAD | `b440b81` (`8c09ec8..157192b..6a191f1..b440b81`) |
| Fixture binary | `/tmp/opencode/kurcl-fixture-final`, sha256 `ed1f6a817ce4…` |
| Build | `go build -trimpath -o <path> ./internal/tui/cmd/fixture`, first attempt |
| Dirty at build | `docs/redesign/api-progress.md`, `internal/app/subscription_impact_test.go`, `internal/daemon/reconcile.go`, `internal/tui/pages/subscriptions/page.go`, `internal/tui/pages/subscriptions/subscriptions_test.go`, `internal/tui/render_once.go`, plus untracked reports/`TUI_SPEC.md`/`fixture` |
| Smoke | 31/31 frozen scenario/screen pairs at 80×24 |
| Fonts | JetBrains Mono Regular 15px + pinned Noto Sans CJK SC and Noto Color Emoji; `doctor --require-unicode` = pass |
| Concurrency | 3 bounded workers for fixture captures, 1 for the real daemon |

The dirty `internal/tui/render_once.go` is the owner's in-progress headless
fix. It is compiled into the fixture binary but is not used: every frame here
is a real PTY capture, not `RenderOnce`.

**Post-build caveat.** Four commits landed while the matrix ran and are **not**
in the binary: `15bc4f3` (root modal host refactor), `1556aef` (RenderOnce
bound), `a468956` (age-stale detail refresh), `6152e03` (API CONNECTED naming).
The frames reflect `b440b81` plus the six worktree files that were dirty at
build time. `PROVENANCE.json.post_build_commits` lists them; `15bc4f3` touches
`internal/tui/app.go` and could affect modal behaviour, so a re-run after those
commits is a reasonable follow-up if the parent wants HEAD-exact frames.

## 2. Exact matrix counts

| Block | Planned | Passed | Failed |
|---|---|---|---|
| Frozen dark matrix (31 scenario/screen pairs × 7 sizes + 4 boundary widths = 11) | 341 | 340 | 1 |
| Theme matrix (31 pairs × 120×40 × light/ansi/none) | 93 | 93 | 0 |
| Representative PNG plan | 70 | 70 | 0 |
| Real daemon | 3 | 3 | 0 |
| **Captures total** | **507** | **506** | **1** |

- 341 = 31 pairs × 11 sizes (7 required + 119/120/95/96 boundary).
- Themes: dark is covered by the 341 block at every size; light, ANSI-16 and
  no-color/ASCII are covered for all 31 pairs at 120×40.
- PNG: 74 frames (70 fixture + 3 real daemon + 1 defect diagnostic), 32 SVG,
  507 text frames, 581 ANSI transcripts.

## 3. Coverage

Base pages, PNG at every required size (7/7 each):

| Page | Fixture | Sizes |
|---|---|---|
| overview | F01 | 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12 |
| nodes | F01 | 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12 |
| subscriptions | F01 | 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12 |
| logs | F06 | 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12 |
| settings-diagnostics | F07 | 60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12 |

Variants:

| Variant | Fixture / screen | Sizes |
|---|---|---|
| no-loadable | F05 overview | 7/7 |
| core-stopped diagnostics | F06 settings-diagnostics | 7/7 |
| unicode | F11 nodes | 7/7 |
| add-form | F15 add-form | **6/7** (40×12 defect) |

Themes at 120×40 for overview and nodes: dark, light, ANSI-16, no-color — 8/8.

Every fixture frame shows `TEST FIXTURE`; the 3 real-daemon frames do not.

## 4. PNG paths (parent should read these)

Base pages:

```text
P-F01-overview-{60x18,72x24,80x24,100x30,120x40,150x70,40x12}-dark/01-frame.png
P-F01-nodes-{...same 7...}-dark/01-frame.png
P-F01-subscriptions-{...same 7...}-dark/01-frame.png
P-F06-logs-{...same 7...}-dark/01-frame.png
P-F07-settings-diagnostics-{...same 7...}-dark/01-diagnostics.png
```

Variants and themes:

```text
P-F05-overview-{7 sizes}-dark/01-frame.png
P-F06-settings-diagnostics-{7 sizes}-dark/01-diagnostics.png
P-F11-nodes-{7 sizes}-dark/01-frame.png
P-F15-add-form-{60x18,72x24,80x24,100x30,120x40,150x70}-dark/01-frame.png
P-F01-overview-120x40-{light,ansi,none}/01-frame.png
P-F01-nodes-120x40-{light,ansi,none}/01-frame.png
```

Semantic and real daemon:

```text
P-F10-overview-120x40-dark/01-frame.png
P-F14-nodes-120x40-dark/01-frame.png
D-REAL-overview-120x40/01-frame.png
D-REAL-logs-120x40/01-logs.png
D-REAL-settings-diagnostics-120x40/01-settings.png
FAIL-F15-add-form-40x12-dark/01-frame.png
```

Each PNG has a sibling `.svg` where listed in `index.json`/manifest, plus
`.txt` (plain grid) and `.ansi` (terminal transcript).

## 5. Defects and limitations (not silently rendered as success)

1. **F15 add-form at 40×12 — FAIL.** The fullscreen modal replaces the shell,
   so `TEST FIXTURE` is not visible. The capture tool refuses the frame; the
   diagnostic frame is in `FAIL-F15-add-form-40x12-dark/` and the exact reason
   is in `index.json.failures`. This violates FIXTURE-CONTRACT §2 ("banner
   visible at 40×12").
2. **F10 reconnect phase — limitation.** The fixture client is permanently
   stale, so the frame shows RPC offline + stale + "reconnecting"; the
   reconnect-to-online phase is not simulated. `P-F10-overview-120x40-dark`.
3. **F14 row-disappearance — limitation.** The fixture exposes the transition
   only through `SnapshotCount()`; the PTY root does not re-snapshot, so the
   frame shows the initial 18-node pool. `P-F14-nodes-120x40-dark`.

Verified fixed from the v2 review: Activity panel bottom border closes at
100×30/120×40/150×70; Diagnostics `Gate reason` appears once; Overview pool
counts are spaced (`2 untested · 1 failed`).

## 6. Real daemon capture

Actual `kurcld` + `kurctctl` from HEAD, private 0700 XDG paths, socket `0600`,
loopback port **18081**, configured core binary `/opt/kurcl/bin/mihomo`
deliberately missing, no subscriptions, no credentials.

Observed (from `status --json` and the frames):

- state `DAEMON_STATE_IDLE`, desired `DESIRED_CONNECTIVITY_DISCONNECTED`
- core `mihomo` / `CORE_LIFECYCLE_STATE_STOPPED`, version detection failed
- SOCKS5 configured `127.0.0.1:18081`, listener stopped, 0 nodes
- Overview shows `FIRST RUN`; Logs shows the real daemon log line; Diagnostics
  leads with `Runtime` and reports `VERSION_DETECTION_FAILED`
- concurrent `kurctctl status --json` on the same socket while the TUI was open
- `q` exited the TUI; the daemon PID stayed alive; `SIGTERM` exited 0 and
  removed the socket
- no `TEST FIXTURE` banner in any real frame

No connected-proxy screenshot: no verified local backend harness was used, so
none is claimed.

## 7. Reproduce

```sh
scripts/tui-capture-setup
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture-fonts
GOCACHE=/tmp/opencode/tui-capture-build/cache \
GOTMPDIR=/tmp/opencode/tui-capture-build/tmp GOFLAGS=-mod=readonly \
  go build -trimpath -o /tmp/opencode/kurcl-fixture-final ./internal/tui/cmd/fixture

TOOL=/tmp/opencode/tui-capture-venv/bin/python
OUT=docs/screenshots/redesign/final

$TOOL scripts/tui-capture smoke-fixtures --out /tmp/opencode/final/smoke --size 80x24 \
  -- /tmp/opencode/kurcl-fixture-final

$TOOL scripts/tui-capture matrix --out $OUT --boundary --themes dark --jobs 3 \
  --cell-formats text --png-formats text --evidence fixture -- /tmp/opencode/kurcl-fixture-final
$TOOL scripts/tui-capture matrix --out $OUT --sizes 120x40 --themes light,ansi,none --jobs 3 \
  --cell-formats text --png-formats text --evidence fixture -- /tmp/opencode/kurcl-fixture-final

$TOOL tests/visual/scripts/run_final_pngs.py --binary /tmp/opencode/kurcl-fixture-final --out $OUT --jobs 3
$TOOL tests/visual/scripts/run_real_daemon.py --out $OUT
$TOOL tests/visual/scripts/aggregate_final.py --out $OUT --binary /tmp/opencode/kurcl-fixture-final
$TOOL scripts/tui-capture validate --manifest $OUT/manifest.json --check-files
```

## 8. Artifact budget

`.runs/` holds the intermediate per-capture manifests and can be deleted after
`aggregate_final.py`; the aggregated `manifest.json` is ~3.2 MB and
`index.json` is the compact coverage view. The full 341+93 matrix keeps text and
metadata only; PNG/SVG are limited to the representative set to avoid
duplicating large assets.
