package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/charmbracelet/x/ansi"
)

func openFixtureAddForm(t *testing.T, m *Model) {
	t.Helper()
	_, cmd := m.Update(keyRune('a'))
	if cmd == nil {
		t.Fatal("open add form produced no command")
	}
	if err := drain(context.Background(), m, []tea.Cmd{cmd}, 256); err != nil {
		t.Fatalf("drain add-form messages: %v", err)
	}
	if len(m.modals) != 1 {
		t.Fatalf("add form did not open: %d modals", len(m.modals))
	}
}

// TestTinyFullscreenModalKeepsBannerRow proves the fullscreen fallback at 40x12
// keeps the generic Options.Banner in one real terminal row and insets the
// modal into the remaining 11 rows, leaving Esc/Ctrl+C usable.
func TestTinyFullscreenModalKeepsBannerRow(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F15, 40, 12)
	m.opts.Banner = "TEST FIXTURE"
	m.banner = "TEST FIXTURE"
	openFixtureAddForm(t, m)

	top := m.modals[0]
	_, h, full := m.modalSize(top)
	if !full {
		t.Fatal("40x12 modal did not use the fullscreen fallback")
	}
	if h != m.height {
		t.Fatalf("fullscreen modal height = %d, want terminal height %d", h, m.height)
	}
	if got := h - 1; got != 11 {
		t.Fatalf("available modal rows = %d, want 11", got)
	}

	out := ansi.Strip(m.View().Content)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 12 {
		t.Fatalf("rendered %d rows, want 12:\n%s", len(lines), out)
	}
	if !strings.Contains(lines[0], "TEST FIXTURE") {
		t.Fatalf("fixture banner is not the visible first terminal row:\n%s", out)
	}
	for i, line := range lines {
		if got := ansi.StringWidth(line); got > 40 {
			t.Fatalf("row %d width = %d, want <= 40: %q", i, got, line)
		}
	}

	// Esc closes the form and restores the page.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(m.modals) != 0 {
		t.Fatal("Esc did not close the fullscreen form")
	}
	if m.quitting {
		t.Fatal("Esc quit the whole TUI instead of closing the modal")
	}

	// Ctrl+C is the global emergency quit even with a modal open.
	openFixtureAddForm(t, m)
	m.Update(ctrlC())
	if !m.quitting {
		t.Fatal("Ctrl+C did not quit with the fullscreen form open")
	}
}

// TestF15TinyRenderKeepsBannerMaskAndCancel drives the real F15 script through
// RenderOnce at the smallest supported size. The form must remain usable while
// the banner occupies one of the 12 rows.
func TestF15TinyRenderKeepsBannerMaskAndCancel(t *testing.T) {
	clock := testClock()
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F15), clock)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := RenderOnce(ctx, fake, Options{
		Theme:         theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit: true,
		InitialPage:   fixtures.ScreenPage(fixtures.ScreenAddForm),
		Clock:         clock,
		Banner:        "TEST FIXTURE",
		ReducedMotion: true,
		AutoInput:     autoInputForTest(fixtures.F15),
	}, 40, 12)
	if err != nil {
		t.Fatalf("RenderOnce: %v", err)
	}
	plain := ansi.Strip(out)
	lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
	if len(lines) != 12 {
		t.Fatalf("rendered %d rows, want 12:\n%s", len(lines), plain)
	}
	if !strings.Contains(lines[0], "TEST FIXTURE") {
		t.Fatalf("banner missing from the first row:\n%s", plain)
	}
	for i, line := range lines {
		if got := ansi.StringWidth(line); got > 40 {
			t.Fatalf("row %d width = %d, want <= 40: %q", i, got, line)
		}
	}
	for _, want := range []string{"Add subscription", "Source URL", "Cancel", "***"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("tiny form missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "not-a-url") {
		t.Fatalf("typed URL leaked unmasked:\n%s", plain)
	}
}
