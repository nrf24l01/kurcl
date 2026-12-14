# Auto-switch clarity pass — design

Date: 2026-12-14
Status: approved (conversation 2026-12-14, "Now implement it")

## Intent

A naive user must be able to answer "is auto-switch on?" and fix a broken
setup from what the screens themselves show. Two rules:

1. **Plain outcomes, not algorithms:** "auto-switch", never "sticky".
2. **Shown keys work on their screen:** no instruction sentences, no pointers
   ("press 5, then I"); a key printed on a screen must fire there.

## Changes

### TUI

- **Auto-switch wording.** `overview.routingText`/`routingCompactText` render
  `Auto-switch: ON` / `Auto-switch: OFF · pinned to <node>` /
  `Auto-switch: ON · spreading across N members`; apply-state label and reason
  appended only when not applied. `format.RouteModeLabel`:
  sticky→`auto-switch`, single→`pinned` (used consistently: modal configured/
  effective lines, refusal messages).
- **Routing modal.** Options become `Auto-switch (recommended)` /
  `Pin this node` / `Spread traffic (round-robin)` with one-line outcome
  descriptions; an `Auto-switch: ON/OFF` summary line heads the dialog.
- **Notification lines** (footer status line): "Connected · auto-switch on" /
  "auto-switch off (pinned)" / "Auto-switch in progress — moving to a working
  proxy" replace sticky vocabulary.
- **Working keys on Overview.** `pageActions[PageOverview]` gains
  `ActionTestAll` + `ActionInstallCore` (the FAILOVER hero advertises `t`
  today and it does not fire; `I` lives only on Settings). Overview
  `handleKey` handles `I` (offline-guarded, emits `pages.OpenInstallCore{}`).
  `Hints()` advertises `I` only in version-blocked states and `t` only in
  failover/no-usable states.
- **Hero copy.** FAILOVER: "Your proxy stopped responding." NO USABLE NODES /
  CORE ERROR: "traffic is NOT proxied" replaces "fail-closed"; CORE NOT
  FOUND footer offers `I Install core · R Retry`.
- **Footer right side removed.** `footerRight()` (`STATE · version`) is pure
  duplication: state is in the top bar and hero; version is already in
  Settings → General ("App version") and Core/Diagnostics. Right side stays
  empty except the tiny-height toast path.
- **State label.** `format.StateLabel(StateNoAvailable)`: `NO_AVAILABLE_NODES`
  → `NO WORKING PROXY`.

### CLI

- `kurctctl routing set auto` accepted as an alias for sticky.
- `routeModeLabel` (cli/routing.go): sticky→`auto-switch`, single→`pinned`.
- `kurctctl status` prints an `Auto-switch: on/off` line and the
  `NO WORKING PROXY` state label.

## Non-goals

No mode/state/RPC behavior changes; no key rebinding; `round-robin` naming
kept (renaming it everywhere would churn CLI+proto vocabulary for no gain).

## Verification

- TDD per task; goldens regenerated (footer/state text diffs only) and each
  diff eyeballed; full `build`/`vet`/`test`/`-race`/`gofmt` gate; push; CI.
