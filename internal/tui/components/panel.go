package components

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// PanelSpec is a bounded panel view model. Rect is authoritative; the panel
// renders exactly Rect.W x Rect.H cells (including its border and padding).
type PanelSpec struct {
	Rect     layout.Rect
	Title    string
	Subtitle string
	Body     string
	Footer   string
	Focused  bool
	NoBorder bool
	Status   theme.Status
	PaddingH int // 0 = default one cell; negative = zero
	PaddingV int // 0 = default zero; negative = zero
	WrapBody bool
	Scroll   int
	// FooterRaw marks Footer as already-composed trusted content (for example
	// styled action buttons). Untrusted text must be sanitized before use.
	FooterRaw bool
}

// PanelInner returns the content rectangle inside the panel frame. It is useful
// for callers that need to wrap a long error before handing it to the panel.
func PanelInner(rect layout.Rect, paddingH, paddingV int, noBorder bool) layout.Rect {
	ph := paddingH
	if ph == 0 {
		ph = 1
	}
	if ph < 0 {
		ph = 0
	}
	pv := max(0, paddingV)
	border := 2
	if noBorder {
		border = 0
	}
	return layout.Rect{
		X: rect.X + border/2 + ph,
		Y: rect.Y + border/2 + pv,
		W: max(0, rect.W-border-2*ph),
		H: max(0, rect.H-border-2*pv),
	}
}

// BoundedPanel renders a panel with a title, optional body and footer. It is a
// pure function over the spec; it owns no state and never exceeds its bounds.
func BoundedPanel(t theme.Theme, spec PanelSpec) string {
	r := spec.Rect
	if r.Empty() {
		return ""
	}
	style := t.Styles.Panel
	if spec.Focused {
		style = t.Styles.PanelFocused
	}
	if spec.Status != theme.StatusNeutral {
		style = style.BorderForeground(t.StatusStyle(spec.Status).GetForeground())
	}
	if spec.NoBorder {
		style = style.Border(lipgloss.RoundedBorder(), false, false, false, false)
	}
	ph := spec.PaddingH
	if ph == 0 {
		ph = 1
	}
	if ph < 0 {
		ph = 0
	}
	pv := max(0, spec.PaddingV)
	style = style.Width(r.W).Height(r.H).Padding(pv, ph)

	innerW := r.W - style.GetHorizontalFrameSize()
	innerH := r.H - style.GetVerticalFrameSize()
	if innerW <= 0 || innerH <= 0 {
		// Too small for a border/padding frame: return a safe clipped block
		// rather than a negative-width Lip Gloss render. Sanitize before the
		// fallback branch too; untrusted text must never bypass sanitization.
		title := SanitizeLine(spec.Title)
		body := SanitizeMultiline(spec.Body)
		return FitBlock(title+"\n"+body, r.W, r.H)
	}

	title := SanitizeLine(spec.Title)
	subtitle := SanitizeLine(spec.Subtitle)
	footer := spec.Footer
	if !spec.FooterRaw {
		footer = SanitizeLine(spec.Footer)
	}

	titleH, subtitleH, footerH := 0, 0, 0
	if title != "" {
		titleH = 1
	}
	if subtitle != "" {
		subtitleH = 1
	}
	if footer != "" {
		footerH = 1
	}
	// Shed optional lines from the bottom up when the panel is short.
	for titleH+subtitleH+footerH > innerH {
		switch {
		case footerH > 0:
			footerH = 0
		case subtitleH > 0:
			subtitleH = 0
		case titleH > 0:
			titleH = 0
		}
	}
	bodyH := innerH - titleH - subtitleH - footerH

	lines := make([]string, 0, innerH)
	if titleH > 0 {
		lines = append(lines, SectionHeader(t, SectionHeaderSpec{
			Width:   innerW,
			Title:   title,
			Detail:  subtitle,
			Focused: spec.Focused,
		}))
	} else if subtitleH > 0 {
		lines = append(lines, Pad(t.Styles.Subtitle.Render(subtitle), innerW))
	}
	if bodyH > 0 {
		body := spec.Body
		if spec.WrapBody {
			body = WrapBlockTail(body, innerW, bodyH, spec.Scroll, t.Symbols.Ellipsis)
		} else {
			body = FitBlock(body, innerW, bodyH)
		}
		lines = append(lines, strings.Split(body, "\n")...)
	}
	if footerH > 0 {
		footerLine := t.Styles.Muted.Render(footer)
		if spec.FooterRaw {
			footerLine = footer
		}
		lines = append(lines, Pad(footerLine, innerW))
	}

	content := FitBlock(strings.Join(lines, "\n"), innerW, innerH)
	return style.Render(content)
}

// Panel is an alias for BoundedPanel.
func Panel(t theme.Theme, spec PanelSpec) string { return BoundedPanel(t, spec) }

// SectionHeaderSpec is a one-line heading with an optional right-aligned
// detail. Width is exact.
type SectionHeaderSpec struct {
	Width   int
	Title   string
	Detail  string
	Right   string
	Focused bool
}

// SectionHeader renders a single aligned heading line. The optional summary
// (Detail) is truncated before the right-aligned actions, matching DESIGN.md.
func SectionHeader(t theme.Theme, spec SectionHeaderSpec) string {
	w := spec.Width
	if w <= 0 {
		return ""
	}
	titleStyle := t.Styles.Section
	if spec.Focused {
		titleStyle = t.Styles.Title
	}
	titleText := SanitizeLine(spec.Title)
	if spec.Focused && t.IsNoColor() && titleText != "" {
		titleText = "> " + titleText
	}
	title := titleStyle.Render(titleText)
	right := SanitizeLine(spec.Right)
	rightRendered := ""
	rw := 0
	if right != "" {
		rightRendered = t.Styles.Muted.Render(right)
		rw = lipgloss.Width(rightRendered)
	}
	left := title
	lw := lipgloss.Width(left)
	if detail := SanitizeLine(spec.Detail); detail != "" {
		avail := w - lw - rw - 2
		if rw > 0 {
			avail-- // gap before right-aligned actions
		}
		if avail > 0 {
			detailRendered := t.Styles.Subtitle.Render(ClipTail(detail, avail, t.Symbols.Ellipsis))
			left += "  " + detailRendered
			lw = lipgloss.Width(left)
		}
	}
	if rightRendered == "" {
		return Pad(left, w)
	}
	if lw+rw+1 > w {
		// The title itself is too wide; preserve the right-aligned actions.
		left = ClipTail(title, max(0, w-rw-1), t.Symbols.Ellipsis)
		lw = lipgloss.Width(left)
	}
	if lw+rw+1 > w {
		return Pad(left, w)
	}
	return Pad(left+strings.Repeat(" ", w-lw-rw)+rightRendered, w)
}
