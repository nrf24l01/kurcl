# TUI hotkey/footer cleanup Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Declutter the TUI footer/help: remove the `1–5 tabs` hint, make keymap hints the single source of truth, and fix the Settings / Nodes-legend / help-close inaccuracies. No key behavior changes.

**Architecture:** Pure display-layer change inside `internal/tui`: the keymap already computes per-context hints (`HintsFor`/`FullHelpFor`); we remove the `ActionPages` aggregate from those lists and from the shell footer, then delete the raw key strings that disagree with generated hints. Digits keep switching pages because each `page.*` action binds its digit directly — `ActionPages` is only an aggregate label.

**Tech Stack:** Go, charm.land/bubbles/v2 key bindings, existing table/panel components.

**Spec:** `docs/superpowers/specs/2026-12-14-tui-hotkey-cleanup-design.md`

## Global Constraints

- No key binding may change scope, keys, or behavior: `MatchPage` digit resolution and all `page.*` bindings stay exactly as they are (`internal/tui/keymap/bindings.go:251–258`, `499–523`).
- Tests are the contract: every existing test that asserts footer/hint text must be updated to the new truth, never deleted wholesale.
- Formatting gates: `gofmt` clean; `go build ./...`, `go vet ./...`, `go test ./...` with `TMPDIR=/tmp/opencode/k`, plus `-race` at the end.
- Do not touch untracked user files (`TUI_SPEC.md`, `fixture`).

## Review Focus

- Compact terminals: footer truncates to 5 hints (`components/footer.go:65`). After removing `ActionPages`, help/quit must still survive truncation — assert `? help` and `q quit` appear in a 1-row footer with many page hints. Test in Task 1.
- Digit switching still works after `ActionPages` leaves the hint lists — an end-to-end keypress test that `1`…`5` change pages. Test in Task 1.
- Offline Settings: `e`/`I` must stay hidden when `snap.rpcOffline` is true. Test in Task 2.
- Settings detail footer on the Raw category must remain a state string ("Read-only YAML view"), not empty when offline. Test in Task 2.
- Help overlay must still close on `?` and `q`/`enter` even though only `esc` is advertised. Test in Task 3.

---

### Task 1: Remove the `1–5 tabs` aggregate from hints and footer

**Files:**
- Modify: `internal/tui/keymap/bindings.go` (HintsFor ~569, ~572, ~576, ~579; FullHelpFor ~636, ~638, ~640, ~642)
- Modify: `internal/tui/app.go:658` (`renderFooter` appends `keymap.ActionPages`)
- Test: `internal/tui/keymap/bindings_test.go` (or wherever HintsFor tests live — grep `ActionPages` in `internal/tui`), `internal/tui/app_test.go` (footer tests — grep `tabs`)

**Interfaces:**
- Consumes: existing `KeyMap.HintsFor(ctx, enabled)`, `KeyMap.FullHelpFor`, `MatchPage` — signatures unchanged.
- Produces: no `key.Binding` for `ActionPages` appears in any `HintsFor`/`FullHelpFor`/`renderFooter` output. `ActionPages` const and binding remain defined (used by `MatchPage` aggregation).

- [ ] **Step 1: Write the failing tests**

```go
// in the keymap test file
func TestHintsForOmitPageTabsAggregate(t *testing.T) {
    // For each page and each non-modal focus, HintsFor/FullHelpFor must not
    // contain the ActionPages binding ("1-5 tabs"), while every page.* digit
    // binding still matches via MatchPage.
    for _, p := range []keymap.Page{keymap.PageOverview, keymap.PageNodes, keymap.PageSubscriptions, keymap.PageLogs, keymap.PageSettings} {
        ctx := keymap.Context{Page: p, Focus: keymap.FocusPrimary}
        for _, b := range keys.HintsFor(ctx, nil) {
            if strings.Contains(b.Help().Desc, "tabs") {
                t.Fatalf("%s hints advertise tabs: %q", p, b.Help().Desc)
            }
        }
    }
}

func TestDigitsStillSwitchPages(t *testing.T) {
    // MatchPage must resolve "1".."5" to page.* actions after the change.
    for i, p := range []keymap.Action{keymap.ActionPageOverview /* … use the real constants */} {
        got, ok := keymap.MatchPage(key.NewBinding(key.WithKeys(strconv.Itoa(i+1))), p)
        // match the real assertion style used by existing MatchPage tests
        _ = got; _ = ok
    }
}
```

Write these against the real existing helpers/constants (grep existing `MatchPage` and `HintsFor` tests first and mirror their style); the assertions that matter are: no hint with desc containing `tabs`, digits still resolve to `page.*` actions, and a footer snapshot test asserting `? help` and `q quit` render before truncation.

- [ ] **Step 2: Run tests to verify they fail**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui/... -run 'Tabs|DigitsStill|Footer' -count=1`
Expected: FAIL (hints still contain `1-5 tabs`).

- [ ] **Step 3: Implement**

Delete `actions = append(actions, ActionPages, …)` occurrences in `HintsFor` (4 sites) and `{ActionPages, …}` inside the group literals in `FullHelpFor` (4 sites), keeping `ActionFocusNext/ActionFocusPrev/ActionBack/ActionHelp/ActionQuit` in those groups. In `app.go` `renderFooter`, delete `actions = append(actions, keymap.ActionPages)`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui/... -count=1`
Expected: PASS. Also fix any pre-existing tests that asserted `1-5 tabs` presence (grep `- 'tabs'` and `- '1-5'` under `internal/tui`).

- [ ] **Step 5: Commit**

```bash
git add internal/tui
git commit -m "tui: drop the 1-5 tabs hint from footers and help

Digits keep switching pages; the tab bar already teaches numbering."
```

### Task 2: Settings — advertise `e`/`I` in generated hints, state-only panel footer

**Files:**
- Modify: `internal/tui/pages/settings/update.go:224–239` (`Hints()`)
- Modify: `internal/tui/pages/settings/view.go:109–125` (`detailPanel` footer strings)
- Test: `internal/tui/pages/settings/*_test.go` (grep `Hints()` and `edit · ` / `install mihomo`)

**Interfaces:**
- Consumes: `keymap.ActionEdit`, `keymap.ActionInstallCore` (bindings.go:54,64), `m.snap.rpcOffline`.
- Produces: `Hints()` returns `ActionEdit` + `ActionInstallCore` when `!m.snap.rpcOffline` (in addition to existing entries); `detailPanel` footer contains no key hints, only state text.

- [ ] **Step 1: Write the failing tests**

Two tests mirroring existing settings tests' setup helpers:
- `TestSettingsHintsAdvertiseEditAndInstallWhenOnline`: online snapshot → `Hints()` contains `keymap.ActionEdit` and `keymap.ActionInstallCore`; offline snapshot → neither.
- `TestSettingsDetailFooterIsStateOnly`: online detail panel output does not contain `e edit`, `I install mihomo`, `L reload`, `C restart`; offline panel still contains `RPC offline`; raw category online still contains `Read-only YAML view`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui/pages/settings -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement**

`Hints()`: append `keymap.ActionEdit, keymap.ActionInstallCore` inside the `if !m.snap.rpcOffline` block; replace the stale comment (the typed settings editor exists; `e` is a live no-op only when offline). `detailPanel`: `footer` becomes `""` in the default and selection cases, keeps `"RPC offline — reload/restart disabled"` / `"Read-only viewport · RPC offline — reload/restart disabled"` when offline and `"Read-only YAML view"` for the raw category online.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui/pages/settings ./internal/tui -count=1`
Expected: PASS. Fix any other tests asserting the old footer strings.

- [ ] **Step 5: Commit**

```bash
git add internal/tui/pages/settings
git commit -m "tui(settings): advertise e/I via generated hints, state-only panel footer

The stale 'no typed config write RPC' comment predates the settings editor;
the raw footer disagreed with generated hints."
```

### Task 3: Nodes badge legend and help-modal close text

**Files:**
- Modify: `internal/tui/pages/nodes/model.go:580–582`
- Modify: `internal/tui/support.go:61`
- Test: `internal/tui/pages/nodes/*_test.go` (grep `M member`), `internal/tui/support_test.go` or the help modal tests (grep `Esc / \? close` / `close · `)

**Interfaces:**
- Consumes: existing footer string assembly in `syncRows` and `helpModal.View` `Footer` field.
- Produces: legend text ` · badges: M member · P pin`; help footer `esc close · ↑↓ scroll`.

- [ ] **Step 1: Write the failing tests**

- Nodes: when a filtered row has `BalancedMember` or `Pinned`, `m.footer` contains `badges: M member · P pin` and does not contain ` · M member · P pin` without the prefix.
- Help modal: rendered footer contains `esc close · ↑↓ scroll` and not `Esc / ? close`. Separately (behavior guard, may already exist): `?`, `q`, `enter` still set `closed`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui/pages/nodes ./internal/tui -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement**

One-line changes in both files as specified in Interfaces.

- [ ] **Step 4: Run tests to verify they pass**

Run: `TMPDIR=/tmp/opencode/k go test ./internal/tui/... -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/tui
git commit -m "tui: mark the nodes role legend as badges; advertise esc for help close"
```

### Task 4: Full gate and README cross-check

**Files:**
- Check: `README.md` (grep for `1-5`, `tabs`, `e edit`, `Esc / ?`) — update any doc text that describes the removed footer strings.

- [ ] **Step 1: README/doc sweep**

Fix only lines that describe footer/hint text changed above; do not restructure docs.

- [ ] **Step 2: Full gate**

```bash
export TMPDIR=/tmp/opencode/k GOWORK=off GOFLAGS=-mod=readonly
go build ./... && go vet ./... && go test -count=1 ./... && go test -race -count=1 -timeout 600s ./...
gofmt -l $(git ls-files '*.go') | head
```
Expected: all pass, no gofmt output.

- [ ] **Step 3: Commit and push**

```bash
git add -A -- README.md docs internal
git commit -m "docs: sync README with the cleaned-up TUI hints"
git push
```

- [ ] **Step 4: CI green**

`gh run list --limit 1` → push run completes `success`.
