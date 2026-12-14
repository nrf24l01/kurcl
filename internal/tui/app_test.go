package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/fixtures"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

func testClock() fixtures.FixedClock {
	return fixtures.FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

// newModelForTest builds a deterministic root model with a loaded snapshot.
func newModelForTest(t testing.TB, id fixtures.ID, w, h int) (*Model, *fixtures.Client) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	clock := testClock()
	sc := fixtures.MustLookup(id)
	fake := fixtures.NewClient(sc, clock)
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      sc.InitialPage,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	resp, err := fake.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	if id := m.snap.ActiveNodeID(); id != "" {
		if d, err := fake.GetNode(ctx, id); err == nil {
			detail := viewmodel.ProjectNodeDetail(d.GetNode(), id, clock.Now())
			m.details[id] = detail
			m.snap.Details = m.details
			m.snap.Checks = viewmodel.ChecksFor(detail)
			m.pushPages()
		}
	}
	if len(m.snap.Traffic.Samples) == 0 {
		m.snap.Traffic.Samples = fixtures.TrafficViews(clock, 40)
		m.snap.Traffic.UpRate = 4200
		m.snap.Traffic.DownRate = 260000
		m.snap.Traffic.SessionUp = 1_200_000
		m.snap.Traffic.SessionDown = 8_400_000
	}
	if len(m.snap.Activity) == 0 {
		m.snap.Activity = fixtures.ActivityFor(sc.ID, clock)
	}
	m.pushPages()
	return m, fake
}

func keyRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func keyCode(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

func ctrlC() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
}

func renderLines(m *Model) []string {
	return strings.Split(m.View().Content, "\n")
}

func TestGeometryAllSizes(t *testing.T) {
	sizes := []struct{ w, h int }{
		{60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}, {40, 12},
	}
	for _, size := range sizes {
		for _, id := range []fixtures.ID{fixtures.F01, fixtures.F05, fixtures.F06, fixtures.F12} {
			t.Run(string(id)+"x", func(t *testing.T) {
				m, _ := newModelForTest(t, id, size.w, size.h)
				lines := renderLines(m)
				if len(lines) != size.h {
					t.Fatalf("%dx%d: rendered %d lines, want %d", size.w, size.h, len(lines), size.h)
				}
				for i, line := range lines {
					if got := components.CellWidth(line); got > size.w {
						t.Fatalf("%dx%d line %d width %d > %d: %q", size.w, size.h, i, got, size.w, line)
					}
				}
				last := ansi.Strip(lines[len(lines)-1])
				if strings.TrimSpace(last) == "" {
					t.Fatalf("%dx%d: footer line is blank", size.w, size.h)
				}
				if size.h >= 24 {
					if !strings.Contains(strings.ToLower(last), "help") &&
						!strings.Contains(strings.ToLower(last), "quit") {
						t.Fatalf("%dx%d: footer lacks key help: %q", size.w, size.h, last)
					}
				}
			})
		}
	}
}

func TestDigitsSwitchPagesAndQQuits(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	if m.page != keymap.PageOverview {
		t.Fatalf("initial page = %v, want overview", m.page)
	}
	for _, tc := range []struct {
		key  rune
		want keymap.Page
	}{
		{'2', keymap.PageNodes},
		{'3', keymap.PageSubscriptions},
		{'4', keymap.PageLogs},
		{'5', keymap.PageSettings},
		{'1', keymap.PageOverview},
	} {
		_, _ = m.Update(keyRune(tc.key))
		if m.page != tc.want {
			t.Fatalf("key %q -> page %v, want %v", tc.key, m.page, tc.want)
		}
	}
	_, cmd := m.Update(keyRune('q'))
	if cmd == nil {
		t.Fatal("q must quit")
	}
	if msg := cmd(); msg != tea.Quit() {
		t.Fatalf("q cmd = %T, want tea.Quit", msg)
	}
	for _, call := range fake.Calls() {
		if call == "Disconnect" {
			t.Fatal("quitting must never send Disconnect")
		}
	}
}

func TestCtrlCAlwaysQuits(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 80, 24)
	_, cmd := m.Update(ctrlC())
	if cmd == nil || cmd() != tea.Quit() {
		t.Fatal("ctrl+c must quit")
	}
}

func TestTypingDoesNotFireGlobalKeys(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	_, _ = m.Update(keyRune('2'))
	if m.page != keymap.PageNodes {
		t.Fatalf("expected nodes page")
	}
	// Enter search mode; printable keys must be consumed by the text input.
	_, _ = m.Update(keyRune('/'))
	if got := m.activePage().Focus(); got != keymap.FocusText {
		t.Fatalf("focus = %v, want text", got)
	}
	for _, r := range []rune{'q', 'c', 'R', '1'} {
		_, cmd := m.Update(keyRune(r))
		if cmd != nil {
			if msg := cmd(); msg == tea.Quit() {
				t.Fatalf("typing %q quit the TUI", r)
			}
		}
	}
	if m.page != keymap.PageNodes {
		t.Fatalf("typing digits switched page to %v", m.page)
	}
	for _, call := range fake.Calls() {
		if call == "Connect" || call == "Reconnect" {
			t.Fatalf("typing fired %s", call)
		}
	}
}

func TestModalConsumesNavigationAndRestoresFocus(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, _ = m.Update(keyRune('?'))
	if len(m.modals) != 1 {
		t.Fatalf("help modal not open")
	}
	_, _ = m.Update(keyRune('2'))
	if m.page != keymap.PageOverview {
		t.Fatalf("digit navigated while modal open: %v", m.page)
	}
	_, _ = m.Update(keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatalf("esc did not close help")
	}
	if got := m.activePage().Focus(); got == keymap.FocusModal {
		t.Fatalf("focus not restored after modal")
	}
}

func TestRPCErrorShowsUnreachableAndNoConnectedClaim(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := testClock()
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      keymap.PageOverview,
		Clock:            clock,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, err: context.DeadlineExceeded})

	if !m.snap.RPCOffline {
		t.Fatal("snapshot error must mark RPC offline")
	}
	view := m.View().Content
	if !strings.Contains(view, "DAEMON UNREACHABLE") {
		t.Fatalf("expected DAEMON UNREACHABLE, got:\n%s", view)
	}
	if strings.Contains(view, "● CONNECTED") || strings.Contains(view, "* CONNECTED") {
		t.Fatalf("offline view must not claim CONNECTED:\n%s", view)
	}
}

func TestThemeVariantsRenderAndNoColorHasNoANSI(t *testing.T) {
	for _, th := range theme.AllVariants() {
		t.Run(th.Mode.String()+"/"+th.Profile.String(), func(t *testing.T) {
			m, _ := newModelForTest(t, fixtures.F01, 100, 30)
			m.opts.ThemeExplicit = true
			m.opts.Theme = theme.Options{Mode: th.Mode, Profile: th.Profile}
			m.theme = th
			for _, p := range m.pages {
				p.SetTheme(th)
			}
			out := m.View().Content
			if th.IsNoColor() && strings.Contains(out, "\x1b[") {
				t.Fatalf("no-color theme emitted ANSI escape")
			}
			if !strings.Contains(out, "Overview") && !strings.Contains(out, "KURCL") {
				t.Fatalf("view lost shell content")
			}
		})
	}
}

func TestResizeBoundaries(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 30)
	for _, size := range []struct{ w, h int }{{119, 30}, {120, 30}, {95, 30}, {96, 30}, {60, 17}, {60, 18}} {
		m.Update(tea.WindowSizeMsg{Width: size.w, Height: size.h})
		lines := renderLines(m)
		if len(lines) != size.h {
			t.Fatalf("%dx%d: %d lines", size.w, size.h, len(lines))
		}
		for _, line := range lines {
			if components.CellWidth(line) > size.w {
				t.Fatalf("%dx%d: overflow", size.w, size.h)
			}
		}
	}
}

func TestBreakpointTransitions(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 119, 30)
	if m.lay.Mode != layout.ModeStandard || !m.lay.HasDetail {
		t.Fatalf("119: mode=%v detail=%v", m.lay.Mode, m.lay.HasDetail)
	}
	main119 := m.lay.Main.W
	detail119 := m.lay.Detail.W
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if m.lay.Mode != layout.ModeWide || !m.lay.HasDetail {
		t.Fatalf("120: mode=%v detail=%v", m.lay.Mode, m.lay.HasDetail)
	}
	if m.lay.Main.W == main119 || m.lay.Detail.W == detail119 {
		t.Fatalf("120 did not reallocate columns: main %d->%d detail %d->%d", main119, m.lay.Main.W, detail119, m.lay.Detail.W)
	}
	m.Update(tea.WindowSizeMsg{Width: 95, Height: 30})
	if m.lay.Mode != layout.ModeCompact || m.lay.HasDetail {
		t.Fatalf("95: mode=%v detail=%v", m.lay.Mode, m.lay.HasDetail)
	}
	m.Update(tea.WindowSizeMsg{Width: 96, Height: 30})
	if m.lay.Mode != layout.ModeStandard || !m.lay.HasDetail {
		t.Fatalf("96: mode=%v detail=%v", m.lay.Mode, m.lay.HasDetail)
	}
}

func TestModalQClosesNotQuits(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, _ = m.Update(keyRune('?'))
	if len(m.modals) != 1 {
		t.Fatal("help not open")
	}
	_, cmd := m.Update(keyRune('q'))
	if cmd != nil {
		if msg := cmd(); msg == tea.Quit() {
			t.Fatal("q in a modal quit the TUI")
		}
	}
	if len(m.modals) != 0 {
		t.Fatal("q did not close the modal")
	}
}

func TestHelpIsGeneratedFromBindings(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, _ = m.Update(keyRune('?'))
	hm, ok := m.modals[0].(*helpModal)
	if !ok || len(hm.lines) == 0 {
		t.Fatal("help modal has no generated content")
	}
	if !strings.Contains(strings.Join(hm.lines, " "), "quit") {
		t.Fatalf("help missing quit binding: %v", hm.lines)
	}
}

func TestHelpModalAdvertisesEscClose(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, _ = m.Update(keyRune('?'))
	hm, ok := m.modals[0].(*helpModal)
	if !ok {
		t.Fatal("help modal did not open")
	}
	out := hm.View(72, 20)
	if !strings.Contains(out, "esc close") {
		t.Fatalf("help footer must advertise esc close:\n%s", out)
	}
	if strings.Contains(out, "? close") {
		t.Fatalf("help footer must not advertise a ?-closes key it renders first:\n%s", out)
	}
	// Behavior guard: ? still closes the overlay it opened.
	next, _ := hm.Update(tea.KeyPressMsg{Code: '?'})
	if !next.Closed() {
		t.Fatal("? no longer closes the help modal")
	}
}

func TestFooterRightCarriesNoDuplicateStateOrVersion(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	out := renderLines(m)
	for _, line := range out {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "· v0.1.0-fixture") || strings.Contains(plain, "CONNECTED · v") {
			t.Fatalf("footer right still duplicates state/version: %q", plain)
		}
	}
}

func TestAllPagesRenderWithinBounds(t *testing.T) {
	for _, size := range []struct{ w, h int }{{60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}, {40, 12}} {
		for page := keymap.PageOverview; page <= keymap.PageSettings; page++ {
			m, _ := newModelForTest(t, fixtures.F01, size.w, size.h)
			m.setPage(page)
			lines := renderLines(m)
			if len(lines) != size.h {
				t.Fatalf("%dx%d page %v: %d lines", size.w, size.h, page, len(lines))
			}
			for _, line := range lines {
				if components.CellWidth(line) > size.w {
					t.Fatalf("%dx%d page %v: line overflows", size.w, size.h, page)
				}
			}
		}
	}
}

func TestCrossPageOpeners(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	// Overview a -> subscriptions add modal.
	m.setPage(keymap.PageOverview)
	_, cmd := m.Update(pages.OpenAddSubscription{})
	if len(m.modals) != 1 {
		t.Fatalf("add-subscription modal not opened: %T", cmd)
	}
	if cmd == nil {
		t.Fatal("root discarded the form Init command")
	}
	if msg := cmd(); msg == nil {
		t.Fatal("form Init command produced no message")
	}
	if m.page != keymap.PageSubscriptions {
		t.Fatalf("did not switch to subscriptions: %v", m.page)
	}
	m.Update(keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatal("esc did not close the add form")
	}
	// OpenSettingsCategory selects a category on the settings page.
	m.Update(pages.OpenSettingsCategory{Name: "core"})
	if m.page != keymap.PageSettings {
		t.Fatalf("did not switch to settings: %v", m.page)
	}
}

// pump feeds a key through the root and then executes returned commands,
// delivering each resulting message back into Update. It mirrors Bubble Tea's
// event loop for deterministic tests (bounded depth, no timers).
func pump(t *testing.T, m *Model, msg tea.Msg) {
	t.Helper()
	next, cmd := m.Update(msg)
	_ = next
	var queue []tea.Cmd
	if cmd != nil {
		queue = append(queue, cmd)
	}
	for depth := 0; len(queue) > 0 && depth < 64; depth++ {
		cmd := queue[0]
		queue = queue[1:]
		out := cmd()
		if out == nil {
			continue
		}
		switch out.(type) {
		case tea.QuitMsg, tea.BatchMsg:
			// tea.BatchMsg is handled by the program; tests batch manually.
			if batch, ok := out.(tea.BatchMsg); ok {
				for _, c := range batch {
					if c != nil {
						queue = append(queue, c)
					}
				}
			}
			continue
		}
		_, c2 := m.Update(out)
		if c2 != nil {
			queue = append(queue, c2)
		}
	}
}

func TestOfflineRefusesLiveActions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := testClock()
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:         theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit: true, Clock: clock, DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, err: context.DeadlineExceeded})
	before := len(fake.Calls())
	_, cmd := m.Update(pages.Connect{})
	if cmd == nil {
		t.Fatal("offline connect produced no explanation")
	}
	if got := len(fake.Calls()); got != before {
		t.Fatalf("offline action reached the client: %d -> %d calls", before, got)
	}
}

func TestOverviewFooterIsContextual(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	lines := renderLines(m)
	footer := ansi.Strip(lines[len(lines)-1])
	for _, unwanted := range []string{"r refresh", "T test"} {
		if strings.Contains(footer, unwanted) {
			t.Fatalf("overview footer advertises %q: %q", unwanted, footer)
		}
	}
	if !strings.Contains(footer, "disconnect") || !strings.Contains(footer, "help") || !strings.Contains(footer, "quit") {
		t.Fatalf("footer missing overview/global actions: %q", footer)
	}
}
