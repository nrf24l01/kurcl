package settings

import (
	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
)

func (m *Model) Update(msg tea.Msg) (pages.Page, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		// The foundation keymap deliberately stops advertising `e` on Settings
		// because no typed write RPC exists. The binding still exists, so
		// invoking it must explain the read-only policy instead of being
		// silently swallowed (DESIGN §9.2, §8.2).
		if m.keys.Matches(msg, keymap.ActionEdit) {
			return m.handle(keymap.ActionEdit)
		}
		if act, ok := m.keys.MatchPage(msg, keymap.PageSettings); ok {
			return m.handle(act)
		}
		// Unmatched keys still scroll the focused widget (for example a future
		// key binding), but only one navigation mechanism receives them.
		if m.focus == keymap.FocusPrimary {
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(msg)
			m.afterListMove()
			return m, cmd
		}
		if m.focus == keymap.FocusDetail || m.focus == keymap.FocusActions {
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(msg)
			return m, cmd
		}
	case pages.MutationResult:
		switch msg.Kind {
		case "config", "config.reload", "config.apply":
			if msg.Err != nil {
				m.lastReload = ""
				m.lastReloadErr = components.SanitizeLine(msg.Err.Error())
				m.notice = "Config reload failed"
				m.noticeStatus = theme.StatusDanger
			} else {
				m.lastReload = components.SanitizeLine(msg.Message)
				m.lastReloadErr = ""
				m.notice = components.SanitizeLine(msg.Message)
				m.noticeStatus = theme.StatusInfo
			}
			m.rebuildDetail(false)
			return m, nil
		}
	case tea.MouseWheelMsg:
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) handle(act keymap.Action) (pages.Page, tea.Cmd) {
	switch act {
	case keymap.ActionInspect:
		switch {
		case m.focus == keymap.FocusPrimary:
			// Enter on a category opens it: compact reveals the detail pane,
			// wide moves focus into the already visible detail pane.
			if m.rect.W < compactWidth {
				m.detailOpen = true
			}
			m.focus = keymap.FocusDetail
			m.layout()
			m.rebuildDetail(true)
			return m, nil
		default:
			// Enter on the detail pane opens the full scrollable redacted
			// report so nothing (notably capability reasons/errors) is only
			// available as a clipped single copy.
			return m, m.openReportCmd()
		}
	case keymap.ActionBack:
		switch m.focus {
		case keymap.FocusActions:
			m.focus = keymap.FocusDetail
		case keymap.FocusDetail:
			m.focus = keymap.FocusPrimary
			if m.rect.W < compactWidth {
				m.detailOpen = false
			}
			m.layout()
		case keymap.FocusPrimary:
			if m.detailOpen {
				m.detailOpen = false
				m.layout()
			}
		}
		return m, nil
	case keymap.ActionReloadConfig:
		if m.snap.rpcOffline {
			return m, notifyCmd("Daemon unreachable", "Config reload needs a live RPC connection. Reconnect is automatic.", theme.StatusDanger)
		}
		return m, openModalCmd(newConfirmReload(m.theme, m.configPath(), m.originFocus()))
	case keymap.ActionInstallCore:
		if m.snap.rpcOffline {
			return m, notifyCmd("Daemon unreachable", "The installer runs locally in the TUI and does not need the daemon; press I again when online to refresh afterwards.", theme.StatusWarning)
		}
		return m, func() tea.Msg { return pages.OpenInstallCore{} }
	case keymap.ActionRouteMode:
		// Live routing policy is distinct from read-only config editing. `m`
		// opens the typed routing dialog; it never reloads or restarts.
		if m.selectedCategory().name != CategorySelection {
			m.OpenCategory(CategorySelection)
		}
		return m, func() tea.Msg { return pages.OpenRoutingMode{} }
	case keymap.ActionRestartCore:
		if m.snap.rpcOffline {
			return m, notifyCmd("Daemon unreachable", "Core restart needs a live RPC connection. Reconnect is automatic.", theme.StatusDanger)
		}
		return m, openModalCmd(newConfirmRestart(m.theme, m.originFocus()))
	case keymap.ActionEdit:
		if m.snap.rpcOffline {
			return m, notifyCmd("Daemon unreachable", "Editing settings needs a live RPC connection. Reconnect is automatic.", theme.StatusDanger)
		}
		return m, func() tea.Msg { return pages.OpenSettingsEditor{} }
	case keymap.ActionNavUp:
		if m.focus == keymap.FocusPrimary {
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
			m.afterListMove()
			return m, cmd
		}
		m.viewport.ScrollUp(1)
		return m, nil
	case keymap.ActionNavDown:
		if m.focus == keymap.FocusPrimary {
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
			m.afterListMove()
			return m, cmd
		}
		m.viewport.ScrollDown(1)
		return m, nil
	case keymap.ActionPageUp:
		if m.focus == keymap.FocusPrimary {
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
			m.afterListMove()
			return m, cmd
		}
		m.viewport.PageUp()
		return m, nil
	case keymap.ActionPageDn:
		if m.focus == keymap.FocusPrimary {
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
			m.afterListMove()
			return m, cmd
		}
		m.viewport.PageDown()
		return m, nil
	case keymap.ActionTop:
		if m.focus == keymap.FocusPrimary {
			m.list.Select(0)
			m.afterListMove()
			return m, nil
		}
		m.viewport.GotoTop()
		return m, nil
	case keymap.ActionBottom:
		if m.focus == keymap.FocusPrimary {
			m.list.Select(len(m.categories) - 1)
			m.afterListMove()
			return m, nil
		}
		m.viewport.GotoBottom()
		return m, nil
	}
	return m, nil
}

// openReportCmd opens the full report for the selected category. Root hosts it
// as a page modal; the modal never performs RPC or disk access.
func (m *Model) openReportCmd() tea.Cmd {
	idx := m.selected
	title := reportTitle(m.selectedCategory().label)
	modal := newReportModal(m.theme, m.keys, title, func(width int) string {
		return m.detailContentFor(idx, width)
	})
	return openModalCmd(modal)
}

// originFocus is the focus context that opened a confirm, restored on close.
func (m *Model) originFocus() keymap.Focus {
	switch m.focus {
	case keymap.FocusPrimary, keymap.FocusDetail, keymap.FocusActions:
		return m.focus
	default:
		return keymap.FocusDetail
	}
}

func (m *Model) afterListMove() {
	idx := m.list.Index()
	if idx < 0 || idx >= len(m.categories) {
		return
	}
	if idx != m.selected {
		m.selected = idx
		m.rebuildDetail(true)
	}
}

func openModalCmd(m pages.Modal) tea.Cmd {
	return func() tea.Msg { return pages.OpenModal{Modal: m} }
}

func notifyCmd(message, detail string, status theme.Status) tea.Cmd {
	return func() tea.Msg {
		return pages.Notify{Message: components.SanitizeLine(message), Detail: components.SanitizeLine(detail), Status: status}
	}
}

// Hints returns only actions that work. The typed settings editor exists
// (WriteSupported), so edit is advertised when the RPC is up; live actions are
// hidden while offline because there is no daemon to apply them to.
func (m *Model) Hints() []keymap.Action {
	h := make([]keymap.Action, 0, 6)
	// Enter works in both places: it opens a category from the list and the
	// full report from the detail pane.
	h = append(h, keymap.ActionInspect)
	h = append(h, keymap.ActionRouteMode)
	if m.focus == keymap.FocusDetail || m.focus == keymap.FocusActions || m.detailOpen {
		h = append(h, keymap.ActionBack)
	}
	if !m.snap.rpcOffline {
		h = append(h, keymap.ActionEdit, keymap.ActionInstallCore, keymap.ActionReloadConfig, keymap.ActionRestartCore)
	}
	return h
}
