# TUI redesign — progress ledger

Status: **Implementation, independent reviews and architect visual acceptance
complete.** See `ACCEPTANCE.md`. This is the architect-owned coordination ledger.
Current closure work below supersedes the older phase-checkpoint notes.
An item is `DONE` only with linked tests, review, or reproducible evidence.

## Current acceptance closure — 2026-12-06

Baseline: `6ef1acc` (source baseline `6152e03`). Preserve the user-owned
`TUI_SPEC.md`, existing review reports, and untracked permanent regression tests.
No remote credential changes, daemon/core redesign, or history rewrites.

| Card | Outcome / scope | Dependencies | State / owner |
|---|---|---|---|
| C1 | Real PTY F10 offline-to-online and F14 node-removal transitions; visible tiny-screen fixture banner; commit the two existing permanent TUI regression tests | — | DONE / `7368f0d`, `725fb38`; accepted through C3/C4; `closure-fixtures.md` |
| C2 | Capture-script transition controls and assertions; remove the F15 exclusion; maintain strict provenance checks | — | DONE at `c8cf412`; C3 approved; architect Python suite 117 PASS |
| C3 | Independent review of C1/C2 at their exact integrated revision | C1, C2 | APPROVED at `c8cf412`; `reviews/acceptance-closure-review.md` |
| C4 | HEAD-exact full size/theme matrix and actual-daemon captures; architect image inspection | C3, C7 | DONE `b0ca091` from reviewed `3060193`; 868 required + 496 boundary PASS; architect inspected representative PNGs |
| C5 | Fresh full gates, evidence/README/status reconciliation and scoped artifact commits | C4, C6, C7 | DONE / architect; `ACCEPTANCE.md`, final build/test/vet/race PASS, Python117 PASS, manifest zero issues |
| C6 | Diagnose fresh standby scheduler race-run failure without changing frozen capture source | — | DONE `abf583d`; test-only; independent approval; fresh full normal/race/vet/build/pinned-core PASS after integration |
| C7 | Real-daemon missing-core traffic capability must agree with typed Diagnostics, never label supported-but-unavailable as unsupported | — | DONE `3060193`; independent APPROVED `reviews/traffic-capability-review.md`; architect full build/test/vet/race/module/pinned-core PASS |

Shared contract: the dedicated fixture binary may handle `SIGUSR1` solely to
advance F10/F14 test-client phases. The PTY driver may send this signal only in
validated fixture-evidence mode. Phase changes must flow through real client
responses/events and the production Update/View loop, not direct rendered-state
mutation. Capture both sides with text/event assertions, without timing-only
claims. Production `kurctctl` must not install this signal handler.

Tiny-screen decision: preserve a one-row **generic option banner** in the root
modal canvas when `Options.Banner` is set, resizing the fullscreen modal into the
remaining rows. This preserves the existing strict in-terminal fixture-label
contract; it must not change ordinary production modal layout.

Review policy: one scoped independent review after C1/C2, then regenerate
evidence from a committed source revision. Do not relabel old captures as new.
All commits use `git commit --only` with explicit owned paths. The old
24 MB `fixture` binary is not source and must never be staged.

Architect-run verification during C3 (source revision `64ce6e6`; the following
`f8c0965` changes documentation only):

- `go build ./cmd/kurcld ./cmd/kurctctl`: PASS.
- `go test -count=1 -timeout 240s ./...`: PASS.
- `go vet ./...`: PASS.
- `go test -race -count=1 -timeout 300s ./...`: PASS.
- Python visual-tool tests: 106 PASS.
- Verified pinned archive SHA-256
  `223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc`;
  actual binary reports Mihomo v1.19.34.
- `MIHOMO_BINARY=/tmp/opencode/kurcl-stage2/mihomo go test -race -count=1
  -timeout 240s ./internal/core/mihomo`: PASS.

These are implementation gates, not visual acceptance. C4 must still regenerate
and inspect evidence; C1/C2 targeted PTY smoke does not replace the full matrix.

Additional architect gates from isolated `git archive f8c0965` export:
`go mod verify` PASS; pinned protoc 36.1 regeneration matches `api/gen` exactly;
staged `make install` PASS with executable modes 0755, unit mode 0644 and
`ExecStart=/usr/local/bin/kurcld`. Both installed version subcommands report the
staged version and commit. No host installation or service activation occurred.

Fresh frozen-revision `c8cf412` run during C4: build, normal full tests, vet,
module verification and pinned-core race integration PASS. Full `-race` run
FAILED `internal/healthcheck.TestSchedulerStandbyIntervalIsNotSuspend`:
`generation changed on a normal standby interval: 1 -> 2`.
Log: `/tmp/opencode/kurcl-c8cf-race-tests.log`.
Do not supersede this failure with the earlier successful race run.
C6 diagnosis is required before final acceptance; no source changes while
C4's committed-revision capture is running.

C6 is integrated as `abf583d`; full race checks passed afterward.
C7 `3060193` corrects typed traffic support after version-detection errors and
renders unknown/error availability explicitly. Architect fresh full tests,
race tests, build, vet, module verification and pinned-core integration PASS.
An isolated archive of `3060193` regenerates identical proto bindings and passes
staged install with correct modes, version output and service ExecStart.
No host install/service activation occurred. Final capture regeneration must
use the reviewed C7 source rather than retain the incorrect real-daemon frame.

Date: 2026-12-06
Baseline: `1c671d9`; client `kurctctl`; `TUI_SPEC.md` is user-owned and remains
untouched (its `curclctl` spelling is stale and must not be reintroduced).
Owner labels are roles from the work order, not new subagents.

Legend: `DONE` evidence exists · `WIP` in progress · `TODO` not started ·
`BLOCKED` waiting on a named dependency · `N/A` genuinely not applicable (must
state why).

---

## 0. Phase ledger

| ID | Phase | Owner | Status | Evidence |
|---|---|---|---|---|
| P0 | Audit, design, API contract, plan, ledger | audit/design lead | DONE | this commit; `AUDIT.md`, `DESIGN.md`, `API-CONTRACT.md`, plan |
| P1 | Foundation: theme/layout/shell/components/keymap | architect | CODE / REVIEW COMPLETE | `reviews/foundation-review.md` |
| P2 | API projection/diagnostics/log independence/subscription edit | architect | CODE / REVIEW COMPLETE | `reviews/api-review.md`; native-counter traffic and coherent snapshot regressions |
| P3 | Overview + Nodes | architect | CODE / REVIEW COMPLETE | `reviews/root-review.md`; final live-fixture evidence still C1/C4 |
| P4 | Subscriptions | architect | CODE / REVIEW COMPLETE | `reviews/subscriptions-review.md`; final tiny-screen fixture evidence still C1/C4 |
| P5 | Logs + Settings/Diagnostics | architect | CODE / REVIEW COMPLETE | `reviews/logs-settings-review.md` |
| P6 | Verification, perf, screenshots, docs | architect | DONE | C1–C7 and `ACCEPTANCE.md`; old 506/507 matrix superseded |

Phase gates:

- [ ] P1 tests/goldens pass.
- [ ] P2 proto/domain/daemon/rpc/client tests pass; version-gate + log
      independence evidence recorded.
- [ ] P3 F01–F07/F12–F14 pass; 5k benchmark recorded.
- [ ] P4 F08/F09/F15 pass; keep-secret/revision tests pass.
- [ ] P5 F06/F07/F10/F11/F13 pass; daemon logs visible with core stopped.
- [ ] P6 §15 + F01–F15 + sizes/themes/boundaries/perf/screenshots complete.
- [ ] `go build`, `go test`, `go test -race`, `go vet` pass.
- [ ] README/docs updated; no secrets; user files untouched.

### Implementation status snapshot (not a phase sign-off)

At the time of this Phase 0 commit, concurrent workers had already added:

```text
docs/redesign/foundation-contract.md          P1 contract
docs/redesign/API-IMPLEMENTATION-CONTRACT.md  P2 contract
docs/redesign/HYSTERIA-CONTRACT.md            parallel owner
docs/redesign/PAGE-CONTRACT.md                P3 contract (Huh adapter)
docs/redesign/FIXTURE-CONTRACT.md             P3 fixture contract
internal/tui/{theme,layout,components,keymap} P1 code
internal/tui/{viewmodel,pages}                P3 projection/contract code
internal/core/diagnostics.go                  P2 domain
internal/daemon/{diagnostics,operations}.go   P2 domain
api/proto/kurcl/v1/*.proto + generated Go     P2 wire
migrations/0004_tui_projection.sql            P2 storage
scripts/, tests/visual/                       P6 harness start
```

This ledger marks those as `WIP`, not `DONE`: their own phase gates and the
full acceptance matrix were not verified by this audit task. Do not claim a
phase complete from file presence alone.

### P3 page contract checkpoint (2026-12-06)

`DONE` (contract only; pages not implemented yet):

- `docs/redesign/PAGE-CONTRACT.md` is frozen for parallel page work: exact
  `pages.Page`/`Deps`/`Modal`/`FormAdapter`/action types, root ownership,
  key-routing order, modal stack, Huh v2.0.3 form adapter decision, and the
  fixture boundary.
- `docs/redesign/FIXTURE-CONTRACT.md` is frozen: env/flags, F01–F15 screen/
  theme/dimension/input matrix, fixture package API, separate
  `internal/tui/cmd/fixture` launcher, no production import.
- `internal/tui/viewmodel` compiles: immutable `Snapshot` plus `Project`,
  `ProjectNodeDetail`, `ProjectConfig`, `ProjectLogEntry`,
  `ProjectTrafficSample`, `ChecksFor`. Tests: `go test
  ./internal/tui/viewmodel/...`.
- `internal/tui/pages` compiles: `Page`, `Deps`, `Clock`, `Client`,
  `ExtendedAPI`, `Modal`, `FormAdapter`, `FormModal`, `OpMessage`, and every
  root action message. Tests: `go test ./internal/tui/pages/...`.
- `internal/tui.Client` is now a type alias for `pages.Client`; the public
  `tui.Run(ctx, Client) error` entry point is unchanged and `cmd/kurctctl`
  still builds.
- Evidence: `go build ./internal/tui/... ./cmd/kurctctl`; `go test
  ./internal/tui/viewmodel/... ./internal/tui/pages/... ./internal/tui`.

Next: replace the root presentation (shell, session, modal host, commands) and
implement Overview + Nodes against this contract. Subscriptions and
Logs/Settings workers can start from the frozen contract without editing root.

### P3 root + Overview/Nodes progress (2026-12-06, later)

`DONE` (scoped, evidence in `docs/redesign/root-pages-report.md`):

- Root presentation replaced: `app.go`, `session.go`, `commands.go`,
  `messages.go`, `options.go`, `render_once.go`, `support.go`, `format/`.
  Old god model/render files deleted; `Run(ctx, Client)` preserved.
- Overview implemented (state-specific hero, pool denominators, typed checks,
  real-only traffic with gaps, activity, safe compact mode).
- Nodes implemented (responsive table, stable-ID cursor, independent active
  marker, search/filter/sort menus, detail pane, select/test/enable/add with
  confirmations and exact blocked reasons, 5k-node benchmarks).
- Root modal host: origin tracking, focus restore, single `Result()` dispatch
  (root action → `PageMessage` → origin page), root-owned `MutationResult`
  delivery to the top modal (fixes forms needing a keypress and the Logs filter
  result being dropped).
- Fixtures F01–F15 + deterministic fake client + `cmd/fixture` launcher with
  `--render-once`; boundary test: only the launcher imports fixtures.
- `go build ./internal/tui/... ./cmd/kurctctl`, `go test ./internal/tui/...`,
  `go test -race` (tui/overview/nodes/fixtures/viewmodel), `go vet` pass.

Visual-review fixes (hero facts, 100×30 two-pane, bounded activity, Nodes
compact/list columns, full pool categories, Overview header/footer, check
semantics, right-aligned latency) are recorded in
`docs/redesign/root-pages-report.md` §10.

Not done here: whole-tree `go build ./...` is blocked by `internal/daemon/ops.go`
(API worker WIP); `pages/subscriptions` should drop its duplicate
`MutationResult` forwarding; PTY screenshots belong to the screenshot worker.

---

## 1. `TUI_SPEC.md` §15 definition-of-done checklist (every bullet)

| ID | Requirement | Status | Evidence required |
|---|---|---|---|
| D1 | Every page uses the shared header, focus treatment, bottom-aligned contextual footer | TODO | P1 shell tests + P3–P5 page screenshots |
| D2 | Overview has dominant connection/status panel, useful pool, three-check info, accurate traffic/activity states | TODO | P3 F01/F02/F03/F04/F06/F07/F12/F13 |
| D3 | The actual screenshot failure (four imported XHTTP nodes, none loadable, stopped core) shows a typed diagnostic reason and next steps, not four unexplained UNKNOWN rows | TODO | P2 version-gate + P3 F05; real PTY capture |
| D4 | Nodes show cursor independent of active node, responsive columns, details, search/filter/sort, test/select | TODO | P3 tests + screenshots |
| D5 | Subscriptions support add and management in TUI with validated forms and recoverable errors | TODO | P4 tests + screenshots |
| D6 | Daemon logs remain visible when core is stopped; unsupported vs unavailable distinct | TODO | P2 log independence + P5 F06 |
| D7 | Settings default to structured categories; raw redacted YAML secondary; complete compatibility errors inspectable | TODO | P5 tests + screenshots |
| D8 | All visible controls work, are disabled with a reason, or are explicitly read-only; no placeholders | TODO | P1–P5 control audit test |
| D9 | Real Bubble Tea v2, Bubbles v2, Lip Gloss v2 used; Huh v2.0.3 embedded for complex forms; charts via Lip Gloss sparkline | DONE (decision) / WIP (impl) | `AUDIT.md` §9; `PAGE-CONTRACT.md` §8; P1/P4 compile checks |
| D10 | All resize/focus/text-input/error/async/security/stream tests pass; no output exceeds measured bounds | TODO | P6 full suite + size matrix |
| D11 | Screenshots demonstrate connected, no-loadable-nodes, nodes, subscriptions, add form, logs, settings/diagnostics at standard/wide + compact; fixture captures labeled | TODO | P6 `docs/screenshots/*` |
| D12 | Closing TUI does not stop/disconnect `kurcld`; no proxy-core imports cross into UI | TODO | P3/P6 tests; boundary test |
| D13 | README documents launch, keybindings, dependency choices, fixture/screenshot reproduction, limitations | TODO | P6 README update |

---

## 2. Required fixtures F01–F15

Each fixture must render on the relevant page(s), use real projection types,
deterministic timestamps/size/theme, and have a golden/semantic assertion.
“Screenshot” means a real PTY capture, fixture-labeled.

| ID | Scenario | Expected visible result | Status | Owner/phase |
|---|---|---|---|---|
| F01 | Connected, 18 nodes, 2 subscriptions | Active node, real checks/latency, endpoint, traffic, pool summary | TODO | P3 |
| F02 | Initial connection, partial test progress | Phase + true progress, no false CONNECTED | TODO | P3 |
| F03 | Primary failed, fallback passed | DEGRADED but connected, no auto-switch | TODO | P3 |
| F04 | Active node fails both checks | FAILOVER phase, candidate progress, next attempt | TODO | P3 |
| F05 | Four VLESS/XHTTP nodes imported, none loadable | Count breakdown, precise compatibility/version reason, no fabricated ping | TODO | P2+P3 |
| F06 | Core stopped, daemon alive | Daemon logs visible; core traffic unavailable (not unsupported unless proven) | TODO | P2+P5 |
| F07 | Core missing/invalid version | Actual binary/version detection error + route to diagnostics | TODO | P2+P5 |
| F08 | No subscriptions | First-run add-subscription affordance | TODO | P4 |
| F09 | Refresh failed, old snapshot valid | Prior count preserved, attempt/error + last success | TODO | P4 |
| F10 | RPC disconnected then reconnects | Stale state, disabled live actions, clean resync | TODO | P5/P6 |
| F11 | Long names/errors, Unicode | No overflow, full details accessible, safe clipping | TODO | P6 |
| F12 | Manual disconnect | Desired state manual-off, no auto-connect claim | TODO | P3 |
| F13 | Traffic not implemented by adapter | Explicit unsupported state, other dashboard sections unaffected | TODO | P3/P5 |
| F14 | Node disappears while selected | Stable cursor recovery, no accidental connection change | TODO | P3 |
| F15 | Add/edit form pending or validation error | Focus, preserved safe draft, no token leak | TODO | P4 |

Fixture quality gates:

- [ ] Fixtures are imported only by tests/screenshot harness (boundary test).
- [ ] No network, private tokens, real provider URLs, UUIDs, or credentials.
- [ ] Deterministic clock; no random data; no animation-dependent output.
- [ ] Each fixture has a golden text snapshot + semantic style assertion.
- [ ] Each fixture renders at its page’s standard and compact sizes.

---

## 3. Size matrix

Every relevant screen must be captured/tested at all seven sizes. Assert:
total display width ≤ terminal width; total height ≤ terminal height; footer
reachable; no mandatory action hidden; modal fits or scrolls; no negative
widget size; no broken grapheme.

| ID | Size | Status | Evidence |
|---|---|---|---|
| S1 | 60×18 | TODO | geometry test + screenshot |
| S2 | 72×24 | TODO | geometry test + screenshot |
| S3 | 80×24 | TODO | geometry test + screenshot |
| S4 | 100×30 | TODO | geometry test + screenshot |
| S5 | 120×40 | TODO | geometry test + screenshot |
| S6 | 150×70 | TODO | geometry test + screenshot |
| S7 | 40×12 (extreme safe mode) | TODO | geometry test + screenshot; footer reachable |

Per-size page coverage:

- [ ] Overview, Nodes, Subscriptions, Logs, Settings at S1–S7.
- [ ] Add/edit modal at S1–S7 (full-screen fallback below 60×18).
- [ ] Confirm dialog and help overlay at S1–S7.
- [ ] Resize while editing a URL/search field (no lost text, no key theft).

---

## 4. Breakpoint boundaries

| ID | Transition | Status | Evidence |
|---|---|---|---|
| B1 | width 119→120 (Standard→Wide; detail pane appears; columns reallocate; rows rebuild) | TODO | table/field consistency test + screenshot pair |
| B2 | width 95→96 (Compact→Standard; columns/split policy change) | TODO | test + screenshot pair |
| B3 | height 35→36 (Normal→Tall; activity/chart appears) | TODO | test |
| B4 | height 23→24 (Short→Normal; footer 1→2 lines) | TODO | test |
| B5 | height 17→18 (Safe→Short) | TODO | test |
| B6 | resize with detail open (no header/row field mismatch) | TODO | regression test for the reproduced bug |

---

## 5. Theme matrix

| ID | Theme | Status | Evidence |
|---|---|---|---|
| T1 | Dark truecolor | TODO | golden + semantic style test |
| T2 | Light truecolor | TODO | golden + contrast/semantic test |
| T3 | ANSI-16/256 fallback | TODO | golden; no truecolor assumptions |
| T4 | ASCII/no-color (`NO_COLOR`, `TERM=dumb`) | TODO | golden; zero ANSI bytes; focus/active/status readable |

Theme acceptance:

- [ ] Focused row distinguishable from active node without color.
- [ ] Status understandable by word/symbol only.
- [ ] Inactive tabs readable (not dim-only).
- [ ] No gradients; no patched-font requirement; no flag emoji dependency.
- [ ] Theme detection covers explicit config, background query, `NO_COLOR`,
      `TERM=dumb`, and truecolor vs 256-color.

---

## 6. Functional interaction tests (`TUI_SPEC.md` §13, all 12)

| ID | Test | Status | Evidence |
|---|---|---|---|
| X1 | Tab switching/focus restoration; modal consumes navigation; typing `q/c/R/1` in URL/search does not quit/connect/refresh/switch | TODO | keymap + page tests |
| X2 | Moving selection never changes production; explicit select does; cursor restored by ID after sort/events | TODO | Nodes tests |
| X3 | Node test async, does not change active node; incompatible node reports exact reason | TODO | Nodes tests |
| X4 | Add subscription validates URL, retains input on recoverable failure, clears sensitive buffers, closes only on accepted/completed result | TODO | Subscriptions tests |
| X5 | Refresh one/all and disable/remove use correct targets/confirmations; failed refresh preserves rows; dedup respected | TODO | Subscriptions tests |
| X6 | Log follow/pause/filter: no jump while paused; daemon logs survive core stop; bounded ring; clear reconnect | TODO | Logs tests |
| X7 | Settings drafts do not mutate applied config; invalid/stale revision shows conflict; disruptive changes confirm | TODO | Settings tests |
| X8 | RPC connected ≠ proxy connected; primary fail + fallback success = degraded; no-available never shows fake endpoint | TODO | Overview tests |
| X9 | Lost stream/stale events: revision gap resyncs; old response cannot overwrite newer; contexts canceled on exit/reconnect | TODO | Session tests |
| X10 | Quit TUI while daemon connected: SOCKS5 continues; no Disconnect RPC | TODO | PTY test + fake client call log |
| X11 | Sanitization: malicious CSI/OSC/multiline/token-like text cannot alter terminal or leak | TODO | Sanitizer + render tests |
| X12 | `go test ./...`, `go test -race ./...`, `go vet ./...`, lint; document skips; benchmarks recorded | TODO | P6 logs |
| X13 | Huh form compiles behind `pages.FormAdapter`/`tea.Model` wrapper; no nested `tea.Program`; root does not import Huh | TODO | `internal/tui/forms` compile + boundary test |
| X14 | Masked URL contains no secret; reveal/hide re-fetches current focused field, preserves focus, and rebuilds; clear drops the draft | TODO | form adapter test |
| X15 | Edit empty URL valid = keep secret; replacement validates HTTP(S); invalid URL blocks progression and keeps draft | TODO | form + API test |
| X16 | Huh height accounting: help disabled = exact height, help enabled = +1 reserved; fits 40×12/60×18 | TODO | form geometry test |
| X17 | Root modal key capture: background page gets no keys; `Esc` cancels; `Ctrl+C` exits; `q/c/R/1` do not leak | TODO | root modal test |

---

## 7. API acceptance

| ID | Requirement | Status | Evidence |
|---|---|---|---|
| A1 | Version diagnostics expose installed/required/check via `GetDiagnostics`/snapshot; no diagnostic `Unimplemented` | WIP | `internal/core/diagnostics.go`, `internal/daemon/diagnostics.go`; test pending |
| A2 | Daemon logs stream while core stopped/blocked; `log_sources` separates core logs | WIP | `daemon.monitorCapabilitiesWith`, `WatchLogs`; test pending |
| A3 | Node eligibility/load/compatibility typed; health not forced INCOMPATIBLE | WIP | `NodeSummary` fields, `NodeView`; test pending |
| A4 | Pool counts imported/eligible/loaded/tested/healthy/degraded/failed/untested/incompatible/disabled | WIP | `PoolSummary`, `summarizePool`; test pending |
| A5 | Check outcome NOT_RUN/CHECKING/PASS/FAIL/SKIPPED/STALE/UNSUPPORTED/UNAVAILABLE/NOT_NEEDED | WIP | `CheckOutcome`, conversion; test pending |
| A6 | Subscription revision/last attempt/last success/next refresh/shared count/last error detail | WIP | `SubscriptionView`, migration 0004; test pending |
| A7 | EditSubscription keep-secret URL (`replace_url`), expected revision, conflict; no URL leak | WIP | `EditRequest`/manager; RPC/client wiring pending |
| A8 | Operation IDs in Test/Refresh events and snapshot operations; late events ignored | WIP | `Operation`, events; test pending |
| A9 | Typed `RESYNC_REQUIRED` / `REVISION_CONFLICT`; no substring parsing | WIP | enums present; client sentinel pending |
| A10 | Config categories read-only with reasons; reload `restart_required`; no write endpoint | WIP | `ConfigCategory`/`ConfigField`; test pending |
| A11 | Proto regeneration reproducible; generated code committed; import boundary passes | TODO | `go generate`/buf log |

---

## 8. Performance

| ID | Requirement | Status | Evidence |
|---|---|---|---|
| P1 | 5,000-node table: bounded memory, visible-row rendering, stable cursor, no full restyle per event | TODO | `BenchmarkNodes5000` ns/op, allocs, peak mem; before/after |
| P2 | Busy log stream (e.g. 100 entries/s, 2,000 buffer): coalesced rendering, no O(n) per entry | TODO | `BenchmarkLogsBusy`; frame/update timing |
| P3 | Idle TUI does not spin/poll at frame rate; push streams preferred; clock ~1 Hz only when visible | TODO | CPU/idle test; tick audit |
| P4 | Traffic history/logs bounded; no unbounded strings; overflow → stale/resync | TODO | memory test |
| P5 | No fake progress; spinner only real work; progress only real counters | TODO | interaction tests |

Record actual numbers; do not invent targets. Compare baseline `1c671d9`
code paths (full row rebuild, full log rebuild) with the new projection.

---

## 9. Screenshot ledger

All screenshots from real PTY rendering; fixture captures labeled “fixture”;
at least one real-daemon capture labeled “real daemon (sanitized)”. No secrets.

| ID | Capture | Sizes | Status |
|---|---|---|---|
| SS1 | Connected overview | 120×40, 100×30 | TODO |
| SS2 | No usable nodes / version blocked | 120×40, 100×30 | TODO |
| SS3 | Nodes table + focus + active marker | 120×40, 80×24 | TODO |
| SS4 | Node detail + checks + compatibility | 120×40 | TODO |
| SS5 | Subscriptions table + detail | 120×40, 80×24 | TODO |
| SS6 | Add subscription modal | 120×40, 80×24 | TODO |
| SS7 | Edit subscription modal (masked, keep-secret) | 120×40 | TODO |
| SS8 | Logs (daemon + core sources, follow/paused) | 120×40, 60×18 | TODO |
| SS9 | Settings categories | 120×40, 100×30 | TODO |
| SS10 | Core diagnostics (healthy and version mismatch) | 120×40 | TODO |
| SS11 | Compact 60×18 and safe 40×12 | 60×18, 40×12 | TODO |
| SS12 | ASCII/no-color | 120×40 | TODO |
| SS13 | Real daemon session (sanitized, private creds) | 120×40 | TODO |

Screenshot pipeline gates:

- [ ] Real PTY (`scripts/tui_capture/pty_session.py`), fixed size, deterministic
      wait/ready; no shell.
- [ ] `pyte` terminal emulation + cell-grid validation
      (`scripts/tui_capture/terminal.py`); no synthesized cells.
- [ ] PNG/SVG render with a real monospace font
      (`scripts/tui_capture/render.py`); missing glyphs reported.
- [ ] Sanitizer/scanner (`scripts/tui_capture/sanitize.py`) removes URLs,
      hostnames, UUIDs, tokens, passwords, pins; manifest records hashes.
- [ ] Fixture vs real-daemon label recorded in the verification report.

---

## 10. Security and safety

| ID | Requirement | Status | Evidence |
|---|---|---|---|
| SEC1 | No credentials/UUIDs/tokens/raw URLs in tables, logs, fixtures, screenshots | TODO | scanner + review |
| SEC2 | Terminal escape injection (CSI/OSC/DCS, CR, bell, hyperlinks) neutralized | TODO | malicious fixture test |
| SEC3 | Display-cell clipping for CJK/emoji/combining marks; no split graphemes | TODO | Unicode geometry test |
| SEC4 | No direct traffic/secret leakage; fail-closed states never shown as connected | TODO | state tests |
| SEC5 | No backend imports in TUI; no journald shell-out; no hidden daemon mutations on quit | TODO | boundary + PTY test |

---

## 11. Verification commands

Run at the end of each phase and record exact output in
`docs/redesign/verification.md`:

```sh
V1  go build ./cmd/kurcld ./cmd/kurctctl
V2  go test ./...
V3  go test -race ./...
V4  go vet ./...
V5  go test -bench . -benchmem ./internal/tui/...
V6  go test -run 'TestRender|TestGeometry|TestTheme|TestFocus|TestModal|TestF0' ./internal/tui/...
```

Platform notes: `-race` may be unavailable on some platforms; document skips
and why. Do not claim a gate passed without pasted command/result evidence.

---

## 12. Current blockers / notes

- **P1/P2 can start now**; P3–P5 must not duplicate foundation/API work.
- Hysteria2 `pinSHA256` handling is owned by another worker; the UI only shows
  `PIN_UNSUPPORTED` as a neutral reason. Do not edit node/parser/adapter.
- The system `/usr/bin/mihomo` currently reports `v1.19.34` but has a different
  SHA-256 from the verified archive; the gate is version-string-only. Do not
  bypass. Diagnostics must show installed/required and the check state.
- `TUI_SPEC.md` and `docs/reports/remote-interoperability.md` remain untracked
  user files; never stage or overwrite them.
- Huh v2.0.3 is **accepted** for complex add/edit subscription forms (user
  directive). It is embedded behind `internal/tui/forms`/`pages.FormAdapter`
  (`PAGE-CONTRACT.md` §8), never a nested `tea.Program`; root does not import
  Huh. Masked URL/reveal, keep-secret, height and key-capture behavior are
  verified in `AUDIT.md` §9.1 and tracked in §7/§6 of this ledger. ntcharts is
  rejected (v1 Charm stack); Lip Gloss sparkline is the documented chart
  alternative.
- No product code was changed in Phase 0. Only the five new docs were committed.
