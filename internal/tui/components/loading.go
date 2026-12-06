package components

import (
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// Progress is real completed/total progress from the daemon. Total zero means
// the daemon did not report a denominator; no fabricated percentage is shown.
type Progress struct {
	Completed int
	Total     int
	Width     int
	Label     string
}

// LoadingStateSpec is a bounded pending indicator. SpinnerView is supplied by
// the root's Bubbles spinner; the component never starts its own animation.
// With ReducedMotion the spinner is replaced by a static marker, and nothing
// animates when Pending is false.
type LoadingStateSpec struct {
	Rect          layout.Rect
	Message       string
	Detail        string
	Pending       bool
	SpinnerView   string
	ReducedMotion bool
	Progress      *Progress
}

func LoadingState(t theme.Theme, spec LoadingStateSpec) string {
	if spec.Rect.Empty() || !spec.Pending {
		return ""
	}
	msg := SanitizeLine(spec.Message)
	detail := SanitizeLine(spec.Detail)
	marker := spec.SpinnerView
	if spec.ReducedMotion || marker == "" {
		marker = t.Symbols.Ellipsis
	}
	marker = SanitizeLine(marker)
	line := t.Styles.Spinner.Render(marker)
	if msg != "" {
		line += " " + t.Styles.Value.Render(msg)
	}
	if detail != "" {
		line += " " + t.Styles.Muted.Render(detail)
	}
	lines := []string{line}
	if p := spec.Progress; p != nil && p.Total > 0 {
		lines = append(lines, progressLine(t, spec.Rect.W, *p))
	}
	return FitBlock(strings.Join(lines, "\n"), spec.Rect.W, spec.Rect.H)
}

func progressLine(t theme.Theme, width int, p Progress) string {
	label := SanitizeLine(p.Label)
	completed := max(0, p.Completed)
	total := max(1, p.Total)
	if completed > total {
		completed = total
	}
	counts := itoa(completed) + "/" + itoa(total)
	barW := p.Width
	if barW <= 0 {
		barW = min(24, max(8, width-len(counts)-2))
	}
	barW = max(1, barW)
	filled := completed * barW / total
	full, empty := "█", "░"
	if t.IsNoColor() {
		full, empty = "#", "-"
	}
	bar := t.Styles.Progress.Render(strings.Repeat(full, filled)) +
		t.Styles.ProgressEmpty.Render(strings.Repeat(empty, barW-filled))
	out := bar + " " + t.Styles.Muted.Render(counts)
	if label != "" {
		out = t.Styles.Value.Render(label) + "  " + out
	}
	if width > 0 {
		return Pad(out, width)
	}
	return out
}
