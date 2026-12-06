package components

import (
	"charm.land/lipgloss/v2"
	"github.com/Technik12345/kurcl/internal/tui/layout"
)

// Overlay is a rendered modal layer and its terminal-cell rectangle. Content is
// exactly Rect.W x Rect.H cells. Fullscreen means the narrow/short fallback was
// used; the caller must route all non-emergency keys to the modal.
type Overlay struct {
	Content    string
	Rect       layout.Rect
	Fullscreen bool
}

// RenderOverlay composites a centred modal over a full-screen background using
// Lip Gloss v2's cell-based compositor. It never concatenates the dialog below
// the screen: the result is always exactly termW x termH cells.
func RenderOverlay(background string, ov Overlay, termW, termH int) string {
	if termW <= 0 || termH <= 0 {
		return ""
	}
	bg := FitBlock(background, termW, termH)
	if ov.Fullscreen || ov.Rect.Empty() {
		return FitBlock(ov.Content, termW, termH)
	}
	r := ov.Rect.Clamp(termW, termH)
	content := FitBlock(ov.Content, r.W, r.H)
	canvas := lipgloss.NewCanvas(termW, termH)
	comp := lipgloss.NewCompositor(
		lipgloss.NewLayer(bg),
		lipgloss.NewLayer(content).X(r.X).Y(r.Y).Z(1),
	)
	out := canvas.Compose(comp).Render()
	return FitBlock(out, termW, termH)
}
