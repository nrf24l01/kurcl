package settings

import (
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
)

func (m *Model) Resize(rect layout.Rect) {
	oldW := m.rect.W
	m.rect = rect
	m.layout()
	if oldW != rect.W {
		m.rebuildDetail(true)
	} else {
		m.rebuildDetail(false)
	}
}

func (m *Model) layout() {
	r := m.rect
	m.headerRect = layout.Rect{}
	m.listRect = layout.Rect{}
	m.detailRect = layout.Rect{}
	m.split = false
	if r.Empty() {
		m.list.SetWidth(0)
		m.list.SetHeight(0)
		m.viewport.SetWidth(0)
		m.viewport.SetHeight(0)
		return
	}
	headerH := 0
	if r.H >= 4 {
		m.headerRect = layout.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}
		headerH = 1
	}
	body := layout.Rect{X: r.X, Y: r.Y + headerH, W: r.W, H: max(0, r.H-headerH)}
	if body.Empty() {
		return
	}
	if r.W >= compactWidth && body.H >= 6 {
		sidebar := min(30, max(22, r.W/4))
		if body.W-sidebar-1 >= 30 {
			m.split = true
			m.listRect = layout.Rect{X: body.X, Y: body.Y, W: sidebar, H: body.H}
			m.detailRect = layout.Rect{X: body.X + sidebar + 1, Y: body.Y, W: body.W - sidebar - 1, H: body.H}
		}
	}
	if !m.split {
		if m.detailOpen {
			m.detailRect = body
		} else {
			m.listRect = body
		}
	}

	if !m.listRect.Empty() {
		inner := components.PanelInner(m.listRect, 1, 0, false)
		// The panel title consumes one inner line and there is no footer.
		m.list.SetWidth(max(1, inner.W))
		m.list.SetHeight(max(1, inner.H-1))
	} else {
		m.list.SetWidth(0)
		m.list.SetHeight(0)
	}
	if !m.detailRect.Empty() {
		inner := components.PanelInner(m.detailRect, 1, 0, false)
		m.viewport.SetWidth(max(1, inner.W))
		// Panel title + footer consume two inner lines.
		m.viewport.SetHeight(max(1, inner.H-2))
		m.viewport.SetYOffset(m.viewport.YOffset())
	} else {
		m.viewport.SetWidth(0)
		m.viewport.SetHeight(0)
	}
}

func (m *Model) headerLine() string {
	right := "Read-only"
	if m.snap.rpcOffline {
		right = "RPC OFFLINE"
	} else if m.selectedCategory().name == CategorySelection {
		right = "Config read-only · live routing"
	}
	return components.SectionHeader(m.theme, components.SectionHeaderSpec{
		Width:  m.headerRect.W,
		Title:  "Settings",
		Detail: m.selectedCategory().label,
		Right:  right,
	})
}

func (m *Model) listPanel() string {
	if m.listRect.Empty() {
		return ""
	}
	return components.BoundedPanel(m.theme, components.PanelSpec{
		Rect:     m.listRect,
		Title:    "Categories",
		Body:     m.list.View(),
		Focused:  m.focus == keymap.FocusPrimary,
		PaddingH: 1,
	})
}

func (m *Model) detailPanel() string {
	if m.detailRect.Empty() {
		return ""
	}
	footer := "Read-only · L reload · C restart"
	raw := m.selectedCategory().name == CategoryRaw
	selection := m.selectedCategory().name == CategorySelection
	if m.snap.rpcOffline {
		footer = "RPC offline — reload/restart disabled"
		if raw {
			footer = "Read-only viewport · RPC offline — reload/restart disabled"
		}
	} else if raw {
		footer = "Read-only viewport · L reload · C restart"
	} else if selection {
		footer = "Config read-only · m live routing · L reload · C restart"
	}
	return components.BoundedPanel(m.theme, components.PanelSpec{
		Rect:     m.detailRect,
		Title:    m.selectedCategory().label,
		Body:     m.viewport.View(),
		Footer:   footer,
		Focused:  m.focus == keymap.FocusDetail || m.focus == keymap.FocusActions,
		PaddingH: 1,
	})
}

// View renders exactly rect.W x rect.H display cells. It does not rebuild
// detail content or resize widgets; Resize/Update/SetSnapshot own those actions.
func (m *Model) View(rect layout.Rect) string {
	if rect.Empty() {
		return ""
	}
	lines := make([]string, 0, rect.H)
	if !m.headerRect.Empty() {
		lines = append(lines, m.headerLine())
	}
	bodyH := rect.H - len(lines)
	if bodyH <= 0 {
		return components.FitBlock(strings.Join(lines, "\n"), rect.W, rect.H)
	}
	body := layout.Rect{X: rect.X, Y: rect.Y + len(lines), W: rect.W, H: bodyH}
	var rendered string
	switch {
	case m.split:
		rendered = components.SplitPane(components.SplitPaneSpec{
			Rect:       body,
			MainRect:   m.listRect,
			DetailRect: m.detailRect,
			Main:       m.listPanel(),
			Detail:     m.detailPanel(),
			Gap:        1,
		})
	case m.detailOpen:
		rendered = m.detailPanel()
	default:
		rendered = m.listPanel()
	}
	if rendered == "" {
		rendered = components.FitBlock(m.theme.Styles.Muted.Render("Resize the terminal to show settings."), body.W, body.H)
	}
	lines = append(lines, strings.Split(rendered, "\n")...)
	if len(lines) == 0 {
		lines = append(lines, m.headerLine())
	}
	return components.FitBlock(strings.Join(lines, "\n"), rect.W, rect.H)
}
