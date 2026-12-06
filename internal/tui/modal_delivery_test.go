package tui

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// closingModal is a minimal form-like modal that closes on a matching
// MutationResult. It verifies root delivery without depending on Huh internals.
type closingModal struct {
	kind    string
	closed  bool
	got     int
	results []pages.MutationResult
}

func (c *closingModal) Kind() keymap.ModalKind { return keymap.ModalTextDetail }
func (c *closingModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "esc" {
		c.closed = true
		return c, nil
	}
	res, ok := msg.(pages.MutationResult)
	if !ok || c.closed {
		return c, nil
	}
	if c.kind != "" && res.Kind != c.kind {
		return c, nil
	}
	c.got++
	c.results = append(c.results, res)
	if res.Err == nil {
		c.closed = true
	}
	return c, nil
}
func (c *closingModal) View(w, h int) string { return "" }
func (c *closingModal) Resize(int, int)      {}
func (c *closingModal) DesiredSize(termW, termH int) (int, int, bool) {
	return 40, 10, false
}
func (c *closingModal) Closed() bool              { return c.closed }
func (c *closingModal) Result() tea.Msg           { return nil }
func (c *closingModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (c *closingModal) Destructive() bool         { return true }
func (c *closingModal) Reset()                    { c.closed = true }

func TestMutationResultClosesTopModalWithoutKeypress(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	modal := &closingModal{kind: "subscription.add"}
	m.Update(pages.OpenModal{Modal: modal})
	if len(m.modals) != 1 {
		t.Fatal("modal not pushed")
	}
	_, _ = m.Update(mutationMsg{MutationResult: pages.MutationResult{Key: "k", Kind: "subscription.add"}})
	if len(m.modals) != 0 {
		t.Fatalf("modal still open after successful result (needs a keypress to close)")
	}
	if modal.got != 1 {
		t.Fatalf("modal received %d results, want 1", modal.got)
	}
}

func TestMutationErrorKeepsModalOpenAndDraft(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	modal := &closingModal{kind: "subscription.add"}
	m.Update(pages.OpenModal{Modal: modal})
	_, _ = m.Update(mutationMsg{MutationResult: pages.MutationResult{Kind: "subscription.add", Err: context.DeadlineExceeded}})
	if len(m.modals) != 1 {
		t.Fatal("modal must stay open on a recoverable error")
	}
	if modal.closed {
		t.Fatal("modal closed on error")
	}
	if modal.got != 1 {
		t.Fatalf("modal got %d results, want 1", modal.got)
	}
}

func TestUnrelatedMutationDoesNotCloseModal(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	modal := &closingModal{kind: "subscription.add"}
	m.Update(pages.OpenModal{Modal: modal})
	_, _ = m.Update(mutationMsg{MutationResult: pages.MutationResult{Kind: "node.enable", EntityID: "n-1"}})
	if len(m.modals) != 1 || modal.closed {
		t.Fatal("an unrelated mutation closed the form")
	}
}

func TestEscRestoresFocusAfterModal(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageNodes)
	modal := &closingModal{kind: "subscription.add"}
	m.Update(pages.OpenModal{Modal: modal})
	_, _ = m.Update(keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatal("esc did not close the modal")
	}
	if got := m.activePage().Focus(); got == keymap.FocusModal {
		t.Fatal("focus not restored")
	}
}

func TestRootOwnsSingleMutationDelivery(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	modal := &closingModal{kind: "subscription.add"}
	m.Update(pages.OpenModal{Modal: modal})
	_, cmd := m.Update(mutationMsg{MutationResult: pages.MutationResult{Kind: "subscription.add"}})
	// Root reloads the snapshot once; it must not issue a second mutation RPC.
	if cmd == nil {
		t.Fatal("root did not reload after a mutation")
	}
	for _, call := range fake.Calls() {
		switch call {
		case "AddSubscription", "EditSubscription", "RemoveSubscription":
			t.Fatalf("root issued a mutation RPC from a result message: %s", call)
		}
	}
}

var _ pages.Modal = (*closingModal)(nil)
var _ = theme.StatusNeutral

// recordingModal counts every message it receives so root routing can be
// asserted without depending on Huh internals or blocking ticks.
type recordingModal struct {
	closed bool
	keys   int
	others int
}

func (r *recordingModal) Kind() keymap.ModalKind { return keymap.ModalAddSubscription }
func (r *recordingModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		if key.String() == "esc" {
			r.closed = true
			return r, nil
		}
		r.keys++
		return r, nil
	}
	r.others++
	return r, nil
}
func (r *recordingModal) View(int, int) string { return "" }
func (r *recordingModal) Resize(int, int)      {}
func (r *recordingModal) DesiredSize(int, int) (int, int, bool) {
	return 60, 18, false
}
func (r *recordingModal) Closed() bool              { return r.closed }
func (r *recordingModal) Result() tea.Msg           { return nil }
func (r *recordingModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (r *recordingModal) Destructive() bool         { return false }
func (r *recordingModal) Reset()                    {}

type probeCmdMsg struct{ value int }

func TestOpenModalOwnsNonKeyCommandMessages(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageSubscriptions)
	modal := &recordingModal{}
	m.Update(pages.OpenModal{Modal: modal})
	if len(m.modals) != 1 {
		t.Fatal("modal not pushed")
	}
	// A Huh/Bubbles command message (focus advance, blink) must return to the
	// modal, not be forwarded to the background page.
	m.Update(probeCmdMsg{value: 7})
	if modal.others != 1 {
		t.Fatalf("modal received %d non-key messages, want 1", modal.others)
	}
	// A key must also reach the modal.
	m.Update(keyCode(tea.KeyTab))
	if modal.keys != 1 {
		t.Fatalf("modal received %d keys, want 1", modal.keys)
	}
	// Background page must not have consumed the Tab as focus movement.
	if m.page != keymap.PageSubscriptions {
		t.Fatalf("background navigation occurred while a modal was open: %v", m.page)
	}
}
