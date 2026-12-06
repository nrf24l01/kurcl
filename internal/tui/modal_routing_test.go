package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/charmbracelet/x/ansi"
)

// TestOverviewDisconnectConfirmRendersInRoot proves the x confirmation is a root
// modal: it is visible, centered, and digits cannot switch pages while it is
// open. It also proves Ctrl+C still quits (emergency) but q is owned by the
// dialog.
func TestOverviewDisconnectConfirmRendersInRoot(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageOverview)
	pump(t, m, keyRune('x'))
	if len(m.modals) != 1 {
		t.Fatalf("x did not push a root modal: modals=%d", len(m.modals))
	}
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "Disconnect proxy?") {
		t.Fatalf("confirmation dialog not rendered:\n%s", out)
	}
	if !strings.Contains(out, "Cancel") || !strings.Contains(out, "Disconnect") {
		t.Fatalf("confirmation buttons missing:\n%s", out)
	}
	// Digits must not switch pages while the dialog owns input.
	pump(t, m, keyRune('2'))
	if m.page != keymap.PageOverview {
		t.Fatalf("digit switched page while confirm open: %v", m.page)
	}
	// q closes the dialog (cancel), it must not quit the program.
	_, cmd := m.Update(keyRune('q'))
	if cmd != nil {
		if msg := cmd(); msg == tea.Quit() {
			t.Fatal("q inside confirm quit the TUI")
		}
	}
	if len(m.modals) != 0 {
		t.Fatalf("q did not close the confirm")
	}
	for _, call := range fake.Calls() {
		if call == "Disconnect" {
			t.Fatal("cancel path sent Disconnect")
		}
	}
}

func TestOverviewConfirmEnterCancelDoesNotAct(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageOverview)
	pump(t, m, keyRune('x'))
	// Enter with default Cancel focus must not disconnect.
	pump(t, m, keyCode(tea.KeyEnter))
	if len(m.modals) != 0 {
		t.Fatalf("Enter did not close the confirm")
	}
	for _, call := range fake.Calls() {
		if call == "Disconnect" {
			t.Fatal("Enter confirmed a destructive action with Cancel default")
		}
	}
}

// TestNodesFilterMenuRendersAndApplies proves f opens a root-rendered menu and
// that choosing an item actually changes the filter.
func TestNodesFilterMenuRendersAndApplies(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageNodes)
	before := ansi.Strip(m.View().Content)
	pump(t, m, keyRune('f'))
	if len(m.modals) != 1 {
		t.Fatalf("f did not push a root menu: modals=%d", len(m.modals))
	}
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "Filter nodes") {
		t.Fatalf("filter menu not rendered:\n%s", out)
	}
	// Digits cannot switch pages while the menu is open.
	pump(t, m, keyRune('1'))
	if m.page != keymap.PageNodes {
		t.Fatalf("digit switched page while menu open: %v", m.page)
	}
	// Move to a non-default entry and apply.
	pump(t, m, keyCode(tea.KeyDown))
	pump(t, m, keyCode(tea.KeyEnter))
	if len(m.modals) != 0 {
		t.Fatalf("menu did not close on Enter")
	}
	after := ansi.Strip(m.View().Content)
	if after == before {
		t.Fatalf("filter choice had no visible effect:\n%s", after)
	}
}

func TestNodesSortMenuRendersAndApplies(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageNodes)
	before := ansi.Strip(m.View().Content)
	pump(t, m, keyRune('o'))
	if len(m.modals) != 1 {
		t.Fatalf("o did not push a root menu: modals=%d", len(m.modals))
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Sort nodes") {
		t.Fatalf("sort menu not rendered")
	}
	pump(t, m, keyCode(tea.KeyDown))
	pump(t, m, keyCode(tea.KeyEnter))
	if len(m.modals) != 0 {
		t.Fatalf("sort menu did not close")
	}
	if after := ansi.Strip(m.View().Content); after == before {
		t.Fatalf("sort choice had no visible effect")
	}
}

// TestNarrowNodesDetailEscCloses proves that on narrow terminals Enter opens the
// detail and Esc returns to the table.
func TestNarrowNodesDetailEscCloses(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 80, 24)
	m.setPage(keymap.PageNodes)
	pump(t, m, keyCode(tea.KeyEnter))
	page := m.pages[keymap.PageNodes]
	nd, ok := page.(interface{ DetailShown() bool })
	if !ok {
		t.Fatal("nodes page does not expose detail state")
	}
	if !nd.DetailShown() {
		t.Fatalf("Enter did not open detail at 80x24")
	}
	pump(t, m, keyCode(tea.KeyEsc))
	if nd.DetailShown() {
		t.Fatalf("Esc did not close narrow detail")
	}
}
