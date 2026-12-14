package overview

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

func TestOverviewKeysWorkWhereShown(t *testing.T) {
	// FAILOVER advertises `t Test all`; the key must fire on Overview.
	m := newPage(t, fixtures.F01)
	snap := m.snap
	snap.Status.State = viewmodel.StateFailover
	m.SetSnapshot(snap)
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'T', Text: "T"})
	if next != m {
		t.Fatalf("t mutated the model: %T", next)
	}
	msg := cmdMsgOverview(t, cmd)
	if tn, ok := msg.(pages.TestNodes); !ok || !tn.All {
		t.Fatalf("T on failover overview = %#v, want TestNodes{All:true}", msg)
	}

	// CORE NOT FOUND advertises `I Install core`; the key must fire.
	m = newPage(t, fixtures.F07)
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'I', Text: "I"})
	if got := cmdMsgOverview(t, cmd); got == nil {
		t.Fatalf("I on core-missing overview produced no command")
	}
	if _, ok := cmdMsgOverview(t, cmd).(pages.OpenInstallCore); !ok {
		t.Fatalf("I on core-missing overview = %#v, want OpenInstallCore", cmdMsgOverview(t, cmd))
	}
	_ = next

	// Offline: I must explain, not open the installer (Settings parity).
	m = newPage(t, fixtures.F07)
	snap = m.snap
	snap.RPCOffline = true
	snap.Stale = true
	m.SetSnapshot(snap)
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'I', Text: "I"})
	if _, ok := cmdMsgOverview(t, cmd).(pages.Notify); !ok {
		t.Fatalf("I offline = %#v, want Notify", cmdMsgOverview(t, cmd))
	}
}

func cmdMsgOverview(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	return cmd()
}

func TestOverviewHintsMatchAdvertisedKeys(t *testing.T) {
	// Version-blocked: I advertised; connected healthy: not.
	m := newPage(t, fixtures.F07)
	if !containsAction(m.Hints(), keymap.ActionInstallCore) {
		t.Fatal("core-missing overview does not advertise I install")
	}
	m = newPage(t, fixtures.F01)
	if containsAction(m.Hints(), keymap.ActionInstallCore) {
		t.Fatal("healthy overview advertises I install")
	}
	// Failover: t advertised; connected: not.
	snap := m.snap
	snap.Status.State = viewmodel.StateFailover
	m.SetSnapshot(snap)
	if !containsAction(m.Hints(), keymap.ActionTestAll) {
		t.Fatal("failover overview does not advertise T test all")
	}
	m.SetSnapshot(newPage(t, fixtures.F01).snap)
	if containsAction(m.Hints(), keymap.ActionTestAll) {
		t.Fatal("connected overview advertises t test all")
	}
}

func containsAction(hints []keymap.Action, want keymap.Action) bool {
	for _, a := range hints {
		if a == want {
			return true
		}
	}
	return false
}

func TestRoutingTextSaysAutoSwitch(t *testing.T) {
	m := newPage(t, fixtures.F01)
	base := m.snap

	// Sticky applied: plain ON, no jargon, no apply-state noise.
	snap := base
	snap.Status.Routing.ConfiguredMode = viewmodel.RouteModeSticky
	snap.Status.Routing.EffectiveMode = viewmodel.RouteModeSticky
	snap.Status.Routing.State = viewmodel.RouteApplyStateApplied
	snap.Status.Routing.ActiveID = "n-fi-3-main"
	m.SetSnapshot(snap)
	if got := m.routingText(); got != "Auto-switch: ON" {
		t.Fatalf("sticky routingText = %q, want Auto-switch: ON", got)
	}

	// Single: OFF, names the pin.
	snap.Status.Routing.ConfiguredMode = viewmodel.RouteModeSingle
	snap.Status.Routing.EffectiveMode = viewmodel.RouteModeSingle
	snap.Status.Routing.PinnedID = "n-fi-3-main"
	m.SetSnapshot(snap)
	if got := m.routingText(); !strings.HasPrefix(got, "Auto-switch: OFF") || !strings.Contains(got, "pinned") {
		t.Fatalf("single routingText = %q, want Auto-switch: OFF · pinned …", got)
	}

	// Round-robin: ON, names the member count.
	snap.Status.Routing.ConfiguredMode = viewmodel.RouteModeRoundRobin
	snap.Status.Routing.EffectiveMode = viewmodel.RouteModeRoundRobin
	snap.Status.Routing.PinnedID = ""
	snap.Status.Routing.Members = []string{"a", "b", "c", "d"}
	m.SetSnapshot(snap)
	if got := m.routingText(); got != "Auto-switch: ON · spreading across 4 members" {
		t.Fatalf("round-robin routingText = %q, want spreading across 4 members", got)
	}

	// Pending apply states stay visible.
	snap.Status.Routing.State = viewmodel.RouteApplyStatePending
	m.SetSnapshot(snap)
	if got := m.routingText(); !strings.Contains(got, "PENDING") {
		t.Fatalf("pending routingText = %q, want PENDING suffix", got)
	}

	// Legacy daemon: honest, not "sticky".
	snap.Status.Routing.Present = false
	m.SetSnapshot(snap)
	if got := m.routingText(); !strings.Contains(got, "Auto-switch: unavailable") {
		t.Fatalf("legacy routingText = %q", got)
	}
}

func TestFailoverHeroIsPlain(t *testing.T) {
	m := newPage(t, fixtures.F01)
	snap := m.snap
	snap.Status.State = viewmodel.StateFailover
	m.SetSnapshot(snap)
	out := view(m, 120, 40)
	for _, want := range []string{"Your proxy stopped responding", "Auto-switch"} {
		if !strings.Contains(out, want) {
			t.Fatalf("failover hero missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "connectivity targets") || strings.Contains(out, "sticky") {
		t.Fatalf("failover hero still speaks jargon:\n%s", out)
	}

	snap = newPage(t, fixtures.F01).snap
	snap.Status.State = viewmodel.StateNoAvailable
	m.SetSnapshot(snap)
	out = view(m, 120, 40)
	if strings.Contains(out, "fail-closed") {
		t.Fatalf("no-usable hero still says fail-closed:\n%s", out)
	}
	if !strings.Contains(out, "traffic is NOT proxied") {
		t.Fatalf("no-usable hero must state the plain consequence:\n%s", out)
	}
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
	for _, want := range []string{"Overview", "CONNECTED", "Finland 3 · main", "24 ms", "SOCKS5/HTTP 127.0.0.1:1080", "18m 42s", "1.19.34", "VLESS/XHTTP"} {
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
