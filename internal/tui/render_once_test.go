package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// TestRunCmdBoundedBlockingFailsExplicitly proves a command that never returns
// (for example a stream Recv that ignores its context) is bounded and reported
// as an error, not awaited forever.
func TestRunCmdBoundedBlockingFailsExplicitly(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	cmd := func() tea.Msg { <-block; return nil }
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, err := runCmdBounded(ctx, cmd, 100*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("blocking command returned no error")
	}
	if !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("blocking command was not bounded: %v", elapsed)
	}
}

// TestRenderOnceBounded verifies the headless renderer completes within a
// bounded wall time for representative fixtures and produces a real frame.
func TestRenderOnceBounded(t *testing.T) {
	clock := testClock()
	cases := []struct {
		name   string
		id     fixtures.ID
		screen keymap.Page
		theme  theme.Options
		want   string
	}{
		{"F01-overview-nocolor", fixtures.F01, keymap.PageOverview, theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileNone}, "CONNECTED"},
		{"F10-overview", fixtures.F10, keymap.PageOverview, theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor}, "DAEMON UNREACHABLE"},
		{"F15-add-form", fixtures.F15, keymap.PageSubscriptions, theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor}, "Add subscription"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := fixtures.NewClient(fixtures.MustLookup(tc.id), clock)
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			start := time.Now()
			out, err := RenderOnce(ctx, fake, Options{
				Theme: tc.theme, ThemeExplicit: true, InitialPage: tc.screen,
				Clock: clock, Banner: "TEST FIXTURE", ReducedMotion: true,
				AutoInput: autoInputForTest(tc.id),
			}, 120, 40)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("RenderOnce error: %v", err)
			}
			if elapsed > 8*time.Second {
				t.Fatalf("RenderOnce exceeded its deadline: %v", elapsed)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("frame missing %q:\n%s", tc.want, out)
			}
			if tc.theme.Profile == theme.ProfileNone && strings.Contains(out, "\x1b[") {
				t.Fatalf("no-color frame emitted ANSI")
			}
		})
	}
}

// autoInputForTest mirrors the fixture launcher's script mapping for scenarios
// that need it.
func autoInputForTest(id fixtures.ID) []InputStep {
	sc := fixtures.MustLookup(id)
	if len(sc.Input) == 0 {
		return nil
	}
	out := make([]InputStep, 0, len(sc.Input))
	for _, st := range sc.Input {
		out = append(out, InputStep{Kind: st.Kind, Value: st.Value})
	}
	return out
}
