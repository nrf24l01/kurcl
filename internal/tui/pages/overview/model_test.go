package overview

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"github.com/charmbracelet/x/ansi"
)

func newPage(t *testing.T, id fixtures.ID) *Model {
	t.Helper()
	clock := fixtures.FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	fake := fixtures.NewClient(fixtures.MustLookup(id), clock)
	resp, err := fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	snap := viewmodel.Project(resp, clock.Now())
	active := snap.ActiveNodeID()
	if active != "" {
		if d, err := fake.GetNode(context.Background(), active); err == nil {
			snap.Details[active] = viewmodel.ProjectNodeDetail(d.GetNode(), active, clock.Now())
			snap.Checks = viewmodel.ChecksFor(snap.Details[active])
		}
	}
	if len(snap.Traffic.Samples) == 0 {
		snap.Traffic.Samples = fixtures.TrafficViews(clock, 40)
		snap.Traffic.SessionUp = 1_200_000
		snap.Traffic.SessionDown = 8_400_000
		snap.Traffic.UpRate = 4200
		snap.Traffic.DownRate = 260000
	}
	if len(snap.Activity) == 0 {
		snap.Activity = fixtures.ActivityViews(clock)
	}
	deps := pages.Deps{Client: fake, Clock: clock, Theme: theme.DarkTheme(), Keys: keymap.Default()}
	m := New(deps).(*Model)
	m.SetSnapshot(snap)
	m.Resize(layout.Rect{W: 120, H: 35})
	return m
}

func view(m *Model, w, h int) string {
	m.Resize(layout.Rect{W: w, H: h})
	return ansi.Strip(m.View(layout.Rect{W: w, H: h}))
}

func TestConnectedHero(t *testing.T) {
	m := newPage(t, fixtures.F01)
	out := view(m, 120, 35)
	for _, want := range []string{"CONNECTED", "SOCKS5", "Proxy pool", "VPN connect", "Fallback", "Live traffic"} {
		if !strings.Contains(out, want) {
			t.Fatalf("overview missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "NOT NEEDED") {
		t.Fatalf("fallback not rendered as NOT NEEDED:\n%s", out)
	}
}

func TestNoUsableNodesShowsTypedBreakdown(t *testing.T) {
	m := newPage(t, fixtures.F05)
	out := view(m, 120, 35)
	for _, want := range []string{"CORE VERSION BLOCKED", "1.19.3", "1.19.34", "4 imported", "0 eligible"} {
		if !strings.Contains(out, want) {
			t.Fatalf("F05 missing %q:\n%s", want, out)
		}
	}
}

func TestManualDisconnectNotAutoConnect(t *testing.T) {
	m := newPage(t, fixtures.F12)
	out := view(m, 120, 35)
	if !strings.Contains(out, "DISCONNECTED (manual)") {
		t.Fatalf("manual disconnect hero missing:\n%s", out)
	}
	if strings.Contains(out, "auto-connect") && strings.Contains(out, "Connecting") {
		t.Fatalf("manual disconnect implies auto connect:\n%s", out)
	}
}

func TestTrafficUnsupportedIsExplicit(t *testing.T) {
	m := newPage(t, fixtures.F13)
	out := view(m, 120, 35)
	if !strings.Contains(out, "not supported by this core") {
		t.Fatalf("unsupported traffic not explicit:\n%s", out)
	}
}

func TestCoreStoppedTrafficUnavailableNotUnsupported(t *testing.T) {
	m := newPage(t, fixtures.F06)
	out := view(m, 120, 35)
	if strings.Contains(out, "not supported by this core") {
		t.Fatalf("stopped core mislabelled unsupported:\n%s", out)
	}
}

func TestFirstRunOffersAdd(t *testing.T) {
	m := newPage(t, fixtures.F08)
	out := view(m, 120, 35)
	if !strings.Contains(out, "FIRST RUN") || !strings.Contains(out, "Add subscription") {
		t.Fatalf("first run affordance missing:\n%s", out)
	}
}

func TestOverviewBoundsAllSizes(t *testing.T) {
	for _, size := range []struct{ w, h int }{{60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}, {40, 12}} {
		m := newPage(t, fixtures.F01)
		out := m.View(layout.Rect{W: size.w, H: size.h})
		lines := strings.Split(out, "\n")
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

func TestConnectActionAndDisconnectConfirmDefaultsCancel(t *testing.T) {
	m := newPage(t, fixtures.F01)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if cmd == nil {
		t.Fatal("c did not emit connect")
	}
	if _, ok := cmd().(pages.Connect); !ok {
		t.Fatalf("c emitted %T", cmd())
	}
	_, _ = m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.confirm == nil {
		t.Fatal("x did not open confirmation")
	}
	// Enter with default Cancel must not disconnect.
	if _, c := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); c != nil {
		if _, ok := c().(pages.Disconnect); ok {
			t.Fatal("Enter confirmed a destructive action with Cancel default")
		}
	}
}
