// Package confirmdialog provides the shared confirmation modal used by pages.
// Root hosts it in the modal stack; it never starts its own program.
package confirmdialog

import (
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// Modal is a confirmation dialog. Cancel is the default focus; Enter confirms
// only when Confirm is visibly focused. Destructive dialogs enforce the same
// rule.
type Modal struct {
	th          theme.Theme
	title       string
	message     string
	confirmLbl  string
	destructive bool
	action      tea.Msg
	focus       int // 0 cancel, 1 confirm
	closed      bool
}

// New builds a confirmation dialog that emits action on confirm.
func New(th theme.Theme, title, message, confirmLabel string, destructive bool, action tea.Msg) *Modal {
	if confirmLabel == "" {
		confirmLabel = "Confirm"
	}
	return &Modal{th: th, title: title, message: message, confirmLbl: confirmLabel, destructive: destructive, action: action}
}

func (c *Modal) Kind() keymap.ModalKind { return keymap.ModalConfirm }

func (c *Modal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return c, nil
	}
	switch key.String() {
	case "esc", "n", "q":
		c.closed = true
	case "left", "shift+tab":
		c.focus = 0
	case "right", "tab":
		c.focus = 1
	case "y":
		c.closed = true
		return c, c.emit()
	case "enter":
		if c.focus == 1 {
			c.closed = true
			return c, c.emit()
		}
		c.closed = true
	}
	return c, nil
}

func (c *Modal) emit() tea.Cmd {
	action := c.action
	return func() tea.Msg { return action }
}

func (c *Modal) View(width, height int) string {
	return components.BoundedPanel(c.th, components.PanelSpec{
		Rect:      layout.Rect{W: width, H: height},
		Title:     c.title,
		Body:      components.SanitizeMultiline(c.message),
		Footer:    c.buttons(width),
		Focused:   true,
		Status:    dialogStatus(c.destructive),
		PaddingH:  1,
		WrapBody:  true,
		FooterRaw: true,
	})
}

func (c *Modal) buttons(width int) string {
	cancel := "[ Cancel ]"
	confirm := "[ " + c.confirmLbl + " ]"
	if c.focus == 1 {
		confirm = c.th.Styles.ButtonPrimaryFocus.Render(confirm)
		if c.destructive {
			confirm = c.th.Styles.ButtonDangerFocused.Render(confirm)
		}
		cancel = c.th.Styles.Button.Render(cancel)
	} else {
		cancel = c.th.Styles.ButtonFocused.Render(cancel)
		confirm = c.th.Styles.Button.Render(confirm)
	}
	return components.Pad(cancel+"   "+confirm, width)
}

func (c *Modal) Resize(int, int) {}

func (c *Modal) DesiredSize(termW, termH int) (int, int, bool) {
	w := min(64, max(36, termW-8))
	h := min(14, max(9, termH-6))
	return w, h, termW < 60 || termH < 18
}

func (c *Modal) Closed() bool              { return c.closed }
func (c *Modal) Result() tea.Msg           { return nil }
func (c *Modal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (c *Modal) Destructive() bool         { return c.destructive }
func (c *Modal) Reset()                    {}

func dialogStatus(destructive bool) theme.Status {
	if destructive {
		return theme.StatusDanger
	}
	return theme.StatusNeutral
}
