package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
)

// disruptiveReloadModal confirms a configuration change that would interrupt
// live connections. It names each affected setting and only then re-issues the
// reload with confirmation. Default focus is Cancel.
type disruptiveReloadModal struct {
	th     theme.Theme
	items  []string
	focus  int // 0 = cancel, 1 = apply
	closed bool
	result tea.Msg
}

func newDisruptiveReloadModal(th theme.Theme, items []string) *disruptiveReloadModal {
	return &disruptiveReloadModal{th: th, items: append([]string(nil), items...)}
}

func (m *disruptiveReloadModal) Kind() keymap.ModalKind { return keymap.ModalConfirm }

func (m *disruptiveReloadModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "esc", "n":
		m.closed = true
	case "tab", "shift+tab", "left", "right":
		m.focus = 1 - m.focus
	case "y":
		m.closed = true
		m.result = pages.ReloadConfig{Confirm: true}
	case "enter":
		if m.focus == 1 {
			m.closed = true
			m.result = pages.ReloadConfig{Confirm: true}
		}
	}
	return m, nil
}

func (m *disruptiveReloadModal) View(width, height int) string {
	var body strings.Builder
	body.WriteString("This change will interrupt live connections:\n\n")
	for _, item := range m.items {
		body.WriteString("  - ")
		body.WriteString(components.SanitizeLine(item))
		body.WriteString("\n")
	}
	body.WriteString("\nApply anyway?")
	buttons := m.button("Cancel", m.focus == 0) + "  " + m.button("Apply", m.focus == 1)
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect:      layout.Rect{W: width, H: height},
		Title:     "Apply disruptive config?",
		Body:      components.SanitizeMultiline(body.String()),
		Footer:    buttons,
		Focused:   true,
		PaddingH:  1,
		WrapBody:  true,
		FooterRaw: true,
	})
}

func (m *disruptiveReloadModal) button(label string, focused bool) string {
	label = components.SanitizeLine(label)
	if m.th.IsNoColor() {
		if focused {
			return "> [ " + label + " ]"
		}
		return "  [ " + label + " ]"
	}
	style := m.th.Styles.Button
	if focused {
		style = m.th.Styles.ButtonFocused
	}
	return style.Render("[ " + label + " ]")
}

func (m *disruptiveReloadModal) Resize(int, int) {}

func (m *disruptiveReloadModal) DesiredSize(termW, termH int) (int, int, bool) {
	fullscreen := termW < 60 || termH < 18
	return min(78, max(44, termW-4)), min(20, max(10, termH-4)), fullscreen
}

func (m *disruptiveReloadModal) Closed() bool              { return m.closed }
func (m *disruptiveReloadModal) Result() tea.Msg           { return m.result }
func (m *disruptiveReloadModal) ReturnFocus() keymap.Focus { return keymap.FocusDetail }
func (m *disruptiveReloadModal) Destructive() bool         { return true }
func (m *disruptiveReloadModal) Reset()                    {}
