# TUI hotkey/footer cleanup — design

Date: 2026-12-14
Status: approved (conversation 2026-12-14)

## Intent

The TUI footer repeats keys nobody needs (`1–5 tabs` on every page) and two
footer systems — keymap-generated hints and hardcoded raw strings — disagree
with each other. This change declutters what is *shown*; every key keeps
working exactly as before.

## Goals

- Drop the `1–5 tabs` aggregate hint from every footer and every help group.
  Digits still switch pages (the tab bar already teaches numbering once).
- One source of truth for keys: hints come from the keymap. Raw hardcoded key
  strings are removed where they contradict or duplicate generated hints.
- Fix small inaccuracies: Settings advertises `e` (it works — the comment
  saying there is no typed config write RPC predates the settings editor);
  the Nodes row legend `M member · P pin` is marked as a badge legend, not
  keys; the help overlay advertises only close routes that exist
  (`esc close · ↑↓ scroll`).

## Non-goals

- No key rebinding, no new actions, no mouse/clipboard work (separate effort).
- Overview hero hints (`heroActions("c Connect", …)`) stay: they appear only
  in empty/broken states where there is nothing else on screen, and they are
  accurate. This is my call; the approved proposal said "raw strings removed"
  — these are empty-state guidance, not footers, and removing them would hurt
  first-run UX. Flagged here so it can be reversed.
- Subscriptions detail-panel footer stays: it is accurate today and shows
  keys the generated hints hide in detail focus.

## Change list

1. `internal/tui/keymap/bindings.go`: remove `ActionPages` from every
   `HintsFor`/`FullHelpFor` action/group list. `ActionPages` binding and the
   `MatchPage` digit resolution stay — digits keep switching pages.
2. `internal/tui/app.go` `renderFooter`: stop appending `keymap.ActionPages`.
3. `internal/tui/pages/settings/update.go` `Hints()`: include `ActionEdit`
   and `ActionInstallCore` when online; fix the stale comment.
4. `internal/tui/pages/settings/view.go` `detailPanel`: panel footer carries
   state text only ("RPC offline — reload/restart disabled",
   "Read-only YAML view"); the `e edit · I install mihomo · L reload ·
   C restart` strings go.
5. `internal/tui/pages/nodes/model.go`: footer legend becomes
   `badges: M member · P pin`.
6. `internal/tui/support.go` help modal footer: `esc close · ↑↓ scroll`.

## Verification

- TUI unit tests updated for every assertion that expected `1-5 tabs`,
  `e edit · I install`, the old legend or help-footer text.
- New assertions: generated hints no longer contain the pages aggregate;
  Settings hints contain `e` and `I` when online.
- Full gate: `go build ./...`, `go vet ./...`, `go test ./...`, `-race`.
