# E5 capture report — endpoint routing UI evidence

Status: **IMPLEMENTED — evidence regenerated at source `f682086` and validated;
parent-owned visual inspection and acceptance are still required.**

- Task: E5 bounded feature evidence for the routing UI subset (D diagnostics,
  `m` mode control, Nodes M/P roles, Settings Selection, mode-aware footer).
- Capture source revision: `f68208645492e51a33a104f7dc9ff1b3b78f9e98`
  (`fix(tui): describe the effective routing mode in footer status`, copy-only
  on top of `adea7c2`); tree `f3f04c4c3132cf30a9ed9e132011b9140cf18933`.
- Evidence commit: this report plus the refreshed `docs/screenshots/endpoint-routing/**`
  and unchanged committed JSON drivers. It changes no product, core, UI, client,
  schema, README, STATUS or ledger file.
- Work directory: repository root; `TMPDIR=/tmp/opencode/k`,
  `PYTHONDONTWRITEBYTECODE=1`.
- User files `TUI_SPEC.md` and `fixture` remain untracked and untouched.

## Why re-captured

The parent inspected the prior `adea7c2` images and found the Single Overview
footer still read `Connected · automatic failover enabled`, which is false for
single mode. Product fix `f682086` makes the footer depend on the effective
routing mode. This delivery freezes `f682086`, rebuilds one new fixture binary,
and repeats the same 18 runs / 65 frames with the committed driver JSON
unchanged, replacing the endpoint-routing artifacts only after validation.

## Build provenance (one binary, existing archive builder)

Built once, before any capture, from the clean committed source with
`tests/visual/scripts/build_fixture_revision.py`:

| Field | Value |
|---|---|
| HEAD | `f68208645492e51a33a104f7dc9ff1b3b78f9e98` |
| tree | `f3f04c4c3132cf30a9ed9e132011b9140cf18933` |
| clean source | true (no tracked/untracked source changes) |
| isolation | `git-archive` export; source worktree not used |
| archive SHA-256 | `68be9524a11db009e2aa575d6a222e1380f2f8cc11062c13bf1ce94b9b308982` |
| archive members | `8523` |
| binary | `/tmp/opencode/k/kurcl-fixture-e5b` |
| binary SHA-256 | `a302b9e96d1b2a5e6d46737bf666e9b908ed9d296cadf4aa3bb9d69ea9687600` |
| Go | `go version go1.27.4-X:nodwarf5 linux/amd64` |
| `SOURCE_DATE_EPOCH` | `0` |

The complete authoritative record is
`docs/screenshots/endpoint-routing/build-revision.json`. The only untracked
user/generated material at build time was `TUI_SPEC.md`, `fixture` and
`scripts/tui_capture/__pycache__`; it is never part of the build. The committed
driver JSON was already tracked and clean; captures ran into a fresh `/tmp`
output directory and the repo artifacts were replaced only after validation, so
no new untracked source existed during the build.

## Evidence produced

- Directory: `docs/screenshots/endpoint-routing/`
- 18 PTY runs, 65 frames, each with PNG + text + ANSI (same IDs as the prior
  set; no added or dropped captures).
- Portable `manifest.json` (validated with `--check-files`), `index.json` run
  summary, `build-revision.json`, and a reproduction README.
- All 18 runs record the same HEAD, tree and binary SHA-256; all exited
  `code=0`, `timed_out=false`, `termios_restored=true`, `signal=null`; every
  capture sanitization status is `pass`; no missing files.

Coverage (unchanged from the prior set):

| Requirement | Evidence |
|---|---|
| `D` diagnostic 120x40 dark/light/ansi/none, 72x24 dark, 40x12 dark/none | 7 runs; `DIRECT — not proxy health`, `HTTPS 443: failed at tls`, `HTTP 80: responded HTTP 403`, visible `TEST FIXTURE` |
| Mode chooser + applied sticky/single/round-robin | 120x40, 72x24, 40x12; dark plus light/ansi/none samples |
| Overview mode/apply state + footer | sticky, single and round-robin lines with APPLIED/INACTIVE |
| Nodes pin/member indication | single `P` marker + `Pinned` detail; round-robin `M` markers + `Member` detail; 40x12 markers |
| Settings Selection | actual key navigation to `Selection`, live policy block at 120x40/72x24/40x12 |
| Disconnected intent | F12 120x40 `INACTIVE — saved while disconnected`, persisted single pin, no APPLIED claim |
| Pin transition | F14 120x40: draft alt, one owned-process advance removes main, Enter applies `n-fi-3-alt`, phases exactly `before`/`after` |
| Modal lifecycle | combined `m` → apply → Esc → Nodes → Enter detail → `D` → Esc → quit session; Settings `m` → Esc |

## Mode-aware footer (f682086)

- single → `Connected · pinned node — no automatic fallback`
- round-robin → `Connected · round-robin across verified members`
- sticky → `Connected · automatic failover enabled` (unchanged)

Verified directly in the new frames: single 120x40 Overview shows the
no-fallback footer, balanced 120x40 Overview shows the round-robin footer, and
the sticky baseline keeps the unchanged footer. At 40x12 the compact dashboard
omits the notification line (`Resize for full dashboard.`), so no stale sticky
footer is rendered there. No frame pairs a single/round-robin route with the old
`automatic failover enabled` string.

## Contract result details

- F14 transition record: `fixture_advance_signals=1`, `same_process=true`,
  `phases=["before","after"]`, `signal=SIGUSR1`, one owned PTY child. The
  before frame shows the explicit draft `n-fi-3-alt`; the after frame shows
  `Pinned: Finland 3 · alt (n-fi-3-alt)` and forbids `n-fi-3-main`.
- Disconnected F12 frames forbid `APPLIED — effective route verified` and
  `Routing single→single · APPLIED`; the saved policy remains `INACTIVE`.
- Round-robin frames assert `Members: 16`, `Active: none — round-robin has no
  single active node`, and `M` member markers; no fake active node is claimed.
- Diagnostics frames assert both scheme labels at every required size, and the
  synthetic trace label is visible at 120x40.

## Validation commands

```text
TMPDIR=/tmp/opencode/k PYTHONDONTWRITEBYTECODE=1 \
  /tmp/opencode/tui-capture-venv/bin/python tests/visual/scripts/build_fixture_revision.py \
  --repo . --binary /tmp/opencode/k/kurcl-fixture-e5b \
  --out /tmp/opencode/capture-feature/build-f682086
# {"status": "pass", "head": "f682086...", "tree": "f3f04c4...",
#  "binary_sha256": "a302b9e...", "build_isolation": "git-archive"}

/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture validate \
  --manifest docs/screenshots/endpoint-routing/manifest.json --check-files
# {"issues": [], "status": "pass"}
```

The README contains the self-contained reproduction loop and the archive-builder
command. The capture driver was a staging-only script outside the repository;
the committed plan and per-flow JSON scripts reproduce the exact key sequences.

## Scope and limitations

- This directory is **fixture evidence**, not live daemon/Mihomo/network proof.
  The actual local CLI → daemon → curl diagnostic proof is the separate E3D
  test suite and is not claimed here.
- `D` on Nodes opens endpoint diagnostics; `curl` is required only for this
  feature. Missing `curl` is unavailable, not node unhealthy. CLI:
  `kurctctl nodes diagnose <id> [--json]`.
- TUI mode key is `m`, advertised on Overview and Settings only; on Nodes the
  diagnostic key is `D`. CLI routing syntax:
  `kurctctl routing show [--json]`,
  `kurctctl routing set sticky|single|balancer [--node <id>]
  [--expected-generation <n>]`. Single is a persisted pin with no fallback;
  sticky stays until failure; balancer round-robins new connections.
- No mode/health/member update automatically reloads or restarts the core; an
  unprepared/unsupported backend remains unapplied and is shown as
  unavailable/rejected, never APPLIED.
- Website system-CA diagnostics do not test tunnel REALITY, proxy credentials,
  certificate pins or configured ALPN and do not prove tunnel health; genuine
  proxied health checks remain separate.
- All fixture endpoints use documentation-range `198.51.100.0/24` and
  `.example` hosts; there are no private endpoints, credentials or production
  data. Remaining remote endpoint pin-mismatch and baseline limitations are
  unchanged. No publishing, history rewrite or deployment was performed.
- Visible stale/refusal/unavailable routing states are covered by the E4R unit
  tests; no fake fixture guard or source flag was added to force them here.
  F12 provides the disconnected `INACTIVE` intent evidence.
- The fixture pool is synthetic; an inactive fixture node carrying a historical
  active flag is labelled fixture and is not a live-network claim.
- Parent owns image inspection and acceptance. No human acceptance is claimed
  by this report.
