# Endpoint routing UI evidence — fixture PTY captures

Status: **evidence regenerated at source `f682086`, validated and architect
accepted.** See [acceptance](../../reports/endpoint-routing-acceptance.md).
These images are real PTY
captures of the test-only fixture launcher, not live network sessions and not a
mockup.

Task: E5 bounded feature evidence (re-captured after the mode-footer fix). Source
revision: `f68208645492e51a33a104f7dc9ff1b3b78f9e98` (tree
`f3f04c4c3132cf30a9ed9e132011b9140cf18933`, `fix(tui): describe the effective
routing mode in footer status`, copy-only on top of `adea7c2`).

## Provenance

| Field | Value |
|---|---|
| HEAD | `f68208645492e51a33a104f7dc9ff1b3b78f9e98` |
| tree | `f3f04c4c3132cf30a9ed9e132011b9140cf18933` |
| clean source | `true` |
| fixture binary | `/tmp/opencode/k/kurcl-fixture-e5b` |
| binary SHA-256 | `a302b9e96d1b2a5e6d46737bf666e9b908ed9d296cadf4aa3bb9d69ea9687600` |
| build method | `git-archive` (private `git archive` export; source worktree not used) |
| archive SHA-256 | `68be9524a11db009e2aa575d6a222e1380f2f8cc11062c13bf1ce94b9b308982` |
| archive members | `8523` |
| Go | `go version go1.27.4-X:nodwarf5 linux/amd64` |

`build-revision.json` is the complete build record. `manifest.json` is the
portable artifact index; `index.json` is the run summary. Every one of the
18 runs records the same HEAD, tree and binary SHA-256 above.

## Coverage

18 PTY runs, 65 frames (PNG + text + ANSI). Sizes 120x40, 72x24 and
40x12; themes dark, light, ansi and none; fixtures F01 (connected),
F12 (manual disconnect) and F14 (node disappears).

| Area | Evidence |
|---|---|
| `D` endpoint diagnostic | 120x40 dark/light/ansi/none, 72x24 dark, 40x12 dark/none; DIRECT, not-proxy-health, HTTPS 443 TLS failure and HTTP 80 403 response; visible `TEST FIXTURE` label |
| Mode chooser | 120x40 dark/light/ansi/none, 72x24, 40x12; sticky/single/round-robin choices |
| Applied sticky | Overview 120x40 and 72x24; footer `Connected · automatic failover enabled` |
| Applied single | dialog, Overview, Nodes `P` pin marker + detail, Settings Selection at 120x40, 72x24 and 40x12; 120x40 footer `Connected · pinned node — no automatic fallback` |
| Applied round-robin | dialog, Overview, Nodes `M` member markers + detail, Settings Selection at 120x40 and 72x24; 120x40 footer `Connected · round-robin across verified members` |
| Disconnected intent | F12 120x40: `INACTIVE — saved while disconnected`, single pin persisted, no APPLIED claim; footer `Disconnected (manual) — proxy is not routing` |
| Pin transition | F14 120x40: draft alt, one owned-process `fixture_advance` removes main, Enter applies alt (`n-fi-3-alt`), phases exactly `before`/`after` |
| Modal lifecycle | single 120x40 session: `m` → apply single → Esc → Nodes → Enter detail → `D` → Esc → quit; also Settings `m` → Esc |

## Mode footer (f682086)

The footer/notification line follows the effective routing mode:

- single → `Connected · pinned node — no automatic fallback`
- round-robin → `Connected · round-robin across verified members`
- sticky → `Connected · automatic failover enabled` (unchanged)

At 40x12 the compact dashboard omits the notification line and shows
`Resize for full dashboard.`, so no stale sticky footer is rendered there. No
frame pairs a single/round-robin route with the old `automatic failover
enabled` string.

## Exact key flows

- Single: `m`, `↓`, `Enter` applies single with the default pin `n-fi-3-main`;
  `Esc` returns to Overview (`Routing single→single · APPLIED · pin
  n-fi-3-main`), `2` opens Nodes with the `P` role marker.
- Round-robin: `m`, `↓`, `↓`, `Enter`; `Esc` returns to Overview
  (`Routing round-robin→round-robin · APPLIED · 16 members`). There is no
  single globally active node; Nodes shows `M` member markers.
- Settings: `5`, `↓` x3 to `Selection` (compact sizes: `Enter` reveals the
  detail pane), then `m` opens the live routing dialog.
- Disconnected: `m`, `↓`, `Tab`, `↓`, `Enter` saves single as `INACTIVE`;
  the core is not started, reloaded or restarted.
- F14: on Nodes `1` to Overview, `m`, `↓`, `Tab`, `↓` drafts `n-fi-3-alt`,
  one `SIGUSR1` removes main, `Enter` applies alt, `Esc` returns.

## What this evidence does and does not claim

- Every frame is a **synthetic `TEST FIXTURE`** render. It is not live
  daemon/Mihomo/network proof. The actual local CLI → daemon → curl
  diagnostic proof is the separate E3D test suite; it is not claimed here.
- `D` on Nodes opens endpoint diagnostics; `curl` is required only for this
  feature. A missing `curl` is reported as unavailable, not as an unhealthy
  node. CLI: `kurctctl nodes diagnose <id> [--json]`.
- `m` is the TUI mode control, advertised on Overview and Settings only; on
  Nodes the diagnostic key is `D`. CLI routing syntax:
  `kurctctl routing show [--json]` and
  `kurctctl routing set sticky|single|balancer [--node <id>]
  [--expected-generation <n>]`.
  `single` persists one pin with no automatic fallback; `sticky` stays on the
  lowest healthy latency until failure; `balancer`/round-robin balances new
  connections across verified healthy members.
- No mode, health or membership update automatically reloads or restarts the
  core. An unprepared/unsupported backend remains unapplied and is shown as
  unavailable/rejected, not APPLIED.
- Website system-CA diagnostics do not test tunnel REALITY, proxy
  credentials, certificate pins or configured ALPN, and do not prove tunnel
  health. Genuine proxied health checks remain separate.
- All fixture addresses are documentation-range `198.51.100.0/24` and all
  hostnames use `.example`; there are no private endpoints, credentials or
  production data. Remaining remote endpoint pin-mismatch and baseline
  limitations are unchanged. No publishing, history rewrite or deployment is
  performed or implied.
- Visible stale/refusal/unavailable routing states are proven by the E4R unit
  tests, not by adding fake fixture guards or source flags for this capture
  set. F12 proves the disconnected `INACTIVE` intent path.
- The fixture pool is synthetic; an inactive fixture node that carries a
  historical active flag is labelled fixture and is not a live-network claim.

## Validation performed

```text
/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture validate \
  --manifest docs/screenshots/endpoint-routing/manifest.json --check-files
=> {"issues": [], "status": "pass"}
```

All 18 runs exited `code=0`, `timed_out=false`, `termios_restored=true`,
`signal=null`; every capture sanitization status is `pass`; every listed
PNG/text/ANSI file exists and the manifest has no issues. All runs agree on
HEAD, tree and binary SHA-256. F14 has exactly one `fixture_advance`
(`SIGUSR1`, `same_process=true`) and phases `["before", "after"]`.

## Reproduction

The committed drivers are `tests/visual/scripts/endpoint-routing-*.json`
(the plan plus one script per flow). Rebuild one fixture binary from the
recorded committed revision with the existing archive builder, then run the
plan. Captures must run before the JSON drivers are committed, otherwise the
builder correctly refuses an untracked-source worktree.

```sh
TMPDIR=/tmp/opencode/k PYTHONDONTWRITEBYTECODE=1 \
  /tmp/opencode/tui-capture-venv/bin/python tests/visual/scripts/build_fixture_revision.py \
  --repo . --binary /tmp/opencode/k/kurcl-fixture-e5b \
  --out /tmp/opencode/capture-feature/build-f682086

TMPDIR=/tmp/opencode/k PYTHONDONTWRITEBYTECODE=1 \
  /tmp/opencode/tui-capture-venv/bin/python - <<'PY'
import json, subprocess, sys
from pathlib import Path
repo = Path('.').resolve()
sys.path.insert(0, str(repo / 'scripts'))
from tui_capture.manifest import load_manifest, merge_manifest, tool_info
plan_path = repo / 'tests/visual/scripts/endpoint-routing-plan.json'
plan = json.loads(plan_path.read_text())
out = repo / 'docs/screenshots/endpoint-routing'
out.mkdir(parents=True, exist_ok=True)
runs = out / '.runs'; runs.mkdir(exist_ok=True)
for item in plan['runs']:
    cmd = [sys.executable, str(repo/'scripts/tui-capture'), 'capture',
        '--out', str(out), '--label', item['label'],
        '--width', str(item['width']), '--height', str(item['height']),
        '--theme', item['theme'], '--fixture-id', item['fixture'],
        '--screen', item['screen'], '--deterministic', '--evidence', 'fixture',
        '--env-mode', 'minimal', '--formats', plan['formats'],
        '--script', str(plan_path.parent/item['script']),
        '--manifest', str(runs/(item['label']+'.json')), '--no-append']
    for text in item.get('required', []):
        cmd += ['--require-text', text]
    cmd += ['--', '/tmp/opencode/k/kurcl-fixture-e5b']
    subprocess.run(cmd, check=True)
manifest = out/'manifest.json'
if manifest.exists(): manifest.unlink()
for item in plan['runs']:
    single = load_manifest(runs/(item['label']+'.json'))
    for run in single['runs']:
        merge_manifest(manifest, tool=tool_info(repo), run=run,
            captures=[c for c in single['captures'] if c['run_id']==run['id']],
            replace_label=True)
PY

/tmp/opencode/tui-capture-venv/bin/python scripts/tui-capture validate \
  --manifest docs/screenshots/endpoint-routing/manifest.json --check-files
```

## PNG index

- `endpoint-routing-balanced-F01-overview-120x40-dark/01-balanced-chooser.png` — endpoint-routing-balanced-F01-overview-120x40-dark/01-balanced-chooser (120x40, dark)
- `endpoint-routing-balanced-F01-overview-120x40-dark/02-balanced-applied.png` — endpoint-routing-balanced-F01-overview-120x40-dark/02-balanced-applied (120x40, dark)
- `endpoint-routing-balanced-F01-overview-120x40-dark/03-balanced-overview.png` — endpoint-routing-balanced-F01-overview-120x40-dark/03-balanced-overview (120x40, dark)
- `endpoint-routing-balanced-F01-overview-120x40-dark/04-balanced-nodes.png` — endpoint-routing-balanced-F01-overview-120x40-dark/04-balanced-nodes (120x40, dark)
- `endpoint-routing-balanced-F01-overview-120x40-dark/05-balanced-node-detail.png` — endpoint-routing-balanced-F01-overview-120x40-dark/05-balanced-node-detail (120x40, dark)
- `endpoint-routing-balanced-F01-overview-120x40-dark/06-balanced-settings.png` — endpoint-routing-balanced-F01-overview-120x40-dark/06-balanced-settings (120x40, dark)
- `endpoint-routing-balanced-F01-overview-40x12-dark/01-balanced-chooser.png` — endpoint-routing-balanced-F01-overview-40x12-dark/01-balanced-chooser (40x12, dark)
- `endpoint-routing-balanced-F01-overview-40x12-dark/02-balanced-applied.png` — endpoint-routing-balanced-F01-overview-40x12-dark/02-balanced-applied (40x12, dark)
- `endpoint-routing-balanced-F01-overview-40x12-dark/03-balanced-overview.png` — endpoint-routing-balanced-F01-overview-40x12-dark/03-balanced-overview (40x12, dark)
- `endpoint-routing-balanced-F01-overview-40x12-dark/04-balanced-nodes.png` — endpoint-routing-balanced-F01-overview-40x12-dark/04-balanced-nodes (40x12, dark)
- `endpoint-routing-balanced-F01-overview-72x24-dark/01-balanced-chooser.png` — endpoint-routing-balanced-F01-overview-72x24-dark/01-balanced-chooser (72x24, dark)
- `endpoint-routing-balanced-F01-overview-72x24-dark/02-balanced-applied.png` — endpoint-routing-balanced-F01-overview-72x24-dark/02-balanced-applied (72x24, dark)
- `endpoint-routing-balanced-F01-overview-72x24-dark/03-balanced-overview.png` — endpoint-routing-balanced-F01-overview-72x24-dark/03-balanced-overview (72x24, dark)
- `endpoint-routing-balanced-F01-overview-72x24-dark/04-balanced-nodes.png` — endpoint-routing-balanced-F01-overview-72x24-dark/04-balanced-nodes (72x24, dark)
- `endpoint-routing-balanced-F01-overview-72x24-dark/05-balanced-settings.png` — endpoint-routing-balanced-F01-overview-72x24-dark/05-balanced-settings (72x24, dark)
- `endpoint-routing-diag-F01-nodes-120x40-ansi/01-endpoint-diagnostic.png` — endpoint-routing-diag-F01-nodes-120x40-ansi/01-endpoint-diagnostic (120x40, ansi)
- `endpoint-routing-diag-F01-nodes-120x40-dark/01-endpoint-diagnostic.png` — endpoint-routing-diag-F01-nodes-120x40-dark/01-endpoint-diagnostic (120x40, dark)
- `endpoint-routing-diag-F01-nodes-120x40-light/01-endpoint-diagnostic.png` — endpoint-routing-diag-F01-nodes-120x40-light/01-endpoint-diagnostic (120x40, light)
- `endpoint-routing-diag-F01-nodes-120x40-none/01-endpoint-diagnostic.png` — endpoint-routing-diag-F01-nodes-120x40-none/01-endpoint-diagnostic (120x40, none)
- `endpoint-routing-diag-F01-nodes-40x12-dark/01-endpoint-diagnostic.png` — endpoint-routing-diag-F01-nodes-40x12-dark/01-endpoint-diagnostic (40x12, dark)
- `endpoint-routing-diag-F01-nodes-40x12-none/01-endpoint-diagnostic.png` — endpoint-routing-diag-F01-nodes-40x12-none/01-endpoint-diagnostic (40x12, none)
- `endpoint-routing-diag-F01-nodes-72x24-dark/01-endpoint-diagnostic.png` — endpoint-routing-diag-F01-nodes-72x24-dark/01-endpoint-diagnostic (72x24, dark)
- `endpoint-routing-disconnected-F12-overview-120x40-dark/01-disconnected-overview-default.png` — endpoint-routing-disconnected-F12-overview-120x40-dark/01-disconnected-overview-default (120x40, dark)
- `endpoint-routing-disconnected-F12-overview-120x40-dark/02-disconnected-single-chooser.png` — endpoint-routing-disconnected-F12-overview-120x40-dark/02-disconnected-single-chooser (120x40, dark)
- `endpoint-routing-disconnected-F12-overview-120x40-dark/03-disconnected-inactive-applied.png` — endpoint-routing-disconnected-F12-overview-120x40-dark/03-disconnected-inactive-applied (120x40, dark)
- `endpoint-routing-disconnected-F12-overview-120x40-dark/04-disconnected-overview-single.png` — endpoint-routing-disconnected-F12-overview-120x40-dark/04-disconnected-overview-single (120x40, dark)
- `endpoint-routing-f14-pin-transition-120x40-dark/01-before.png` — endpoint-routing-f14-pin-transition-120x40-dark/01-before (120x40, dark, phase before)
- `endpoint-routing-f14-pin-transition-120x40-dark/02-after.png` — endpoint-routing-f14-pin-transition-120x40-dark/02-after (120x40, dark, phase after)
- `endpoint-routing-single-F01-overview-120x40-ansi/01-mode-chooser.png` — endpoint-routing-single-F01-overview-120x40-ansi/01-mode-chooser (120x40, ansi)
- `endpoint-routing-single-F01-overview-120x40-ansi/02-single-applied.png` — endpoint-routing-single-F01-overview-120x40-ansi/02-single-applied (120x40, ansi)
- `endpoint-routing-single-F01-overview-120x40-ansi/03-single-overview.png` — endpoint-routing-single-F01-overview-120x40-ansi/03-single-overview (120x40, ansi)
- `endpoint-routing-single-F01-overview-120x40-dark/01-overview-sticky.png` — endpoint-routing-single-F01-overview-120x40-dark/01-overview-sticky (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/02-settings-selection-sticky.png` — endpoint-routing-single-F01-overview-120x40-dark/02-settings-selection-sticky (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/03-mode-chooser.png` — endpoint-routing-single-F01-overview-120x40-dark/03-mode-chooser (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/04-single-pin-chooser.png` — endpoint-routing-single-F01-overview-120x40-dark/04-single-pin-chooser (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/05-single-applied.png` — endpoint-routing-single-F01-overview-120x40-dark/05-single-applied (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/06-single-overview.png` — endpoint-routing-single-F01-overview-120x40-dark/06-single-overview (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/07-single-nodes.png` — endpoint-routing-single-F01-overview-120x40-dark/07-single-nodes (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/08-single-node-detail.png` — endpoint-routing-single-F01-overview-120x40-dark/08-single-node-detail (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/09-single-endpoint-diagnostic.png` — endpoint-routing-single-F01-overview-120x40-dark/09-single-endpoint-diagnostic (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/10-nodes-after-diagnostic-esc.png` — endpoint-routing-single-F01-overview-120x40-dark/10-nodes-after-diagnostic-esc (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/11-settings-selection-single.png` — endpoint-routing-single-F01-overview-120x40-dark/11-settings-selection-single (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/12-settings-routing-chooser.png` — endpoint-routing-single-F01-overview-120x40-dark/12-settings-routing-chooser (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-dark/13-settings-after-chooser-esc.png` — endpoint-routing-single-F01-overview-120x40-dark/13-settings-after-chooser-esc (120x40, dark)
- `endpoint-routing-single-F01-overview-120x40-light/01-mode-chooser.png` — endpoint-routing-single-F01-overview-120x40-light/01-mode-chooser (120x40, light)
- `endpoint-routing-single-F01-overview-120x40-light/02-single-applied.png` — endpoint-routing-single-F01-overview-120x40-light/02-single-applied (120x40, light)
- `endpoint-routing-single-F01-overview-120x40-light/03-single-overview.png` — endpoint-routing-single-F01-overview-120x40-light/03-single-overview (120x40, light)
- `endpoint-routing-single-F01-overview-120x40-none/01-mode-chooser.png` — endpoint-routing-single-F01-overview-120x40-none/01-mode-chooser (120x40, none)
- `endpoint-routing-single-F01-overview-120x40-none/02-single-applied.png` — endpoint-routing-single-F01-overview-120x40-none/02-single-applied (120x40, none)
- `endpoint-routing-single-F01-overview-120x40-none/03-single-overview.png` — endpoint-routing-single-F01-overview-120x40-none/03-single-overview (120x40, none)
- `endpoint-routing-single-F01-overview-40x12-dark/01-overview-sticky.png` — endpoint-routing-single-F01-overview-40x12-dark/01-overview-sticky (40x12, dark)
- `endpoint-routing-single-F01-overview-40x12-dark/02-mode-chooser.png` — endpoint-routing-single-F01-overview-40x12-dark/02-mode-chooser (40x12, dark)
- `endpoint-routing-single-F01-overview-40x12-dark/03-single-pin-chooser.png` — endpoint-routing-single-F01-overview-40x12-dark/03-single-pin-chooser (40x12, dark)
- `endpoint-routing-single-F01-overview-40x12-dark/04-single-applied.png` — endpoint-routing-single-F01-overview-40x12-dark/04-single-applied (40x12, dark)
- `endpoint-routing-single-F01-overview-40x12-dark/05-single-overview.png` — endpoint-routing-single-F01-overview-40x12-dark/05-single-overview (40x12, dark)
- `endpoint-routing-single-F01-overview-40x12-dark/06-single-nodes.png` — endpoint-routing-single-F01-overview-40x12-dark/06-single-nodes (40x12, dark)
- `endpoint-routing-single-F01-overview-40x12-dark/07-settings-selection-single.png` — endpoint-routing-single-F01-overview-40x12-dark/07-settings-selection-single (40x12, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/01-overview-sticky.png` — endpoint-routing-single-F01-overview-72x24-dark/01-overview-sticky (72x24, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/02-settings-selection-sticky.png` — endpoint-routing-single-F01-overview-72x24-dark/02-settings-selection-sticky (72x24, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/03-mode-chooser.png` — endpoint-routing-single-F01-overview-72x24-dark/03-mode-chooser (72x24, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/04-single-pin-chooser.png` — endpoint-routing-single-F01-overview-72x24-dark/04-single-pin-chooser (72x24, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/05-single-applied.png` — endpoint-routing-single-F01-overview-72x24-dark/05-single-applied (72x24, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/06-single-overview.png` — endpoint-routing-single-F01-overview-72x24-dark/06-single-overview (72x24, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/07-single-nodes.png` — endpoint-routing-single-F01-overview-72x24-dark/07-single-nodes (72x24, dark)
- `endpoint-routing-single-F01-overview-72x24-dark/08-settings-selection-single.png` — endpoint-routing-single-F01-overview-72x24-dark/08-settings-selection-single (72x24, dark)
