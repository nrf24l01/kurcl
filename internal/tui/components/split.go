package components

import (
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/layout"
)

// SplitPaneSpec composes two pre-rendered pane blocks into the exact Rect.
// Layout owns the allocation; this component only joins and pads, so a page
// cannot accidentally introduce a 50/50 split or exceed terminal bounds.
type SplitPaneSpec struct {
	Rect       layout.Rect
	MainRect   layout.Rect
	DetailRect layout.Rect
	Main       string
	Detail     string
	Gap        int
}

func SplitPane(spec SplitPaneSpec) string {
	r := spec.Rect
	if r.Empty() {
		return ""
	}
	if spec.Detail == "" || spec.DetailRect.Empty() {
		return FitBlock(spec.Main, r.W, r.H)
	}
	mainRect := spec.MainRect
	detailRect := spec.DetailRect
	if mainRect.Empty() || detailRect.Empty() {
		return FitBlock(spec.Main, r.W, r.H)
	}
	gap := max(0, spec.Gap)
	main := FitBlock(spec.Main, mainRect.W, mainRect.H)
	detail := FitBlock(spec.Detail, detailRect.W, detailRect.H)
	mainLines := strings.Split(main, "\n")
	detailLines := strings.Split(detail, "\n")
	lines := make([]string, r.H)
	for i := 0; i < r.H; i++ {
		left := ""
		if i < len(mainLines) {
			left = mainLines[i]
		}
		right := ""
		if i < len(detailLines) {
			right = detailLines[i]
		}
		line := Pad(left, mainRect.W) + strings.Repeat(" ", gap) + Pad(right, detailRect.W)
		lines[i] = Pad(line, r.W)
	}
	return strings.Join(lines, "\n")
}

// SplitRects allocates a main/detail pair inside rect using an explicit detail
// width. It is a convenience for pages that need a split not covered by the
// shell's default breakpoints; it still clamps to rect.
func SplitRects(rect layout.Rect, detailW, gap int) (main, detail layout.Rect) {
	if rect.Empty() {
		return layout.Rect{}, layout.Rect{}
	}
	gap = max(0, gap)
	detailW = min(max(0, detailW), max(0, rect.W-gap-1))
	mainW := max(0, rect.W-detailW-gap)
	main = layout.Rect{X: rect.X, Y: rect.Y, W: mainW, H: rect.H}
	detail = layout.Rect{X: rect.X + mainW + gap, Y: rect.Y, W: detailW, H: rect.H}
	return main, detail
}
