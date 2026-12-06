package components

import (
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// ActionKind selects the visual weight of a button.
type ActionKind int

const (
	ActionSecondary ActionKind = iota
	ActionPrimary
	ActionDanger
)

// Action is a visible button/action. Enabled false must be rendered disabled
// with a reason available to the caller; components never invent an action.
type Action struct {
	ID             string
	Label          string
	Kind           ActionKind
	Enabled        bool
	DisabledReason string
}

func actionStyle(t theme.Theme, a Action, focused bool) (theme.Theme, string) {
	label := SanitizeLine(a.Label)
	label = "[ " + label + " ]"
	if t.IsNoColor() {
		if focused {
			label = "> " + label
		} else {
			label = "  " + label
		}
	}
	if !a.Enabled {
		return t, t.Styles.ButtonDisabled.Render(label)
	}
	switch a.Kind {
	case ActionDanger:
		if focused {
			return t, t.Styles.ButtonDangerFocused.Render(label)
		}
		return t, t.Styles.ButtonDanger.Render(label)
	case ActionPrimary:
		if focused {
			return t, t.Styles.ButtonPrimaryFocus.Render(label)
		}
		return t, t.Styles.ButtonPrimary.Render(label)
	default:
		if focused {
			return t, t.Styles.ButtonFocused.Render(label)
		}
		return t, t.Styles.Button.Render(label)
	}
}

func renderActions(t theme.Theme, actions []Action, focus, width int) string {
	if len(actions) == 0 {
		return ""
	}
	parts := make([]string, 0, len(actions))
	for i, a := range actions {
		_, rendered := actionStyle(t, a, i == focus)
		parts = append(parts, rendered)
	}
	out := strings.Join(parts, " ")
	if width > 0 {
		return Pad(ClipTail(out, width, t.Symbols.Ellipsis), width)
	}
	return out
}

// EmptyStateSpec is a structured empty state. It never fabricates rows.
type EmptyStateSpec struct {
	Rect    layout.Rect
	Title   string
	Message string
	Status  theme.Status
	Actions []Action
	Focus   int
}

func EmptyState(t theme.Theme, spec EmptyStateSpec) string {
	r := spec.Rect
	if r.Empty() {
		return ""
	}
	title := SanitizeLine(spec.Title)
	message := SanitizeMultiline(spec.Message)
	titleStyle := t.Styles.Section
	if spec.Status != theme.StatusNeutral {
		titleStyle = t.StatusStyle(spec.Status)
		if !t.IsNoColor() {
			titleStyle = titleStyle.Bold(true)
		}
	}
	var lines []string
	if title != "" {
		lines = append(lines, titleStyle.Render(title))
	}
	if message != "" {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, strings.Split(Wrap(message, r.W), "\n")...)
	}
	if len(spec.Actions) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, renderActions(t, spec.Actions, spec.Focus, r.W))
	}
	if len(lines) == 0 {
		return FitBlock("", r.W, r.H)
	}
	// Keep a little intentional breathing room, but never exceed the region.
	if len(lines) < r.H {
		top := min(2, (r.H-len(lines))/2)
		lines = append(make([]string, top), lines...)
	}
	return FitBlock(strings.Join(lines, "\n"), r.W, r.H)
}

// ErrorBannerSpec is a persistent, actionable error. The complete message is
// wrapped; when the bounded region is shorter than the message the caller can
// pass a Scroll offset (the root owns the viewport/scroll state).
type ErrorBannerSpec struct {
	Rect    layout.Rect
	Title   string
	Message string
	Detail  string
	Status  theme.Status
	Actions []Action
	Focus   int
	Scroll  int
}

func ErrorBanner(t theme.Theme, spec ErrorBannerSpec) string {
	r := spec.Rect
	if r.Empty() {
		return ""
	}
	status := spec.Status
	if status == theme.StatusNeutral {
		status = theme.StatusDanger
	}
	title := SanitizeLine(spec.Title)
	if title == "" {
		title = "Error"
	}
	message := SanitizeMultiline(spec.Message)
	if detail := SanitizeLine(spec.Detail); detail != "" {
		if message != "" {
			message += "\n"
		}
		message += detail
	}
	inner := PanelInner(r, 1, 0, false)
	titleH, footerH := 0, 0
	if title != "" {
		titleH = 1
	}
	footer := renderActions(t, spec.Actions, spec.Focus, inner.W)
	if footer != "" {
		footerH = 1
	}
	bodyH := max(0, inner.H-titleH-footerH)
	body := ""
	if bodyH > 0 {
		body = WrapBlockTail(message, inner.W, bodyH, spec.Scroll, t.Symbols.Ellipsis)
	}
	return BoundedPanel(t, PanelSpec{
		Rect:      r,
		Title:     title,
		Body:      body,
		Footer:    footer,
		Status:    status,
		PaddingH:  1,
		FooterRaw: true,
	})
}
