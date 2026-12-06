package cli

import (
	"strings"
	"unicode/utf8"
)

// Terminal-injection guard for human output.
//
// Every string that reaches a human-readable CLI line and originates from the
// daemon, a subscription, a proxy URI or a core log is untrusted. Imported
// content (node names, servers, SNI, subscription metadata, log lines, health
// reasons, errors, redacted config text) must never reach the terminal as
// control sequences: a malicious provider could otherwise emit CSI/OSC/DCS
// sequences to spoof output, retitle the window or write the clipboard.
//
// This helper is intentionally small, neutral and self-contained: it does not
// import the TUI sanitizer (avoiding cross-component coupling), the node/domain
// parsers, or a styling library. It applies the same policy as the TUI: drop
// C0/C1 controls, DEL, invalid UTF-8 and bidirectional/format overrides; keep
// printable Unicode. ESC (0x1b) is a C0 control, so dropping it neutralizes
// CSI/OSC/DCS introducers and the remaining payload becomes inert printable
// text.
//
// Sanitization is display-only. Values sent to the daemon (URLs, URIs, search
// terms, ids) are never modified here, and --json output is produced by the
// protobuf JSON encoder, which natively escapes control characters; JSON values
// are therefore not passed through this helper.

// sanitizeLine makes an untrusted single-line field safe for a table or a
// labeled line. Newlines, carriage returns and tabs become spaces so a field
// cannot break the surrounding layout or forge extra lines.
func sanitizeLine(s string) string {
	return sanitizeText(s, false)
}

// sanitizeMultiline makes untrusted text safe while preserving line structure
// for genuinely multi-line contexts (for example the redacted config YAML).
// Control and bidi characters are still removed on every line.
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
// overrides that can alter terminal state or how trusted text is displayed.
func unsafeTerminalRune(r rune) bool {
	switch {
	case r < 0x20: // C0 controls, including ESC (0x1b), BEL (0x07) and NUL
		return true
	case r == 0x7f: // DEL
		return true
	case r >= 0x80 && r <= 0x9f: // C1 controls (CSI/OSC/DCS single-byte forms)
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

// sanitizeLines applies sanitizeLine to each element.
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
