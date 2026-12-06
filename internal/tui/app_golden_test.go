package tui

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/charmbracelet/x/ansi"
)

var updateGoldens = flag.Bool("update", false, "update root golden files")

func TestGoldenShell(t *testing.T) {
	type tc struct {
		name string
		id   fixtures.ID
		page tea.KeyPressMsg
		w, h int
		none bool
	}
	cases := []tc{
		{"F01-overview-120x40", fixtures.F01, tea.KeyPressMsg{}, 120, 40, false},
		{"F01-overview-100x30", fixtures.F01, tea.KeyPressMsg{}, 100, 30, false},
		{"F01-overview-60x18", fixtures.F01, tea.KeyPressMsg{}, 60, 18, false},
		{"F01-overview-40x12", fixtures.F01, tea.KeyPressMsg{}, 40, 12, false},
		{"F05-overview-120x40", fixtures.F05, tea.KeyPressMsg{}, 120, 40, false},
		{"F06-overview-120x40", fixtures.F06, tea.KeyPressMsg{}, 120, 40, false},
		{"F12-overview-120x40", fixtures.F12, tea.KeyPressMsg{}, 120, 40, false},
		{"F13-overview-120x40", fixtures.F13, tea.KeyPressMsg{}, 120, 40, false},
		{"F01-nodes-120x40", fixtures.F01, tea.KeyPressMsg{Code: '2', Text: "2"}, 120, 40, false},
		{"F01-overview-100x30-none", fixtures.F01, tea.KeyPressMsg{}, 100, 30, true},
	}
	for _, c := range cases {
		m, _ := newModelForTest(t, c.id, c.w, c.h)
		if c.page.Code != 0 {
			m.Update(c.page)
		}
		if c.none {
			th := theme.NoColorTheme(theme.ModeDark)
			m.opts.Theme = theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileNone}
			m.opts.ThemeExplicit = true
			m.theme = th
			for _, p := range m.pages {
				p.SetTheme(th)
			}
		}
		out := ansi.Strip(m.View().Content)
		name := filepath.Join("testdata", "golden", c.name+".txt")
		if *updateGoldens {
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
			t.Fatalf("missing golden %s (run -update): %v", name, err)
		}
		if got, exp := trimRight(out), trimRight(string(want)); got != exp {
			t.Fatalf("golden mismatch %s\n--- got ---\n%s\n--- want ---\n%s", name, got, exp)
		}
	}
}

func trimRight(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}
