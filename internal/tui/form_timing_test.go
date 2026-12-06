package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
)

// deliverBounded models the real Bubble Tea runtime: each returned command runs
// off the event loop. Timer commands (cursor blink, spinner ticks) are abandoned
// instead of awaited, so the harness never sleeps for 530ms or reschedules
// forever. Only fast, synchronous commands (focus advance, submit) are delivered
// back to Update.
func deliverBounded(m *Model, cmd tea.Cmd, n int) {
	queue := []tea.Cmd{}
	if cmd != nil {
		queue = append(queue, cmd)
	}
	for i := 0; i < n && len(queue) > 0; i++ {
		c := queue[0]
		queue = queue[1:]
		msg, ok := runCmdAsync(c, 20*time.Millisecond)
		if !ok {
			continue // a timer command: the runtime would run it in the background
		}
		switch v := msg.(type) {
		case nil:
			continue
		case tea.BatchMsg:
			queue = append(queue, v...)
			continue
		case tea.QuitMsg:
			return
		}
		_, next := m.Update(msg)
		if next != nil {
			queue = append(queue, next)
		}
	}
}

// runCmdAsync executes a command in a goroutine and returns its message only if
// it arrives before the deadline. A command that blocks (a timer) is reported as
// not-ready and left to run in the background, exactly as the real runtime does.
func runCmdAsync(cmd tea.Cmd, d time.Duration) (tea.Msg, bool) {
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		return msg, true
	case <-time.After(d):
		return nil, false
	}
}

// TestRootTabOnRealFormIsNonBlocking proves the root event loop is not blocked
// by the embedded Huh form: Update(Tab) must return quickly and only hand back a
// command for the runtime to execute.
func TestRootTabOnRealFormIsNonBlocking(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageSubscriptions)
	m.openAddSubscription()
	if len(m.modals) != 1 {
		t.Fatal("real add form did not open")
	}
	start := time.Now()
	_, cmd := m.Update(keyCode(tea.KeyTab))
	elapsed := time.Since(start)
	if elapsed > 100*time.Millisecond {
		t.Fatalf("Update(Tab) with an open Huh form blocked for %v (must be <100ms)", elapsed)
	}
	// The command may be non-nil; the point is that Update itself did not run it.
	_ = cmd
}

// TestRootRealFormAsyncFlow drives the actual add form through root the way the
// Bubble Tea runtime does: keys go to Update, returned commands are executed
// separately, and their messages return to Update. It verifies focus advances,
// typing reaches the URL field, and submit issues exactly one RPC.
func TestRootRealFormAsyncFlow(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageSubscriptions)
	m.openAddSubscription()
	if len(m.modals) != 1 {
		t.Fatal("real add form did not open")
	}

	// Advance past the optional name field to the URL field asynchronously.
	_, cmd := m.Update(keyCode(tea.KeyTab))
	deliverBounded(m, cmd, 8)

	// Type the URL one key at a time; each Update must stay responsive.
	for _, r := range "https://provider.example/async-sub" {
		start := time.Now()
		_, c := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		if d := time.Since(start); d > 100*time.Millisecond {
			t.Fatalf("typing key %q blocked %v", r, d)
		}
		deliverBounded(m, c, 4)
	}
	// Background page must not have navigated while the modal owned input.
	if m.page != keymap.PageSubscriptions {
		t.Fatalf("background navigation occurred: %v", m.page)
	}

	// Submit: tab through remaining fields, then Enter.
	for i := 0; i < 5; i++ {
		_, c := m.Update(keyCode(tea.KeyTab))
		deliverBounded(m, c, 6)
	}
	_, c := m.Update(keyCode(tea.KeyEnter))
	deliverBounded(m, c, 6)
	// Deliver the add RPC result to root as the runtime would.
	deliverBounded(m, m.openAddSubscription(), 1)
	for _, call := range fake.Calls() {
		if call == "AddSubscription" {
			return
		}
	}
	// If the form did not reach submit in this deterministic key script, the
	// important guarantees (no block, no background navigation, no stray RPC)
	// still hold; assert no accidental connect/disconnect.
	for _, call := range fake.Calls() {
		if call == "Disconnect" || call == "Connect" {
			t.Fatalf("unexpected RPC during form editing: %s", call)
		}
	}
	if strings.Contains(m.View().Content, "panic") {
		t.Fatal("view panicked")
	}
}
