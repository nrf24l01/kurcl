# Auto-switch clarity pass Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Say "auto-switch" instead of "sticky", make every key shown on a screen fire on that screen, and strip the duplicated footer state/version.

**Architecture:** Display-layer pass: one shared label function (`format.RouteModeLabel`), the overview routing-text builders, the routing modal label arrays, two new entries in `pageActions[PageOverview]`, and the CLI label/alias layer. No mode, state-machine, or RPC change.

**Tech Stack:** Go, bubbletea v2, golden-file tests.

**Spec:** `docs/superpowers/specs/2026-12-14-auto-switch-clarity-design.md`

## Global Constraints

- No behavior change: modes, states, RPCs, and existing key bindings keep their semantics. New Overview keys are wired through the existing page-handler pattern (offline-guarded like Settings).
- Every golden diff must be footer/state-text only; anything else is a bug.
- Gates: `gofmt`, `go build ./...`, `go vet ./...`, `TMPDIR=/tmp/opencode/k go test ./...`, final `-race`; push; CI success.
- Untracked user files (`TUI_SPEC.md`, `fixture`) stay untouched.

## Review Focus

- `format.RouteModeLabel` is used in refusal messages ("X is not supported by this backend") — new labels must read correctly there. Test in Task 2.
- Overview `I` when RPC offline must notify, not open the installer (Settings parity). Test in Task 1.
- `t` on Overview must emit `pages.TestNodes{All:true}` exactly like Nodes does. Test in Task 1.
- Footer-right removal must keep the tiny-height toast path working (toast still renders on the right when `lay.Footer.H < 2`). Test in Task 3.
- CLI `routing set auto` must be case-compatible with existing `sticky|single|balancer`; unknown values still exit 2. Test in Task 4.

---

### Task 1: Overview gains working `I` (install) and `t` (test all)

**Files:**
- Modify: `internal/tui/keymap/bindings.go` `pageActions` Overview entry (~line 501)
- Modify: `internal/tui/pages/overview/model.go` (`Hints` 63–98, `handleKey` 124–191, hero footers ~947, ~991)
- Test: `internal/tui/pages/overview/overview_test.go` (mirror existing newModelForTest helpers in `internal/tui`)

**Interfaces:**
- Consumes: `pages.OpenInstallCore{}` (same msg Settings emits at `settings/update.go:108`), `pages.TestNodes{All:true}` (already handled at overview/model.go:174).
- Produces: `t` and `I` resolve via `MatchPage(msg, PageOverview)`; Overview `Hints()` contains `ActionInstallCore` only when `snap.Diagnostics.VersionCheck.Reason.Code` ∈ {VersionMismatch, VersionUnverified, VersionDetectionFailed, BinaryNotFound, BinaryNotExecutable} (the hero's CORE NOT FOUND/BLOCKED set), and `ActionTestAll` only when State ∈ {StateFailover, StateNoAvailable} or `Pool.Imported > 0 && Pool.Eligible == 0`.

- [ ] **Step 1: Write the failing tests** — three tests: (a) `t` on a failover snapshot emits `pages.TestNodes{All:true}`; (b) `I` on a version-blocked snapshot emits `pages.OpenInstallCore{}`, and `I` with `snap.RPCOffline` emits `pages.Notify`; (c) `Hints()` contains InstallCore only in the blocked state and TestAll only in the failover state.
- [ ] **Step 2: RED** — `TMPDIR=/tmp/opencode/k go test ./internal/tui/pages/overview -count=1` fails (keys unresolved / hints absent).
- [ ] **Step 3: Implement** — keymap map entries; `handleKey` case `ActionInstallCore` (offline notify mirrors settings/update.go:106 wording); Hints conditionals; CORE NOT FOUND/BLOCKED hero footers become `["I Install core", "R Retry"]`.
- [ ] **Step 4: GREEN** — full `./internal/tui/...`; regenerate root goldens with `-update` and verify diffs are text-only.
- [ ] **Step 5: Commit** — `tui(overview): make I install and t test-all real keys on the overview`.

### Task 2: Auto-switch wording in TUI

**Files:**
- Modify: `internal/tui/format/format.go:21-32` (`RouteModeLabel`)
- Modify: `internal/tui/pages/overview/model.go:1195-1245` (`routingText`, `routingCompactText`), hero lines 1034-1064 (FAILOVER copy, "fail-closed" strings at 989, 1055, 1061)
- Modify: `internal/tui/routing.go:849-866` (modal labels/descriptions + summary line)
- Modify: `internal/tui/app.go:714-734` (`notificationLine`)
- Test: `internal/tui/routing_test.go` (asserts "Sticky lowest ping" etc.), `internal/tui/routing_notification_test.go`, `internal/tui/format` tests if any, goldens.

**Interfaces:**
- Produces: `routingText()` returns one of `Auto-switch: ON`, `Auto-switch: OFF · pinned to <name>`, `Auto-switch: ON · spreading across N members`, with ` · <APPLY-STATE>` and reason appended only when not applied/rejected, plus `(stale)` when RPC offline. `RouteModeLabel`: sticky→`auto-switch`, single→`pinned`, round-robin→`round-robin`.

- [ ] **Step 1: Write failing tests** — routingText for each mode (fixture snapshots mutated per mode), modal renders "Auto-switch: ON" + new option labels + old jargon absent, notification table updated to the new strings, refusal message reads "pinned is not supported by this backend".
- [ ] **Step 2: RED** — run `./internal/tui -count=1`.
- [ ] **Step 3: Implement** per Files above. Modal summary line "Auto-switch: ON/OFF" above the option list; descriptions from the spec.
- [ ] **Step 4: GREEN** — full suite; goldens `-update`; verify text-only diffs.
- [ ] **Step 5: Commit** — `tui: say auto-switch, not sticky`.

### Task 3: Footer right side removal + state label

**Files:**
- Modify: `internal/tui/app.go:772-778` (`footerRight`), `format/format.go:174+` (`StateLabel` NoAvailable → `NO WORKING PROXY`)
- Test: `internal/tui/app_test.go` / goldens; `internal/tui/format` tests asserting `NO_AVAILABLE_NODES`.

**Interfaces:**
- Produces: footer right empty unless the tiny-height toast path overrides it; `StateLabel(StateNoAvailable) == "NO WORKING PROXY"`.

- [ ] **Step 1: Failing tests** — footer at 120x40 contains neither `CONNECTED ·` nor `· v` right side; toast at tiny height still renders on the right; StateLabel mapping.
- [ ] **Step 2: RED.**
- [ ] **Step 3: Implement** — `footerRight()` returns `""` (keep the function and toast override at app.go:665-667); StateLabel mapping.
- [ ] **Step 4: GREEN** — full suite; goldens `-update`; text-only diffs.
- [ ] **Step 5: Commit** — `tui: drop the duplicated footer state/version; rename NO_AVAILABLE_NODES`.

### Task 4: CLI alias, labels, status line

**Files:**
- Modify: `internal/cli/routing.go` (`routeModeFromCLI` 104-114, `routeModeLabel` 155+, `printRoutingStatus`)
- Modify: `internal/cli/output.go` (`printSnapshot` — add `Auto-switch:` line; state label source)
- Test: `internal/cli/cli_test.go`

**Interfaces:**
- Produces: `routing set auto` == sticky; labels `auto-switch`/`pinned`; `kurctctl status` prints `Auto-switch: on|off|round-robin` from routing mode.

- [ ] **Step 1: Failing tests** — alias resolution; label rendering; status line; unknown value still exit 2.
- [ ] **Step 2: RED.** - [ ] **Step 3: Implement.** - [ ] **Step 4: GREEN.**
- [ ] **Step 5: Commit** — `cli: routing set auto alias, auto-switch labels and status line`.

### Task 5: Docs, full gate, push, CI

- [ ] README sweep for sticky/`routing set` mentions (add the `auto` alias); plan/spec committed.
- [ ] Full gate: build, vet, test, `-race`, gofmt.
- [ ] Push; push-triggered CI completes `success`.
