// Package layout turns the authoritative terminal size into deterministic
// rectangles. It is pure: no Lip Gloss rendering, no terminal access and no
// global state. Pages and components receive the resulting rectangles and must
// never recompute terminal geometry from string lengths.
package layout

import "math"

// Breakpoints from TUI_SPEC.md §3.1.
const (
	BreakpointWide           = 120
	BreakpointStandard       = 96
	BreakpointCompact        = 72
	BreakpointNarrow         = 60
	BreakpointMinHeight      = 18
	BreakpointExpandedHeight = 36
	BreakpointCompactHeight  = 24
)

// Mode is the horizontal layout class.
type Mode int

const (
	// ModeMinimal is the safe compact mode used below 60 columns or 18 rows.
	// It never hides a modal behind an off-screen trap and never panics.
	ModeMinimal Mode = iota
	// ModeNarrow is 60-71 columns: list-based essentials.
	ModeNarrow
	// ModeCompact is 72-95 columns: one primary pane, detail replaces it.
	ModeCompact
	// ModeStandard is 96-119 columns: split only when minimum widths fit.
	ModeStandard
	// ModeWide is 120+ columns: main table plus a bounded detail pane.
	ModeWide
)

func (m Mode) String() string {
	switch m {
	case ModeNarrow:
		return "narrow"
	case ModeCompact:
		return "compact"
	case ModeStandard:
		return "standard"
	case ModeWide:
		return "wide"
	default:
		return "minimal"
	}
}

// HeightClass is the vertical layout class.
type HeightClass int

const (
	HeightTiny      HeightClass = iota // < 18 rows
	HeightEssential                    // 18-23 rows
	HeightCompact                      // 24-35 rows
	HeightExpanded                     // >= 36 rows
)

func (h HeightClass) String() string {
	switch h {
	case HeightEssential:
		return "essential"
	case HeightCompact:
		return "compact"
	case HeightExpanded:
		return "expanded"
	default:
		return "tiny"
	}
}

// Size is a terminal cell size.
type Size struct {
	W int
	H int
}

// Rect is a half-open terminal-cell rectangle. W and H are always >= 0.
type Rect struct {
	X int
	Y int
	W int
	H int
}

func (r Rect) Right() int  { return r.X + r.W }
func (r Rect) Bottom() int { return r.Y + r.H }
func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Inset returns a rectangle shrunk by insets, clamped at zero size.
func (r Rect) Inset(top, right, bottom, left int) Rect {
	top = max(0, top)
	right = max(0, right)
	bottom = max(0, bottom)
	left = max(0, left)
	w := max(0, r.W-left-right)
	h := max(0, r.H-top-bottom)
	return Rect{X: r.X + left, Y: r.Y + top, W: w, H: h}
}

// Clamp constrains a rectangle to a terminal of w x h cells.
func (r Rect) Clamp(w, h int) Rect {
	w = max(0, w)
	h = max(0, h)
	x := min(max(0, r.X), w)
	y := min(max(0, r.Y), h)
	return Rect{X: x, Y: y, W: min(max(0, r.W), w-x), H: min(max(0, r.H), h-y)}
}

// Layout is the complete shell geometry for one terminal size. Body is the
// content region; Main and Detail are the page regions. When HasDetail is
// false, Main is the full body and pages must show detail by replacing the
// primary pane (DetailFull) or by an explicit Enter action.
type Layout struct {
	Size   Size
	Mode   Mode
	Height HeightClass

	Inset  int
	Gap    int
	Header Rect
	Tabs   Rect

	// Divider separates the tab bar from page content.
	Divider Rect
	// Content is the full inset content width. Header/Tabs/Footer span the
	// full terminal width; Body/Main/Detail use Content's horizontal inset.
	Content Rect

	Body Rect

	Main       Rect
	Detail     Rect
	HasDetail  bool
	DetailFull bool

	// Footer is bottom-aligned. Notification and Help are its two lines.
	FooterSeparator Rect
	Footer          Rect
	Notification    Rect
	Help            Rect

	ShowTabs bool
	Minimal  bool
}

// MinMain/MinDetail are the minimum usable pane widths. The wide detail pane
// is capped at MaxDetail so it never becomes a second main column.
const (
	MinMain   = 48
	MinDetail = 24
	MaxDetail = 44
)

// Compute builds the layout for a terminal size. Non-positive sizes are
// normalised to a 1-cell terminal; callers should pass WindowSizeMsg values.
func Compute(w, h int) Layout {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}

	mode := ModeMinimal
	switch {
	case w >= BreakpointWide && h >= BreakpointMinHeight:
		mode = ModeWide
	case w >= BreakpointStandard && h >= BreakpointMinHeight:
		mode = ModeStandard
	case w >= BreakpointCompact && h >= BreakpointMinHeight:
		mode = ModeCompact
	case w >= BreakpointNarrow && h >= BreakpointMinHeight:
		mode = ModeNarrow
	}

	heightClass := HeightTiny
	switch {
	case h >= BreakpointExpandedHeight:
		heightClass = HeightExpanded
	case h >= BreakpointCompactHeight:
		heightClass = HeightCompact
	case h >= BreakpointMinHeight:
		heightClass = HeightEssential
	}

	inset := 0
	if w >= BreakpointNarrow {
		inset = 1
	}
	contentW := max(1, w-2*inset)

	gap := 1
	if w >= BreakpointWide {
		gap = 2
	}

	l := Layout{
		Size:   Size{W: w, H: h},
		Mode:   mode,
		Height: heightClass,
		Inset:  inset,
		Gap:    gap,
		Content: Rect{
			X: inset,
			Y: 0,
			W: contentW,
			H: h,
		},
		Minimal: mode == ModeMinimal,
	}

	headerH := 1
	showTabs := mode != ModeMinimal
	dividerH := 1
	footerLines := 2
	footerSepH := 1
	// DESIGN.md §3.1: two footer lines at >=24 rows, one line below that.
	// Safe mode always keeps one line.
	if h < BreakpointCompactHeight || mode == ModeMinimal {
		footerLines = 1
	}
	if h < BreakpointMinHeight {
		showTabs = false
		dividerH = 0
		footerSepH = 0
	}
	if h < 2 {
		footerLines = 0
	}

	// Shrink optional chrome before allowing a negative body height.
	reserved := func() int {
		return headerH + boolInt(showTabs) + dividerH + footerSepH + footerLines
	}
	if reserved() >= h && showTabs {
		showTabs = false
	}
	if reserved() >= h && dividerH > 0 {
		dividerH = 0
	}
	if reserved() >= h && footerSepH > 0 {
		footerSepH = 0
	}
	if reserved() >= h && footerLines > 1 {
		footerLines = 1
	}
	if reserved() >= h && footerLines > 0 && headerH > 0 {
		// Keep the footer at the bottom even on extremely short terminals.
		// The header is the only chrome that may be sacrificed.
		headerH = 0
	}

	bodyH := max(0, h-reserved())
	y := 0
	if headerH > 0 && y < h {
		l.Header = Rect{X: 0, Y: y, W: w, H: 1}
		y++
	}
	if showTabs && y < h {
		l.Tabs = Rect{X: 0, Y: y, W: w, H: 1}
		y++
	}
	if dividerH > 0 && y < h {
		l.Divider = Rect{X: 0, Y: y, W: w, H: 1}
		y++
	}
	l.Body = Rect{X: inset, Y: y, W: contentW, H: bodyH}
	y += bodyH
	if footerSepH > 0 && y < h {
		l.FooterSeparator = Rect{X: 0, Y: y, W: w, H: 1}
		y++
	}
	if footerLines > 0 && y < h {
		fh := min(footerLines, h-y)
		l.Footer = Rect{X: 0, Y: y, W: w, H: fh}
		y += fh
	}

	// Absorb any arithmetic remainder into the body so the shell always fills
	// the terminal exactly without drawing below it.
	if y < h && bodyH >= 0 {
		l.Body.H += h - y
	}
	if l.Body.H < 0 {
		l.Body.H = 0
	}

	switch l.Footer.H {
	case 0:
	case 1:
		l.Help = l.Footer
	default:
		l.Notification = Rect{X: 0, Y: l.Footer.Y, W: w, H: 1}
		l.Help = Rect{X: 0, Y: l.Footer.Y + 1, W: w, H: 1}
	}

	l.Main = l.Body
	l.Detail = l.Body
	l.ShowTabs = showTabs

	if l.Body.Empty() {
		return l
	}

	detailW := 0
	switch mode {
	case ModeWide:
		detailW = clampInt(contentW*30/100, 28, MaxDetail)
	case ModeStandard:
		detailW = clampInt(contentW*28/100, 24, 32)
	default:
		l.DetailFull = mode == ModeCompact || mode == ModeNarrow
		return l
	}
	mainW := contentW - gap - detailW
	if mainW < MinMain || detailW < MinDetail {
		l.DetailFull = mode == ModeCompact || mode == ModeNarrow
		return l
	}
	l.Main = Rect{X: inset, Y: l.Body.Y, W: mainW, H: l.Body.H}
	l.Detail = Rect{X: inset + mainW + gap, Y: l.Body.Y, W: detailW, H: l.Body.H}
	l.HasDetail = true
	return l
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func clampInt(v, low, high int) int {
	if high < low {
		high = low
	}
	return min(max(v, low), high)
}

// Center returns a rectangle of contentW x contentH centred in a terminal,
// clamped so it never leaves the terminal.
func Center(termW, termH, contentW, contentH int) Rect {
	termW = max(0, termW)
	termH = max(0, termH)
	contentW = min(max(0, contentW), termW)
	contentH = min(max(0, contentH), termH)
	return Rect{
		X: (termW - contentW) / 2,
		Y: (termH - contentH) / 2,
		W: contentW,
		H: contentH,
	}
}

// OverlayRect returns a centred overlay rectangle. fits is false when the
// desired dialog cannot fit inside the terminal minus margin; in that case the
// caller must use a deterministic full-screen fallback rather than appending an
// overlay below the already full-height screen.
func OverlayRect(termW, termH, desiredW, desiredH, margin int) (rect Rect, fits bool) {
	termW = max(0, termW)
	termH = max(0, termH)
	margin = max(0, margin)
	maxW := max(0, termW-2*margin)
	maxH := max(0, termH-2*margin)
	if desiredW <= 0 || desiredH <= 0 || desiredW > maxW || desiredH > maxH {
		return Rect{X: 0, Y: 0, W: termW, H: termH}, false
	}
	return Center(termW, termH, desiredW, desiredH), true
}

// VisibleRows reports how many rows fit in a bounded region after a header.
func VisibleRows(rectH, headerH int) int {
	return max(0, rectH-max(0, headerH))
}

// ClampScroll clamps a scroll offset so it never scrolls past the last page.
func ClampScroll(offset, total, visible int) int {
	if visible <= 0 {
		return 0
	}
	maxOffset := max(0, total-visible)
	if offset < 0 {
		return 0
	}
	return min(offset, maxOffset)
}

// EnsureVisible adjusts a scroll offset so the selected index is visible.
func EnsureVisible(offset, selected, total, visible int) int {
	if visible <= 0 || total <= 0 {
		return 0
	}
	selected = min(max(0, selected), total-1)
	if selected < offset {
		offset = selected
	}
	if selected >= offset+visible {
		offset = selected - visible + 1
	}
	return ClampScroll(offset, total, visible)
}

// Ratio returns the percentage of total represented by part, rounded.
func Ratio(part, total int) int {
	if total <= 0 {
		return 0
	}
	return int(math.Round(float64(part) * 100 / float64(total)))
}
