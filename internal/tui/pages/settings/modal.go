package settings

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

type dialogFocus int

const (
	focusCancel dialogFocus = iota
	focusConfirm
)

// confirmModal is a real confirmation layer. It never mutates applied config;
// it emits exactly one root action on confirmation. Default focus is Cancel.
type confirmModal struct {
	theme       theme.Theme
	title       string
	message     string
	detail      string
	confirmText string
	destructive bool
	focus       dialogFocus
	returnFocus keymap.Focus
	closed      bool
	result      tea.Msg
	scroll      int
}

func newConfirmReload(t theme.Theme, path string, origin keymap.Focus) *confirmModal {
	return &confirmModal{
		theme:       t,
		title:       "Reload configuration",
		message:     "Validate and reload the on-disk configuration?",
		detail:      "Validates " + path + ". This can interrupt connectivity while the daemon revalidates. This release reports restart_required when runtime state cannot be hot-applied; it never claims the running proxy changed when it did not.",
		confirmText: "Reload",
		returnFocus: origin,
	}
}

func newConfirmRestart(t theme.Theme, origin keymap.Focus) *confirmModal {
	return &confirmModal{
		theme:       t,
		title:       "Restart core",
		message:     "Restart the proxy core now?",
		detail:      "Active connections will be interrupted. The daemon restores desired connectivity after the core restarts.",
		confirmText: "Restart core",
		destructive: true,
		returnFocus: origin,
	}
}

func (m *confirmModal) Kind() keymap.ModalKind { return keymap.ModalConfirm }

func (m *confirmModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "esc", "n":
		m.closed = true
		return m, nil
	case "tab", "shift+tab", "right", "left":
		if m.focus == focusCancel {
			m.focus = focusConfirm
		} else {
			m.focus = focusCancel
		}
		return m, nil
	case "y":
		// y confirms only when the dialog is visible, which it is here.
		return m.confirm()
	case "enter":
		// Enter confirms only when the user explicitly moved focus to the
		// destructive action; the default is Cancel.
		if m.focus == focusConfirm {
			return m.confirm()
		}
		return m, nil
	}
	return m, nil
}

func (m *confirmModal) confirm() (pages.Modal, tea.Cmd) {
	m.closed = true
	if m.destructive {
		m.result = pages.RestartCore{}
	} else {
		m.result = pages.ReloadConfig{}
	}
	return m, nil
}

func (m *confirmModal) View(width, height int) string {
	body := components.SanitizeMultiline(m.message)
	if strings.TrimSpace(m.detail) != "" {
		body += "\n\n" + components.SanitizeMultiline(m.detail)
	}
	buttons := m.buttons()
	return components.BoundedPanel(m.theme, components.PanelSpec{
		Rect:      layout.Rect{X: 0, Y: 0, W: width, H: height},
		Title:     m.title,
		Body:      body,
		Footer:    buttons,
		Focused:   true,
		PaddingH:  1,
		WrapBody:  true,
		Scroll:    m.scroll,
		FooterRaw: true,
	})
}

func (m *confirmModal) buttons() string {
	cancel := components.Action{Label: "Cancel", Kind: components.ActionSecondary, Enabled: true}
	kind := components.ActionPrimary
	if m.destructive {
		kind = components.ActionDanger
	}
	confirm := components.Action{Label: m.confirmText, Kind: kind, Enabled: true}
	return m.renderButton(cancel, m.focus == focusCancel) + "  " + m.renderButton(confirm, m.focus == focusConfirm)
}

func (m *confirmModal) renderButton(a components.Action, focused bool) string {
	label := components.SanitizeLine(a.Label)
	if m.theme.IsNoColor() {
		if focused {
			return "> [ " + label + " ]"
		}
		return "  [ " + label + " ]"
	}
	style := m.theme.Styles.Button
	if focused {
		style = m.theme.Styles.ButtonFocused
	}
	if a.Kind == components.ActionDanger {
		if focused {
			style = m.theme.Styles.ButtonDangerFocused
		} else {
			style = m.theme.Styles.ButtonDanger
		}
	}
	return style.Render("[ " + label + " ]")
}

func (m *confirmModal) Resize(int, int) {}

func (m *confirmModal) DesiredSize(termW, termH int) (int, int, bool) {
	fullscreen := termW < 60 || termH < 18
	width := min(74, max(40, termW-4))
	height := min(16, max(10, termH-4))
	return width, height, fullscreen
}

func (m *confirmModal) Closed() bool    { return m.closed }
func (m *confirmModal) Result() tea.Msg { return m.result }
func (m *confirmModal) ReturnFocus() keymap.Focus {
	if m.returnFocus == keymap.FocusNone || m.returnFocus == keymap.FocusModal {
		return keymap.FocusDetail
	}
	return m.returnFocus
}
func (m *confirmModal) Destructive() bool { return m.destructive }
func (m *confirmModal) Reset()            {}

var _ pages.Modal = (*confirmModal)(nil)
