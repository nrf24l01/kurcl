package keymap

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

func press(r rune, text string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: text}
}

func special(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

func TestTabIsFocusNotPage(t *testing.T) {
	km := Default()
	if a, ok := km.MatchPage(special(tea.KeyTab), PageOverview); !ok || a != ActionFocusNext {
		t.Fatalf("tab = %q ok=%v, want focus-next", a, ok)
	}
	shiftTab := tea.KeyPressMsg{Code: tea.KeyTab, Mod: 1} // ModShift
	if a, ok := km.MatchPage(shiftTab, PageNodes); !ok || a != ActionFocusPrev {
		t.Fatalf("shift+tab = %q ok=%v, want focus-prev", a, ok)
	}
	if km.Has(ActionPageOverview) && km.Binding(ActionPageOverview).Help().Key != "1" {
		t.Fatal("page action must be 1, not tab")
	}
}

func TestPagesAndEnterInspect(t *testing.T) {
	km := Default()
	want := []Action{ActionPageOverview, ActionPageNodes, ActionPageSubs, ActionPageLogs, ActionPageSettings}
	for i, w := range want {
		a, ok := km.MatchPage(press(rune('1'+i), string(rune('1'+i))), PageNodes)
		if !ok || a != w {
			t.Fatalf("page %d = %q ok=%v, want %q", i+1, a, ok, w)
		}
	}
	a, ok := km.MatchPage(special(tea.KeyEnter), PageNodes)
	if !ok || a != ActionInspect {
		t.Fatalf("enter on nodes = %q ok=%v, want inspect", a, ok)
	}
	a, ok = km.MatchPage(press('s', "s"), PageNodes)
	if !ok || a != ActionSelectNode {
		t.Fatalf("s on nodes = %q ok=%v, want select", a, ok)
	}
}

func TestPageOwnedKeys(t *testing.T) {
	km := Default()
	a, ok := km.MatchPage(press('R', "R"), PageOverview)
	if !ok || a != ActionReconnect {
		t.Fatalf("R overview = %q ok=%v", a, ok)
	}
	a, ok = km.MatchPage(press('R', "R"), PageSubscriptions)
	if !ok || a != ActionRefreshAll {
		t.Fatalf("R subscriptions = %q ok=%v", a, ok)
	}
	a, ok = km.MatchPage(press('f', "f"), PageNodes)
	if !ok || a != ActionFilter {
		t.Fatalf("f nodes = %q ok=%v", a, ok)
	}
	a, ok = km.MatchPage(press('f', "f"), PageLogs)
	if !ok || a != ActionSource {
		t.Fatalf("f logs = %q ok=%v", a, ok)
	}
}

func TestModalAndTextOwnKeys(t *testing.T) {
	km := Default()
	if a, ok := km.MatchModal(press('y', "y")); !ok || a != ActionConfirm {
		t.Fatalf("modal y = %q ok=%v", a, ok)
	}
	if a, ok := km.MatchModal(special(tea.KeyEscape)); !ok || a != ActionDeny {
		t.Fatalf("modal esc = %q ok=%v", a, ok)
	}
	if a, ok := km.MatchModal(press('q', "q")); ok {
		t.Fatalf("modal must not route q to global, got %q", a)
	}
	if a, ok := km.MatchText(special(tea.KeyEnter)); !ok || a != ActionSubmit {
		t.Fatalf("text enter = %q ok=%v", a, ok)
	}
	if a, ok := km.MatchText(press('q', "q")); ok {
		t.Fatalf("text q must be printable input, got %q", a)
	}
}

func TestHintsAreContextual(t *testing.T) {
	km := Default()
	hints := km.HintsFor(Context{Page: PageLogs}, nil)
	for _, b := range hints {
		if b.Help().Key == "tab" && b.Help().Desc == "next view" {
			t.Fatal("old Tab-switches-page hint leaked")
		}
	}
	if len(hints) == 0 {
		t.Fatal("expected logs hints")
	}
	// No duplicate f filter/source hint on Logs.
	fCount := 0
	for _, b := range hints {
		if b.Help().Key == "f" {
			fCount++
		}
	}
	if fCount != 1 {
		t.Fatalf("logs should have exactly one f hint, got %d", fCount)
	}
	disabled := km.WithDisabled(ActionQuit)
	for _, b := range disabled.HintsFor(Context{Page: PageOverview}, nil) {
		if b.Help().Desc == "quit UI" {
			t.Fatal("disabled action leaked into help")
		}
	}
}

func TestOverridesAndTableMaps(t *testing.T) {
	km := Default().WithOverrides(map[Action][]string{ActionSelectNode: {"S"}})
	if !km.Matches(press('S', "S"), ActionSelectNode) {
		t.Fatal("override did not rebind")
	}
	if km.Matches(press('s', "s"), ActionSelectNode) {
		t.Fatal("old key still bound after override")
	}
	tm := km.TableKeyMap()
	if !tm.LineDown.Enabled() || tm.HalfPageDown.Enabled() {
		t.Fatal("table keymap must enable line/page and disable half-page")
	}
	vm := km.ViewportKeyMap()
	if !vm.Up.Enabled() || vm.Left.Enabled() {
		t.Fatal("viewport keymap must enable vertical and disable horizontal")
	}
}

func TestFullHelpDropsEmptyGroups(t *testing.T) {
	km := Default().WithDisabled(ActionConnect)
	groups := km.FullHelp([][]Action{{ActionConnect}, {ActionDisconnect}})
	if len(groups) != 1 {
		t.Fatalf("expected one non-empty group, got %d", len(groups))
	}
}

func TestPageNavigation(t *testing.T) {
	km := Default()
	if a, ok := km.MatchPage(press('j', "j"), PageNodes); !ok || a != ActionNavDown {
		t.Fatalf("j on nodes = %q ok=%v", a, ok)
	}
	if a, ok := km.MatchPage(special(tea.KeyPgDown), PageOverview); !ok || a != ActionPageDn {
		t.Fatalf("pgdown = %q ok=%v", a, ok)
	}
	if a, ok := km.MatchPage(special(tea.KeyEnd), PageLogs); !ok || a != ActionFollow {
		t.Fatalf("end on logs should follow, got %q ok=%v", a, ok)
	}
	if a, ok := km.MatchPage(special(tea.KeyEnd), PageNodes); !ok || a != ActionBottom {
		t.Fatalf("end on nodes = %q ok=%v", a, ok)
	}
}

func TestNodeSearchAndForceQuit(t *testing.T) {
	km := Default()
	if a, ok := km.MatchPage(press('/', "/"), PageNodes); !ok || a != ActionSearch {
		t.Fatalf("slash on nodes = %q ok=%v", a, ok)
	}
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: 4} // ModCtrl
	if a, ok := km.MatchPage(ctrlC, PageNodes); !ok || a != ActionForceQuit {
		t.Fatalf("ctrl+c = %q ok=%v", a, ok)
	}
}

func TestLogsHelpDoesNotDuplicateEnd(t *testing.T) {
	km := Default()
	for _, focus := range []Focus{FocusPrimary, FocusNav, FocusNone} {
		hints := km.HintsFor(Context{Page: PageLogs, Focus: focus}, nil)
		endHints := 0
		for _, b := range hints {
			for _, k := range b.Keys() {
				if k == "end" {
					endHints++
					if b.Help().Desc != "follow" {
						t.Fatalf("logs focus %v advertises end as %q", focus, b.Help().Desc)
					}
				}
			}
		}
		if endHints != 1 {
			t.Fatalf("logs focus %v advertises end %d times: %+v", focus, endHints, bindingHelps(hints))
		}
		if a, ok := km.MatchPage(special(tea.KeyEnd), PageLogs); !ok || a != ActionFollow {
			t.Fatalf("logs End = %q ok=%v, want follow", a, ok)
		}
	}
	for _, group := range km.FullHelpFor(Context{Page: PageLogs, Focus: FocusPrimary}, nil) {
		for _, b := range group {
			for _, k := range b.Keys() {
				if k == "end" && b.Help().Desc != "follow" {
					t.Fatalf("logs full help advertises invalid end hint: %+v", b.Help())
				}
			}
		}
	}
}

func TestPrimaryHelpAdvertisesBothFocusDirections(t *testing.T) {
	km := Default()
	for _, page := range []Page{PageOverview, PageNodes, PageSubscriptions, PageLogs, PageSettings} {
		hints := km.HintsFor(Context{Page: page, Focus: FocusPrimary}, nil)
		if !hasKey(hints, "tab") || !hasKey(hints, "shift+tab") {
			t.Fatalf("%s primary hints lack tab/shift+tab: %+v", page, bindingHelps(hints))
		}
		full := km.FullHelpFor(Context{Page: page, Focus: FocusPrimary}, nil)
		var flat []key.Binding
		for _, g := range full {
			flat = append(flat, g...)
		}
		if !hasKey(flat, "tab") || !hasKey(flat, "shift+tab") {
			t.Fatalf("%s primary full help lacks tab/shift+tab: %+v", page, bindingHelps(flat))
		}
	}
}

func TestHintsForOmitPageTabsAggregate(t *testing.T) {
	km := Default()
	foci := []Focus{FocusPrimary, FocusNav, FocusActions, FocusDetail}
	for _, page := range []Page{PageOverview, PageNodes, PageSubscriptions, PageLogs, PageSettings} {
		for _, focus := range foci {
			hints := km.HintsFor(Context{Page: page, Focus: focus}, nil)
			for _, b := range hints {
				if strings.Contains(b.Help().Desc, "tabs") || strings.Contains(b.Help().Key, "1-5") {
					t.Fatalf("%s/%v hints advertise the tabs aggregate: %+v", page, focus, b.Help())
				}
			}
			var flat []key.Binding
			for _, g := range km.FullHelpFor(Context{Page: page, Focus: focus}, nil) {
				flat = append(flat, g...)
			}
			for _, b := range flat {
				if strings.Contains(b.Help().Desc, "tabs") || strings.Contains(b.Help().Key, "1-5") {
					t.Fatalf("%s/%v full help advertises the tabs aggregate: %+v", page, focus, b.Help())
				}
			}
		}
	}
}

func hasKey(bs []key.Binding, keyName string) bool {
	for _, b := range bs {
		for _, k := range b.Keys() {
			if k == keyName {
				return true
			}
		}
	}
	return false
}

func bindingHelps(bs []key.Binding) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.Help().Key+"="+b.Help().Desc)
	}
	return out
}
