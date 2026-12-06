package components

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// DialogFocus is the actual button focus supplied by the root model. It is not
// a fake action: the component only renders the focus it is given.
type DialogFocus int

const (
	DialogFocusCancel DialogFocus = iota
	DialogFocusConfirm
)

// DESIGN §9.3 dialog caps. Bodies scroll inside these bounds; only narrow or
// short terminals fall back to a deterministic full-screen dialog.
const (
	dialogMaxWidth  = 72
	dialogMaxHeight = 20
)

func dialogRect(termW, termH, desiredW, desiredH int) (layout.Rect, bool) {
	termW = max(1, termW)
	termH = max(1, termH)
	if termW < layout.BreakpointNarrow || termH < layout.BreakpointMinHeight {
		return layout.Rect{X: 0, Y: 0, W: termW, H: termH}, true
	}
	maxW := min(dialogMaxWidth, max(1, termW-4))
	maxH := min(dialogMaxHeight, max(1, termH-4))
	w := min(max(1, desiredW), maxW)
	h := min(max(1, desiredH), maxH)
	rect, fits := layout.OverlayRect(termW, termH, w, h, 1)
	if !fits {
		return layout.Rect{X: 0, Y: 0, W: termW, H: termH}, true
	}
	return rect, false
}

// ConfirmDialogSpec is a centred confirmation dialog. Cancel is the default
// focus and is always distinct from the destructive action.
type ConfirmDialogSpec struct {
	TermW         int
	TermH         int
	Title         string
	Message       string
	Detail        string
	ConfirmLabel  string
	CancelLabel   string
	Destructive   bool
	Focus         DialogFocus
	Pending       bool
	ReducedMotion bool
	SpinnerView   string
	Scroll        int
}

// ConfirmDialog renders a confirmation overlay. At narrow/short sizes it uses a
// deterministic full-screen fallback; it never appends content below a
// full-height screen and never traps the user (Esc is owned by the root).
func ConfirmDialog(t theme.Theme, spec ConfirmDialogSpec) Overlay {
	title := SanitizeLine(spec.Title)
	if title == "" {
		title = "Confirm"
	}
	message := SanitizeMultiline(spec.Message)
	if detail := SanitizeMultiline(spec.Detail); detail != "" {
		if message != "" {
			message += "\n\n"
		}
		message += detail
	}
	cancelLabel := SanitizeLine(spec.CancelLabel)
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	confirmLabel := SanitizeLine(spec.ConfirmLabel)
	if confirmLabel == "" {
		confirmLabel = "Confirm"
	}
	buttons := dialogButtons(t, cancelLabel, confirmLabel, spec.Destructive, spec.Focus, spec.Pending, spec.ReducedMotion, spec.SpinnerView)

	innerW := clampInt(max(36, lipgloss.Width(title)+2), 32, 68)
	innerW = min(innerW, max(1, spec.TermW-4))
	desiredW := innerW + 4
	msgLines := len(strings.Split(Wrap(message, innerW), "\n"))
	desiredH := msgLines + 6 // title, gap, message, gap, buttons, frame
	if spec.Pending {
		desiredH++
	}
	if desiredH < 9 {
		desiredH = 9
	}

	rect, fullscreen := dialogRect(spec.TermW, spec.TermH, desiredW, desiredH)
	panel := BoundedPanel(t, PanelSpec{
		Rect:      rect,
		Title:     title,
		Body:      message,
		Footer:    buttons,
		Focused:   true,
		Status:    dialogStatus(spec.Destructive),
		PaddingH:  1,
		WrapBody:  true,
		Scroll:    spec.Scroll,
		FooterRaw: true,
	})
	return Overlay{Content: panel, Rect: rect, Fullscreen: fullscreen}
}

// TextDialogSpec is a text-entry dialog. InputView is owned and rendered by the
// root's Bubbles textinput; this component is a pure view model and never edits
// text itself.
type TextDialogSpec struct {
	TermW         int
	TermH         int
	Title         string
	Label         string
	InputView     string
	Placeholder   string
	Help          string
	Error         string
	Masked        bool
	ConfirmLabel  string
	CancelLabel   string
	Focus         DialogFocus
	Pending       bool
	ReducedMotion bool
	SpinnerView   string
	Scroll        int
}

func TextDialog(t theme.Theme, spec TextDialogSpec) Overlay {
	title := SanitizeLine(spec.Title)
	if title == "" {
		title = "Edit"
	}
	label := SanitizeLine(spec.Label)
	help := SanitizeLine(spec.Help)
	errText := SanitizeMultiline(spec.Error)
	cancelLabel := SanitizeLine(spec.CancelLabel)
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	confirmLabel := SanitizeLine(spec.ConfirmLabel)
	if confirmLabel == "" {
		confirmLabel = "Save"
	}
	buttons := dialogButtons(t, cancelLabel, confirmLabel, false, spec.Focus, spec.Pending, spec.ReducedMotion, spec.SpinnerView)

	innerW := clampInt(max(36, lipgloss.Width(title)+2), 32, 68)
	innerW = min(innerW, max(1, spec.TermW-4))
	desiredW := innerW + 4
	inputView := spec.InputView
	if inputView == "" {
		inputView = t.Styles.Muted.Render(SanitizeLine(spec.Placeholder))
	}
	boxStyle := t.Styles.Panel.Border(t.Styles.Panel.GetBorderStyle()).Width(innerW).Height(3)
	boxInner := max(1, innerW-boxStyle.GetHorizontalFrameSize())
	inputBox := boxStyle.Render(Pad(inputView, boxInner))
	bodyLines := 0
	if label != "" {
		bodyLines++
	}
	bodyLines += 3 // input box
	if help != "" {
		bodyLines++
	}
	if spec.Masked {
		bodyLines++
	}
	errLines := 0
	if errText != "" {
		errLines = len(strings.Split(Wrap(errText, innerW), "\n"))
		bodyLines += errLines
	}
	desiredH := bodyLines + 6
	if desiredH < 12 {
		desiredH = 12
	}
	rect, fullscreen := dialogRect(spec.TermW, spec.TermH, desiredW, desiredH)

	body := make([]string, 0, bodyLines+2)
	if label != "" {
		body = append(body, t.Styles.FieldLabel.Render(label))
	}
	body = append(body, inputBox)
	if help != "" {
		body = append(body, t.Styles.Muted.Render(help))
	}
	if spec.Masked {
		body = append(body, t.Styles.Muted.Render("Value is masked; it is never shown in snapshots."))
	}
	if errText != "" {
		body = append(body, t.Styles.Danger.Render(Wrap(errText, innerW)))
	}
	inner := PanelInner(rect, 1, 0, false)
	bodyH := max(0, inner.H-2) // title + footer
	bodyText := ScrollBlock(strings.Join(body, "\n"), inner.W, bodyH, spec.Scroll)
	panel := BoundedPanel(t, PanelSpec{
		Rect:      rect,
		Title:     title,
		Body:      bodyText,
		Footer:    buttons,
		Focused:   true,
		PaddingH:  1,
		WrapBody:  false,
		Scroll:    spec.Scroll,
		FooterRaw: true,
	})
	return Overlay{Content: panel, Rect: rect, Fullscreen: fullscreen}
}

func dialogStatus(destructive bool) theme.Status {
	if destructive {
		return theme.StatusDanger
	}
	return theme.StatusNeutral
}

func dialogButtons(t theme.Theme, cancelLabel, confirmLabel string, destructive bool, focus DialogFocus, pending, reduced bool, spinnerView string) string {
	cancel := Action{Label: cancelLabel, Kind: ActionSecondary, Enabled: true}
	confirmKind := ActionPrimary
	if destructive {
		confirmKind = ActionDanger
	}
	confirm := Action{Label: confirmLabel, Kind: confirmKind, Enabled: true}
	if pending {
		marker := spinnerView
		if reduced || marker == "" {
			marker = t.Symbols.Ellipsis
		}
		confirm.Label = SanitizeLine(marker) + " Working"
		confirm.Enabled = false
	}
	focusIndex := 0
	if focus == DialogFocusConfirm && !pending {
		focusIndex = 1
	}
	return renderActions(t, []Action{cancel, confirm}, focusIndex, 0)
}

func clampInt(v, low, high int) int {
	if high < low {
		high = low
	}
	return min(max(v, low), high)
}
