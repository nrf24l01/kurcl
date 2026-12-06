# FINAL VISUAL MATRIX — C4 recapture on `3060193` (development fixture + real daemon)

**Verdict: `PASS`** for the automated capture contract: **868/868 required
cells**, **1364/1364** matrix cells (required + boundary), **78/78**
representative PNG plan cells, **9/9** signal-transition runs (24 frames),
**3/3** real-daemon captures, **0** manifest issues, **0** provenance issues,
**0** gaps and **0** failures.

This is **not** human visual acceptance. Passing cell bounds, provenance and
metadata is not the same as a person approving the rendered images. The parent
must open the PNGs listed in §4 before sign-off.

This recapture replaces the previous `c8cf4128` matrix with a single run built
from the corrected source `306019341a8a2cb276b1adf026f8d792402ff8b8`, which fixes
the C7 real-daemon traffic-capability truthfulness. No old frame is cropped,
relabelled or reused, and no mixed-revision manifest is published.

## 1. Provenance

See `PROVENANCE.json`, `index.json` and `revision.json`. Summary:

| Item | Value |
|---|---|
| Source HEAD | `306019341a8a2cb276b1adf026f8d792402ff8b8` |
| Tracked tree | `812dae584163768eba7070b5c6beac759e65605f` |
| Fixture binary | `/tmp/opencode/c4-corrected/kurcl-fixture-c4` |
| Fixture binary SHA-256 | `f73247875ef4bef2aae205be113f531e4ee1f5d246c866abe5c7f6feb540de80` |
| Fixture build | `go build -trimpath -buildvcs=false -o <path> ./internal/tui/cmd/fixture` |
| Build isolation | `git-archive`, archive SHA-256 `d6a5f54c5fa2d251d72cae147fa81b96df3d54156e5d1a16e3ab5fccc4c69b3d`, 8202 members, `source_worktree_used=false` |
| Build env | `GOWORK=off`, `GOENV=off`, `GO111MODULE=on`, `CGO_ENABLED=0`, `SOURCE_DATE_EPOCH=0`, `GOFLAGS=-mod=readonly` |
| Worktree at build | `tracked_dirty_source=[]`, `untracked_source=[]`; allowed `tracked_dirty_other=[docs/redesign/progress.md]`, `untracked_user=[TUI_SPEC.md, docs/redesign/reviews/**, fixture]` |
| Smoke | 31/31 frozen scenario/screen pairs at 80×24 |
| Fonts | JetBrains Mono Regular 15 px + pinned Noto Sans CJK SC and Noto Color Emoji; `doctor --require-unicode` pass |
| Concurrency | 3 bounded workers for fixture captures and PNG plan, 1 for the real daemon |

The fixture binary was built once, before any capture, from a private
`git archive` export of `3060193`; the live worktree was never the build cwd.
Every fixture run in `manifest.json` records the same HEAD, tree and binary
SHA-256, cross-checked by `aggregate_final.py --build-record revision.json`.

### Real-daemon build (truthful, separate from the fixture archive)

`run_real_daemon.py` builds the **actual** `kurcld` and `kurctctl` from the live
clean `3060193` worktree (`GOWORK=off`, `GOENV=off`, `GOFLAGS=-mod=readonly`,
`CGO_ENABLED` default), not from the fixture archive. The archive isolation
statement applies only to the fixture binary. The worktree compiled here is the
same committed source `3060193` (tree `812dae58…`); there were no ignored or
untracked `*.go` files and no `go.work`, verified with `git status --ignored`
and `git status --porcelain` before the run. Binaries:

- `kurcld` SHA-256 `4a98306c70b4c35d15e56dbc6e9a8d4541510c1bae29e6e067d31845d3de7571`
- `kurctctl` SHA-256 `605be152169539533436b578c952d30a158fa320cb51e768b9bf2d3cb9206bd6`

The real-daemon runs record `code_revision.head=3060193…`, `tree=812dae58…`
and the `kurctctl` binary hash above.

## 2. Exact matrix counts

| Block | Planned | Passed | Failed |
|---|---:|---:|---:|
| Matrix: 31 pairs × 7 required sizes × 4 themes | 868 | 868 | 0 |
| Matrix: 31 pairs × 4 boundary widths (119/120/95/96×30) × 4 themes | 496 | 496 | 0 |
| **Matrix total** | **1364** | **1364** | **0** |
| Representative PNG plan | 78 cells / 93 frames | 78 | 0 |
| Signal transitions (F10 overview, F10 logs, F14 nodes × 72×24, 120×40, 150×70) | 9 runs / 24 frames | 9 | 0 |
| Real daemon (overview, logs, settings-diagnostics) | 3 | 3 | 0 |

Aggregate totals: **1445 runs**, **1460 captures**, **96 PNG frames**, **54 SVG
frames**, **24 transition frames**, **868/868 required coverage**, `verdict=PASS`.

## 3. Coverage

Required cells: every frozen scenario/screen pair (31) × seven required sizes
(`60×18, 72×24, 80×24, 100×30, 120×40, 150×70, 40×12`) × four themes
(`dark, light, ansi, none`). `index.json.coverage_requirements` reports
`cells=868, present=868, missing=0`.

Boundary widths `119×30, 120×30, 95×30, 96×30` were additionally captured for
all 31 pairs in all four themes (496 cells) and all passed.

Representative PNG groups (each at 7 required sizes unless noted):

| Page / fixture | Sizes |
|---|---|
| F01 overview, nodes, subscriptions | 7/7 |
| F05 overview (no loadable nodes) | 7/7 |
| F06 logs, settings-diagnostics (core stopped) | 7/7 |
| F07 settings-diagnostics (missing/invalid core) | 7/7 |
| F11 nodes (Unicode) | 7/7 |
| F15 add-form (validation error) | **7/7, including 40×12** |
| F01 overview and nodes at 120×40 | dark, light, ansi, none (8/8) |

Every fixture frame shows `TEST FIXTURE`, including F15 at 40×12. The three
real-daemon frames do not.

## 4. PNG paths (parent should read these)

Base pages:

```text
P-F01-overview-{60x18,72x24,80x24,100x30,120x40,150x70,40x12}-dark/01-frame.png
P-F01-nodes-{...same 7...}-dark/01-frame.png
P-F01-subscriptions-{...same 7...}-dark/01-frame.png
P-F06-logs-{...same 7...}-dark/01-frame.png
P-F07-settings-diagnostics-{...same 7...}-dark/01-diagnostics.png
```

Variants, themes and transitions:

```text
P-F05-overview-{7 sizes}-dark/01-frame.png
P-F06-settings-diagnostics-{7 sizes}-dark/01-diagnostics.png
P-F11-nodes-{7 sizes}-dark/01-frame.png
P-F15-add-form-{7 sizes incl 40x12}-dark/01-add-form.png      # tiny-banner guard
P-F01-overview-120x40-{light,ansi,none}/01-frame.png
P-F01-nodes-120x40-{light,ansi,none}/01-frame.png
P-F10-overview-transition-{72x24,120x40,150x70}-dark/0{1,2,3}-{initial,offline,recovered}.png
P-F10-logs-transition-{72x24,120x40,150x70}-dark/0{1,2,3}-{initial,offline,recovered}.png
P-F14-nodes-transition-{72x24,120x40,150x70}-dark/0{1,2}-{before,after}.png
```

Real daemon (actual `kurcld`/`kurctctl`, no fixture banner):

```text
D-REAL-overview-120x40/01-frame.png
D-REAL-logs-120x40/01-logs.png
D-REAL-settings-diagnostics-120x40/01-settings.png
```

Each PNG has sibling `.txt` (plain grid) and `.ansi` (terminal transcript);
rich groups also carry `.svg` and `.cells.json` as listed in `manifest.json`.

## 5. Semantic evidence (metadata-level; images still need human review)

- **Real-daemon traffic (C7 fix, this recapture's reason)** — Overview now shows
  `Traffic unavailable — mihomo.VersionCheck: unavailable: mihomo -v fail…`
  (the reason is truncated by the panel width), and the forbidden string
  `Traffic metrics not supported by this core` is **absent**. Diagnostics, from
  the same process, shows `traffic  SUPPORTED  UNKNOWN  VERSION_DETECTION_FAILED`.
  The missing-core case is therefore reported as supported-but-unknown/
  unavailable, not as an unsupported stream.
- **F10 reconnect** — one PTY child, two `SIGUSR1` advances, phases
  `initial → offline → recovered`. Overview: `CONNECTED` → `DAEMON UNREACHABLE`
  (last known snapshot preserved) → `CONNECTED`. Logs: no `RPC reconnecting` →
  `RPC reconnecting` → no `RPC reconnecting`. `same_process=true`,
  `fixture_advance_signals=2`.
- **F14 row disappearance** — one PTY child, one `SIGUSR1` advance. `Nodes (18)`
  with `Finland 3 · main` → `Nodes (17)` with the focused row
  `›● Finland 3 · alt`; `Finland 3 · main` is absent. Production selection is
  unchanged; the cursor moved to the nearest survivor.
- **F15 40×12** — the fullscreen add-form modal keeps `TEST FIXTURE` visible,
  shows the `http(s) URL` validation text and masks the typed value (`*********`).
  There is no expected-failure or documented-defect exception.
- **F05** — `NO AVAILABLE NODES`, `CORE VERSION BLOCKED`, `4 imported · 0
  eligible · 0 loaded · 0 tested`; no fabricated ping.
- **F11** — CJK (`日本`), regional-indicator emoji, combining marks and a
  malicious OSC/CSI node name render; the control payload is neutralised to
  `Evil node`.

The fixture matrix is deterministic fake data (separate label, `TEST FIXTURE`
banner); no real-daemon state is injected into it. The fixture F13 traffic
branch is unchanged by C7 (no fixture uses `SUPPORTED/UNKNOWN`).

## 6. Real daemon capture

Actual `kurcld` + `kurctctl` from the clean `3060193` worktree, private `0700`
XDG paths, socket `0600`, loopback port **18081**, configured core binary
`/opt/kurcl/bin/mihomo` deliberately missing, no subscriptions, no credentials,
no systemd, no network.

Observed from `status --json` and the frames:

- state `DAEMON_STATE_IDLE`, desired `DESIRED_CONNECTIVITY_DISCONNECTED`
- core `mihomo` / `CORE_LIFECYCLE_STATE_STOPPED`, version detection failed
- SOCKS5 configured `127.0.0.1:18081`, listener stopped, 0 nodes
- Overview shows `FIRST RUN` and `Traffic unavailable — mihomo.VersionCheck: …`
- Logs shows a real daemon log line; Diagnostics leads with `Runtime` and shows
  `VERSION_DETECTION_FAILED` with `traffic SUPPORTED UNKNOWN`
- concurrent `kurctctl status --json` on the same socket while the TUI was open
- `q` exited the TUI; the daemon PID stayed alive; `SIGTERM` exited 0 and
  removed the socket
- no `TEST FIXTURE` banner in any real frame

No connected-proxy screenshot is claimed: no verified local backend harness was
used. The real-daemon evidence is the idle/first-use missing-core case.

## 7. Reproduce

```sh
TOOL=/tmp/opencode/tui-capture-venv/bin/python
export TMPDIR=/tmp/opencode/k PYTHONDONTWRITEBYTECODE=1

$TOOL tests/visual/scripts/build_fixture_revision.py \
  --repo . --binary /tmp/opencode/c4-corrected/kurcl-fixture-c4 \
  --out /tmp/opencode/c4-corrected/record --tmp-root /tmp/opencode

$TOOL scripts/tui-capture smoke-fixtures --out /tmp/opencode/c4-corrected/smoke \
  --size 80x24 -- /tmp/opencode/c4-corrected/kurcl-fixture-c4

$TOOL scripts/tui-capture matrix --out /tmp/opencode/c4-corrected/out --boundary \
  --themes dark,light,ansi,none --jobs 3 --cell-formats text,ansi \
  --png-formats text --evidence fixture -- /tmp/opencode/c4-corrected/kurcl-fixture-c4

$TOOL tests/visual/scripts/run_final_pngs.py \
  --binary /tmp/opencode/c4-corrected/kurcl-fixture-c4 \
  --out /tmp/opencode/c4-corrected/out --jobs 3

GOWORK=off GOENV=off $TOOL tests/visual/scripts/run_real_daemon.py \
  --out /tmp/opencode/c4-corrected/out --base /tmp/opencode/c4-corrected/daemon

$TOOL tests/visual/scripts/aggregate_final.py --out /tmp/opencode/c4-corrected/out \
  --binary /tmp/opencode/c4-corrected/kurcl-fixture-c4 \
  --build-record /tmp/opencode/c4-corrected/record/revision.json

$TOOL scripts/tui-capture validate \
  --manifest /tmp/opencode/c4-corrected/out/manifest.json --check-files
```

## 8. Artifact budget

The intermediate `.runs/` directory (per-capture manifests) is **not**
committed; the aggregated `manifest.json` and `index.json` are the machine
index. Total published artifact payload is about 67 MB. PNG/SVG are limited to
the representative and transition set to avoid duplicating large assets for all
1364 text cells.
