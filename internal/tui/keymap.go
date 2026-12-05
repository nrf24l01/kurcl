package tui

import (
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
)

// KeyMap is the single source of truth for TUI key bindings. Views and the
// embedded Bubbles components derive their navigation bindings from this map so
// the help text and actual behavior cannot drift apart.
type KeyMap struct {
	Quit      key.Binding
	ForceQuit key.Binding
	Help      key.Binding
	NextView  key.Binding
	PrevView  key.Binding

	Up       key.Binding
	Down     key.Binding
	PageUp   key.Binding
	PageDown key.Binding
	Top      key.Binding
	Bottom   key.Binding

	Filter key.Binding
	Submit key.Binding
	Back   key.Binding

	Details      key.Binding
	Test         key.Binding
	TestAll      key.Binding
	Refresh      key.Binding
	RefreshAll   key.Binding
	Add          key.Binding
	Remove       key.Binding
	ToggleEnable key.Binding
	SelectNode   key.Binding
	Sort         key.Binding

	Connect      key.Binding
	Disconnect   key.Binding
	Reconnect    key.Binding
	RestartCore  key.Binding
	ReloadConfig key.Binding

	Pause  key.Binding
	Follow key.Binding
	Level  key.Binding
	Source key.Binding

	ConfirmYes key.Binding
	ConfirmNo  key.Binding
}

// DefaultKeyMap returns the documented Kurcl TUI key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Quit:      key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit TUI")),
		ForceQuit: key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "quit TUI")),
		Help:      key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		NextView:  key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next view")),
		PrevView:  key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "previous view")),

		Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		PageUp:   key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup", "page up")),
		PageDown: key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "page down")),
		Top:      key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("g/home", "top")),
		Bottom:   key.NewBinding(key.WithKeys("end", "G"), key.WithHelp("G/end", "bottom")),

		Filter: key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter")),
		Submit: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "submit")),
		Back:   key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back/cancel")),

		Details:      key.NewBinding(key.WithKeys("enter", "i"), key.WithHelp("enter/i", "details")),
		Test:         key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "test")),
		TestAll:      key.NewBinding(key.WithKeys("T"), key.WithHelp("T", "test all")),
		Refresh:      key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "refresh")),
		RefreshAll:   key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh all")),
		Add:          key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add")),
		Remove:       key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "remove")),
		ToggleEnable: key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "enable/disable")),
		SelectNode:   key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "select node")),
		Sort:         key.NewBinding(key.WithKeys("S"), key.WithHelp("S", "sort")),

		Connect:      key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "connect")),
		Disconnect:   key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "disconnect")),
		Reconnect:    key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "reconnect")),
		RestartCore:  key.NewBinding(key.WithKeys("C"), key.WithHelp("C", "restart core")),
		ReloadConfig: key.NewBinding(key.WithKeys("L"), key.WithHelp("L", "reload config")),

		Pause:  key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "pause/follow")),
		Follow: key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "follow")),
		Level:  key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "level filter")),
		Source: key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "source filter")),

		ConfirmYes: key.NewBinding(key.WithKeys("y", "enter"), key.WithHelp("y", "confirm")),
		ConfirmNo:  key.NewBinding(key.WithKeys("n", "esc"), key.WithHelp("n", "cancel")),
	}
}

func disabledBinding() key.Binding {
	return key.NewBinding(key.WithDisabled())
}

// tableKeyMap derives table navigation from the central key map. Half-page
// bindings are disabled so letters such as d/f remain available for actions.
func tableKeyMap(km KeyMap) table.KeyMap {
	return table.KeyMap{
		LineUp:       km.Up,
		LineDown:     km.Down,
		PageUp:       km.PageUp,
		PageDown:     km.PageDown,
		HalfPageUp:   disabledBinding(),
		HalfPageDown: disabledBinding(),
		GotoTop:      km.Top,
		GotoBottom:   km.Bottom,
	}
}

// viewportKeyMap derives scrolling from the central key map. It intentionally
// does not bind d/f/b/space, which are application actions in Kurcl.
func viewportKeyMap(km KeyMap) viewport.KeyMap {
	return viewport.KeyMap{
		PageDown:     km.PageDown,
		PageUp:       km.PageUp,
		HalfPageUp:   disabledBinding(),
		HalfPageDown: disabledBinding(),
		Up:           km.Up,
		Down:         km.Down,
		Left:         disabledBinding(),
		Right:        disabledBinding(),
	}
}
