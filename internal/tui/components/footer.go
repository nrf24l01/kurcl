package components

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// FooterSpec is the bottom-aligned shell footer. It reserves a notification
// line and a contextual key-help line; the root passes only bindings that are
// currently valid.
type FooterSpec struct {
	Rect               layout.Rect
	Notification       string
	NotificationStatus theme.Status
	Hints              []key.Binding
	Right              string
	Compact            bool
}

func Footer(t theme.Theme, spec FooterSpec) string {
	r := spec.Rect
	if r.Empty() {
		return ""
	}
	notification := SanitizeLine(spec.Notification)
	hints := footerHints(t, spec.Hints, spec.Compact)
	right := SanitizeLine(spec.Right)

	if r.H == 1 {
		if notification != "" {
			return Pad(t.StatusStyle(spec.NotificationStatus).Render(notification), r.W)
		}
		return footerLine(t, hints, right, r.W)
	}
	line1 := ""
	if notification != "" {
		line1 = t.StatusStyle(spec.NotificationStatus).Render(notification)
	}
	line2 := footerLine(t, hints, right, r.W)
	return FitBlock(line1+"\n"+line2, r.W, r.H)
}

func footerHints(t theme.Theme, bindings []key.Binding, compact bool) string {
	parts := make([]string, 0, len(bindings))
	for _, b := range bindings {
		if !b.Enabled() {
			continue
		}
		h := b.Help()
		if h.Key == "" && h.Desc == "" {
			continue
		}
		var item string
		if h.Key == "" {
			item = t.Styles.FooterDesc.Render(SanitizeLine(h.Desc))
		} else {
			item = t.Styles.FooterKey.Render(SanitizeLine(h.Key)) + " " +
				t.Styles.FooterDesc.Render(SanitizeLine(h.Desc))
		}
		parts = append(parts, item)
	}
	if compact && len(parts) > 5 {
		parts = parts[:5]
	}
	return strings.Join(parts, "  ")
}

func footerLine(t theme.Theme, hints, right string, width int) string {
	if width <= 0 {
		return ""
	}
	rightRendered := ""
	if right != "" {
		rightRendered = t.Styles.Muted.Render(right)
	}
	if hints == "" && rightRendered == "" {
		return Pad("", width)
	}
	hw := CellWidth(hints)
	rw := CellWidth(rightRendered)
	if hw+rw+1 <= width {
		return Pad(hints+strings.Repeat(" ", width-hw-rw)+rightRendered, width)
	}
	// Keep the summary readable; truncate hints first, then the summary.
	if rw < width {
		hints = ClipTail(hints, max(0, width-rw-1), t.Symbols.Ellipsis)
		hw = CellWidth(hints)
		if hw+rw+1 <= width {
			return Pad(hints+strings.Repeat(" ", width-hw-rw)+rightRendered, width)
		}
	}
	if rw > 0 && rw > width/3 {
		rightRendered = ClipTail(rightRendered, width/3, t.Symbols.Ellipsis)
		rw = CellWidth(rightRendered)
	}
	if rw < width {
		hints = ClipTail(hints, max(0, width-rw-1), t.Symbols.Ellipsis)
	}
	return Pad(hints+rightRendered, width)
}
