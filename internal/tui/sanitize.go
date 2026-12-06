package tui

import (
	"strings"
	"unicode/utf8"
)

// Untrusted daemon content (node names, subscription metadata, log lines,
// health reasons, errors and redacted config) must never reach the terminal as
// control sequences. Sanitization happens before any Lip Gloss styling, so the
// only ANSI sequences in the final frame are the ones this TUI adds itself.
//
// sanitizeLine is for single-line fields: newlines and tabs become spaces.
// sanitizeMultiline preserves newlines and tabs for log/detail/config panels.
func sanitizeLine(s string) string {
	return sanitizeText(s, false)
}

func sanitizeMultiline(s string) string {
	return sanitizeText(s, true)
}

func sanitizeText(s string, multiline bool) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			// Invalid UTF-8 byte: drop it rather than render a replacement rune.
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
		case '\t':
			if multiline {
				b.WriteByte('\t')
			} else {
				b.WriteByte(' ')
			}
			continue
		case '\r':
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

// unsafeTerminalRune reports C0/C1 controls, DEL and bidirectional/format
// overrides that can alter how trusted text is displayed. ESC (0x1b) is a C0
// control and is dropped here, which also neutralizes CSI/OSC introducers; the
// remaining payload becomes inert printable text.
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
	case '\u061c', // Arabic letter mark
		'\u200b', '\u200c', '\u200d', '\u200e', '\u200f', // zero width / direction marks
		'\u202a', '\u202b', '\u202c', '\u202d', '\u202e', // bidi embeddings/override
		'\u2060', '\u2066', '\u2067', '\u2068', '\u2069', // word joiner / bidi isolates
		'\ufeff': // BOM / zero width no-break space
		return true
	}
	return false
}

func sanitizeLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = sanitizeLine(line)
	}
	return out
}
