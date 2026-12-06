package logs

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// setSourceMsg is the result of the Bubbles list source chooser.
type setSourceMsg struct{ source string }

// setLevelMsg is the result of the Bubbles list level chooser.
type setLevelMsg struct{ level viewmodel.LogLevel }

func (m *Model) Update(msg tea.Msg) (pages.Page, tea.Cmd) {
	switch msg := msg.(type) {
	case setSourceMsg:
		m.filterSource = msg.source
		m.rebuild()
		return m, nil
	case setLevelMsg:
		m.filterLevel = msg.level
		m.rebuild()
		return m, nil
	case tea.KeyPressMsg:
		if m.searching {
			return m.updateSearch(msg)
		}
		if act, ok := m.keys.MatchPage(msg, keymap.PageLogs); ok {
			return m.handleAction(act)
		}
	case tea.MouseWheelMsg:
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		if m.viewport.AtBottom() && m.paused {
			m.resumeFollow()
		} else if !m.viewport.AtBottom() {
			m.pauseHere()
		}
		m.syncSelection()
		return m, cmd
	}
	return m, nil
}

func (m *Model) handleAction(act keymap.Action) (pages.Page, tea.Cmd) {
	switch act {
	case keymap.ActionSearch:
		return m, m.beginSearch()
	case keymap.ActionSource:
		return m, openModalCmd(newFilterModal(keymap.ModalTextDetail, m.theme, m.sourceOptions(), m.filterSource, true))
	case keymap.ActionLevel:
		return m, openModalCmd(newFilterModal(keymap.ModalTextDetail, m.theme, m.levelOptions(), string(m.filterLevel), false))
	case keymap.ActionPause:
		if m.paused {
			m.resumeFollow()
		} else {
			m.pauseHere()
		}
		return m, nil
	case keymap.ActionFollow:
		m.resumeFollow()
		return m, nil
	case keymap.ActionInspect:
		e, ok := m.selectedEntry()
		if !ok {
			return m, notifyCmd("No log entry selected", "Wait for a log entry or change the filters.", theme.StatusMuted)
		}
		return m, openModalCmd(newEntryModal(m.theme, m.deps.Keys, e))
	case keymap.ActionNavUp:
		m.viewport.ScrollUp(1)
		m.pauseHere()
		m.syncSelection()
		return m, nil
	case keymap.ActionNavDown:
		m.viewport.ScrollDown(1)
		if m.viewport.AtBottom() {
			m.resumeFollow()
		} else {
			m.syncSelection()
		}
		return m, nil
	case keymap.ActionPageUp:
		m.viewport.PageUp()
		m.pauseHere()
		m.syncSelection()
		return m, nil
	case keymap.ActionPageDn:
		m.viewport.PageDown()
		if m.viewport.AtBottom() {
			m.resumeFollow()
		} else {
			m.syncSelection()
		}
		return m, nil
	case keymap.ActionTop:
		m.viewport.GotoTop()
		m.pauseHere()
		m.syncSelection()
		return m, nil
	case keymap.ActionBottom:
		m.resumeFollow()
		return m, nil
	case keymap.ActionBack:
		return m, m.clearLayer()
	}
	return m, nil
}

// clearLayer gives normal-mode Esc a defined, visible effect instead of
// swallowing the key: it clears the committed search first, then the source and
// level filters. With nothing to clear it explains that there is no layer.
func (m *Model) clearLayer() tea.Cmd {
	if q := strings.TrimSpace(m.searchQuery); q != "" {
		m.searchQuery = ""
		m.searchBefore = ""
		m.search.SetValue("")
		m.rebuild()
		return notifyCmd("Search cleared", "Press / to search again.", theme.StatusMuted)
	}
	if m.filterSource != sourceAll || m.filterLevel != viewmodel.LogLevelInfo {
		m.filterSource = sourceAll
		m.filterLevel = viewmodel.LogLevelInfo
		m.rebuild()
		return notifyCmd("Filters cleared", "Showing all sources at INFO+.", theme.StatusMuted)
	}
	return notifyCmd("Nothing to close", "Logs has no detail layer open. ↑/↓ scrolls, End follows.", theme.StatusMuted)
}

func (m *Model) updateSearch(msg tea.KeyPressMsg) (pages.Page, tea.Cmd) {
	if m.keys.Matches(msg, keymap.ActionBack) || msg.String() == "esc" {
		m.cancelSearch()
		return m, nil
	}
	if m.keys.Matches(msg, keymap.ActionSubmit) || msg.String() == "enter" {
		m.commitSearch()
		return m, nil
	}
	before := m.search.Value()
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	if m.search.Value() != before {
		m.searchQuery = m.search.Value()
		m.rebuild()
	}
	return m, cmd
}

func (m *Model) beginSearch() tea.Cmd {
	m.searchBefore = m.searchQuery
	m.searching = true
	m.focus = keymap.FocusText
	m.search.SetValue(m.searchQuery)
	m.search.CursorEnd()
	return m.search.Focus()
}

func (m *Model) commitSearch() {
	if !m.searching {
		return
	}
	m.searchQuery = strings.TrimSpace(m.search.Value())
	m.searchBefore = m.searchQuery
	m.searching = false
	m.focus = keymap.FocusPrimary
	m.search.Blur()
	m.rebuild()
}

func (m *Model) cancelSearch() {
	m.searchQuery = m.searchBefore
	m.search.SetValue(m.searchQuery)
	m.searching = false
	m.focus = keymap.FocusPrimary
	m.search.Blur()
	m.rebuild()
}

func (m *Model) pauseHere() {
	if !m.paused {
		m.pauseSeq = m.lastEntrySeq()
	}
	m.paused = true
	m.newCount = m.countNew()
	m.syncSelection()
}

func (m *Model) resumeFollow() {
	m.paused = false
	m.pauseSeq = 0
	m.newCount = 0
	if len(m.lines) > 0 {
		m.viewport.GotoBottom()
	}
	m.syncSelection()
}

func (m *Model) lastEntrySeq() uint64 {
	var seq uint64
	for i := range m.entries {
		if m.entries[i].seq > seq {
			seq = m.entries[i].seq
		}
	}
	return seq
}

func (m *Model) sourceOptions() []filterOption {
	status := make(map[string]viewmodel.CapabilityStatusView, len(m.sources))
	for _, s := range m.sources {
		status[normalizeSource(s.Source)] = s.Status
	}
	opts := make([]filterOption, 0, len(m.sortedSources()))
	for _, name := range m.sortedSources() {
		label := "All sources"
		if name != sourceAll {
			label = titleSource(name)
		}
		desc := ""
		if st, ok := status[name]; ok {
			desc = strings.TrimSpace(string(st.Support) + " / " + string(st.Availability))
			if r := reasonText(st.Reason); r != "" {
				desc += " · " + r
			}
		} else if name == sourceAll {
			desc = "daemon, core, subscription, health, selector"
		}
		opts = append(opts, filterOption{Value: name, Label: label, Detail: desc})
	}
	return opts
}

func (m *Model) levelOptions() []filterOption {
	levels := []viewmodel.LogLevel{
		viewmodel.LogLevelDebug,
		viewmodel.LogLevelInfo,
		viewmodel.LogLevelWarn,
		viewmodel.LogLevelError,
	}
	opts := make([]filterOption, 0, len(levels))
	for _, l := range levels {
		opts = append(opts, filterOption{
			Value: string(l),
			Label: levelLabel(l) + "+",
			Detail: map[viewmodel.LogLevel]string{
				viewmodel.LogLevelDebug: "show debug, info, warn, error",
				viewmodel.LogLevelInfo:  "show info, warn, error",
				viewmodel.LogLevelWarn:  "show warn and error",
				viewmodel.LogLevelError: "show error only",
			}[l],
		})
	}
	return opts
}

func titleSource(s string) string {
	s = cleanLine(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func openModalCmd(m pages.Modal) tea.Cmd {
	return func() tea.Msg { return pages.OpenModal{Modal: m} }
}

func notifyCmd(message, detail string, status theme.Status) tea.Cmd {
	return func() tea.Msg {
		return pages.Notify{Message: components.SanitizeLine(message), Detail: components.SanitizeLine(detail), Status: status}
	}
}

// Hints returns only actions that work in the current context. Edit-like
// actions are never advertised because this page has no write path.
func (m *Model) Hints() []keymap.Action {
	if m.searching {
		return []keymap.Action{keymap.ActionSubmit, keymap.ActionBack}
	}
	h := []keymap.Action{
		keymap.ActionSearch,
		keymap.ActionSource,
		keymap.ActionLevel,
		keymap.ActionPause,
		keymap.ActionFollow,
	}
	if len(m.filtered) > 0 {
		h = append(h, keymap.ActionInspect)
	}
	if strings.TrimSpace(m.searchQuery) != "" || m.filterSource != sourceAll || m.filterLevel != viewmodel.LogLevelInfo {
		h = append(h, keymap.ActionBack)
	}
	return h
}
