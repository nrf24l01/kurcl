// Command fixture runs the real Kurcl Bubble Tea UI against deterministic,
// sanitized fixture data. It is a test/screenshot-only binary: it is never
// imported by production code, never installed, and never reads the real XDG
// config, SQLite, socket, network or credentials.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Technik12345/kurcl/internal/tui"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

func main() { os.Exit(run()) }

func run() int {
	id := flag.String("fixture-id", env("KURCL_FIXTURE_ID", ""), "fixture id F01..F15 (required; no silent default)")
	screen := flag.String("screen", env("KURCL_FIXTURE_SCREEN", "overview"), "overview|nodes|subscriptions|add-form|logs|settings-diagnostics")
	themeName := flag.String("theme", env("KURCL_THEME", "dark"), "dark|light|ansi|none")
	clockStr := flag.String("clock", env("KURCL_FIXTURE_CLOCK", "2026-01-01T00:00:00Z"), "deterministic RFC3339 clock")
	seed := flag.Int("seed", 0, "must be 0 (no randomness)")
	banner := flag.String("banner", env("KURCL_FIXTURE_BANNER", "TEST FIXTURE"), "visible fixture banner")
	width := flag.Int("width", 0, "headless fallback width (real PTY wins)")
	height := flag.Int("height", 0, "headless fallback height (real PTY wins)")
	list := flag.Bool("list", false, "list scenarios and exit")
	timeout := flag.Duration("timeout", 0, "exit after this duration (headless capture helper)")
	renderOnce := flag.Bool("render-once", false, "render one deterministic frame to stdout and exit (no TTY required)")
	flag.Parse()

	if *list {
		for _, id := range fixtures.All() {
			sc := fixtures.MustLookup(id)
			fmt.Printf("%s\t%s\t%s\n", sc.ID, sc.Name, scriptString(sc.Input))
		}
		return 0
	}
	// Enforce the frozen activation contract: a non-empty KURCL_FIXTURE must be
	// "1"; the launcher never silently falls back to a default scenario.
	if v, ok := os.LookupEnv("KURCL_FIXTURE"); ok && v != "1" {
		fmt.Fprintln(os.Stderr, "fixture: KURCL_FIXTURE must be 1 when set")
		return 2
	}
	if v := os.Getenv("KURCL_FIXTURE_SEED"); v != "" && v != "0" {
		fmt.Fprintln(os.Stderr, "fixture: KURCL_FIXTURE_SEED must be 0; fixtures are deterministic")
		return 2
	}
	if *seed != 0 {
		fmt.Fprintln(os.Stderr, "fixture: seed must be 0; fixtures are deterministic")
		return 2
	}
	if strings.TrimSpace(*id) == "" {
		fmt.Fprintln(os.Stderr, "fixture: --fixture-id or KURCL_FIXTURE_ID is required")
		return 2
	}
	sc, ok := fixtures.Lookup(fixtures.ID(*id))
	if !ok {
		fmt.Fprintf(os.Stderr, "fixture: unknown id %q (valid: %s)\n", *id, joinIDs(fixtures.All()))
		return 2
	}
	at, err := time.Parse(time.RFC3339, *clockStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fixture: invalid clock: %v\n", err)
		return 2
	}
	mode, ansi, none := fixtures.ParseTheme(*themeName)
	opts := theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor}
	if mode == "light" {
		opts.Mode = theme.ModeLight
	}
	switch {
	case none:
		opts.Profile = theme.ProfileNone
	case ansi:
		opts.Profile = theme.ProfileANSI256
	}

	page := fixtures.ScreenPage(fixtures.Screen(*screen))
	if *screen == "" {
		page = sc.InitialPage
	}

	clock := fixtures.FixedClock{At: at.UTC()}
	client := fixtures.NewClient(sc, clock)

	if *renderOnce {
		w, h := *width, *height
		if w <= 0 {
			w = 120
		}
		if h <= 0 {
			h = 40
		}
		out, err := tui.RenderOnce(context.Background(), client, tui.Options{
			Theme:            opts,
			ThemeExplicit:    true,
			InitialPage:      page,
			Clock:            clock,
			Banner:           *banner,
			ReducedMotion:    true,
			DisableLiveTicks: true,
			AutoInput:        autoInput(sc.Input),
		}, w, h)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fixture: %v\n", err)
			return 1
		}
		fmt.Print(out)
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}
	// SIGUSR1 is a fixture-only control: it advances F10 (online -> offline ->
	// recovered) and F14 (18 -> 17 nodes). It is installed by this dedicated
	// screenshot launcher only; production kurctctl never handles it. The
	// handler receives the final context so it exits on cancellation without
	// racing a later timeout reassignment.
	usr1 := make(chan os.Signal, 1)
	signal.Notify(usr1, syscall.SIGUSR1)
	defer signal.Stop(usr1)
	go func(ctx context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case <-usr1:
				client.AdvanceScenario()
			}
		}
	}(ctx)

	err = tui.RunWithOptions(ctx, client, tui.Options{
		Theme:            opts,
		ThemeExplicit:    true,
		InitialPage:      page,
		Clock:            clock,
		Banner:           *banner,
		ReducedMotion:    true,
		DisableLiveTicks: false,
		InitialWidth:     *width,
		InitialHeight:    *height,
		AutoInput:        autoInput(sc.Input),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "fixture: %v\n", err)
		return 1
	}
	return 0
}

// scriptString renders a scenario input script in the stable
// "kind:value;kind:value" form used by FIXTURE-CONTRACT.md.
func scriptString(steps []fixtures.Step) string {
	parts := make([]string, 0, len(steps))
	for _, st := range steps {
		parts = append(parts, st.Kind+":"+st.Value)
	}
	return strings.Join(parts, ";")
}

// autoInput maps fixture steps to the root's scripted-input type.
func autoInput(steps []fixtures.Step) []tui.InputStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]tui.InputStep, 0, len(steps))
	for _, st := range steps {
		out = append(out, tui.InputStep{Kind: st.Kind, Value: st.Value})
	}
	return out
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func joinIDs(ids []fixtures.ID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
	}
	return strings.Join(parts, ",")
}
