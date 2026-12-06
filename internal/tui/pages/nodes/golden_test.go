package nodes

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/charmbracelet/x/ansi"
)

var update = flag.Bool("update", false, "update golden files")

func TestGoldenNodes(t *testing.T) {
	cases := []struct {
		id   fixtures.ID
		w, h int
	}{
		{fixtures.F01, 120, 40},
		{fixtures.F01, 80, 24},
		{fixtures.F05, 120, 40},
		{fixtures.F14, 120, 40},
	}
	for _, tc := range cases {
		m, _, _ := newTestPage(t, tc.id)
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
		if got := norm(out); got != norm(string(want)) {
			t.Fatalf("golden mismatch %s\n--- got ---\n%s\n--- want ---\n%s", name, got, norm(string(want)))
		}
	}
}

func norm(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}
