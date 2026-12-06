package overview

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/layout"
)

var update = flag.Bool("update", false, "update golden files")

func TestGoldenOverview(t *testing.T) {
	cases := []struct {
		id fixtures.ID
		w  int
		h  int
	}{
		{fixtures.F01, 120, 40},
		{fixtures.F01, 80, 24},
		{fixtures.F05, 120, 40},
		{fixtures.F06, 120, 40},
		{fixtures.F12, 120, 40},
	}
	for _, tc := range cases {
		m := newPage(t, tc.id)
		m.Resize(layout.Rect{W: tc.w, H: tc.h})
		out := ansi.Strip(m.View(layout.Rect{W: tc.w, H: tc.h}))
		name := filepath.Join("testdata", "golden", string(tc.id)+"-"+strconv.Itoa(tc.w)+"x"+strconv.Itoa(tc.h)+".txt")
		if *update {
			if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte(out), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("missing golden %s (run with -update): %v", name, err)
		}
		if got := normalize(out); got != normalize(string(want)) {
			t.Fatalf("golden mismatch for %s\n--- got ---\n%s\n--- want ---\n%s", name, got, normalize(string(want)))
		}
	}
}

func normalize(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}
