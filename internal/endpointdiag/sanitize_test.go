package endpointdiag

import (
	"strings"
	"testing"
)

func sanitizeFragments(fragments ...string) string {
	var s sanitizer
	var out []byte
	for _, fragment := range fragments {
		out = append(out, s.Write([]byte(fragment))...)
	}
	s.Flush()
	return string(out)
}

func TestSanitizerRemovesTerminalControls(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "csi color", in: "\x1b[31mred\x1b[0m", want: "red"},
		{name: "csi cursor", in: "a\x1b[2Kb", want: "ab"},
		{name: "osc title bel", in: "\x1b]0;pwned\x07visible", want: "visible"},
		{name: "osc hyperlink st", in: "\x1b]8;;https://evil\x1b\\label\x1b]8;;\x1b\\", want: "label"},
		{name: "dcs payload", in: "\x1bP1;2;3qpayload\x1b\\after", want: "after"},
		{name: "two byte escape", in: "\x1b7saved\x1b8", want: "saved"},
		{name: "charset designation", in: "\x1b(Blatin", want: "latin"},
		{name: "c0 controls", in: "a\x00b\r\nc\x07d\x7f", want: "abcd"},
		{name: "tab preserved", in: "a\tb", want: "a\tb"},
		{name: "utf8 preserved", in: "héllo→", want: "héllo→"},
		{name: "bidi override removed", in: "safe\u202eevil\u202c", want: "safeevil"},
		{name: "zero width joiner removed", in: "a\u200db", want: "ab"},
		{name: "invalid utf8 replaced", in: "a\xffb", want: "a\uFFFDb"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := sanitizeFragments(test.in); got != test.want {
				t.Fatalf("sanitize(%q) = %q, want %q", test.in, got, test.want)
			}
		})
	}
}

func TestSanitizerHandlesFragmentedEscapes(t *testing.T) {
	cases := []struct {
		name      string
		fragments []string
		want      string
	}{
		{
			name:      "fragmented csi",
			fragments: []string{"ok\x1b", "[3", "1mred"},
			want:      "okred",
		},
		{
			name:      "fragmented osc with bel",
			fragments: []string{"\x1b]0;ti", "tle\x07after"},
			want:      "after",
		},
		{
			name:      "fragmented osc with st",
			fragments: []string{"pre\x1b]8;;url\x1b", "\\link\x1b]8;;\x1b", "\\post"},
			want:      "prelinkpost",
		},
		{
			name:      "fragmented plain escape",
			fragments: []string{"a\x1b", "7b"},
			want:      "ab",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := sanitizeFragments(test.fragments...); got != test.want {
				t.Fatalf("sanitize fragments %q = %q, want %q", test.fragments, got, test.want)
			}
		})
	}
}

func TestSanitizerDropsUnterminatedEscape(t *testing.T) {
	var s sanitizer
	if got := string(s.Write([]byte("visible\x1b]0;unterminated"))); got != "visible" {
		t.Fatalf("Write() = %q, want visible", got)
	}
	s.Flush()
	if got := string(s.Write([]byte("later"))); got != "later" {
		t.Fatalf("Write() after Flush = %q, want later", got)
	}
}

func TestSanitizerBoundsPendingEscape(t *testing.T) {
	var s sanitizer
	huge := "\x1b[" + strings.Repeat("9", maxPendingEscape*2)
	_ = s.Write([]byte(huge))
	if len(s.pending) > maxPendingEscape+1 {
		t.Fatalf("pending escape = %d bytes, want bounded", len(s.pending))
	}
	if got := string(s.Write([]byte("safe"))); strings.Contains(got, "\x1b") {
		t.Fatalf("sanitizer leaked escape after bounded drop: %q", got)
	}
}
