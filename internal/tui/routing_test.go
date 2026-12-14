package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/fixtures"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

// routingLegacyClient hides the optional RoutingAPI while still satisfying the frozen
// pages.Client contract.
type routingLegacyClient struct{ pages.Client }

func newRoutingModel(t *testing.T, id fixtures.ID, c Client, w, h int) *Model {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	clock := testClock()
	sc := fixtures.MustLookup(id)
	m := NewWithOptions(ctx, cancel, c, Options{
		Theme:            theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit:    true,
		InitialPage:      sc.InitialPage,
		Clock:            clock,
		ReducedMotion:    true,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	resp, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	if id := m.snap.ActiveNodeID(); id != "" {
		if d, err := c.GetNode(ctx, id); err == nil {
			detail := viewmodel.ProjectNodeDetail(d.GetNode(), id, clock.Now())
			m.details[id] = detail
			m.snap.Details = m.details
			m.snap.Checks = viewmodel.ChecksFor(detail)
		}
	}
	m.pushPages()
	return m
}

func applyTestTheme(m *Model, th theme.Theme) {
	m.opts.Theme = theme.Options{Mode: th.Mode, Profile: th.Profile}
	m.opts.ThemeExplicit = true
	m.theme = th
	for _, p := range m.pages {
		p.SetTheme(th)
	}
	for _, modal := range m.modals {
		if ta, ok := modal.(pages.ThemeAware); ok {
			ta.SetTheme(th)
		}
	}
}

func TestRouteModeKeymapAndHints(t *testing.T) {
	km := keymap.Default()
	key := keyRune('m')
	if !km.Matches(key, keymap.ActionRouteMode) {
		t.Fatal("m does not match ActionRouteMode")
	}
	for _, page := range []keymap.Page{keymap.PageOverview, keymap.PageSettings} {
		action, ok := km.MatchPage(key, page)
		if !ok || action != keymap.ActionRouteMode {
			t.Fatalf("m on %v = %v/%v, want route.mode", page, action, ok)
		}
		hints := km.HintsFor(keymap.Context{Page: page, Focus: keymap.FocusPrimary}, nil)
		found := false
		for _, h := range hints {
			if strings.Contains(h.Help().Key, "m") && strings.Contains(h.Help().Desc, "routing") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%v hints do not advertise m routing mode: %+v", page, hints)
		}
	}
	// Nodes must keep D for diagnostics and not gain the routing action.
	if action, ok := km.MatchPage(keyRune('m'), keymap.PageNodes); ok {
		t.Fatalf("m unexpectedly matched on Nodes: %v", action)
	}
}

func TestRouteModeDialogOpensFromOverviewAndSettings(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageOverview)
	pump(t, m, keyRune('m'))
	if len(m.modals) != 1 {
		t.Fatalf("m did not push a modal: %d", len(m.modals))
	}
	if _, ok := m.modals[0].(*routingModal); !ok {
		t.Fatalf("m pushed %T, want routingModal", m.modals[0])
	}
	out := ansi.Strip(m.View().Content)
	for _, want := range []string{"Routing mode", "Auto-switch (recommended)", "Pin this node", "Spread traffic", "Auto-switch: ON", "Configured: auto-switch", "Effective: auto-switch", "APPLIED", "Generation: 1", "never reloads or restarts"} {
		if !strings.Contains(out, want) {
			t.Fatalf("routing dialog missing %q:\n%s", want, out)
		}
	}
	pump(t, m, keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatal("Esc did not close the routing dialog")
	}
	for _, call := range fake.Calls() {
		if call == "SetRoutingPolicy" {
			t.Fatal("opening the dialog performed an apply RPC")
		}
	}

	m.setPage(keymap.PageSettings)
	m.Update(pages.OpenSettingsCategory{Name: "Selection"})
	out = ansi.Strip(m.View().Content)
	if !strings.Contains(out, "Live routing policy") || strings.Contains(out, "Sticky built-in") {
		t.Fatalf("Settings Selection still hardcodes/omits live routing:\n%s", out)
	}
	pump(t, m, keyRune('m'))
	if len(m.modals) != 1 {
		t.Fatalf("m on Settings Selection did not open the routing dialog")
	}
}

func TestRouteModeDraftSurvivesLiveTick(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // single
	// A live clock tick pushes the snapshot into the open modal. It must not
	// reset the user's explicit draft back to the configured mode.
	m.Update(clockTickMsg{})
	pump(t, m, keyCode(tea.KeyEnter))
	calls := fake.RoutingCalls()
	if len(calls) != 1 || calls[0].GetMode() != kurclv1.RouteMode_ROUTE_MODE_SINGLE {
		t.Fatalf("draft was reset by a tick: %+v", calls)
	}
}

func TestRouteModeSingleApplySendsTypedRequestAndCAS(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // sticky -> single
	pump(t, m, keyCode(tea.KeyEnter))
	if len(m.modals) != 1 {
		t.Fatalf("apply closed the dialog unexpectedly")
	}
	calls := fake.RoutingCalls()
	if len(calls) != 1 {
		t.Fatalf("routing calls = %d, want 1", len(calls))
	}
	req := calls[0]
	if req.GetMode() != kurclv1.RouteMode_ROUTE_MODE_SINGLE {
		t.Fatalf("mode = %v, want SINGLE", req.GetMode())
	}
	if req.GetPinnedNodeId() != "n-fi-3-main" {
		t.Fatalf("pinned = %q, want current active", req.GetPinnedNodeId())
	}
	if req.ExpectedGeneration == nil || *req.ExpectedGeneration != 1 {
		t.Fatalf("expected generation = %v, want 1", req.ExpectedGeneration)
	}
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "APPLIED") || !strings.Contains(out, "effective route verified live") {
		t.Fatalf("apply result not visible:\n%s", out)
	}
	for _, call := range fake.Calls() {
		switch call {
		case "RestartCore", "ReloadConfig", "Connect", "Reconnect":
			t.Fatalf("mode apply performed forbidden lifecycle call %q", call)
		}
	}
	pump(t, m, keyCode(tea.KeyEsc))
	overview := ansi.Strip(m.View().Content)
	if !strings.Contains(overview, "Auto-switch: OFF") || !strings.Contains(overview, "pinned") {
		t.Fatalf("Overview does not show single routing/pin:\n%s", overview)
	}
}

func TestRouteModeRoundRobinApplyNoFakeActiveNode(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown))
	pump(t, m, keyCode(tea.KeyDown)) // round-robin
	pump(t, m, keyCode(tea.KeyEnter))
	calls := fake.RoutingCalls()
	if len(calls) != 1 || calls[0].GetMode() != kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN {
		t.Fatalf("routing calls = %+v", calls)
	}
	if calls[0].GetPinnedNodeId() != "" {
		t.Fatalf("round-robin sent a pinned node %q", calls[0].GetPinnedNodeId())
	}
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "Members:") {
		t.Fatalf("balanced member count missing:\n%s", out)
	}
	pump(t, m, keyCode(tea.KeyEsc))
	if m.snap.ActiveNodeID() != "" {
		t.Fatalf("balanced snapshot has active node %q", m.snap.ActiveNodeID())
	}
	overview := ansi.Strip(m.View().Content)
	if !strings.Contains(overview, "ROUND-ROBIN") || !strings.Contains(overview, "Member checks") {
		t.Fatalf("Overview did not present balanced member checks:\n%s", overview)
	}
	if strings.Contains(overview, "Active node checks") {
		t.Fatalf("Overview fabricated an active-node check panel in balance:\n%s", overview)
	}
	if !strings.Contains(overview, "Per-member checks are on the Nodes page") {
		t.Fatalf("Overview does not explain per-member checks:\n%s", overview)
	}

	m.setPage(keymap.PageNodes)
	nodes := ansi.Strip(m.View().Content)
	if !strings.Contains(nodes, "M member") || !strings.Contains(nodes, "P pin") {
		t.Fatalf("Nodes does not show balanced member badges/legend:\n%s", nodes)
	}
	if strings.Contains(nodes, "● ACTIVE") {
		t.Fatalf("Nodes fabricated an active node in balance:\n%s", nodes)
	}
}

func TestRouteModeStaleCASStaysUnappliedUntilExplicitRetry(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // single, expected generation 1
	// Simulate a newer external policy after the dialog captured generation 1.
	expected := uint64(1)
	if _, err := fake.SetRoutingPolicy(context.Background(), &kurclv1.SetRoutingPolicyRequest{
		Mode: kurclv1.RouteMode_ROUTE_MODE_STICKY, ExpectedGeneration: &expected,
	}); err != nil {
		t.Fatal(err)
	}
	pump(t, m, keyCode(tea.KeyEnter))
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "STALE") || !strings.Contains(out, "nothing was applied") {
		t.Fatalf("stale conflict not visible:\n%s", out)
	}
	if strings.Contains(out, "APPLIED — effective route verified") {
		t.Fatalf("stale conflict was presented as applied:\n%s", out)
	}
	calls := fake.RoutingCalls()
	if len(calls) != 2 {
		t.Fatalf("routing calls = %d, want external + stale attempt", len(calls))
	}
	if calls[1].ExpectedGeneration == nil || *calls[1].ExpectedGeneration != 1 {
		t.Fatalf("stale attempt expected = %v, want 1", calls[1].ExpectedGeneration)
	}
	// Explicit retry re-captures the newer generation and applies.
	pump(t, m, keyRune('r'))
	calls = fake.RoutingCalls()
	if len(calls) != 3 {
		t.Fatalf("retry calls = %d, want 3", len(calls))
	}
	if calls[2].ExpectedGeneration == nil || *calls[2].ExpectedGeneration != 2 {
		t.Fatalf("retry expected = %v, want 2", calls[2].ExpectedGeneration)
	}
	out = ansi.Strip(m.View().Content)
	if !strings.Contains(out, "APPLIED") {
		t.Fatalf("explicit retry did not apply:\n%s", out)
	}
}

func TestRouteModeDisconnectedSaveIsInactive(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F12, 120, 40)
	pump(t, m, keyRune('m'))
	pump(t, m, keyRune('2')) // single
	pump(t, m, keyCode(tea.KeyTab))
	pump(t, m, keyCode(tea.KeyDown)) // first eligible pin
	pump(t, m, keyCode(tea.KeyEnter))
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "INACTIVE") {
		t.Fatalf("disconnected save is not INACTIVE:\n%s", out)
	}
	if strings.Contains(out, "APPLIED — effective route verified") {
		t.Fatalf("disconnected save was presented as applied:\n%s", out)
	}
	for _, call := range fake.Calls() {
		switch call {
		case "Connect", "Reconnect", "RestartCore", "ReloadConfig":
			t.Fatalf("disconnected save performed %q", call)
		}
	}
	pump(t, m, keyCode(tea.KeyEsc))
	overview := ansi.Strip(m.View().Content)
	if !strings.Contains(overview, "DISCONNECTED (manual)") || !strings.Contains(overview, "INACTIVE") {
		t.Fatalf("Overview lost disconnected/inactive state:\n%s", overview)
	}
}

func TestRouteModeUnsupportedLegacyClientRefusesVisibly(t *testing.T) {
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), testClock())
	m := newRoutingModel(t, fixtures.F01, routingLegacyClient{Client: fake}, 120, 40)
	pump(t, m, keyRune('m'))
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "Backend: unavailable") || !strings.Contains(out, "not supported by this client/daemon") {
		t.Fatalf("legacy client did not show explicit unavailability:\n%s", out)
	}
	pump(t, m, keyCode(tea.KeyEnter))
	out = ansi.Strip(m.View().Content)
	if !strings.Contains(out, "UNAVAILABLE") {
		t.Fatalf("legacy refusal not visible after apply attempt:\n%s", out)
	}
	for _, call := range fake.Calls() {
		if call == "SetRoutingPolicy" {
			t.Fatal("legacy client was called despite missing RoutingAPI")
		}
	}
}

// blockingRoutingClient lets a test observe the PENDING state before the
// typed apply completes.
type blockingRoutingClient struct {
	*fixtures.Client
	started chan struct{}
	release chan struct{}
}

func (b *blockingRoutingClient) SetRoutingPolicy(ctx context.Context, req *kurclv1.SetRoutingPolicyRequest) (*kurclv1.SetRoutingPolicyResponse, error) {
	close(b.started)
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.Client.SetRoutingPolicy(ctx, req)
}

func TestRouteModePendingNavigationAndLateResultAfterClose(t *testing.T) {
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), testClock())
	blocking := &blockingRoutingClient{Client: fake, started: make(chan struct{}), release: make(chan struct{})}
	m := newRoutingModel(t, fixtures.F01, blocking, 120, 40)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // single
	_, cmd := m.Update(keyCode(tea.KeyEnter))
	if cmd == nil {
		t.Fatal("apply did not return a command")
	}
	// The modal first returns a typed apply request; root turns it into the
	// actual blocking RPC command.
	request := cmd()
	if _, ok := request.(routingApplyRequestMsg); !ok {
		t.Fatalf("apply command returned %T, want routingApplyRequestMsg", request)
	}
	_, applyCmd := m.Update(request)
	if applyCmd == nil {
		t.Fatal("root did not start the apply RPC")
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- applyCmd() }()
	select {
	case <-blocking.started:
	case <-time.After(2 * time.Second):
		t.Fatal("apply command did not start")
	}
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "PENDING") {
		t.Fatalf("applying dialog does not show PENDING:\n%s", out)
	}
	if strings.Contains(out, "APPLIED — effective route verified") {
		t.Fatalf("applying dialog claimed APPLIED:\n%s", out)
	}
	// Navigation and scrolling stay responsive while the RPC is in flight.
	pump(t, m, keyCode(tea.KeyDown))
	pump(t, m, keyCode(tea.KeyUp))
	if len(m.modals) != 1 {
		t.Fatal("navigation closed the applying dialog")
	}
	// Esc closes and cancels; a late completion must not reopen or mutate it.
	pump(t, m, keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatal("Esc did not close the applying dialog")
	}
	close(blocking.release)
	var late tea.Msg
	select {
	case late = <-result:
	case <-time.After(2 * time.Second):
		t.Fatal("apply command did not finish")
	}
	m.Update(late)
	if len(m.modals) != 0 {
		t.Fatal("late routing result reopened a closed dialog")
	}
	if m.route.active {
		t.Fatal("late routing result kept the request active")
	}
}

func TestRouteModeDialogBoundsAllSizesAndThemes(t *testing.T) {
	sizes := []struct{ w, h int }{{40, 12}, {72, 24}, {120, 40}, {150, 70}}
	themes := []theme.Theme{
		theme.DarkTheme(), theme.LightTheme(),
		theme.ANSI256Theme(theme.ModeDark), theme.ANSI16Theme(theme.ModeDark),
		theme.NoColorTheme(theme.ModeDark),
	}
	for _, size := range sizes {
		for _, th := range themes {
			m, _ := newModelForTest(t, fixtures.F01, size.w, size.h)
			applyTestTheme(m, th)
			pump(t, m, keyRune('m'))
			out := m.View().Content
			lines := strings.Split(out, "\n")
			if len(lines) != size.h {
				t.Fatalf("%dx%d theme %v: %d lines, want %d", size.w, size.h, th.Profile, len(lines), size.h)
			}
			for i, line := range lines {
				if components.CellWidth(line) > size.w {
					t.Fatalf("%dx%d line %d width %d > %d", size.w, size.h, i, components.CellWidth(line), size.w)
				}
			}
			plain := ansi.Strip(out)
			for _, want := range []string{"Routing mode", "Auto-switch (recommended)", "Pin this node", "Spread traffic"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("%dx%d theme %v missing %q:\n%s", size.w, size.h, th.Profile, want, plain)
				}
			}
			if th.IsNoColor() && strings.ContainsRune(out, '\x1b') {
				t.Fatalf("%dx%d no-color output contains ANSI escapes", size.w, size.h)
			}
			if size.w >= 72 && !strings.Contains(plain, "APPLIED") {
				t.Fatalf("%dx%d theme %v missing APPLIED:\n%s", size.w, size.h, th.Profile, plain)
			}
		}
	}
}

func TestRouteModeAndDiagnosticShareModalStackLifecycle(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	pump(t, m, keyRune('m'))
	if _, ok := m.modals[len(m.modals)-1].(*routingModal); !ok {
		t.Fatal("routing dialog not on the modal stack")
	}
	pump(t, m, keyCode(tea.KeyEsc))
	m.setPage(keymap.PageNodes)
	pump(t, m, keyCode(tea.KeyEnter)) // open detail
	pump(t, m, keyRune('D'))
	if len(m.modals) != 1 {
		t.Fatalf("D did not open diagnostic after routing dialog: %d modals", len(m.modals))
	}
	if _, ok := m.modals[0].(*diagnosticModal); !ok {
		t.Fatalf("D pushed %T, want diagnosticModal", m.modals[0])
	}
	pump(t, m, keyCode(tea.KeyEsc))
	if len(m.modals) != 0 {
		t.Fatal("Esc did not close the diagnostic modal")
	}
}

func TestRouteModeNodesPinBadgeIndependentOfCursor(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // single, default active pin
	pump(t, m, keyCode(tea.KeyEnter))
	pump(t, m, keyCode(tea.KeyEsc))
	m.setPage(keymap.PageNodes)
	before := ansi.Strip(m.View().Content)
	if !strings.Contains(before, "P pin") {
		t.Fatalf("Nodes does not show pin badge/legend:\n%s", before)
	}
	pump(t, m, keyCode(tea.KeyDown))
	pump(t, m, keyCode(tea.KeyUp))
	after := ansi.Strip(m.View().Content)
	if strings.Count(after, "P pin") != strings.Count(before, "P pin") {
		t.Fatalf("moving the cursor changed the persistent pin badge")
	}
	pump(t, m, keyCode(tea.KeyEnter))
	detail := ansi.Strip(m.View().Content)
	if !strings.Contains(detail, "Pinned") || !strings.Contains(detail, "persistent") {
		t.Fatalf("node detail does not explain the persistent pin:\n%s", detail)
	}
}

func TestRouteModeRemovedPinRawIDStaysVisible(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	// Project a snapshot whose pin no longer exists in the node pool.
	m.snap.Status.Routing.PinnedID = "n-removed-pin"
	m.snap.Status.Routing.ConfiguredMode = viewmodel.RouteModeSingle
	m.snap.Status.Routing.EffectiveMode = viewmodel.RouteModeSingle
	m.snap.Status.Routing.State = viewmodel.RouteApplyStateRejected
	m.pushPages()
	overview := ansi.Strip(m.View().Content)
	if !strings.Contains(overview, "n-removed-pin") || !strings.Contains(overview, "not in pool") {
		t.Fatalf("Overview hid the removed pin raw ID:\n%s", overview)
	}
	m.setPage(keymap.PageSettings)
	m.Update(pages.OpenSettingsCategory{Name: "Selection"})
	settings := ansi.Strip(m.View().Content)
	if !strings.Contains(settings, "n-removed-pin") || !strings.Contains(settings, "not in pool") {
		t.Fatalf("Settings hid the removed pin raw ID:\n%s", settings)
	}
}

// pushFixtureSnapshot injects a fresh snapshot into the open model the same way
// the root's snapshot handler does, so open modals receive SetSnapshot.
func pushFixtureSnapshot(t *testing.T, m *Model, fake *fixtures.Client) {
	t.Helper()
	resp, err := fake.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
}

func topRoutingModal(t *testing.T, m *Model) *routingModal {
	t.Helper()
	if len(m.modals) == 0 {
		t.Fatal("no open modal")
	}
	rm, ok := m.modals[len(m.modals)-1].(*routingModal)
	if !ok {
		t.Fatalf("top modal is %T, want *routingModal", m.modals[len(m.modals)-1])
	}
	return rm
}

// TestRouteModeDraftPinStableIDSurvivesNodeRemoval is the blocking regression:
// F14 removes the node at index 0 while the user has explicitly drafted the alt
// node at index 1. The draft must keep its stable ID (now index 0) instead of
// silently retargeting to whatever node moved into the old index.
func TestRouteModeDraftPinStableIDSurvivesNodeRemoval(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F14, 120, 40)
	m.setPage(keymap.PageOverview)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // single
	pump(t, m, keyCode(tea.KeyTab))  // pin section (default index 0 = main)
	pump(t, m, keyCode(tea.KeyDown)) // explicit draft: index 1 = alt
	rm := topRoutingModal(t, m)
	if rm.draftPinID != "n-fi-3-alt" {
		t.Fatalf("draft pin = %q, want n-fi-3-alt", rm.draftPinID)
	}
	if rm.pinIndex != 1 {
		t.Fatalf("pin index = %d, want 1 before removal", rm.pinIndex)
	}

	// Advance F14: the index-0 node (main) disappears, so alt is now index 0.
	if !fake.AdvanceScenario() {
		t.Fatal("fixture did not advance")
	}
	pushFixtureSnapshot(t, m, fake)

	rm = topRoutingModal(t, m)
	if rm.pinIndex != 0 || rm.pinIndex >= len(rm.nodes) || rm.nodes[rm.pinIndex].id != "n-fi-3-alt" {
		t.Fatalf("draft retargeted after removal: index=%d nodes=%v", rm.pinIndex, nodeIDs(rm.nodes))
	}

	pump(t, m, keyCode(tea.KeyEnter))
	calls := fake.RoutingCalls()
	if len(calls) != 1 {
		t.Fatalf("routing calls = %d, want 1", len(calls))
	}
	if calls[0].GetMode() != kurclv1.RouteMode_ROUTE_MODE_SINGLE || calls[0].GetPinnedNodeId() != "n-fi-3-alt" {
		t.Fatalf("applied %v pin=%q, want SINGLE n-fi-3-alt", calls[0].GetMode(), calls[0].GetPinnedNodeId())
	}
}

// TestRouteModeRemovedDraftPinBlocksApply proves an explicitly drafted node that
// disappears is cleared to an unresolved cursor, shows a choose-another message,
// and cannot be applied until the user chooses again. It never falls back to a
// different node or the live current pin.
func TestRouteModeRemovedDraftPinBlocksApply(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F14, 120, 40)
	m.setPage(keymap.PageOverview)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // single
	pump(t, m, keyCode(tea.KeyTab))  // pin section
	pump(t, m, keyCode(tea.KeyDown)) // index 1 alt
	pump(t, m, keyCode(tea.KeyUp))   // index 0 main, explicitly touched
	rm := topRoutingModal(t, m)
	if rm.draftPinID != "n-fi-3-main" || rm.pinIndex != 0 {
		t.Fatalf("draft = %q index=%d, want n-fi-3-main/0", rm.draftPinID, rm.pinIndex)
	}

	if !fake.AdvanceScenario() {
		t.Fatal("fixture did not advance")
	}
	pushFixtureSnapshot(t, m, fake)

	rm = topRoutingModal(t, m)
	if rm.pinIndex != -1 {
		t.Fatalf("removed draft pin index = %d, want -1", rm.pinIndex)
	}
	lines, _, _ := rm.bodyLines()
	body := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(strings.ToLower(body), "draft pin n-fi-3-main") ||
		!strings.Contains(strings.ToLower(body), "choose another") {
		t.Fatalf("removed draft pin warning missing:\n%s", body)
	}

	before := len(fake.RoutingCalls())
	pump(t, m, keyCode(tea.KeyEnter))
	if len(fake.RoutingCalls()) != before {
		t.Fatal("apply ran with a removed draft pin")
	}
	out := strings.ToLower(ansi.Strip(m.View().Content))
	if !strings.Contains(out, "draft pin") || !strings.Contains(out, "choose another") {
		t.Fatalf("refusal not visible after Enter:\n%s", ansi.Strip(m.View().Content))
	}
}

func nodeIDs(nodes []routingNodeChoice) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.id)
	}
	return out
}

func routingSnapshotForTest(gen uint64, nodes ...viewmodel.NodeView) viewmodel.Snapshot {
	return viewmodel.Snapshot{
		Status: viewmodel.DaemonView{
			Routing: viewmodel.RoutingView{
				Present: true, Supported: true,
				ConfiguredMode: viewmodel.RouteModeSticky, EffectiveMode: viewmodel.RouteModeSticky,
				Generation: gen, State: viewmodel.RouteApplyStateApplied,
				SupportedModes: []viewmodel.RouteMode{
					viewmodel.RouteModeSticky, viewmodel.RouteModeSingle, viewmodel.RouteModeRoundRobin,
				},
			},
		},
		Nodes: nodes,
	}
}

func routingNodeForTest(id string) viewmodel.NodeView {
	return viewmodel.NodeView{ID: id, Name: id, Enabled: true, Eligibility: viewmodel.EligibilityEligible}
}

// TestRoutingDraftPinStableIDInStaleGenerationBranch proves the early-return
// stale-generation branch of SetSnapshot also re-resolves the draft pin by
// stable ID (and clears a removed one), not by index.
func TestRoutingDraftPinStableIDInStaleGenerationBranch(t *testing.T) {
	th := theme.DarkTheme()
	keys := keymap.Default()

	// Preserved draft: alt moves from index 1 to index 0.
	modal := newRoutingModal(th, keys, 1, routingSnapshotForTest(1,
		routingNodeForTest("n-main"), routingNodeForTest("n-alt"), routingNodeForTest("n-nl")), true)
	modal.modeIndex = 1
	modal.pinTouched = true
	modal.draftPinID = "n-alt"
	modal.pinIndex = modal.nodeIndexByID("n-alt")
	modal.latestGeneration = 5
	// Stale snapshot (gen 1) with n-main removed, so n-alt is now index 0.
	modal.SetSnapshot(routingSnapshotForTest(1, routingNodeForTest("n-alt"), routingNodeForTest("n-nl")))
	if modal.pinIndex != 0 || modal.nodes[modal.pinIndex].id != "n-alt" {
		t.Fatalf("stale branch retargeted draft: index=%d nodes=%v", modal.pinIndex, nodeIDs(modal.nodes))
	}

	// Removed draft: main disappears from a stale snapshot.
	removed := newRoutingModal(th, keys, 2, routingSnapshotForTest(1,
		routingNodeForTest("n-main"), routingNodeForTest("n-alt")), true)
	removed.modeIndex = 1
	removed.pinTouched = true
	removed.draftPinID = "n-main"
	removed.pinIndex = removed.nodeIndexByID("n-main")
	removed.latestGeneration = 5
	removed.SetSnapshot(routingSnapshotForTest(1, routingNodeForTest("n-alt")))
	if removed.pinIndex != -1 {
		t.Fatalf("stale branch kept removed draft index %d, want -1", removed.pinIndex)
	}
}

// TestRouteModeServerUnsupportedRefuses proves a server that reports routing but
// not live support is refused visibly and never called.
func TestRouteModeServerUnsupportedRefuses(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	m.snap.Status.Routing.Supported = false
	m.snap.Status.Routing.CapabilityReason = "core is not prepared for live routing"
	m.pushPages()
	pump(t, m, keyRune('m'))
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "Backend: unavailable") || !strings.Contains(out, "not prepared") {
		t.Fatalf("unsupported server not shown as unavailable:\n%s", out)
	}
	pump(t, m, keyCode(tea.KeyEnter))
	out = ansi.Strip(m.View().Content)
	if !strings.Contains(out, "UNAVAILABLE") {
		t.Fatalf("unsupported refusal not visible:\n%s", out)
	}
	for _, call := range fake.Calls() {
		if call == "SetRoutingPolicy" {
			t.Fatal("unsupported server was called")
		}
	}
}

// TestRouteModeViewportPreservedOnUnchangedTick is the 40x12 regression: a
// snapshot tick with no selection change must not scroll away a visible result.
func TestRouteModeViewportPreservedOnUnchangedTick(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 40, 12)
	pump(t, m, keyRune('m'))
	pump(t, m, keyCode(tea.KeyDown)) // single
	pump(t, m, keyCode(tea.KeyEnter))
	rm := topRoutingModal(t, m)
	if rm.resultMessage == "" {
		t.Fatal("expected an apply result message")
	}
	before := rm.scroll
	// An unchanged snapshot tick (same nodes/generation) must not reposition.
	pushFixtureSnapshot(t, m, fake)
	if rm.scroll != before {
		t.Fatalf("unchanged tick scrolled viewport %d -> %d", before, rm.scroll)
	}
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "APPLIED") {
		t.Fatalf("result scrolled out of view at 40x12:\n%s", out)
	}
}
