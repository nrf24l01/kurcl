// Package keymap is the single typed source of truth for Kurcl TUI key
// bindings. Pages route keys through Context/Page matching instead of
// maintaining their own key tables, and contextual help is generated from the
// same bindings.
package keymap

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
)

// Action is a semantic command, independent of the physical key that triggers
// it. The same action can be rebound per user configuration.
type Action string

const (
	ActionQuit      Action = "quit"
	ActionForceQuit Action = "force-quit"
	ActionHelp      Action = "help"

	ActionFocusNext Action = "focus-next"
	ActionFocusPrev Action = "focus-prev"
	ActionBack      Action = "back"
	ActionSubmit    Action = "submit"
	ActionConfirm   Action = "confirm"
	ActionDeny      Action = "deny"

	ActionPages        Action = "pages"
	ActionPageOverview Action = "page.overview"
	ActionPageNodes    Action = "page.nodes"
	ActionPageSubs     Action = "page.subscriptions"
	ActionPageLogs     Action = "page.logs"
	ActionPageSettings Action = "page.settings"

	ActionNavUp   Action = "nav.up"
	ActionNavDown Action = "nav.down"
	ActionPageUp  Action = "nav.page-up"
	ActionPageDn  Action = "nav.page-down"
	ActionTop     Action = "nav.top"
	ActionBottom  Action = "nav.bottom"

	ActionInspect    Action = "inspect"
	ActionSelectNode Action = "node.select"
	ActionDiagnose   Action = "node.diagnose"
	ActionTest       Action = "node.test"
	ActionTestAll    Action = "node.test-all"
	ActionRefresh    Action = "refresh"
	ActionRefreshAll Action = "refresh-all"
	ActionAdd        Action = "add"
	ActionEdit       Action = "edit"
	ActionRemove     Action = "remove"
	ActionToggle     Action = "toggle"
	ActionFilter     Action = "filter"
	ActionSort       Action = "sort"
	ActionSearch     Action = "search"

	ActionConnect      Action = "connect"
	ActionDisconnect   Action = "disconnect"
	ActionReconnect    Action = "reconnect"
	ActionInstallCore  Action = "core.install"
	ActionRouteMode    Action = "route.mode"
	ActionRestartCore  Action = "core.restart"
	ActionReloadConfig Action = "config.reload"
	ActionCopy         Action = "copy"

	ActionPause  Action = "logs.pause"
	ActionFollow Action = "logs.follow"
	ActionLevel  Action = "logs.level"
	ActionSource Action = "logs.source"
)

// Scope describes where a binding is valid. Global bindings must not be
// dispatched while a text input or modal owns the keyboard.
type Scope string

const (
	ScopeGlobal     Scope = "global"
	ScopePage       Scope = "page"
	ScopeNavigation Scope = "navigation"
	ScopeModal      Scope = "modal"
	ScopeText       Scope = "text"
)

// Binding is a semantic action plus its default keys and help text. KeyLabel is
// the human-readable form shown in help (for example "↑/k"); when empty it is
// derived from Keys.
type Binding struct {
	Action   Action
	Keys     []string
	KeyLabel string
	Desc     string
	Scope    Scope
}

// KeyMap is an immutable-ish binding set. Use WithOverrides/WithBindings to
// create a customised copy; never mutate a shared map.
type KeyMap struct {
	bindings map[Action]Binding
	order    []Action
}

// Default returns the documented Kurcl bindings. Note that Tab is focus
// navigation, not page navigation: pages are selected only with 1-5.
func Default() KeyMap {
	bs := []Binding{
		{Action: ActionQuit, Keys: []string{"q"}, KeyLabel: "q", Desc: "quit UI", Scope: ScopeGlobal},
		{Action: ActionForceQuit, Keys: []string{"ctrl+c"}, KeyLabel: "ctrl+c", Desc: "quit UI", Scope: ScopeGlobal},
		{Action: ActionHelp, Keys: []string{"?"}, KeyLabel: "?", Desc: "help", Scope: ScopeGlobal},

		{Action: ActionFocusNext, Keys: []string{"tab"}, KeyLabel: "tab", Desc: "focus next", Scope: ScopeGlobal},
		{Action: ActionFocusPrev, Keys: []string{"shift+tab"}, KeyLabel: "shift+tab", Desc: "focus previous", Scope: ScopeGlobal},
		{Action: ActionBack, Keys: []string{"esc"}, KeyLabel: "esc", Desc: "back/cancel", Scope: ScopeGlobal},
		{Action: ActionSubmit, Keys: []string{"enter"}, KeyLabel: "enter", Desc: "submit", Scope: ScopeText},
		{Action: ActionConfirm, Keys: []string{"y", "enter"}, KeyLabel: "y/enter", Desc: "confirm", Scope: ScopeModal},
		{Action: ActionDeny, Keys: []string{"n", "esc"}, KeyLabel: "n/esc", Desc: "cancel", Scope: ScopeModal},

		{Action: ActionPages, Keys: []string{"1", "2", "3", "4", "5"}, KeyLabel: "1–5", Desc: "tabs", Scope: ScopeGlobal},
		{Action: ActionPageOverview, Keys: []string{"1"}, KeyLabel: "1", Desc: "overview", Scope: ScopeGlobal},
		{Action: ActionPageNodes, Keys: []string{"2"}, KeyLabel: "2", Desc: "nodes", Scope: ScopeGlobal},
		{Action: ActionPageSubs, Keys: []string{"3"}, KeyLabel: "3", Desc: "subscriptions", Scope: ScopeGlobal},
		{Action: ActionPageLogs, Keys: []string{"4"}, KeyLabel: "4", Desc: "logs", Scope: ScopeGlobal},
		{Action: ActionPageSettings, Keys: []string{"5"}, KeyLabel: "5", Desc: "settings", Scope: ScopeGlobal},

		{Action: ActionNavUp, Keys: []string{"up", "k"}, KeyLabel: "↑/k", Desc: "move up", Scope: ScopeNavigation},
		{Action: ActionNavDown, Keys: []string{"down", "j"}, KeyLabel: "↓/j", Desc: "move down", Scope: ScopeNavigation},
		{Action: ActionPageUp, Keys: []string{"pgup"}, KeyLabel: "pgup", Desc: "page up", Scope: ScopeNavigation},
		{Action: ActionPageDn, Keys: []string{"pgdown"}, KeyLabel: "pgdn", Desc: "page down", Scope: ScopeNavigation},
		{Action: ActionTop, Keys: []string{"home", "g"}, KeyLabel: "g/home", Desc: "top", Scope: ScopeNavigation},
		{Action: ActionBottom, Keys: []string{"end", "G"}, KeyLabel: "G/end", Desc: "bottom", Scope: ScopeNavigation},

		{Action: ActionInspect, Keys: []string{"enter"}, KeyLabel: "enter", Desc: "inspect", Scope: ScopePage},
		{Action: ActionSelectNode, Keys: []string{"s"}, KeyLabel: "s", Desc: "select node", Scope: ScopePage},
		{Action: ActionDiagnose, Keys: []string{"D"}, KeyLabel: "D", Desc: "DIRECT diagnostic", Scope: ScopePage},
		{Action: ActionTest, Keys: []string{"t"}, KeyLabel: "t", Desc: "test", Scope: ScopePage},
		{Action: ActionTestAll, Keys: []string{"T"}, KeyLabel: "T", Desc: "test all", Scope: ScopePage},
		{Action: ActionRefresh, Keys: []string{"r"}, KeyLabel: "r", Desc: "refresh", Scope: ScopePage},
		{Action: ActionRefreshAll, Keys: []string{"R"}, KeyLabel: "R", Desc: "refresh all", Scope: ScopePage},
		{Action: ActionAdd, Keys: []string{"a"}, KeyLabel: "a", Desc: "add", Scope: ScopePage},
		{Action: ActionEdit, Keys: []string{"e"}, KeyLabel: "e", Desc: "edit", Scope: ScopePage},
		{Action: ActionRemove, Keys: []string{"d"}, KeyLabel: "d", Desc: "remove", Scope: ScopePage},
		{Action: ActionToggle, Keys: []string{"space"}, KeyLabel: "space", Desc: "enable/disable", Scope: ScopePage},
		{Action: ActionFilter, Keys: []string{"f"}, KeyLabel: "f", Desc: "filter", Scope: ScopePage},
		{Action: ActionSort, Keys: []string{"o"}, KeyLabel: "o", Desc: "sort", Scope: ScopePage},
		{Action: ActionSearch, Keys: []string{"/"}, KeyLabel: "/", Desc: "search", Scope: ScopePage},

		{Action: ActionConnect, Keys: []string{"c"}, KeyLabel: "c", Desc: "connect", Scope: ScopePage},
		{Action: ActionDisconnect, Keys: []string{"x"}, KeyLabel: "x", Desc: "disconnect", Scope: ScopePage},
		{Action: ActionReconnect, Keys: []string{"R"}, KeyLabel: "R", Desc: "reconnect", Scope: ScopePage},
		{Action: ActionRouteMode, Keys: []string{"m"}, KeyLabel: "m", Desc: "routing mode", Scope: ScopePage},
		{Action: ActionInstallCore, Keys: []string{"I"}, KeyLabel: "I", Desc: "install mihomo", Scope: ScopePage},
		{Action: ActionRestartCore, Keys: []string{"C"}, KeyLabel: "C", Desc: "restart core", Scope: ScopePage},
		{Action: ActionReloadConfig, Keys: []string{"L"}, KeyLabel: "L", Desc: "reload config", Scope: ScopePage},
		{Action: ActionCopy, Keys: []string{"y"}, KeyLabel: "y", Desc: "copy SOCKS", Scope: ScopePage},

		{Action: ActionPause, Keys: []string{"space"}, KeyLabel: "space", Desc: "pause", Scope: ScopePage},
		{Action: ActionFollow, Keys: []string{"end"}, KeyLabel: "end", Desc: "follow", Scope: ScopePage},
		{Action: ActionLevel, Keys: []string{"l"}, KeyLabel: "l", Desc: "level", Scope: ScopePage},
		{Action: ActionSource, Keys: []string{"f"}, KeyLabel: "f", Desc: "source", Scope: ScopePage},
	}
	k := KeyMap{bindings: make(map[Action]Binding, len(bs)), order: make([]Action, 0, len(bs))}
	for _, b := range bs {
		k.bindings[b.Action] = b
		k.order = append(k.order, b.Action)
	}
	return k
}

// Binding returns a Bubbles key.Binding for an action. Unknown or keyless
// actions return a disabled binding.
func (k KeyMap) Binding(a Action) key.Binding {
	b, ok := k.bindings[a]
	if !ok || len(b.Keys) == 0 {
		return key.NewBinding(key.WithDisabled())
	}
	return key.NewBinding(
		key.WithKeys(b.Keys...),
		key.WithHelp(b.helpKey(), b.Desc),
	)
}

func (b Binding) helpKey() string {
	if b.KeyLabel != "" {
		return b.KeyLabel
	}
	return strings.Join(b.Keys, "/")
}

// Has reports whether an action has at least one key.
func (k KeyMap) Has(a Action) bool {
	b, ok := k.bindings[a]
	return ok && len(b.Keys) > 0
}

// Matches reports whether msg triggers the action.
func (k KeyMap) Matches(msg tea.KeyPressMsg, a Action) bool {
	b, ok := k.bindings[a]
	if !ok {
		return false
	}
	return key.Matches(msg, k.Binding(a)) || matchesRaw(msg, b.Keys)
}

func matchesRaw(msg tea.KeyPressMsg, keys []string) bool {
	s := msg.String()
	for _, v := range keys {
		if s == v {
			return true
		}
	}
	return false
}

// Match returns the first matching action in declaration order. Page-aware code
// should use MatchPage so keys such as R can mean reconnect on Overview and
// refresh-all on Subscriptions.
func (k KeyMap) Match(msg tea.KeyPressMsg) (Action, bool) {
	for _, a := range k.order {
		if k.Matches(msg, a) {
			return a, true
		}
	}
	return "", false
}

// MatchPage resolves a key for a page: page actions first, then global
// navigation. It maps the 1-5 page keys to their specific page actions.
func (k KeyMap) MatchPage(msg tea.KeyPressMsg, page Page) (Action, bool) {
	for _, a := range pageActions[page] {
		if k.Matches(msg, a) {
			return a, true
		}
	}
	for _, a := range []Action{ActionPageOverview, ActionPageNodes, ActionPageSubs, ActionPageLogs, ActionPageSettings} {
		if k.Matches(msg, a) {
			return a, true
		}
	}
	for _, a := range navigationActions {
		if k.Matches(msg, a) {
			return a, true
		}
	}
	for _, a := range globalActions {
		if !k.Matches(msg, a) {
			continue
		}
		if a == ActionPages {
			for _, pageAction := range []Action{ActionPageOverview, ActionPageNodes, ActionPageSubs, ActionPageLogs, ActionPageSettings} {
				if k.Matches(msg, pageAction) {
					return pageAction, true
				}
			}
			return "", true
		}
		return a, true
	}
	return "", false
}

// MatchModal resolves a key while a confirm/modal layer owns input. ActionHelp
// is included so a help overlay can be closed with the same `?` key that opened
// it (the root decides whether ? toggles help or opens it).
func (k KeyMap) MatchModal(msg tea.KeyPressMsg) (Action, bool) {
	for _, a := range []Action{ActionConfirm, ActionDeny, ActionHelp, ActionFocusNext, ActionFocusPrev} {
		if k.Matches(msg, a) {
			return a, true
		}
	}
	return "", false
}

// MatchText resolves the non-printable keys a text field may consume. Printable
// text must be routed to the Bubbles textinput before calling this method.
func (k KeyMap) MatchText(msg tea.KeyPressMsg) (Action, bool) {
	for _, a := range []Action{ActionSubmit, ActionBack, ActionFocusNext, ActionFocusPrev} {
		if k.Matches(msg, a) {
			return a, true
		}
	}
	return "", false
}

// TableKeyMap derives Bubbles table navigation from the central map. Half-page
// bindings are disabled so letters such as d/f remain page actions.
func (k KeyMap) TableKeyMap() table.KeyMap {
	return table.KeyMap{
		LineUp:       k.Binding(ActionNavUp),
		LineDown:     k.Binding(ActionNavDown),
		PageUp:       k.Binding(ActionPageUp),
		PageDown:     k.Binding(ActionPageDn),
		HalfPageUp:   key.NewBinding(key.WithDisabled()),
		HalfPageDown: key.NewBinding(key.WithDisabled()),
		GotoTop:      k.Binding(ActionTop),
		GotoBottom:   k.Binding(ActionBottom),
	}
}

// ViewportKeyMap derives Bubbles viewport scrolling from the central map.
func (k KeyMap) ViewportKeyMap() viewport.KeyMap {
	return viewport.KeyMap{
		PageDown:     k.Binding(ActionPageDn),
		PageUp:       k.Binding(ActionPageUp),
		HalfPageUp:   key.NewBinding(key.WithDisabled()),
		HalfPageDown: key.NewBinding(key.WithDisabled()),
		Up:           k.Binding(ActionNavUp),
		Down:         k.Binding(ActionNavDown),
		Left:         key.NewBinding(key.WithDisabled()),
		Right:        key.NewBinding(key.WithDisabled()),
	}
}

// WithOverrides returns a copy with replacement key lists. It never mutates the
// receiver, so a default map can be shared safely.
func (k KeyMap) WithOverrides(overrides map[Action][]string) KeyMap {
	out := KeyMap{bindings: make(map[Action]Binding, len(k.bindings)), order: append([]Action(nil), k.order...)}
	for a, b := range k.bindings {
		out.bindings[a] = b
	}
	for a, keys := range overrides {
		b, ok := out.bindings[a]
		if !ok {
			b = Binding{Action: a, Scope: ScopePage}
		}
		b.Keys = append([]string(nil), keys...)
		b.KeyLabel = ""
		out.bindings[a] = b
	}
	return out
}

// WithBindings replaces/adds complete bindings. Useful for tests and for a
// future settings editor.
func (k KeyMap) WithBindings(bs ...Binding) KeyMap {
	out := KeyMap{bindings: make(map[Action]Binding, len(k.bindings)+len(bs)), order: append([]Action(nil), k.order...)}
	for a, b := range k.bindings {
		out.bindings[a] = b
	}
	for _, b := range bs {
		if _, exists := out.bindings[b.Action]; !exists {
			out.order = append(out.order, b.Action)
		}
		out.bindings[b.Action] = b
	}
	return out
}

// WithDisabled returns a copy with the given actions unbound. Disabled actions
// are omitted from contextual help.
func (k KeyMap) WithDisabled(actions ...Action) KeyMap {
	out := KeyMap{bindings: make(map[Action]Binding, len(k.bindings)), order: append([]Action(nil), k.order...)}
	for a, b := range k.bindings {
		out.bindings[a] = b
	}
	for _, a := range actions {
		b, ok := out.bindings[a]
		if !ok {
			continue
		}
		b.Keys = nil
		out.bindings[a] = b
	}
	return out
}

// Hints returns enabled Bubbles bindings for the requested actions. Disabled or
// empty actions are omitted, which keeps help context-specific instead of
// listing invalid global commands.
func (k KeyMap) Hints(actions []Action) []key.Binding {
	out := make([]key.Binding, 0, len(actions))
	for _, a := range actions {
		b := k.Binding(a)
		if b.Enabled() {
			out = append(out, b)
		}
	}
	return out
}

// HintsEnabled applies an additional runtime enable predicate (for example a
// page with no selected row disables Test/Select).
func (k KeyMap) HintsEnabled(actions []Action, enabled func(Action) bool) []key.Binding {
	out := make([]key.Binding, 0, len(actions))
	for _, a := range actions {
		if enabled != nil && !enabled(a) {
			continue
		}
		b := k.Binding(a)
		if b.Enabled() {
			out = append(out, b)
		}
	}
	return out
}

// FullHelp returns grouped Bubbles help bindings, omitting disabled actions.
func (k KeyMap) FullHelp(groups [][]Action) [][]key.Binding {
	out := make([][]key.Binding, 0, len(groups))
	for _, group := range groups {
		h := k.Hints(group)
		if len(h) > 0 {
			out = append(out, h)
		}
	}
	return out
}

// Page is a top-level screen. It is intentionally separate from the keymap
// Action values so pages can own their actions.
type Page int

const (
	PageOverview Page = iota
	PageNodes
	PageSubscriptions
	PageLogs
	PageSettings
)

func (p Page) String() string {
	switch p {
	case PageNodes:
		return "Nodes"
	case PageSubscriptions:
		return "Subscriptions"
	case PageLogs:
		return "Logs"
	case PageSettings:
		return "Settings"
	default:
		return "Overview"
	}
}

func (p Page) Action() Action {
	switch p {
	case PageNodes:
		return ActionPageNodes
	case PageSubscriptions:
		return ActionPageSubs
	case PageLogs:
		return ActionPageLogs
	case PageSettings:
		return ActionPageSettings
	default:
		return ActionPageOverview
	}
}

// Focus describes what owns the keyboard in the current context.
type Focus int

const (
	FocusNone Focus = iota
	FocusNav
	FocusPrimary
	FocusDetail
	FocusActions
	FocusText
	FocusModal
)

// FocusInput is kept as a compatibility alias for FocusText.
const FocusInput = FocusText

// ModalKind describes an open modal layer.
type ModalKind int

const (
	ModalNone ModalKind = iota
	ModalConfirm
	ModalAddSubscription
	ModalEditSubscription
	ModalNodeDetail
	ModalHelp
	ModalTextDetail
	ModalFullScreenDialog
	ModalDiagnostic
	ModalRouteMode
)

// Modal is a compatibility alias for ModalKind.
type Modal = ModalKind

// ModalText is the short name for a text-entry dialog.
const ModalText = ModalTextDetail

// Context is the current interaction context used to generate contextual help.
type Context struct {
	Page      Page
	Focus     Focus
	Modal     Modal
	TextInput bool
}

var pageActions = map[Page][]Action{
	PageOverview: {
		ActionConnect, ActionDisconnect, ActionReconnect, ActionAdd, ActionCopy,
		ActionRouteMode,
	},
	PageNodes: {
		ActionInspect, ActionSelectNode, ActionDiagnose, ActionTest, ActionTestAll,
		ActionFilter, ActionSort, ActionSearch,
	},
	PageSubscriptions: {
		ActionInspect, ActionAdd, ActionEdit, ActionRefresh, ActionRefreshAll,
		ActionRemove, ActionToggle,
	},
	PageLogs: {
		ActionSearch, ActionSource, ActionLevel, ActionPause, ActionFollow,
		ActionInspect, ActionBack,
	},
	PageSettings: {
		// `e` opens the typed settings editor (config.Update); it saves to disk
		// and reports restart_required. Live routing mode is a separate typed
		// API action, not config editing. `I` installs the pinned core binary.
		ActionInspect, ActionEdit, ActionReloadConfig, ActionRestartCore, ActionRouteMode,
		ActionInstallCore, ActionBack,
	},
}

var navigationActions = []Action{
	ActionNavUp, ActionNavDown, ActionPageUp, ActionPageDn, ActionTop, ActionBottom,
}

var globalActions = []Action{
	ActionPages, ActionFocusNext, ActionFocusPrev, ActionHelp, ActionQuit, ActionBack, ActionForceQuit,
}

// navigationForPage returns the scrolling actions advertised for a page. On
// Logs, End is page-owned by ActionFollow, so ActionBottom (which also binds
// End) must not be advertised a second time; G still works through MatchPage.
func navigationForPage(page Page) []Action {
	if page == PageLogs {
		return []Action{ActionNavUp, ActionNavDown, ActionPageUp, ActionPageDn, ActionTop}
	}
	return navigationActions
}

// HintsFor builds context-sensitive help. It never returns actions that are
// invalid for the current page, focus or modal, and never returns the old
// Tab-switches-page binding. Focus-aware groups prevent table actions from
// appearing while the detail pane or a modal owns the keyboard.
func (k KeyMap) HintsFor(ctx Context, enabled func(Action) bool) []key.Binding {
	if ctx.Modal == ModalConfirm {
		return k.HintsEnabled([]Action{ActionFocusNext, ActionFocusPrev, ActionConfirm, ActionDeny}, enabled)
	}
	if isTextModal(ctx.Modal) || ctx.TextInput || ctx.Focus == FocusText {
		return k.HintsEnabled([]Action{ActionSubmit, ActionFocusNext, ActionFocusPrev, ActionBack}, enabled)
	}
	if ctx.Modal == ModalHelp {
		return helpCloseBindings(k, enabled)
	}

	nav := navigationForPage(ctx.Page)
	var actions []Action
	switch ctx.Focus {
	case FocusDetail:
		actions = append(actions, nav...)
		if ctx.Page == PageNodes {
			actions = append(actions, ActionDiagnose)
		}
		if ctx.Page == PageSettings || ctx.Page == PageOverview {
			actions = append(actions, ActionRouteMode)
		}
		actions = append(actions, ActionPages, ActionFocusNext, ActionFocusPrev, ActionBack, ActionHelp, ActionQuit)
	case FocusActions:
		actions = append(actions, pageActions[ctx.Page]...)
		actions = append(actions, ActionPages, ActionFocusNext, ActionFocusPrev, ActionBack, ActionHelp, ActionQuit)
	case FocusPrimary, FocusNav:
		actions = append(actions, pageActions[ctx.Page]...)
		actions = append(actions, nav...)
		actions = append(actions, ActionPages, ActionFocusNext, ActionFocusPrev, ActionHelp, ActionQuit)
	default:
		actions = append(actions, pageActions[ctx.Page]...)
		actions = append(actions, ActionPages, ActionFocusNext, ActionFocusPrev, ActionHelp, ActionQuit)
	}
	return k.HintsEnabled(dedupeActions(actions), enabled)
}

// helpCloseBindings are the actual close routes for a help overlay. They match
// MatchModal (esc -> deny/close, ? -> help/toggle) rather than advertising a key
// the root cannot receive.
func helpCloseBindings(k KeyMap, enabled func(Action) bool) []key.Binding {
	var out []key.Binding
	if enabled == nil || enabled(ActionBack) {
		out = append(out, key.NewBinding(
			key.WithKeys("esc"), key.WithHelp("esc", "close help")))
	}
	if enabled == nil || enabled(ActionHelp) {
		out = append(out, key.NewBinding(
			key.WithKeys("?"), key.WithHelp("?", "close help")))
	}
	return out
}

func isTextModal(m ModalKind) bool {
	switch m {
	case ModalAddSubscription, ModalEditSubscription, ModalTextDetail:
		return true
	default:
		return false
	}
}

// FullHelpFor returns grouped full help for a context and respects the same
// enabled predicate as HintsFor, including modal groups.
func (k KeyMap) FullHelpFor(ctx Context, enabled func(Action) bool) [][]key.Binding {
	if ctx.Modal == ModalConfirm {
		return k.fullHelpEnabled([][]Action{{ActionFocusNext, ActionFocusPrev, ActionConfirm, ActionDeny}}, enabled)
	}
	if isTextModal(ctx.Modal) || ctx.TextInput || ctx.Focus == FocusText {
		return k.fullHelpEnabled([][]Action{{ActionSubmit, ActionFocusNext, ActionFocusPrev, ActionBack}}, enabled)
	}
	if ctx.Modal == ModalHelp {
		if h := helpCloseBindings(k, enabled); len(h) > 0 {
			return [][]key.Binding{h}
		}
		return nil
	}

	nav := navigationForPage(ctx.Page)
	var groups [][]Action
	switch ctx.Focus {
	case FocusDetail:
		detail := append([]Action(nil), nav...)
		if ctx.Page == PageNodes {
			detail = append(detail, ActionDiagnose)
		}
		if ctx.Page == PageSettings || ctx.Page == PageOverview {
			detail = append(detail, ActionRouteMode)
		}
		groups = [][]Action{detail, {ActionPages, ActionFocusNext, ActionFocusPrev, ActionBack}, {ActionHelp, ActionQuit}}
	case FocusActions:
		groups = [][]Action{pageActions[ctx.Page], {ActionPages, ActionFocusNext, ActionFocusPrev, ActionBack}, {ActionHelp, ActionQuit}}
	case FocusPrimary, FocusNav:
		groups = [][]Action{nav, pageActions[ctx.Page], {ActionPages, ActionFocusNext, ActionFocusPrev}, {ActionHelp, ActionQuit}}
	default:
		groups = [][]Action{nav, pageActions[ctx.Page], {ActionPages, ActionFocusNext, ActionFocusPrev}, {ActionHelp, ActionQuit}}
	}
	return k.fullHelpEnabled(groups, enabled)
}

func (k KeyMap) fullHelpEnabled(groups [][]Action, enabled func(Action) bool) [][]key.Binding {
	out := make([][]key.Binding, 0, len(groups))
	for _, group := range groups {
		h := k.HintsEnabled(dedupeActions(group), enabled)
		if len(h) > 0 {
			out = append(out, h)
		}
	}
	return out
}

func dedupeActions(actions []Action) []Action {
	if len(actions) < 2 {
		return actions
	}
	seen := make(map[Action]struct{}, len(actions))
	out := make([]Action, 0, len(actions))
	for _, a := range actions {
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	return out
}
