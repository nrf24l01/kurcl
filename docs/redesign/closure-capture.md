# Closure capture plan — F10, F14, F15 and the final matrix

Status: **tooling implemented; full closure matrix NOT run.** C1's live
transition control is now documented in `FIXTURE-CONTRACT.md` §2.1 and the
40×12 banner rule in §6.1; this plan uses that actual contract. The historic
`docs/screenshots/redesign/final/` artifacts (507 captures, one F15 40×12
contract failure, two F10/F14 limitations) remain unchanged until the parent's
C4 regeneration. This document plans that regeneration; it does not claim any
new visual acceptance.

Owners:

- capture tooling and scripts: `scripts/tui-capture*`, `scripts/tui_capture/**`,
  `tests/visual/**`, this document and `docs/redesign/capture-contract.md`;
- fixture launcher, live F10/F14 transitions, F15 tiny banner and the root
  model: C1 (`internal/tui/**`);
- ledger, independent review, one clean-revision build and C4 execution:
  parent.

## 1. What must be true before C4

1. C1's dedicated fixture launcher handles `SIGUSR1` only for `F10`/`F14`;
   `FIXTURE-CONTRACT.md` §2.1 defines the phases and visible states
   (`CONNECTED` → `DAEMON UNREACHABLE`/stale → `CONNECTED`; `Nodes (18)` →
   `Nodes (17)` with the cursor on the nearest row).
2. C1's F15 tiny-banner fix (`FIXTURE-CONTRACT.md` §6.1) keeps the literal
   `TEST FIXTURE` visible inside the real 40×12 modal and shows the
   URL-validation text.
3. There is **one** fixture binary built from a clean committed revision.
4. The required coverage is the full frozen scenario/screen matrix: 31 pairs ×
   seven required sizes × four themes = **868 cell captures**, plus 9
   signal-transition runs, representative PNGs and a fresh real-daemon capture.
5. No old frame is cropped, relabelled or reused as new evidence.

The shipped transition scripts already use the actual contract's text:
`CONNECTED`/`DAEMON UNREACHABLE` for F10 overview, `RPC reconnecting` for the
F10 logs banner, and `Nodes (18)`/`Nodes (17)` plus the focused
`Finland 3 · alt` row for F14. If C1 later changes a label, update the script's
`wait_for_text`/`require_text` to the actual screen text. Do not replace the
assertion with a metadata-only check.

## 2. Transition evidence semantics

### F10 — RPC disconnected then reconnects (two signals)

One PTY child process is captured across three phases in one run:

| Phase | Signal | Required visible state | Assertions |
|---|---|---|---|
| `initial` | none | Online/connected overview or live logs | `CONNECTED` (overview) or absence of `RPC reconnecting` (logs); `TEST FIXTURE` |
| `offline` | `SIGUSR1` #1 | Offline/stale with the last known snapshot preserved; live actions disabled | `DAEMON UNREACHABLE` (overview) or `RPC reconnecting` (logs); `TEST FIXTURE` |
| `recovered` | `SIGUSR1` #2 | Recovered online after a fresh snapshot | `CONNECTED` (overview) or absence of `RPC reconnecting` (logs); `TEST FIXTURE` |

The run manifest records `transition.signal="SIGUSR1"`,
`transition.fixture_advance_signals=2`, `transition.same_process=true`,
`transition.pid` and `transition.phases=["initial","offline","recovered"]`.
The three frames therefore share one evidence conversation, not two independent
static processes.

Screens: `overview` and `logs`. Scripts:
`tests/visual/scripts/F10-overview-transition.json` and
`tests/visual/scripts/F10-logs-transition.json`.

### F14 — Node disappears while selected (one signal)

One PTY child process is captured across two phases:

| Phase | Signal | Required visible state | Assertions |
|---|---|---|---|
| `before` | none | Initial 18-node pool, selected node present | `Nodes (18)`, `Finland 3 · main`, `TEST FIXTURE` |
| `after` | `SIGUSR1` #1 | Typed `NodeRemoved` + resnapshot, 17 nodes; cursor moved to nearest survivor; production selection unchanged | `Nodes (17)`, `Finland 3 · alt`, regex `›[^\n]*Finland 3 · alt`; forbid `Nodes (18)` and `Finland 3 · main` |

The `after` frame cannot be manufactured by changing only metadata: the node
count changes, the removed row is absent, and the focused-row marker must be on
the nearest surviving node. A second signal must not remove another node; the
script sends exactly one signal, and the fixture's own tests cover the
subsequent-signal case.

Screen: `nodes`. Script:
`tests/visual/scripts/F14-nodes-transition.json`.

### Transition sizes

Capture each transition at compact `72×24`, standard `120×40` and wide
`150×70`. Compact assertions use the text the compact layout actually shows;
do not require a long message that the layout abbreviates.

## 3. F15 — tiny banner at 40×12

F15 is not exempt at any size. The real add-form modal at 40×12 must:

- keep the literal `TEST FIXTURE` label visible inside the modal;
- show the URL-validation text (`http(s) URL` or the actual contracted text);
- keep the typed URL masked.

`run_final_pngs.py` includes F15 40×12 with the same strict `TEST FIXTURE` and
URL-validation requirements as every other size. It uses
`tests/visual/scripts/F15-add-form-close.json` to close the modal with Esc
before quitting, so the capture terminates cleanly instead of waiting for a
`q` that the form consumes. `aggregate_final.py` has no expected-failure or
documented-defect override for this cell.

## 4. Required coverage

| Block | Cells | Notes |
|---|---:|---|
| Frozen scenario/screen pairs × 7 sizes × 4 themes | 868 | required; aggregate fails on any missing cell |
| Boundary widths 119/120/95/96 | extra | `--boundary`, not a substitute |
| Signal transitions | 9 runs / 24 frames | F10 overview 3×3, F10 logs 3×3, F14 nodes 2×3 |
| Representative PNGs | bounded set | F01/F05/F06/F08/F09/F15 screens at 72×24, 120×40, 150×70 plus theme overviews; includes F15 40×12 |
| Real daemon | 3 | fresh isolated run; labelled real daemon |

The frozen pairs are defined by `scripts/tui_capture/fixture_contract.py` and
`docs/redesign/FIXTURE-CONTRACT.md`. `aggregate_final.py` computes
`coverage_requirements` from that table and reports `missing_sample`; a
non-zero missing count is a failure.

## 5. Build and run

Follow `docs/redesign/capture-contract.md` §8. Summary:

```sh
TOOL=/tmp/opencode/tui-capture-venv/bin/python
OUT=docs/screenshots/redesign/final
BINARY=/tmp/opencode/kurcl-fixture-c4

$TOOL scripts/tui-capture revision --repo .
$TOOL tests/visual/scripts/build_fixture_revision.py \
  --repo . --binary "$BINARY" --out /tmp/opencode/c4 --tmp-root /tmp/opencode

$TOOL scripts/tui-capture smoke-fixtures --out /tmp/opencode/c4/smoke \
  --size 80x24 -- "$BINARY"

$TOOL scripts/tui-capture matrix --out "$OUT" --boundary \
  --themes dark,light,ansi,none --jobs 3 \
  --cell-formats text,ansi --png-formats text \
  --evidence fixture -- "$BINARY"

$TOOL tests/visual/scripts/run_final_pngs.py --binary "$BINARY" --out "$OUT" --jobs 3
$TOOL tests/visual/scripts/run_real_daemon.py --out "$OUT"
$TOOL tests/visual/scripts/aggregate_final.py --out "$OUT" --binary "$BINARY" \
  --build-record /tmp/opencode/c4/revision.json
$TOOL scripts/tui-capture validate --manifest "$OUT/manifest.json" --check-files
```

The builder exports the recorded HEAD with `git archive` into a private
temporary directory and builds there, so ignored/untracked source and `go.work`
cannot enter the binary; `GOWORK=off`, `GOENV=off` and an explicit
`GOFLAGS=-mod=readonly` replace inherited module/overlay flags while approved
cache/toolchain variables are preserved. `aggregate_final.py` is given the
build record (not the current HEAD) and cross-checks every run's
HEAD/tree/binary against it.

Do not run this full matrix as part of the tooling change itself. The parent
reviews the script/manifest contract first, then C4 regenerates once.

## 6. Acceptance gates

- Manifest has no validation issues; every required cell and transition frame
  is present; no secret/sanitization violations.
- Every fixture frame shows `TEST FIXTURE`, including F15 40×12.
- F10 has initial/offline/recovered frames from one run with two advances.
- F14 has before/after frames from one run with one advance; the after frame
  proves 18→17, removed row absent and focus on the nearest survivor.
- F15 40×12 has the banner and URL-validation text.
- Provenance records `head`, tracked tree hash, binary SHA-256, a clean source
  worktree and `build_isolation.method=git-archive` with
  `source_worktree_used=false`; user-untracked `TUI_SPEC.md`/reports are
  distinguished from dirty source files. Every run agrees on the same
  HEAD/tree/binary, and the aggregate is invoked with the build record rather
  than the current HEAD.
- The human reviewer inspects the PNGs; passing metadata is not visual
  approval.

## 7. Tooling smoke (not closure evidence)

A targeted smoke, not the matrix, was run against one binary built from the
committed revision `95d2b5c` (tree
`3df083c699a663c48ff9b18c0d511af238b3e59f`, binary SHA-256
`2f1ead2d6c4b9f79ccdefe9d466eed132eb5b09abc3559fa7ef2ed55da04763c`). The
builder exported that HEAD with `git archive` (archive SHA-256
`b0d74633db1b801dd4f4efa7b9ed6ca33ba04303f8e3709dd685a0b98856428b`, 3045
members, `source_worktree_used=false`) and built in the private export:

- 10 runs / 25 frames: F10 overview and logs at 72×24, 120×40, 150×70
  (initial/offline/recovered each), F14 nodes at the same three sizes
  (before/after), and F15 40×12;
- every run passed, `timed_out=false`, terminal restored;
- every manifest recorded the same HEAD/tree/binary hash;
- `aggregate_final.py --build-record` reported `provenance_issues: []` and
  `consistent: true` for the 10 runs (the aggregate still fails on the
  intentionally missing 868-cell coverage);
- transition runs recorded `same_process=true` with 2 signals for F10 and 1 for
  F14, and the F15 frame showed `TEST FIXTURE` plus `http(s) URL` with a masked
  value.

Artifacts are in `/tmp/opencode/c3-smoke/out` and are deliberately **not**
published into `docs/screenshots`. This smoke proves the tooling/script
contract against C1's committed fixture and the archive-isolated build; it does
not prove 868-cell coverage, the full representative PNG set, a real-daemon
capture or human visual acceptance.

## 8. Non-claims

- This document does not claim C1's live fixture behavior is implemented.
- It does not claim the historical 507-capture matrix is current.
- It does not claim a full matrix, transition frames or F15 40×12 have passed.
- It does not authorize a network request, private endpoint, real provider
  credential or new font asset.