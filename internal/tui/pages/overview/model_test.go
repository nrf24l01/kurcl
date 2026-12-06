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
	var snap viewmodel.Snapshot
	if err != nil {
		// F10 simulates a disconnect; render the offline projection.
		snap = viewmodel.Snapshot{RPCOffline: true, Stale: true, CapturedAt: clock.Now(), Details: map[string]viewmodel.NodeDetailView{}}
	} else {
		snap = viewmodel.Project(resp, clock.Now())
	}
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

// renderShell renders the page through the real shell geometry: it computes the
// layout for the terminal size, tells the page its mode, and renders into the
// actual Body rect. This mirrors production so tests cannot pass on a page rect
// the shell never supplies.
func renderShell(m *Model, w, h int) (string, layout.Rect) {
	l := layout.Compute(w, h)
	m.SetLayout(l)
	m.Resize(l.Body)
	return ansi.Strip(m.View(l.Body)), l.Body
}

func view(m *Model, w, h int) string {
	out, _ := renderShell(m, w, h)
	return out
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

func TestTrafficUnknownAvailabilityShowsReasonNotMeasuring(t *testing.T) {
	m := newPage(t, fixtures.F01)
	m.SetSnapshot(func() viewmodel.Snapshot {
		s := m.snap
		s.Traffic.Support = viewmodel.SupportSupported
		s.Traffic.Availability = viewmodel.AvailabilityUnknown
		s.Traffic.Reason = viewmodel.Reason{
			Code:    viewmodel.ReasonVersionDetectionFailed,
			Message: "mihomo.VersionCheck: unavailable: mihomo -v failed",
		}
		s.Traffic.RateValid = false
		s.Traffic.Samples = nil
		return s
	}())
	for _, size := range []struct{ w, h int }{{120, 40}, {80, 30}} {
		out := view(m, size.w, size.h)
		if !strings.Contains(out, "Traffic unavailable") {
			t.Fatalf("%dx%d: unknown traffic availability not explicit:\n%s", size.w, size.h, out)
		}
		if !strings.Contains(out, "mihomo.VersionCheck: unavailable") {
			t.Fatalf("%dx%d: traffic failure reason missing:\n%s", size.w, size.h, out)
		}
		if strings.Contains(out, "measuring") {
			t.Fatalf("%dx%d: unknown availability rendered as measuring:\n%s", size.w, size.h, out)
		}
		if strings.Contains(out, "not supported by this core") {
			t.Fatalf("%dx%d: unknown availability rendered as unsupported:\n%s", size.w, size.h, out)
		}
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
	// x now emits a root OpenModal (page no longer stores it locally).
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if cmd == nil {
		t.Fatal("x did not emit an action")
	}
	if _, ok := cmd().(pages.OpenModal); !ok {
		t.Fatalf("x emitted %T, want pages.OpenModal", cmd())
	}
}

func TestHeroKeepsEssentialFactsAt100x30(t *testing.T) {
	m := newPage(t, fixtures.F01)
	out := view(m, 100, 30)
	for _, want := range []string{"Overview", "CONNECTED", "Finland 3 · main", "24 ms", "SOCKS5 127.0.0.1:1080", "18m 42s", "1.19.34", "VLESS/XHTTP"} {
		if !strings.Contains(out, want) {
			t.Fatalf("100x30 hero missing %q:\n%s", want, out)
		}
	}
}

func TestPageHeaderActionsPresent(t *testing.T) {
	m := newPage(t, fixtures.F01)
	out := view(m, 120, 40)
	first := strings.Split(out, "\n")[0]
	if !strings.Contains(first, "Overview") || !strings.Contains(first, "Disconnect") {
		t.Fatalf("page header/actions missing: %q", first)
	}
}

func TestPoolShowsAllCategoriesWhenNarrowPane(t *testing.T) {
	m := newPage(t, fixtures.F01)
	out := view(m, 100, 30)
	for _, want := range []string{"18 imported", "16 eligible", "16 loaded", "16 tested", "healthy", "degraded", "failed", "incompat", "disabled"} {
		if !strings.Contains(out, want) {
			t.Fatalf("100x30 pool summary missing %q:\n%s", want, out)
		}
	}
}

func TestTrafficPanelIsNotCroppedAt100x30(t *testing.T) {
	m := newPage(t, fixtures.F01)
	out := view(m, 100, 30)
	lines := strings.Split(out, "\n")
	idx := -1
	for i, l := range lines {
		if strings.Contains(l, "Live traffic") {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("traffic panel missing:\n%s", out)
	}
	// The panel must have a closing border line after its content, inside the
	// body, not a footer/body crop.
	closed := false
	for _, l := range lines[idx+1:] {
		if strings.HasPrefix(l, "╰") || strings.HasPrefix(l, "+") {
			closed = true
			break
		}
		if strings.Contains(l, "Connected · automatic") {
			break
		}
	}
	if !closed {
		t.Fatalf("traffic panel bottom border cropped:\n%s", out)
	}
	// Session rates must be visible (compact form) rather than dropped.
	if !strings.Contains(out, "Session") {
		t.Fatalf("traffic session line missing:\n%s", out)
	}
}

func TestActivityIsBoundedNotStretched(t *testing.T) {
	m := newPage(t, fixtures.F01)
	m.SetSnapshot(func() viewmodel.Snapshot {
		s := m.snap
		s.Activity = fixtures.ActivityViews(fixtures.FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		return s
	}())
	out := view(m, 120, 40)
	lines := strings.Split(out, "\n")
	title := -1
	for i, l := range lines {
		if strings.Contains(l, "Recent activity") {
			title = i
			break
		}
	}
	if title < 1 {
		t.Fatalf("activity panel missing:\n%s", out)
	}
	top := title - 1
	bottom := -1
	for i := title + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "╰") || strings.HasPrefix(lines[i], "+") {
			bottom = i
			break
		}
	}
	if bottom < 0 {
		t.Fatalf("activity panel has no closing border:\n%s", out)
	}
	if h := bottom - top + 1; h > 10 {
		t.Fatalf("activity panel height %d exceeds the 10-line cap:\n%s", h, out)
	}
	for _, l := range lines[bottom+1:] {
		if strings.TrimSpace(l) != "" && !strings.Contains(l, "─") && !strings.Contains(l, "Connected") && !strings.Contains(l, "help") {
			t.Fatalf("unexpected content below activity card: %q", l)
		}
	}
}

func TestFallbackNotNeededIsMutedNotDanger(t *testing.T) {
	if got := checkStatus(viewmodel.CheckOutcomeNotNeeded); got != theme.StatusMuted {
		t.Fatalf("NOT_NEEDED status = %v, want muted", got)
	}
	if got := checkStatus(viewmodel.CheckOutcomeFail); got != theme.StatusDanger {
		t.Fatalf("FAIL status = %v, want danger", got)
	}
}
