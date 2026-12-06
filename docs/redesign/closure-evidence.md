# Closure evidence — C4 final visual matrix

**Status:** `PASS` for the automated capture contract. This is a machine
verification record, **not** human visual acceptance. The parent must inspect the
PNGs in `docs/screenshots/redesign/final/` (paths in its README §4) before any
visual sign-off.

## 1. Exact source and build

| Item | Value |
|---|---|
| Repository | `kurcl` |
| Source HEAD | `c8cf4128eff61bdf4326c75ce5e4dfd8b29dc7e4` |
| Tracked tree | `9ce24685ac90c646b7bc8379cb92843772a90421` |
| Fixture binary | `/tmp/opencode/c4-final/kurcl-fixture-c4` |
| Fixture binary SHA-256 | `2f1ead2d6c4b9f79ccdefe9d466eed132eb5b09abc3559fa7ef2ed55da04763c` |
| Build isolation | `git-archive` of `c8cf4128…`; archive SHA-256 `eec11fa470232a07e2522eef7e7d746e5751021a0abef1782a4a3c2f8ae59545`, 3045 members, `source_worktree_used=false` |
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
`c8cf4128…` worktree (not the fixture archive) with `GOWORK=off`, `GOENV=off`,
`GOFLAGS=-mod=readonly`. Before that run, `git status --ignored` and
`git status --porcelain` showed no ignored/untracked `*.go` and no `go.work`, so
the live build compiled exactly the committed source. Hashes:

- `kurcld` `e1e1b114d0a3c7d723f3a4ab970abc27c003882ee6e04c49dbecf42292eaffd7`
- `kurctctl` `2331ef01e92a9236cb582ca8c76e40f1d4c2429dd00a846bc7b67128db8a489b`

## 2. Commands and return codes

Run with `TOOL=/tmp/opencode/tui-capture-venv/bin/python`,
`TMPDIR=/tmp/opencode/k`, `PYTHONDONTWRITEBYTECODE=1`.

| Step | Command | Return |
|---|---|---:|
| Build (archive) | `build_fixture_revision.py --repo . --binary /tmp/opencode/c4-final/kurcl-fixture-c4 --out /tmp/opencode/c4-final/record --tmp-root /tmp/opencode` | 0 |
| Readiness smoke | `tui-capture smoke-fixtures --out /tmp/opencode/c4-final/smoke --size 80x24 -- <binary>` | 0 |
| Matrix | `tui-capture matrix --out /tmp/opencode/c4-final/out --boundary --themes dark,light,ansi,none --jobs 3 --cell-formats text,ansi --png-formats text --evidence fixture -- <binary>` | 0 |
| PNG plan + transitions | `run_final_pngs.py --binary <binary> --out /tmp/opencode/c4-final/out --jobs 3` | 0 |
| Real daemon | `GOWORK=off GOENV=off run_real_daemon.py --out /tmp/opencode/c4-final/out --base /tmp/opencode/c4-final/daemon` | 0 |
| Aggregate | `aggregate_final.py --out /tmp/opencode/c4-final/out --binary <binary> --build-record revision.json` | 0 |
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

## 4. Transition and semantic evidence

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

## 5. Real daemon evidence

Isolated `kurcld`+`kurctctl`, private `0700` XDG, socket `0600`, port `18081`,
configured core binary `/opt/kurcl/bin/mihomo` absent, no subscriptions, no
credentials, no systemd, no network. State `DAEMON_STATE_IDLE`, desired
`DESIRED_CONNECTIVITY_DISCONNECTED`, core `CORE_LIFECYCLE_STATE_STOPPED`,
version detection failed. Overview `FIRST RUN`; Logs real daemon line;
Diagnostics `Runtime` first with `VERSION_DETECTION_FAILED`. Concurrent CLI
`status --json` succeeded while the TUI was open. `q` left the daemon alive;
`SIGTERM` exited 0 and removed the socket. No `TEST FIXTURE` banner.

## 6. Limitations and non-claims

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
