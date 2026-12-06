package settings

import (
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// reportModal is the full, scrollable, redacted view behind Enter on a detail
// pane. It exists so no diagnostic reason or error is available only as a
// clipped table cell. Root owns placement/keys and hosts this via
// pages.OpenModal; the modal owns its viewport and scrolling only.
type reportModal struct {
	theme  theme.Theme
	keys   keymap.KeyMap
	title  string
	build  func(width int) string
	body   string
	vp     viewport.Model
	closed bool
}

func newReportModal(t theme.Theme, keys keymap.KeyMap, title string, build func(width int) string) *reportModal {
	vp := viewport.New(viewport.WithWidth(1), viewport.WithHeight(1))
	vp.SoftWrap = false
	vp.KeyMap = keys.ViewportKeyMap()
	return &reportModal{theme: t, keys: keys, title: title, build: build, vp: vp}
}

func (m *reportModal) Kind() keymap.ModalKind { return keymap.ModalTextDetail }

func (m *reportModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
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

func (m *reportModal) Resize(width, height int) {
	inner := components.PanelInner(layout.Rect{X: 0, Y: 0, W: width, H: height}, 1, 0, false)
	w := max(1, inner.W)
	h := max(1, inner.H-2)
	m.vp.SetWidth(w)
	m.vp.SetHeight(h)
	m.body = m.build(w)
	m.vp.SetContent(m.body)
	m.vp.SetYOffset(m.vp.YOffset())
}

func (m *reportModal) View(width, height int) string {
	body := m.vp.View()
	if m.vp.Width() <= 0 || m.vp.Height() <= 0 {
		// Not yet resized: render the report clipped rather than empty.
		body = components.FitBlock(m.build(max(1, width-4)), max(1, width-4), max(1, height-2))
	}
	return components.BoundedPanel(m.theme, components.PanelSpec{
		Rect:     layout.Rect{X: 0, Y: 0, W: width, H: height},
		Title:    m.title,
		Body:     body,
		Footer:   "esc close   ↑/↓ pgup/pgdn g/G scroll",
		Focused:  true,
		PaddingH: 1,
	})
}

func (m *reportModal) DesiredSize(termW, termH int) (int, int, bool) {
	fullscreen := termW < 60 || termH < 18
	width := min(96, max(40, termW-4))
	height := min(28, max(12, termH-4))
	return width, height, fullscreen
}

func (m *reportModal) Closed() bool    { return m.closed }
func (m *reportModal) Result() tea.Msg { return nil }
func (m *reportModal) ReturnFocus() keymap.Focus {
	return keymap.FocusDetail
}
func (m *reportModal) Destructive() bool { return false }
func (m *reportModal) Reset()            {}

// content returns the full generated report. Tests and diagnostics use it to
// prove a complete reason is reachable, not merely present in one frame.
func (m *reportModal) content() string { return m.body }

var _ pages.Modal = (*reportModal)(nil)

// reportTitle names the report generically; it never leaks a secret.
func reportTitle(category string) string {
	return components.SanitizeLine("Settings · " + category + " (full report)")
}
