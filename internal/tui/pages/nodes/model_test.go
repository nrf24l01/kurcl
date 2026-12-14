package nodes

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/tui/fixtures"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

func newTestPage(t *testing.T, id fixtures.ID) (*Model, *fixtures.Client, viewmodel.Snapshot) {
	t.Helper()
	clock := fixtures.FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	fake := fixtures.NewClient(fixtures.MustLookup(id), clock)
	resp, err := fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	snap := viewmodel.Project(resp, clock.Now())
	// Give the active node a detail so the pane has content.
	active := snap.ActiveNodeID()
	if active != "" {
		if d, err := fake.GetNode(context.Background(), active); err == nil {
			snap.Details[active] = viewmodel.ProjectNodeDetail(d.GetNode(), active, clock.Now())
		}
	}
	deps := pages.Deps{Client: fake, Clock: clock, Theme: theme.DarkTheme(), Keys: keymap.Default()}
	m := New(deps).(*Model)
	m.SetSnapshot(snap)
	m.Resize(layout.Rect{W: 120, H: 35})
	if cmd := m.AfterSnapshot(); cmd != nil {
		if msg := cmd(); msg != nil {
			m.Update(msg)
		}
	}
	m.Resize(layout.Rect{W: 120, H: 35})
	return m, fake, snap
}

func r(k rune) tea.KeyPressMsg     { return tea.KeyPressMsg{Code: k, Text: string(k)} }
func kc(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func TestFooterLegendMarkedAsBadges(t *testing.T) {
	clock := fixtures.FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	resp, err := fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	snap := viewmodel.Project(resp, clock.Now())
	snap.Nodes[0].Pinned = true
	deps := pages.Deps{Client: fake, Clock: clock, Theme: theme.DarkTheme(), Keys: keymap.Default()}
	m := New(deps).(*Model)
	m.SetSnapshot(snap)
	m.Resize(layout.Rect{W: 120, H: 35})
	if !strings.Contains(m.footer, "badges: M member · P pin") {
		t.Fatalf("footer legend not marked as badges: %q", m.footer)
	}
	if strings.Contains(m.footer, " · M member · P pin") {
		t.Fatalf("legend rendered as bare keys: %q", m.footer)
	}
}

func TestCursorMovementNeverSelectsProduction(t *testing.T) {
	m, fake, snap := newTestPage(t, fixtures.F01)
	active := snap.ActiveNodeID()
	first := m.table.SelectedID()
	m.Update(r('j'))
	m.Update(r('j'))
	if m.table.SelectedID() == first && len(m.filtered) > 2 {
		t.Fatal("cursor did not move")
	}
	for _, call := range fake.Calls() {
		if strings.HasPrefix(call, "SelectNode") {
			t.Fatalf("moving the cursor selected production: %s", call)
		}
	}
	if m.snap.ActiveNodeID() != active {
		t.Fatal("active node changed without an explicit action")
	}
}

func TestExplicitSelectEmitsActionAndConfirmsHealthyActive(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	// Move to a non-active node.
	m.Update(r('j'))
	var got pages.SelectNode
	_, cmd := m.Update(r('s'))
	if cmd == nil {
		t.Fatal("s on an ineligible/other node produced no command")
	}
	msg := cmd()
	switch v := msg.(type) {
	case pages.SelectNode:
		got = v
	case pages.OpenModal:
		// Confirm dialog: cancel by default, confirm with y then capture.
		next, c2 := v.Modal.Update(r('y'))
		_ = next
		if c2 == nil {
			t.Fatal("confirm did not emit an action")
		}
		if sel, ok := c2().(pages.SelectNode); ok {
			got = sel
		} else {
			t.Fatalf("confirm emitted %T", c2())
		}
	default:
		t.Fatalf("s emitted %T", msg)
	}
	if got.NodeID == "" {
		t.Fatal("select action has no node id")
	}
}

func TestIncompatibleNodeExplainsReason(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	// Filter to incompatible nodes.
	m.filter = filterIncompatible
	m.sync()
	if len(m.filtered) == 0 {
		t.Skip("fixture has no incompatible node")
	}
	m.table.SetCursor(0)
	_, cmd := m.Update(r('t'))
	if cmd == nil {
		t.Fatal("t on incompatible node produced no command")
	}
	msg, ok := cmd().(pages.Notify)
	if !ok {
		t.Fatalf("expected explanatory Notify, got %T", cmd())
	}
	if !strings.Contains(strings.ToLower(msg.Detail), "version") &&
		!strings.Contains(strings.ToLower(msg.Detail), "incompat") &&
		!strings.Contains(strings.ToLower(msg.Detail), "requires") {
		t.Fatalf("reason not actionable: %q", msg.Detail)
	}
}

func TestSortRestoresCursorByStableID(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	m.Update(r('j'))
	id := m.table.SelectedID()
	m.sort = sortName
	m.sync()
	if got := m.table.SelectedID(); got != id {
		t.Fatalf("cursor id changed after sort: %q -> %q", id, got)
	}
}

func TestEnterOpensDetailWithoutSelecting(t *testing.T) {
	m, fake, snap := newTestPage(t, fixtures.F01)
	m.Update(r('j'))
	_, cmd := m.Update(kc(tea.KeyEnter))
	if cmd != nil {
		_ = cmd()
	}
	for _, call := range fake.Calls() {
		if strings.HasPrefix(call, "SelectNode") {
			t.Fatal("Enter selected production")
		}
	}
	if m.snap.ActiveNodeID() != snap.ActiveNodeID() {
		t.Fatal("active node changed on Enter")
	}
}

func TestLatencyMissingRendersDash(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	m.filter = filterIncompatible
	m.sync()
	if len(m.filtered) == 0 {
		t.Skip("no incompatible fixture")
	}
	n := m.filtered[0]
	if n.LatencyMS != nil {
		t.Skip("fixture latency present")
	}
	for _, row := range m.table.Rows() {
		if row.ID != n.ID {
			continue
		}
		for _, cell := range row.Cells {
			if strings.Contains(cell.Text, "0 ms") {
				t.Fatalf("absent latency rendered as 0 ms: %+v", row.Cells)
			}
		}
	}
}

func TestSearchConsumesGlobalKeys(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	m.Update(r('/'))
	if m.Focus() != keymap.FocusText {
		t.Fatalf("search did not focus text")
	}
	for _, key := range []rune{'q', 'c', 'R', '1'} {
		_, cmd := m.Update(r(key))
		if cmd != nil {
			if _, ok := cmd().(tea.QuitMsg); ok {
				t.Fatalf("typing %q quit", key)
			}
		}
	}
	if !strings.Contains(m.search.Value(), "qcR1") {
		t.Fatalf("search value = %q, want typed text", m.search.Value())
	}
	m.Update(kc(tea.KeyEsc))
	if m.Focus() != keymap.FocusPrimary {
		t.Fatal("esc did not return focus to the table")
	}
}

func TestResizeWhileEditingKeepsDraft(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	m.Update(r('/'))
	for _, ch := range []rune("fin") {
		m.Update(r(ch))
	}
	want := m.search.Value()
	m.Resize(layout.Rect{W: 95, H: 24})
	m.Resize(layout.Rect{W: 120, H: 40})
	if m.search.Value() != want {
		t.Fatalf("draft lost on resize: %q -> %q", want, m.search.Value())
	}
	if m.Focus() != keymap.FocusText {
		t.Fatal("resize stole text focus")
	}
}

func TestSelectConfirmEnterCancels(t *testing.T) {
	m, fake, _ := newTestPage(t, fixtures.F01)
	m.Update(r('j'))
	_, cmd := m.Update(r('s'))
	if cmd == nil {
		t.Fatal("s produced no command")
	}
	msg := cmd()
	om, ok := msg.(pages.OpenModal)
	if !ok {
		t.Skip("selection did not require confirmation for this fixture")
	}
	next, c2 := om.Modal.Update(kc(tea.KeyEnter))
	if c2 != nil {
		if _, selected := c2().(pages.SelectNode); selected {
			t.Fatal("Enter confirmed a destructive confirm with Cancel default")
		}
	}
	_ = next
	for _, call := range fake.Calls() {
		if strings.HasPrefix(call, "SelectNode") {
			t.Fatal("cancel path selected a node")
		}
	}
}

func TestStyledFocusAndActiveMarkers(t *testing.T) {
	m, _, snap := newTestPage(t, fixtures.F01)
	m.SetFocus(keymap.FocusPrimary)
	focused := m.View(layout.Rect{W: 120, H: 35})
	if !strings.Contains(focused, "›") {
		t.Fatal("focused row lacks the › marker")
	}
	if !strings.Contains(focused, "●") {
		t.Fatal("active node marker missing")
	}
	if !strings.Contains(focused, "48;2;") {
		t.Fatalf("focused row lacks a 24-bit background: %q", focused[:min(400, len(focused))])
	}
	// No color: markers remain, ANSI gone.
	th := theme.NoColorTheme(theme.ModeDark)
	m.SetTheme(th)
	plain := m.View(layout.Rect{W: 120, H: 35})
	if strings.Contains(plain, "\x1b[") {
		t.Fatal("no-color nodes view emitted ANSI")
	}
	if !strings.Contains(plain, ">") || !strings.Contains(plain, "* ACTIVE") {
		t.Fatalf("ASCII markers missing in no-color mode")
	}
	if snap.ActiveNodeID() == "" {
		t.Fatal("fixture has no active node")
	}
}

func TestCompactColumnsMatchRowCells(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	m.Resize(layout.Rect{W: 80, H: 24})
	if !m.compact {
		t.Fatal("80 columns should use the compact policy")
	}
	head := m.table.Columns()
	if len(head) != 3 || head[0].Title != "NAME" || head[1].Title != "STATE" || head[2].Title != "PING" {
		t.Fatalf("compact header = %+v", head)
	}
	rows := m.table.Rows()
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	for _, r := range rows {
		if len(r.Cells) != 3 {
			t.Fatalf("row has %d cells for 3 compact columns", len(r.Cells))
		}
	}
	// Restore wide and confirm the wider policy returns with the same cursor.
	id := m.table.SelectedID()
	m.Resize(layout.Rect{W: 120, H: 40})
	if m.compact {
		t.Fatal("120 columns should use the wide policy")
	}
	if len(m.table.Columns()) != 6 {
		t.Fatalf("wide header = %+v", m.table.Columns())
	}
	if got := m.table.SelectedID(); got != id {
		t.Fatalf("cursor lost across column policy change: %q -> %q", id, got)
	}
	for _, r := range m.table.Rows() {
		if len(r.Cells) != 6 {
			t.Fatalf("wide row has %d cells", len(r.Cells))
		}
	}
}

func TestNarrowNodesUseListEssentials(t *testing.T) {
	m, _, _ := newTestPage(t, fixtures.F01)
	m.Resize(layout.Rect{W: 60, H: 13})
	if len(m.table.Columns()) != 3 {
		t.Fatalf("narrow columns = %+v, want name/state/ping", m.table.Columns())
	}
	for _, c := range m.table.Columns() {
		if c.Title == "PROTOCOL" || c.Title == "AGE" || c.Title == "SOURCE" {
			t.Fatalf("narrow list still shows %s", c.Title)
		}
	}
	out := m.View(layout.Rect{W: 60, H: 13})
	if !strings.Contains(out, "NAME") || !strings.Contains(out, "STATE") || !strings.Contains(out, "PING") {
		t.Fatalf("narrow list missing essentials:\n%s", out)
	}
	if strings.Contains(out, "PROTOCOL") || strings.Contains(out, "AGE") {
		t.Fatalf("narrow list shows wide metadata:\n%s", out)
	}
}
