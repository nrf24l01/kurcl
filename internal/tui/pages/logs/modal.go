package logs

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

type filterOption struct {
	Value  string
	Label  string
	Detail string
}

type filterItem struct{ opt filterOption }

func (i filterItem) FilterValue() string { return i.opt.Label + " " + i.opt.Value }

type filterDelegate struct {
	theme   *theme.Theme
	current string
}

func (d filterDelegate) Height() int  { return 1 }
func (d filterDelegate) Spacing() int { return 0 }
func (d filterDelegate) Update(tea.Msg, *list.Model) tea.Cmd {
	return nil
}

func (d filterDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	it, ok := item.(filterItem)
	if !ok {
		return
	}
	selected := index == m.Index()
	marker := "  "
	if selected {
		marker = d.theme.Symbols.Focus + " "
	}
	label := it.opt.Label
	if selected {
		label = d.theme.Styles.Selection.Render(label)
	} else {
		label = d.theme.Styles.Value.Render(label)
	}
	current := ""
	if it.opt.Value == d.current {
		current = "  " + d.theme.Styles.Muted.Render("(current)")
	}
	line := marker + label + current
	if it.opt.Detail != "" {
		line += "  " + d.theme.Styles.Muted.Render(it.opt.Detail)
	}
	fmt.Fprint(w, components.FitLine(line, m.Width()))
}

type filterModal struct {
	kind   keymap.ModalKind
	title  string
	list   list.Model
	theme  theme.Theme
	width  int
	height int
	closed bool
	result tea.Msg
	source bool
}

func newFilterModal(kind keymap.ModalKind, t theme.Theme, opts []filterOption, current string, source bool) *filterModal {
	items := make([]list.Item, 0, len(opts))
	idx := 0
	for i, o := range opts {
		items = append(items, filterItem{opt: o})
		if o.Value == current {
			idx = i
		}
	}
	d := filterDelegate{theme: &t, current: current}
	m := list.New(items, d, 48, 8)
	m.SetShowTitle(false)
	m.SetShowFilter(false)
	m.SetShowStatusBar(false)
	m.SetShowPagination(false)
	m.SetShowHelp(false)
	m.SetFilteringEnabled(false)
	m.Select(idx)
	return &filterModal{
		kind:   kind,
		title:  titleForFilter(source),
		list:   m,
		theme:  t,
		width:  48,
		height: len(opts) + 4,
		source: source,
	}
}

func titleForFilter(source bool) string {
	if source {
		return "Log source"
	}
	return "Minimum log level"
}

func (m *filterModal) Kind() keymap.ModalKind { return m.kind }

func (m *filterModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}
	if key.String() == "esc" || key.String() == "q" {
		m.closed = true
		return m, nil
	}
	if key.String() == "enter" || key.String() == " " {
		if it, ok := m.list.SelectedItem().(filterItem); ok {
			if m.source {
				m.result = setSourceMsg{source: it.opt.Value}
			} else {
				m.result = setLevelMsg{level: viewmodel.LogLevel(it.opt.Value)}
			}
			m.closed = true
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m *filterModal) View(width, height int) string {
	body := m.list.View()
	return components.BoundedPanel(m.theme, components.PanelSpec{
		Rect:     layout.Rect{X: 0, Y: 0, W: width, H: height},
		Title:    m.title,
		Body:     body,
		Footer:   "enter apply   esc cancel",
		Focused:  true,
		PaddingH: 1,
	})
}

func (m *filterModal) Resize(width, height int) {
	m.width, m.height = width, height
	inner := components.PanelInner(layout.Rect{X: 0, Y: 0, W: width, H: height}, 1, 0, false)
	m.list.SetWidth(max(1, inner.W))
	m.list.SetHeight(max(1, inner.H-2))
}

func (m *filterModal) DesiredSize(termW, termH int) (int, int, bool) {
	fullscreen := termW < 60 || termH < 18
	width := min(56, max(30, termW-4))
	height := min(max(8, len(m.list.Items())+4), max(6, termH-4))
	return width, height, fullscreen
}

func (m *filterModal) Closed() bool    { return m.closed }
func (m *filterModal) Result() tea.Msg { return m.result }
func (m *filterModal) ReturnFocus() keymap.Focus {
	return keymap.FocusPrimary
}
func (m *filterModal) Destructive() bool { return false }
func (m *filterModal) Reset()            {}

// entryModal shows the complete redacted entry, including the real truncation
// reason. The page stores only sanitized/redacted text; there is no way to
// restore bytes the source already dropped, and the modal says so.
type entryModal struct {
	theme  theme.Theme
	keys   keymap.KeyMap
	e      entry
	vp     viewport.Model
	width  int
	height int
	closed bool
}

func newEntryModal(t theme.Theme, keys keymap.KeyMap, e entry) *entryModal {
	vp := viewport.New(viewport.WithWidth(1), viewport.WithHeight(1))
	vp.SoftWrap = false
	vp.KeyMap = keys.ViewportKeyMap()
	return &entryModal{theme: t, keys: keys, e: e, vp: vp}
}

func (m *entryModal) Kind() keymap.ModalKind { return keymap.ModalTextDetail }

func (m *entryModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		if m.keys.Matches(key, keymap.ActionBack) || key.String() == "esc" {
			m.closed = true
			return m, nil
		}
		if m.keys.Matches(key, keymap.ActionTop) {
			m.vp.GotoTop()
			return m, nil
		}
		if m.keys.Matches(key, keymap.ActionBottom) {
			m.vp.GotoBottom()
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)
	return m, cmd
}

func (m *entryModal) View(width, height int) string {
	return components.BoundedPanel(m.theme, components.PanelSpec{
		Rect:     layout.Rect{X: 0, Y: 0, W: width, H: height},
		Title:    "Log entry",
		Body:     m.vp.View(),
		Footer:   "esc close   ↑/↓ pgup/pgdn g/G scroll",
		Focused:  true,
		PaddingH: 1,
	})
}

func (m *entryModal) Resize(width, height int) {
	m.width, m.height = width, height
	m.resize(width, height)
}

func (m *entryModal) resize(width, height int) {
	inner := components.PanelInner(layout.Rect{X: 0, Y: 0, W: width, H: height}, 1, 0, false)
	m.vp.SetWidth(max(1, inner.W))
	m.vp.SetHeight(max(1, inner.H-2))
	content := m.content(inner.W)
	m.vp.SetContent(content)
	if m.vp.YOffset() > 0 {
		m.vp.SetYOffset(m.vp.YOffset())
	}
}

func (m *entryModal) content(width int) string {
	e := m.e
	labelW := 16
	if width < 50 {
		labelW = 12
	}
	var lines []string
	add := func(label, value string) {
		if value == "" {
			return
		}
		lines = append(lines, components.DetailField(m.theme, components.DetailFieldSpec{
			Label: label, Value: value, Width: width, LabelWidth: labelW, Wrap: true,
		}))
	}
	add("Time", e.at.Local().Format("2006-01-02 15:04:05.000"))
	add("Level", levelLabel(e.level))
	add("Source", e.source)
	if e.seq != 0 {
		add("Sequence", fmt.Sprintf("%d", e.seq))
	}
	if e.droppedBefore > 0 {
		add("Dropped before", fmt.Sprintf("%d", e.droppedBefore))
	}
	if reason := truncationReason(e); reason != "" {
		add("Truncation", reason)
	}
	if m.e.localTruncated {
		add("Original bytes", fmt.Sprintf("%d", e.originalBytes))
	}
	if len(e.fields) > 0 {
		add("Fields", fmt.Sprintf("%d", len(e.fields)))
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	msg := e.message
	if msg == "" {
		msg = "(empty message)"
	}
	lines = append(lines, components.DetailField(m.theme, components.DetailFieldSpec{
		Label: "Message", Value: msg, Width: width, LabelWidth: labelW, Wrap: true,
	}))
	if len(e.fields) > 0 {
		lines = append(lines, "")
		for _, f := range e.fields {
			lines = append(lines, components.DetailField(m.theme, components.DetailFieldSpec{
				Label: f.key, Value: f.value, Width: width, LabelWidth: labelW, Wrap: true,
			}))
		}
	}
	return strings.Join(lines, "\n")
}

func truncationReason(e entry) string {
	switch {
	case e.truncated && e.localTruncated:
		return "Truncated by the source before delivery and again by this view. The full original text is not available from the daemon."
	case e.localTruncated:
		return "Truncated by this view at the display byte cap. The full text is larger than the page cache allows; the daemon may still hold it."
	case e.truncated:
		return "Truncated by the source before delivery. The daemon did not send the remaining bytes."
	default:
		return ""
	}
}

func (m *entryModal) DesiredSize(termW, termH int) (int, int, bool) {
	fullscreen := termW < 60 || termH < 18
	width := min(96, max(40, termW-4))
	height := min(24, max(12, termH-4))
	return width, height, fullscreen
}

func (m *entryModal) Closed() bool    { return m.closed }
func (m *entryModal) Result() tea.Msg { return nil }
func (m *entryModal) ReturnFocus() keymap.Focus {
	return keymap.FocusPrimary
}
func (m *entryModal) Destructive() bool { return false }
func (m *entryModal) Reset()            {}

var _ pages.Modal = (*filterModal)(nil)
var _ pages.Modal = (*entryModal)(nil)
