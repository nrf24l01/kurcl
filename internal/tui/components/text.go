package components

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/charmbracelet/x/ansi"
)

func itoa(v int) string { return strconv.Itoa(v) }

// SanitizeLine makes an untrusted single-line field safe for the terminal. It
// removes CSI/OSC/DCS sequences, C0/C1 controls, invalid UTF-8 and bidi/format
// overrides, and normalises line breaks to a single space. It is applied before
// trusted Lip Gloss styling, so only the UI's own ANSI sequences remain.
func SanitizeLine(s string) string { return sanitize(s, false) }

// SanitizeMultiline is SanitizeLine for detail/log/config panels: newlines are
// preserved, tabs are expanded to four spaces, and every other unsafe control
// is removed.
func SanitizeMultiline(s string) string { return sanitize(s, true) }

// SanitizeLines sanitizes a slice of single-line fields.
func SanitizeLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = SanitizeLine(line)
	}
	return out
}

func sanitize(s string, multiline bool) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		// A raw C1 introducer is invalid UTF-8 in Go strings, but terminals
		// can still interpret it. Consume the whole sequence rather than
		// leaving its payload as printable text.
		if c := s[i]; c >= 0x80 && c <= 0x9f {
			i = skipC1(s, i+1, c)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size

		if r == 0x1b {
			i = skipEscape(s, i)
			continue
		}
		if r >= 0x80 && r <= 0x9f {
			i = skipC1(s, i, byte(r))
			continue
		}

		switch r {
		case '\n':
			if multiline {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
			continue
		case '\r':
			if i < len(s) && s[i] == '\n' {
				i++
			}
			if multiline {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
			continue
		case '\t':
			if multiline {
				b.WriteString("    ")
			} else {
				b.WriteByte(' ')
			}
			continue
		case '\u2028', '\u2029':
			if multiline {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
			continue
		}
		if unsafeTerminalRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// unsafeTerminalRune reports C0/DEL controls and bidi/zero-width format
// characters. U+200D (ZWJ) is preserved so emoji sequences remain intact.
func unsafeTerminalRune(r rune) bool {
	switch {
	case r < 0x20:
		return true
	case r == 0x7f:
		return true
	case r >= 0x80 && r <= 0x9f:
		return true
	}
	switch r {
	case '\u00ad', // soft hyphen
		'\u061c',                               // Arabic letter mark
		'\u200b', '\u200c', '\u200e', '\u200f', // zero width / direction marks
		'\u202a', '\u202b', '\u202c', '\u202d', '\u202e', // bidi embeddings/override
		'\u2060', '\u2066', '\u2067', '\u2068', '\u2069', // word joiner / bidi isolates
		'\ufeff': // BOM / zero width no-break space
		return true
	}
	return false
}

// skipEscape consumes an ESC sequence starting at s[i] (the byte after ESC)
// and returns the index after it. Malformed sequences are consumed to the end
// of the string so no payload can leak into the terminal.
func skipEscape(s string, i int) int {
	if i >= len(s) {
		return i
	}
	switch s[i] {
	case '[': // CSI
		i++
		for i < len(s) {
			c := s[i]
			i++
			if c >= 0x40 && c <= 0x7e {
				break
			}
		}
		return i
	case ']': // OSC
		return skipOSC(s, i+1)
	case 'P', 'X', '^', '_': // DCS, SOS, PM, APC
		return skipST(s, i+1)
	default:
		return i + 1
	}
}

// skipC1 consumes a C1 control sequence. i points after the introducer byte.
func skipC1(s string, i int, c byte) int {
	switch c {
	case 0x9b: // CSI
		for i < len(s) {
			v := s[i]
			i++
			if v >= 0x40 && v <= 0x7e {
				break
			}
		}
		return i
	case 0x9d: // OSC
		return skipOSC(s, i)
	case 0x90, 0x98, 0x9e, 0x9f: // DCS, SOS, PM, APC
		return skipST(s, i)
	default:
		return i
	}
}

func skipOSC(s string, i int) int {
	for i < len(s) {
		switch {
		case s[i] == 0x07: // BEL
			return i + 1
		case s[i] == 0x9c: // C1 ST
			return i + 1
		case s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\': // ESC \
			return i + 2
		default:
			i++
		}
	}
	return i
}

func skipST(s string, i int) int {
	for i < len(s) {
		switch {
		case s[i] == 0x9c:
			return i + 1
		case s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\':
			return i + 2
		default:
			i++
		}
	}
	return i
}

// CellWidth returns terminal display-cell width, ignoring ANSI sequences and
// accounting for CJK, combining marks and emoji graphemes.
func CellWidth(s string) int { return ansi.StringWidth(s) }

// ClipTail truncates to width cells and appends tail when the string is wider.
// It never splits a grapheme and closes any style it truncates.
func ClipTail(s string, width int, tail string) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if ansi.StringWidth(tail) > width {
		tail = ""
	}
	out := ansi.Truncate(s, width, tail)
	if strings.Contains(s, "\x1b") {
		out += ansi.ResetStyle
	}
	return out
}

// Clip truncates without a tail.
func Clip(s string, width int) string { return ClipTail(s, width, "") }

// Pad clips or right-pads s to exactly width display cells.
func Pad(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = Clip(s, width)
	if n := width - ansi.StringWidth(s); n > 0 {
		s += strings.Repeat(" ", n)
	}
	return s
}

// FitLine is an alias for Pad, kept for call sites that read better as fitting
// a line into a region.
func FitLine(s string, width int) string { return Pad(s, width) }

// FitBlock clips/pads every line and pads the block to exactly width x height.
// It does not wrap; use WrapBlock when a text field must wrap.
func FitBlock(s string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	out := make([]string, height)
	for i := 0; i < height; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out[i] = Pad(line, width)
	}
	return strings.Join(out, "\n")
}

// Wrap wraps terminal-safe text to width display cells. ANSI sequences are
// preserved; wide graphemes are never split.
func Wrap(s string, width int) string {
	if width < 1 {
		return s
	}
	return ansi.Wrap(s, width, "")
}

// WrapBlock wraps text, takes height lines starting at offset, and pads to
// exactly width x height. If more lines remain below, the last visible line
// receives an ellipsis. Scroll offsets are owned by the caller (the root hands
// them to a Bubbles viewport); this function is pure.
func WrapBlock(s string, width, height, offset int) string {
	// Unparameterized callers may run in ProfileNone. ASCII "..." is safe in
	// every profile; theme-aware callers pass Theme.Symbols.Ellipsis to
	// WrapBlockTail instead.
	return WrapBlockTail(s, width, height, offset, "...")
}

// WrapBlockTail is WrapBlock with a caller-selected truncation marker, so
// no-color/ASCII screens can use "..." instead of a Unicode ellipsis.
func WrapBlockTail(s string, width, height, offset int, tail string) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	wrapped := Wrap(s, width)
	lines := strings.Split(wrapped, "\n")
	offset = max(0, min(offset, max(0, len(lines)-1)))
	end := min(len(lines), offset+height)
	view := lines[offset:end]
	if end < len(lines) && len(view) > 0 {
		last := view[len(view)-1]
		if tail == "" {
			tail = "..."
		}
		view[len(view)-1] = ClipTail(last+" "+tail, width, "")
	}
	return FitBlock(strings.Join(view, "\n"), width, height)
}

// ScrollBlock takes height lines from a pre-wrapped block starting at offset
// and pads to exactly width x height. The root owns the offset.
func ScrollBlock(s string, width, height, offset int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	offset = max(0, min(offset, max(0, len(lines)-1)))
	end := min(len(lines), offset+height)
	return FitBlock(strings.Join(lines[offset:end], "\n"), width, height)
}

// TruncateMiddle shortens a stable identifier while keeping both ends. The
// default tail is ASCII "..." so unparameterized callers never emit a Unicode
// mark in ProfileNone; use TruncateMiddleTail/TruncateMiddleTheme to choose a
// theme-appropriate tail. It is grapheme-aware and never uses byte length for
// geometry.
func TruncateMiddle(s string, width int) string {
	return TruncateMiddleTail(s, width, "...")
}

// TruncateMiddleTheme is the explicit theme-aware variant. It uses
// Theme.Symbols.Ellipsis (Unicode for truecolor/ANSI, ASCII for ProfileNone);
// there is no global mutable theme.
func TruncateMiddleTheme(t theme.Theme, s string, width int) string {
	return TruncateMiddleTail(s, width, t.Symbols.Ellipsis)
}

// TruncateMiddleTail is TruncateMiddle with a caller-selected tail. Theme-aware
// callers pass Theme.Symbols.Ellipsis explicitly.
func TruncateMiddleTail(s string, width int, tail string) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if tail == "" {
		tail = "..."
	}
	tw := ansi.StringWidth(tail)
	if width <= tw {
		return Clip(s, width)
	}
	leftW := (width - tw) / 2
	rightW := width - tw - leftW
	left := ansi.Truncate(s, leftW, "")
	total := ansi.StringWidth(s)
	right := ansi.TruncateLeft(s, total-rightW, "")
	return left + tail + right
}

// Lines returns the number of display lines in a block.
func Lines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}
