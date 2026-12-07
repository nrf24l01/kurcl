package endpointdiag

import (
	"strings"
	"unicode"
)

// maxPendingEscape caps buffered incomplete escape sequences. A hostile server
// cannot grow memory by sending an unterminated OSC/CSI sequence.
const maxPendingEscape = 4096

// sanitizer removes terminal control sequences and control characters while
// preserving printable UTF-8. It is stateful so an escape sequence fragmented
// across writes (or across streamed lines) is still removed.
type sanitizer struct {
	pending []byte
}

func (s *sanitizer) Write(p []byte) []byte {
	buf := p
	if len(s.pending) > 0 {
		buf = append(append([]byte(nil), s.pending...), p...)
		s.pending = nil
	}
	out := make([]byte, 0, len(buf))
	for i := 0; i < len(buf); {
		b := buf[i]
		if b != 0x1b {
			switch {
			case b == '\t':
				out = append(out, b)
			case b < 0x20, b == 0x7f:
				// Drop C0 controls (including CR/LF) and DEL.
			default:
				out = append(out, b)
			}
			i++
			continue
		}
		n, complete := consumeEscape(buf[i:])
		if !complete {
			rest := buf[i:]
			if len(rest) > maxPendingEscape {
				// Abandon an implausibly long sequence rather than buffering it.
				i = len(buf)
				break
			}
			s.pending = append([]byte(nil), rest...)
			break
		}
		i += n
	}
	return cleanUnicodeControls(out)
}

// Flush drops any incomplete trailing escape sequence.
func (s *sanitizer) Flush() {
	s.pending = nil
}

// consumeEscape reports the byte length of the escape sequence starting with
// ESC and whether the sequence is complete.
func consumeEscape(b []byte) (int, bool) {
	if len(b) < 2 {
		return 0, false
	}
	switch b[1] {
	case '[': // CSI: parameters/intermediates then a final byte 0x40-0x7e.
		for i := 2; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				return i + 1, true
			}
		}
		return 0, false
	case ']', 'P', 'X', '^', '_': // OSC/DCS/SOS/PM/APC: BEL or ST terminated.
		for i := 2; i < len(b); i++ {
			if b[i] == 0x07 {
				return i + 1, true
			}
			if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
				return i + 2, true
			}
		}
		return 0, false
	case 0x20, 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27,
		0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f:
		i := 1
		for i < len(b) && b[i] >= 0x20 && b[i] <= 0x2f {
			i++
		}
		if i >= len(b) {
			return 0, false
		}
		return i + 1, true
	default:
		// Two-byte escape, or ESC followed by a stray control byte.
		return 2, true
	}
}

func cleanUnicodeControls(b []byte) []byte {
	s := strings.ToValidUTF8(string(b), "\uFFFD")
	if s == "" {
		return nil
	}
	var out strings.Builder
	out.Grow(len(s))
	for _, r := range s {
		if r == '\t' {
			out.WriteRune(r)
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		out.WriteRune(r)
	}
	return []byte(out.String())
}
