package components

import (
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// SparklineSpec is a pure sparkline over real samples. Samples are displayed
// oldest-to-newest; Missing marks gaps and is rendered as a space, never as a
// zero value. A zero Max selects the sample maximum automatically.
type SparklineSpec struct {
	Width   int
	Height  int
	Samples []float64
	Missing []bool
	Max     float64
	ASCII   bool
}

var sparkUnicode = []rune("▁▂▃▄▅▆▇█")
var sparkASCII = []rune(" .:-=+*#%@")

// Sparkline renders a bounded sparkline. It never invents samples; with no
// samples it returns a blank block of the requested size.
func Sparkline(t theme.Theme, spec SparklineSpec) string {
	w := max(0, spec.Width)
	h := max(1, spec.Height)
	if w == 0 {
		return ""
	}
	if len(spec.Samples) == 0 {
		return FitBlock("", w, h)
	}
	glyphs := sparkUnicode
	if spec.ASCII || t.IsNoColor() {
		glyphs = sparkASCII
	}

	// Use the most recent window and downsample evenly when there are more
	// samples than cells. Missing values remain gaps.
	start := max(0, len(spec.Samples)-w)
	values := spec.Samples[start:]
	missing := spec.Missing
	if len(missing) > start {
		missing = missing[start:]
	}
	step := 1
	if len(values) > w {
		step = (len(values) + w - 1) / w
	}
	cols := make([]float64, 0, w)
	gaps := make([]bool, 0, w)
	for i := 0; i < len(values) && len(cols) < w; i += step {
		cols = append(cols, values[i])
		gap := i < len(missing) && missing[i]
		gaps = append(gaps, gap)
	}
	// Right-align short series so "now" is at the right edge.
	for len(cols) < w {
		cols = append([]float64{0}, cols...)
		gaps = append([]bool{true}, gaps...)
	}

	maxV := spec.Max
	if maxV <= 0 {
		for i, v := range cols {
			if gaps[i] {
				continue
			}
			if v > maxV {
				maxV = v
			}
		}
	}
	var b strings.Builder
	for i, v := range cols {
		if gaps[i] {
			b.WriteByte(' ')
			continue
		}
		idx := 0
		if maxV > 0 {
			idx = int(v / maxV * float64(len(glyphs)-1))
		}
		idx = min(max(0, idx), len(glyphs)-1)
		b.WriteRune(glyphs[idx])
	}
	line := t.Styles.Accent.Render(b.String())
	// A one-line chart sits on the bottom row of a taller region; upper rows
	// stay blank rather than fabricating a scale or grid.
	if h == 1 {
		return Pad(line, w)
	}
	lines := make([]string, h)
	for i := range lines {
		lines[i] = Pad("", w)
	}
	lines[h-1] = Pad(line, w)
	return strings.Join(lines, "\n")
}
