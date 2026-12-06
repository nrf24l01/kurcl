package forms

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// ConfirmOptions configures a small confirmation modal. Destructive confirms
// default to Cancel and require an explicit focus move to the confirm action.
type ConfirmOptions struct {
	Title        string
	Message      string
	Detail       string
	ConfirmLabel string
	CancelLabel  string
	Destructive  bool
	// Irreversible adds an explicit warning for removal. Disabling is
	// disruptive but reversible, so it leaves this false.
	Irreversible bool
	// Action is emitted once when the user confirms. Root executes the RPC.
	Action      tea.Msg
	ReturnFocus keymap.Focus
}

// ConfirmModal is a pages.Modal confirmation layer.
type ConfirmModal struct {
	deps    pages.Deps
	opts    ConfirmOptions
	focus   int // 0 cancel, 1 confirm
	pending bool
	closed  bool
	result  tea.Msg
	width   int
	height  int
}

var _ pages.Modal = (*ConfirmModal)(nil)

// NewConfirm builds a confirmation modal.
func NewConfirm(deps pages.Deps, opts ConfirmOptions) *ConfirmModal {
	if opts.CancelLabel == "" {
		opts.CancelLabel = "Cancel"
	}
	if opts.ConfirmLabel == "" {
		opts.ConfirmLabel = "Confirm"
	}
	if opts.ReturnFocus == keymap.FocusNone {
		opts.ReturnFocus = keymap.FocusPrimary
	}
	m := &ConfirmModal{deps: deps, opts: opts}
	m.Resize(56, 12)
	return m
}

// Kind identifies the modal layer.
func (m *ConfirmModal) Kind() keymap.ModalKind { return keymap.ModalConfirm }

// Destructive reports whether the confirm defaults to Cancel.
func (m *ConfirmModal) Destructive() bool { return m.opts.Destructive }

// ReturnFocus restores focus after the layer closes.
func (m *ConfirmModal) ReturnFocus() keymap.Focus {
	if m.opts.ReturnFocus == keymap.FocusNone {
		return keymap.FocusPrimary
	}
	return m.opts.ReturnFocus
}

// Closed reports whether the layer finished.
func (m *ConfirmModal) Closed() bool { return m.closed }

// Result returns the typed action after a confirmed dialog.
func (m *ConfirmModal) Result() tea.Msg { return m.result }

// Reset clears state and any pending action; no secrets are held here.
func (m *ConfirmModal) Reset() {
	m.pending = false
	m.focus = 0
}

// SetPending disables duplicate confirmation while root executes the action.
func (m *ConfirmModal) SetPending(pending bool) {
	m.pending = pending
	if pending {
		m.focus = 0
	}
}

// Update handles modal keys. Esc/n always cancel; Tab/Shift+Tab move between
// the two visible actions; Enter confirms only when Confirm has focus.
func (m *ConfirmModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	if m.closed {
		return m, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.Keystroke() {
	case "esc", "n", "N":
		m.cancel()
	case "tab", "right", "l":
		m.focus = 1
	case "shift+tab", "left", "h":
		m.focus = 0
	case "enter":
		if m.focus == 1 {
			m.confirm()
		} else {
			m.cancel()
		}
	case "y", "Y":
		// y confirms only for a non-destructive action; destructive confirms
		// require the visible focus move. This prevents an accidental "y" from
		// removing a source.
		if !m.opts.Destructive && !m.pending {
			m.confirm()
		}
	}
	return m, nil
}

func (m *ConfirmModal) confirm() {
	if m.pending {
		return
	}
	m.closed = true
	m.result = m.opts.Action
}

func (m *ConfirmModal) cancel() {
	m.closed = true
	m.result = nil
}

// DesiredSize returns the preferred dialog size. Root clamps it and falls back
// to a full-screen dialog at narrow/short terminals.
func (m *ConfirmModal) DesiredSize(termW, termH int) (int, int, bool) {
	if termW < 60 || termH < 18 {
		return max(1, termW), max(1, termH), true
	}
	w := clamp(64, 36, max(36, min(72, termW-8)))
	h := 11
	if m.opts.Detail != "" {
		h += components.Lines(components.Wrap(m.opts.Detail, max(20, w-6)))
	}
	if m.pending {
		h++
	}
	h = clamp(h, 9, max(9, termH-4))
	return w, h, false
}

// Resize stores the available content size.
func (m *ConfirmModal) Resize(width, height int) {
	m.width = max(1, width)
	m.height = max(1, height)
}

// View renders the dialog content at exactly width x height cells.
func (m *ConfirmModal) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	t := m.deps.Theme
	inner := components.PanelInner(layout.Rect{X: 0, Y: 0, W: width, H: height}, 1, 0, false)
	innerW := max(1, inner.W)
	bodyH := max(1, inner.H-2)
	body := components.SanitizeMultiline(m.opts.Message)
	if detail := components.SanitizeMultiline(m.opts.Detail); detail != "" {
		if body != "" {
			body += "\n"
		}
		body += detail
	}
	if m.opts.Irreversible {
		body += "\n\nThis cannot be undone."
	}
	body = components.WrapBlock(body, innerW, bodyH, 0)

	footer := m.footer()
	return components.BoundedPanel(t, components.PanelSpec{
		Rect:      layout.Rect{X: 0, Y: 0, W: width, H: height},
		Title:     m.opts.Title,
		Body:      body,
		Footer:    footer,
		Focused:   true,
		Status:    confirmStatus(m.opts.Destructive),
		PaddingH:  1,
		FooterRaw: true,
	})
}

func (m *ConfirmModal) footer() string {
	t := m.deps.Theme
	cancelStyle := t.Styles.Button
	confirmStyle := t.Styles.ButtonPrimary
	if m.opts.Destructive {
		confirmStyle = t.Styles.ButtonDanger
	}
	if m.focus == 0 {
		cancelStyle = t.Styles.ButtonFocused
	}
	if m.focus == 1 {
		if m.opts.Destructive {
			confirmStyle = t.Styles.ButtonDangerFocused
		} else {
			confirmStyle = t.Styles.ButtonPrimaryFocus
		}
	}
	confirmLabel := m.opts.ConfirmLabel
	if m.pending {
		confirmStyle = t.Styles.ButtonDisabled
		confirmLabel = m.spinnerText() + " Working"
	}
	parts := []string{
		cancelStyle.Render("[ " + m.opts.CancelLabel + " ]"),
		confirmStyle.Render("[ " + confirmLabel + " ]"),
	}
	if !m.pending {
		parts = append(parts, t.Styles.Muted.Render("Tab select · Enter run · Esc cancel"))
	}
	return strings.Join(parts, " ")
}

func (m *ConfirmModal) spinnerText() string {
	if m.deps.Theme.ReducedMotion {
		return m.deps.Theme.Symbols.Ellipsis
	}
	return "|"
}

func confirmStatus(destructive bool) theme.Status {
	if destructive {
		return theme.StatusDanger
	}
	return theme.StatusNeutral
}
