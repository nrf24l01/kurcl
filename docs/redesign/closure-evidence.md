# Closure evidence — C4 recapture on `3060193`

**Status:** `PASS` for the automated capture contract. This is a machine
verification record, **not** human visual acceptance. The parent must inspect the
PNGs in `docs/screenshots/redesign/final/` (paths in its README §4) before any
visual sign-off.

This recapture supersedes the earlier `c8cf4128` C4 record. It was required by
the C7 fix `3060193` ("preserve typed supported/unknown capability status"),
which changed the real-daemon overview traffic line from the misleading
`Traffic metrics not supported by this core` to `Traffic unavailable — …`. The
whole artifact set was regenerated from one new fixture binary so no run mixes
revisions.

## 1. Exact source and build

| Item | Value |
|---|---|
| Repository | `kurcl` |
| Source HEAD | `306019341a8a2cb276b1adf026f8d792402ff8b8` |
| Tracked tree | `812dae584163768eba7070b5c6beac759e65605f` |
| Fixture binary | `/tmp/opencode/c4-corrected/kurcl-fixture-c4` |
| Fixture binary SHA-256 | `f73247875ef4bef2aae205be113f531e4ee1f5d246c866abe5c7f6feb540de80` |
| Build isolation | `git-archive` of `3060193`; archive SHA-256 `d6a5f54c5fa2d251d72cae147fa81b96df3d54156e5d1a16e3ab5fccc4c69b3d`, 8202 members, `source_worktree_used=false` |
| Build env | `GOWORK=off`, `GOENV=off`, `GO111MODULE=on`, `CGO_ENABLED=0`, `SOURCE_DATE_EPOCH=0`, `GOFLAGS=-mod=readonly` |
| Build record | `docs/screenshots/redesign/final/revision.json` (portable `build_record.path="revision.json"` in `index.json`/`PROVENANCE.json`) |

The worktree at build time had `tracked_dirty_source=[]` and
`untracked_source=[]`. Allowed non-source entries: `tracked_dirty_other=[docs/redesign/progress.md]`
and `untracked_user=[TUI_SPEC.md, docs/redesign/reviews/**, fixture]`. The root
`fixture` binary is not tracked by git (`git ls-files fixture` = empty) and was
not used for this run.

The fixture binary was built once, before any capture, and every fixture run in
the manifest records the same HEAD, tree and binary SHA-256. The aggregate was
invoked with the build record, not the current HEAD.

### Real-daemon binaries (separate build path)

`run_real_daemon.py` builds the actual `kurcld`/`kurctctl` from the live clean
`3060193` worktree (not the fixture archive) with `GOWORK=off`, `GOENV=off`,
`GOFLAGS=-mod=readonly`. Before that run, `git status --ignored` and
`git status --porcelain` showed no ignored/untracked `*.go` and no `go.work`, so
the live build compiled exactly the committed source. Hashes:

- `kurcld` `4a98306c70b4c35d15e56dbc6e9a8d4541510c1bae29e6e067d31845d3de7571`
- `kurctctl` `605be152169539533436b578c952d30a158fa320cb51e768b9bf2d3cb9206bd6`

The real-daemon runs record `code_revision.head=3060193…`, `tree=812dae58…` and
the `kurctctl` binary hash above.

## 2. Commands and return codes

Run with `TOOL=/tmp/opencode/tui-capture-venv/bin/python`,
`TMPDIR=/tmp/opencode/k`, `PYTHONDONTWRITEBYTECODE=1`.

| Step | Command | Return |
|---|---|---:|
| Build (archive) | `build_fixture_revision.py --repo . --binary /tmp/opencode/c4-corrected/kurcl-fixture-c4 --out /tmp/opencode/c4-corrected/record --tmp-root /tmp/opencode` | 0 |
| Readiness smoke | `tui-capture smoke-fixtures --out /tmp/opencode/c4-corrected/smoke --size 80x24 -- <binary>` | 0 |
| Matrix | `tui-capture matrix --out /tmp/opencode/c4-corrected/out --boundary --themes dark,light,ansi,none --jobs 3 --cell-formats text,ansi --png-formats text --evidence fixture -- <binary>` | 0 |
| PNG plan + transitions | `run_final_pngs.py --binary <binary> --out /tmp/opencode/c4-corrected/out --jobs 3` | 0 |
| Real daemon | `GOWORK=off GOENV=off run_real_daemon.py --out /tmp/opencode/c4-corrected/out --base /tmp/opencode/c4-corrected/daemon` | 0 |
| Aggregate | `aggregate_final.py --out /tmp/opencode/c4-corrected/out --binary <binary> --build-record revision.json` | 0 |
| Validate | `tui-capture validate --manifest <out>/manifest.json --check-files` (also rerun on the published `docs/screenshots/redesign/final/manifest.json`) | 0 |

## 3. Counts

| Block | Planned | Passed | Failed |
|---|---:|---:|---:|
| Matrix required cells (31 pairs × 7 sizes × 4 themes) | 868 | 868 | 0 |
| Matrix boundary cells (31 pairs × 4 widths × 4 themes) | 496 | 496 | 0 |
| Matrix total | 1364 | 1364 | 0 |
| Representative PNG plan | 78 cells / 93 frames | 78 | 0 |
| Signal transitions | 9 runs / 24 frames | 9 | 0 |
| Real daemon | 3 | 3 | 0 |

Aggregate result: `verdict=PASS`, `coverage_requirements={cells:868,
present:868, missing:0}`, `gaps=0`, `failures=0`, `manifest_issues=0`,
`provenance_issues=0`, `run_provenance.consistent=true`, **1445 runs / 1460
captures / 96 PNG / 54 SVG / 24 transition frames**.

## 4. C7 traffic truthfulness (this recapture's reason)

The real-daemon capture proves the C7 fix in the actual production render, from
one daemon process:

- `D-REAL-overview-120x40` shows
  `Traffic unavailable — mihomo.VersionCheck: unavailable: mihomo -v fail…`
  (the reason is truncated by the panel width). The previously misleading string
  `Traffic metrics not supported by this core` is **absent** from the frame.
- `D-REAL-settings-diagnostics-120x40` shows, for the same missing core,
  `traffic  SUPPORTED  UNKNOWN  VERSION_DETECTION_FAILED`.

Both frames agree on HEAD `3060193` / tree `812dae58` and the same `kurctctl`
binary. The missing-core case is reported as supported-but-unknown/unavailable,
not as a genuinely unsupported stream. This is checked from the captured frame
text, not from metadata alone; the `run_real_daemon.py` self-checks do not
assert the traffic string.

## 5. Transition and semantic evidence

- **F10** — one PTY child, two `SIGUSR1` advances, phases
  `initial → offline → recovered`, `same_process=true`,
  `fixture_advance_signals=2`. Overview `CONNECTED` → `DAEMON UNREACHABLE`
  (last snapshot preserved) → `CONNECTED`; Logs toggles `RPC reconnecting`.
- **F14** — one PTY child, one `SIGUSR1` advance, phases `before → after`.
  `Nodes (18)` with `Finland 3 · main` → `Nodes (17)` with focused row
  `›● Finland 3 · alt`; `Finland 3 · main` absent; production selection
  unchanged.
- **F15 40×12** — `TEST FIXTURE` visible inside the modal, `http(s) URL`
  validation text shown, typed value masked (`*********`). No defect exception.
- **F05** — `NO AVAILABLE NODES` / `CORE VERSION BLOCKED`, `4 imported · 0
  eligible · 0 loaded · 0 tested`, no fabricated latency.
- **F11** — CJK, regional-indicator emoji, combining marks and a malicious
  OSC/CSI node name render; payload neutralised to `Evil node`.

The fixture matrix remains deterministic fake data (`TEST FIXTURE` label,
separate evidence class); no real-daemon state is injected into it and the
fixture F13 traffic branch is unchanged.

## 6. Real daemon evidence

Isolated `kurcld`+`kurctctl`, private `0700` XDG, socket `0600`, port `18081`,
configured core binary `/opt/kurcl/bin/mihomo` absent, no subscriptions, no
credentials, no systemd, no network. State `DAEMON_STATE_IDLE`, desired
`DESIRED_CONNECTIVITY_DISCONNECTED`, core `CORE_LIFECYCLE_STATE_STOPPED`,
version detection failed. Overview `FIRST RUN` + `Traffic unavailable — …`;
Logs real daemon line; Diagnostics `Runtime` first with `VERSION_DETECTION_FAILED`
and `traffic SUPPORTED UNKNOWN`. Concurrent CLI `status --json` succeeded while
the TUI was open. `q` left the daemon alive; `SIGTERM` exited 0 and removed the
socket. No `TEST FIXTURE` banner.

## 7. Limitations and non-claims

- This record does not claim human visual acceptance; the PNGs still require
  human inspection.
- The real-daemon capture is the idle/first-use missing-core case, not a
  connected-proxy screenshot. No local backend harness or provider credentials
  were used.
- Remote VLESS/XHTTP and Hysteria2 interoperability remain as stated in
  `STATUS.md`; this task did not exercise them.
- The fixture archive-isolation statement applies to the fixture binary only;
  the real-daemon binaries were built from the clean live worktree and are
  recorded separately above.
- No product code, capture tooling, scripts, `go.mod`/`go.sum`, `TUI_SPEC.md`,
  review files, `fixture` binary or daemon behavior was modified by C4.
