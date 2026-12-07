# Routing mode UI — implementation and fix evidence

Status: **IMPLEMENTED** (ready for parent-owned independent integrated review)

- Task: E4R, routing-control subset of Task 4
- Dispatch base: `91a3e48` (`fix(tui): sanitize untrusted diagnostic summary fields`)
- Current base when implemented: `b4a452d` (`fix(routing): invalidate balanced
  rounds on health membership reconcile`, the E3R balanced-round fix). E4R
  consumed the frozen E3R wire contract and did not edit any E3R file.
- Implementation commit: `c0707f99143089180a1a440ad45dbafd1e6541b1`
  (`feat(tui): add visible live routing mode controls`)
- Report commit: this `.wf/E4R-report.md` commit
- Work directory: repository root, `TMPDIR=/tmp/opencode/k`
- Writable paths used only: `internal/tui/**` (code, tests, goldens,
  test-only fixture client) and this report. No backend/proto/`pkg/client`/
  scripts/docs/ledger edits. User files `TUI_SPEC.md` and `fixture` remain
  untracked and untouched. Uncommitted daemon work from the E3R worker was
  preserved and not staged.

## Implemented surface

### Neutral viewmodel projection (`internal/tui/viewmodel`)

- Added `RouteMode`, `RouteApplyState`, `RoutingView` and
  `DaemonView.Routing`.
- `ProjectRouting` preserves additive fields: configured/effective mode,
  generation/effective generation, apply state, reason, pinned/active ID,
  balanced members, supported modes, live-membership flag, support and
  capability reason.
- An absent routing status (older daemon) projects as legacy **sticky** with
  `Present=false`, `Legacy=true`, `Supported=false`; no live-control capability
  is claimed. A present status with an unspecified configured mode is also
  treated as legacy sticky.
- `NodeView.BalancedMember` and `NodeView.Pinned` are projected from the
  additive node fields and stay independent of `Active`. In balanced mode the
  snapshot projection suppresses any node-level active flag and never
  fabricates a globally active node.

### Keymap and actions (`internal/tui/keymap`, `pages`)

- Typed `ActionRouteMode` (`route.mode`), key `m`, label `m`, description
  `routing mode`, page scope.
- Registered on Overview and Settings only. `D` remains the Nodes diagnostic
  action; `d` remains subscription remove; `m` is not advertised on Nodes.
- `ModalRouteMode` kind and `pages.OpenRoutingMode` typed root action.

### Root-owned dialog and async apply (`internal/tui/routing.go`)

- `m` on Overview or Settings Selection opens a root-hosted `routingModal`;
  Settings first selects the Selection category. No RPC is performed on open.
- Mode choices explain sticky (lowest healthy latency until failure), single
  (persistent pin, no fallback, rejects on pin failure) and round-robin
  (balance new connections, no single globally active node).
- Single chooser lists only enabled/eligible imported nodes with sanitized
  names, stable IDs and health. It defaults to the current pin, then the
  verified active node, otherwise requires an explicit choice. Cursor movement
  is only a draft; no production pin changes until apply succeeds.
- The snapshot routing generation captured at dialog open is the
  `expected_generation` CAS value. The typed request carries only mode, optional
  pinned ID and optional expected generation.
- Apply is asynchronous in a `tea.Cmd`; `Update` never blocks or starts a nested
  program. A monotonic dialog/request ID binds every result. Esc, Ctrl+C and
  quit cancel the request; late results are ignored and cannot reopen a dialog.
- After success the typed response is projected immediately, node roles and
  cached detail roles are updated, and a forced fresh snapshot request is
  issued. This prevents a stale pre-change snapshot/tick from reverting the
  just-applied mode. A routing-generation guard in the open dialog also rejects
  older snapshots.
- Stale CAS shows `STALE — routing changed; nothing was applied` and stays
  unapplied. Only an explicit `r` re-captures the latest generation and retries;
  nothing retries automatically.
- Pending/applying shows `PENDING` and never claims APPLIED/CONNECTED.
  Disconnected saves show `INACTIVE` and state that the intent applies on the
  next explicit connect; the core is not started, reloaded or restarted.
- Legacy clients (no `RoutingAPI`), servers without routing capability, and
  refused/unavailable applies show an explicit `UNAVAILABLE`/`REJECTED` reason
  and make no lower-level core/CLI call.
- No mode/health path calls `Reload`, `RestartCore`, `Connect` or `Reconnect`.

### Overview

- Connection hero, compact hero, plain/minimal view and pool summary show the
  live configured/effective mode and apply state even while disconnected; RPC
  offline is marked stale.
- Single shows the stable pin ID (plus the active node name where applicable);
  round-robin shows the member count and never one globally active node.
- The active-node check panel becomes `Member checks` in balance and explains
  that per-member checks are on Nodes. No fake active check result is shown.
- Sticky default stays recognizable as `sticky` / legacy sticky.

### Settings Selection

- Selection now shows a `Live routing policy` block: configured/effective mode,
  apply state, generation, pin/member count, active-or-none, live membership,
  backend support/reason, and apply reason.
- Removed the unconditional `Sticky lowest latency (built-in)` label.
- Retained YAML selection fields are labelled `Bootstrap strategy (YAML)` and
  explicitly described as bootstrap/restart-only.
- `m` is advertised and opens the live dialog; `L` validate/reload and `C`
  explicit restart remain distinct and are never automatic.

### Nodes

- Added a dedicated one-cell routing role marker before the data columns:
  `M` for balanced member, `P` for persistent pin. It is independent of focus,
  active selection, health and the name cell, and appears only when a role
  exists; the footer legend `M member · P pin` explains it.
- Detail pane shows `Balanced member` and `Pinned` fields with full wording.
- A removed/unavailable pin raw ID remains visible in Overview, Settings and the
  dialog as `<id> (not in pool)`.

## Fixture

`internal/tui/fixtures.Client` now deterministically implements
`client.RoutingAPI` (test-only). It validates typed mode/pin, enforces the
expected-generation CAS, updates fixture-only routing status/node roles and
records every request via `RoutingCalls()`. Fixture snapshots now report a
supported sticky default (or INACTIVE for F12). No frozen F01–F15 ID, capture
script or production data was changed; no real endpoint/credential was added.

## TDD coverage

New/updated tests:

- `internal/tui/viewmodel/routing_test.go`
  - configured/effective/generation/member/pin/supported projection
  - absent and zero-mode legacy sticky without claimed capability
  - node balanced/pin roles independent of active
  - balanced snapshot has no fake active selection
- `internal/tui/fixtures/routing_test.go`
  - deterministic single and round-robin apply, generation increments, node
    role flags, selection cleared in balance
  - stale CAS returns typed resync, disconnected apply is INACTIVE
  - invalid/disabled pin rejected, routing calls recorded
- `internal/tui/routing_test.go`
  - `m` keymap/hints on Overview and Settings, not Nodes
  - dialog open from Overview and Settings Selection, no apply RPC on open
  - single apply sends typed mode + pin + expected generation 1; no
    Connect/Reconnect/Restart/Reload calls
  - round-robin apply sends no pin; no fake active node; Overview `Member
    checks`; Nodes member badge/legend
  - stale CAS stays unapplied, explicit `r` retries with the newer generation
  - disconnected F12 save is INACTIVE and remains disconnected
  - legacy client without RoutingAPI shows visible unavailability and is never
    called
  - draft survives a live clock tick
  - PENDING while applying, navigation stays responsive, Esc cancels, late
    result cannot reopen the dialog
  - 40x12/72x24/120x40/150x70 across dark/light/ANSI256/ANSI16/no-color bounds,
    plain labels, no ANSI in no-color
  - routing dialog then Nodes `D` diagnostic then Esc proves shared modal-stack
    lifecycle
  - pin role badge is independent of cursor movement; node detail explains it
  - removed pin raw ID remains visible in Overview and Settings
- Updated goldens only for the intentional Overview routing line and Nodes
  routing-role/detail fields.

## Verification

Run at `c0707f9` (TUI-only commit) on base `b4a452d`:

```text
TMPDIR=/tmp/opencode/k go test ./internal/tui/... -count=1          PASS
TMPDIR=/tmp/opencode/k go test -race ./internal/tui/... -count=1    PASS
TMPDIR=/tmp/opencode/k go vet ./internal/tui/...                    PASS
gofmt -l internal/tui                                               empty
TMPDIR=/tmp/opencode/k go test ./... -count=1                       PASS
```

The full-tree pass includes the accepted E3R fix and the uncommitted E3R
worker's daemon files; E4R staged/committed only `internal/tui/**`.

## Actual PTY smoke (committed fixture binary)

Binary: `/tmp/opencode/k/kurcl-fixture` built from `internal/tui/cmd/fixture`
at `c0707f9`; real PTY via `scripts/tui_capture.pty_session`; F01, overview,
dark, 100x30, `KURCL_FIXTURE=1`.

Exact keyboard sequence and observed evidence:

1. Wait for `CONNECTED`.
2. `m` → wait for `Routing mode`.
3. `↓` → wait for `Pinned node` (Single node selected; default pin
   `n-fi-3-main`).
4. `Enter` → wait for `effective route verified live`.
5. `Esc` → wait for `Routing single` (Overview:
   `Routing single→single · APPLIED · pin n-fi-3-main`).
6. `2` → wait for `Node pool`; wait for `P pin`.
   Observed row: `›●P Finland 3 · ma ...` (dedicated P role marker), footer
   `18 matching / 18 total · M member · P pin`, detail
   `Pinned yes — persistent single-mode pin`.
7. `Enter` → wait for `D DIRECT diagnostic` (node detail).
8. `D` → wait for `Endpoint diagnostic`, then `COMPLETE`.
9. `Esc` → wait for `Node pool`.
10. `q` → exit.

Exit evidence: `code=0`, `signal=None`, `timed_out=False`,
`termios_restored=True`, `alt_exit_seen=True`.

The PTY smoke proves `m` → apply → visible single-mode badge/detail and the
shared modal stack (`Esc` closes routing, `D` opens the diagnostic, `Esc`
returns to Nodes) in the real terminal program.

## Limitations / notes

- The PTY run is deterministic fixture evidence, not a live daemon/Mihomo
  integration. Runtime routing acceptance remains with the E3R fix review and
  the parent's integrated E5 gate.
- The dialog's mode/pin choices are fixture-driven in tests; no fake production
  endpoint or credential was added.
- Balanced membership is not persisted by design (E3R); the UI renders the
  daemon's typed status only.
- The known backend B1 issue remains owned by the E3R fix; this report does not
  claim its acceptance. E4R did not edit or reimplement any backend logic.

## Round 1 review fixes (local report; not re-committed)

Base for this round: `5e1868f` (`fix(routing): enforce loaded-only policy
reconcile without auto reload`, backend B2). Fix commit: this round's TUI-only
commit (see handoff). The accidental `.wf/E4R-report.md` commit `a083354` is
left in history for the parent to untrack; this report is updated locally only.

**Blocking finding — draft pin silently retargeted by index.** The dialog kept
the explicit draft pin as `pinIndex` into a rebuilt node list. F14 removes the
node at index 0 while the user had drafted alt at index 1; after the rebuild the
same index pointed at a different node, so Enter applied the wrong pin.

Fix: the draft is now bound to a stable ID (`draftPinID`), not an index.
`rebuildPinSelection` re-resolves the cursor from that ID in **both** the normal
and the stale-generation early-return branches of `SetSnapshot`. If the drafted
node disappeared, the cursor becomes unresolved (`-1`), a visible
`Draft pin <id> is no longer available — choose another node` message is shown
(inline and in the status block, with the status block scrolled into view), and
`requestApply` refuses until the user explicitly chooses another node. It never
falls back to another node at the same index or to the live current pin. The
captured `expectedGeneration` CAS and explicit-only retry behavior are unchanged.

New red→green tests:

- `TestRouteModeDraftPinStableIDSurvivesNodeRemoval` (F14: draft alt stays alt
  after index-0 removal; Enter applies `n-fi-3-alt`, not `n-nl-1`).
- `TestRouteModeRemovedDraftPinBlocksApply` (F14: drafted main disappears →
  cursor `-1`, warning visible, Enter makes no RPC).
- `TestRoutingDraftPinStableIDInStaleGenerationBranch` (same re-resolution and
  removal clearing through the stale-generation early return).

**Nonblocking UI clarity fixes (minimal):**

- Nodes detail uses short `Member` / `Pinned` labels and no longer renders a
  `Routing role` row when a node has no role (removes the 11-cell label cut and
  the extra row). Table role badge geometry covered by
  `TestTableRoleMarkerGeometry` (M/P marker, no width overflow, all themes).
- Overview `Sources` no longer appends `routingShort` (which truncated
  `INACTIVE` to `IN`); the routing mode/state is already shown in the hero.
- Settings Selection header/footer now read `Config read-only · live routing`
  (and the footer adds `m live routing`) instead of a bare `Read-only`, while
  other categories keep their read-only wording.
- `Resize` is a no-op when the geometry is unchanged, and `SetSnapshot` only
  repositions the viewport when the selection cursor actually changes. This
  fixes the 40x12 regression where every tick/render scrolled an apply result
  out of view; regression test `TestRouteModeViewportPreservedOnUnchangedTick`.
- Added `TestRouteModeServerUnsupportedRefuses` for a server that reports
  routing but not live support (visible refusal, no RPC).

Re-verified after the fixes:

```text
TMPDIR=/tmp/opencode/k go test ./internal/tui/... -count=1       PASS
TMPDIR=/tmp/opencode/k go test -race ./internal/tui/... -count=1 PASS
TMPDIR=/tmp/opencode/k go vet ./internal/tui/...                 PASS
gofmt -l internal/tui                                            empty
TMPDIR=/tmp/opencode/k go test ./... -count=1                    PASS
```

PTY smoke (committed fixture binary, real PTY, F14 overview dark 100x30,
`KURCL_FIXTURE=1 KURCL_FIXTURE_ID=F14`):

- `m` → `↓` → `Tab` → `↓` selects draft `n-fi-3-alt`; `fixture_advance`
  (SIGUSR1 removes node index 0) → selected row still `Finland 3 · alt
  (n-fi-3-alt)`; `Enter` → `Pinned: Finland 3 · alt (n-fi-3-alt)` (applied alt,
  not Netherlands). `Esc` then `q` → `code=0 timed_out=False
  termios_restored=True alt_exit_seen=True`.
- `m` → `↓` → `Tab` → `↓` → `↑` selects draft `n-fi-3-main`; `fixture_advance`
  removes it → `no longer available` warning visible and no pin row selected;
  `Enter` → still `no longer available`, no `APPLIED`; `Esc` `q` → clean exit.
