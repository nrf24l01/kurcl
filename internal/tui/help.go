package tui

import (
	"charm.land/bubbles/v2/key"
)

// ShortHelp implements help.KeyMap. The hints follow the focused view and input
// mode; there is no second, independent key table.
func (m Model) ShortHelp() []key.Binding {
	if m.confirm != nil {
		return []key.Binding{m.keymap.ConfirmYes, m.keymap.ConfirmNo}
	}
	if m.input != inputNone {
		if m.input == inputSubURL || m.input == inputSubName {
			tab := key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next field"))
			return []key.Binding{m.keymap.Submit, tab, m.keymap.Back}
		}
		return []key.Binding{m.keymap.Submit, m.keymap.Back}
	}
	global := []key.Binding{m.keymap.NextView, m.keymap.Help, m.keymap.Quit}
	switch m.view {
	case viewNodes:
		return append([]key.Binding{
			m.keymap.Details, m.keymap.SelectNode, m.keymap.Test, m.keymap.TestAll,
			m.keymap.ToggleEnable, m.keymap.Filter, m.keymap.Add,
		}, global...)
	case viewSubscriptions:
		return append([]key.Binding{
			m.keymap.Add, m.keymap.Refresh, m.keymap.RefreshAll, m.keymap.ToggleEnable,
			m.keymap.Remove,
		}, global...)
	case viewLogs:
		return append([]key.Binding{
			m.keymap.Pause, m.keymap.Follow, m.keymap.Filter, m.keymap.Level, m.keymap.Source,
		}, global...)
	case viewSettings:
		return append([]key.Binding{
			m.keymap.Connect, m.keymap.Disconnect, m.keymap.Reconnect,
			m.keymap.ReloadConfig, m.keymap.RestartCore,
		}, global...)
	default:
		return append([]key.Binding{
			m.keymap.Connect, m.keymap.Disconnect, m.keymap.Reconnect, m.keymap.Refresh,
		}, global...)
	}
}

// FullHelp implements help.KeyMap.
func (m Model) FullHelp() [][]key.Binding {
	navigation := []key.Binding{m.keymap.Up, m.keymap.Down, m.keymap.PageUp, m.keymap.PageDown, m.keymap.Top, m.keymap.Bottom}
	global := []key.Binding{m.keymap.NextView, m.keymap.PrevView, m.keymap.Help, m.keymap.Quit, m.keymap.ForceQuit}
	switch m.view {
	case viewNodes:
		return [][]key.Binding{
			navigation,
			{m.keymap.Details, m.keymap.SelectNode, m.keymap.Test, m.keymap.TestAll},
			{m.keymap.ToggleEnable, m.keymap.Filter, m.keymap.Sort, m.keymap.Add, m.keymap.Refresh},
			global,
		}
	case viewSubscriptions:
		return [][]key.Binding{
			navigation,
			{m.keymap.Add, m.keymap.Refresh, m.keymap.RefreshAll},
			{m.keymap.ToggleEnable, m.keymap.Remove},
			global,
		}
	case viewLogs:
		return [][]key.Binding{
			navigation,
			{m.keymap.Pause, m.keymap.Follow, m.keymap.Filter},
			{m.keymap.Level, m.keymap.Source},
			global,
		}
	case viewSettings:
		return [][]key.Binding{
			navigation,
			{m.keymap.Connect, m.keymap.Disconnect, m.keymap.Reconnect},
			{m.keymap.RestartCore, m.keymap.ReloadConfig, m.keymap.Refresh},
			global,
		}
	default:
		return [][]key.Binding{
			{m.keymap.Connect, m.keymap.Disconnect, m.keymap.Reconnect},
			{m.keymap.RestartCore, m.keymap.Refresh},
			global,
		}
	}
}
