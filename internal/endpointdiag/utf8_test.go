package endpointdiag

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateUTF8PreservesCompleteRunes(t *testing.T) {
	for _, tc := range []struct {
		text string
		max  int
		want string
	}{
		{"éé", 0, ""},
		{"éé", 1, ""},
		{"éé", 2, "é"},
		{"éé", 3, "é"},
		{"éé", 4, "éé"},
		{"😀X", 3, ""},
		{"😀X", 4, "😀"},
		{"😀X", 5, "😀X"},
		{"é", 10, "é"},
	} {
		got := truncateUTF8(tc.text, tc.max)
		if got != tc.want || !utf8.ValidString(got) || len(got) > tc.max {
			t.Errorf("truncateUTF8(%q, %d) = %q; want valid bounded %q", tc.text, tc.max, got, tc.want)
		}
	}
}

func TestTranscriptBudgetTruncationIsValidUTF8(t *testing.T) {
	for _, limit := range []int{8, 9} {
		budget := newTranscriptBudget(limit)
		text, ok := budget.consume("éééé")
		if !ok || text != "ééé" || !budget.truncated || !utf8.ValidString(text) {
			t.Errorf("budget %d returned %q, ok=%t, truncated=%t; want complete UTF-8 prefix", limit, text, ok, budget.truncated)
		}
	}
}

func TestSanitizedErrorTruncationIsValidUTF8(t *testing.T) {
	got := sanitizeLine(strings.Repeat("é", 300))
	if !utf8.ValidString(got) || got != strings.Repeat("é", 256) {
		t.Fatalf("sanitized bounded error must preserve 256 complete runes: bytes=%d valid=%t", len(got), utf8.ValidString(got))
	}
}
