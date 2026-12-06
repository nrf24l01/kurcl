package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// helpModal is the root-owned contextual help overlay. Its content is generated
// from the central keymap for the current page and focus, so it never lists an
// action that cannot run here.
type helpModal struct {
	theme  theme.Theme
	title  string
	lines  []string
	width  int
	height int
	closed bool
	scroll int
}

func newHelpModal(th theme.Theme, page string, lines []string) *helpModal {
	return &helpModal{theme: th, title: "Help · " + titleCase(page), lines: lines, width: 64, height: 18}
}

func (m *helpModal) Kind() keymap.ModalKind { return keymap.ModalHelp }

func (m *helpModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "esc", "?", "q", "enter":
		m.closed = true
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
	case "down", "j":
		m.scroll++
	case "pgup":
		m.scroll = max(0, m.scroll-m.height+4)
	case "pgdown":
		m.scroll += m.height - 4
	}
	return m, nil
}

func (m *helpModal) View(width, height int) string {
	innerH := max(0, height-2)
	body := components.WrapBlock(strings.Join(m.lines, "\n"), max(1, width-2), innerH, m.scroll)
	return components.BoundedPanel(m.theme, components.PanelSpec{
		Rect:     layout.Rect{W: width, H: height},
		Title:    m.title,
		Body:     body,
		Footer:   "Esc / ? close · ↑↓ scroll",
		Focused:  true,
		PaddingH: 1,
	})
}

func (m *helpModal) Resize(width, height int) {
	m.width, m.height = width, height
}

func (m *helpModal) DesiredSize(termW, termH int) (int, int, bool) {
	w := min(72, max(36, termW-8))
	h := min(24, max(12, termH-6))
	return w, h, termW < 60 || termH < 18
}

func (m *helpModal) Closed() bool              { return m.closed }
func (m *helpModal) Result() tea.Msg           { return nil }
func (m *helpModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (m *helpModal) Destructive() bool         { return false }
func (m *helpModal) Reset()                    {}

func titleCase(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// placeholderPage is a clearly labeled transitional page for screens that are
// delivered by parallel workers. It is not a finished feature and never
// pretends to control the daemon.
type placeholderPage struct {
	title string
	note  string
	theme theme.Theme
	rect  layout.Rect
	focus keymap.Focus
}

func newPlaceholderPage(title, note string) *placeholderPage {
	return &placeholderPage{title: title, note: note, focus: keymap.FocusPrimary}
}

func (p *placeholderPage) Init() tea.Cmd                        { return nil }
func (p *placeholderPage) Update(tea.Msg) (pages.Page, tea.Cmd) { return p, nil }
func (p *placeholderPage) Resize(r layout.Rect)                 { p.rect = r }
func (p *placeholderPage) SetSnapshot(viewmodel.Snapshot)       {}
func (p *placeholderPage) SetTheme(t theme.Theme)               { p.theme = t }
func (p *placeholderPage) Focus() keymap.Focus                  { return p.focus }
func (p *placeholderPage) SetFocus(f keymap.Focus)              { p.focus = f }
func (p *placeholderPage) Hints() []keymap.Action               { return nil }

func (p *placeholderPage) View(r layout.Rect) string {
	msg := "This screen is being implemented in a parallel work stream.\n\n" + p.note +
		"\n\nOverview and Nodes are fully interactive. Use 1–5 to navigate."
	return components.EmptyState(p.theme, components.EmptyStateSpec{
		Rect:    r,
		Title:   p.title,
		Message: msg,
		Status:  theme.StatusWarning,
	})
}
