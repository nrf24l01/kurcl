package subscriptions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/forms"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

var testNow = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func testDeps(client pages.Client) pages.Deps {
	return pages.Deps{
		Client: client,
		Clock:  fixedClock{at: testNow},
		Theme:  theme.DarkTheme(),
		Keys:   keymap.Default(),
	}
}

// baseClient implements pages.Client by embedding the interface (nil). These
// tests never perform RPC; they assert the typed actions the page emits.
type baseClient struct{ pages.Client }

// extClient additionally implements pages.ExtendedAPI so edit is available.
type extClient struct{ pages.Client }

func (extClient) EditSubscription(context.Context, *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error) {
	return &kurclv1.EditSubscriptionResponse{}, nil
}

func (extClient) CoreDiagnostics(context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error) {
	return &kurclv1.GetCoreDiagnosticsResponse{}, nil
}

func sub(id, name string, enabled bool) viewmodel.SubscriptionView {
	return viewmodel.SubscriptionView{
		ID: id, Name: name, Enabled: enabled, NodeCount: 10, SharedNodeCount: 2,
		Revision: 3, RefreshInterval: 6 * time.Hour, FetchMode: "direct",
		RedactedURL: "https://provider.example/…",
		LastSuccess: timePtr(testNow.Add(-4 * time.Minute)),
		LastAttempt: timePtr(testNow.Add(-4 * time.Minute)),
		NextRefresh: timePtr(testNow.Add(5*time.Hour + 56*time.Minute)),
	}
}

func timePtr(t time.Time) *time.Time { return &t }

func snapshot(subs ...viewmodel.SubscriptionView) viewmodel.Snapshot {
	return viewmodel.Snapshot{
		Revision: 12,
		Status: viewmodel.DaemonView{
			State:  viewmodel.StateConnected,
			SOCKS5: viewmodel.SOCKS5View{State: viewmodel.ListenerVerified},
		},
		Pool: viewmodel.PoolView{Imported: 18},
		Subs: subs,
	}
}

func keyPress(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	default:
		r := []rune(s)[0]
		return tea.KeyPressMsg{Code: r, Text: s}
	}
}

func newPage(t *testing.T, client pages.Client, snap viewmodel.Snapshot, w, h int) *page {
	t.Helper()
	p := New(testDeps(client)).(*page)
	p.Resize(layout.Rect{W: w, H: h})
	p.SetSnapshot(snap)
	return p
}

func press(t *testing.T, p *page, s string) (pages.Page, tea.Cmd) {
	t.Helper()
	return p.Update(keyPress(s))
}

func messages(cmd tea.Cmd) []tea.Msg {
	var out []tea.Msg
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		switch v := msg.(type) {
		case nil:
		case tea.BatchMsg:
			for _, child := range v {
				run(child)
			}
		default:
			out = append(out, v)
		}
	}
	run(cmd)
	return out
}

func TestRefreshActionsTargetSelectedAndAll(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true), sub("s2", "Backup", true)), 120, 40)
	if _, cmd := press(t, p, "down"); cmd != nil {
		t.Fatalf("navigation returned a command: %T", cmd())
	}
	if p.table.SelectedID() != "s2" {
		t.Fatalf("selected = %q, want s2", p.table.SelectedID())
	}
	_, cmd := press(t, p, "r")
	msgs := messages(cmd)
	if len(msgs) != 1 {
		t.Fatalf("r messages = %#v", msgs)
	}
	refresh, ok := msgs[0].(pages.RefreshSubscriptions)
	if !ok || refresh.All || len(refresh.IDs) != 1 || refresh.IDs[0] != "s2" {
		t.Fatalf("r action = %#v", msgs[0])
	}

	_, cmd = press(t, p, "R")
	msgs = messages(cmd)
	all, ok := msgs[0].(pages.RefreshSubscriptions)
	if !ok || !all.All || len(all.IDs) != 0 {
		t.Fatalf("R action = %#v", msgs[0])
	}
}

func TestAddOpensRealFormAndEditRequiresExtendedAPI(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	_, cmd := press(t, p, "a")
	msgs := messages(cmd)
	open, ok := msgs[0].(pages.OpenModal)
	if !ok {
		t.Fatalf("a action = %#v", msgs)
	}
	if open.Modal.Kind() != keymap.ModalAddSubscription {
		t.Fatalf("a modal kind = %v", open.Modal.Kind())
	}

	_, cmd = press(t, p, "e")
	msgs = messages(cmd)
	note, ok := msgs[0].(pages.Notify)
	if !ok || note.Status != theme.StatusWarning {
		t.Fatalf("edit without extended API = %#v", msgs)
	}

	p = newPage(t, extClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	_, cmd = press(t, p, "e")
	msgs = messages(cmd)
	open, ok = msgs[0].(pages.OpenModal)
	if !ok || open.Modal.Kind() != keymap.ModalEditSubscription {
		t.Fatalf("edit with extended API = %#v", msgs)
	}
}

func TestRemoveConfirmationCancelDefaultAndConfirm(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	_, cmd := press(t, p, "d")
	msgs := messages(cmd)
	open, ok := msgs[0].(pages.OpenModal)
	if !ok || !open.Modal.Destructive() {
		t.Fatalf("d action = %#v", msgs)
	}
	// Default focus is Cancel: Enter must not produce a remove action.
	open.Modal.Update(keyPress("enter"))
	if open.Modal.Result() != nil {
		t.Fatalf("destructive Enter confirmed without focusing Confirm: %T", open.Modal.Result())
	}

	// A second confirmation with explicit focus does produce the typed action.
	_, cmd = press(t, p, "d")
	open = messages(cmd)[0].(pages.OpenModal)
	open.Modal.Update(keyPress("tab"))
	open.Modal.Update(keyPress("enter"))
	remove, ok := open.Modal.Result().(pages.RemoveSubscription)
	if !ok || remove.ID != "s1" {
		t.Fatalf("confirmed removal = %T %+v", open.Modal.Result(), open.Modal.Result())
	}
}

func TestSpaceDisableConfirmsButEnableIsDirect(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	_, cmd := press(t, p, "space")
	msgs := messages(cmd)
	if _, ok := msgs[0].(pages.OpenModal); !ok {
		t.Fatalf("disable did not ask for confirmation: %#v", msgs)
	}

	p = newPage(t, baseClient{}, snapshot(sub("s1", "Backup", false)), 120, 40)
	_, cmd = press(t, p, "space")
	msgs = messages(cmd)
	set, ok := msgs[0].(pages.SetSubscriptionEnabled)
	if !ok || !set.Enabled || set.ID != "s1" {
		t.Fatalf("enable action = %#v", msgs)
	}
}

func TestNoConnectDisconnectOrQuitFromPage(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	for _, k := range []string{"q", "c", "x", "1", "3", "R"} {
		_, cmd := press(t, p, k)
		for _, msg := range messages(cmd) {
			switch msg.(type) {
			case pages.Connect, pages.Disconnect, pages.Quit, pages.Reconnect:
				t.Fatalf("key %q emitted forbidden action %T", k, msg)
			}
		}
	}
}

func TestCursorPreservedByIDAndNearestSurvivor(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("a", "A", true), sub("b", "B", true), sub("c", "C", true)), 120, 40)
	press(t, p, "down")
	if p.table.SelectedID() != "b" {
		t.Fatalf("selected = %q", p.table.SelectedID())
	}
	p.SetSnapshot(snapshot(sub("a", "A", true), sub("c", "C", true)))
	if got := p.table.SelectedID(); got != "c" {
		t.Fatalf("after removal selected = %q, want nearest survivor c", got)
	}
	if p.notice == "" {
		t.Fatal("removal did not produce an inline notice")
	}
}

func TestAddMutationFocusesNewSubscriptionAfterReload(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("a", "A", true), sub("b", "B", true)), 120, 40)
	p.Update(pages.MutationResult{Kind: "subscription.add", EntityID: "c"})
	p.SetSnapshot(snapshot(sub("a", "A", true), sub("b", "B", true), sub("c", "C", true)))
	if got := p.table.SelectedID(); got != "c" {
		t.Fatalf("selected = %q, want new source c", got)
	}
}

func TestOfflineDisablesLiveActionsAndRetainsRows(t *testing.T) {
	snap := snapshot(sub("s1", "Personal", true))
	snap.RPCOffline = true
	snap.Stale = true
	p := newPage(t, baseClient{}, snap, 120, 40)
	for _, hint := range p.Hints() {
		switch hint {
		case keymap.ActionRefresh, keymap.ActionRefreshAll, keymap.ActionRemove, keymap.ActionToggle, keymap.ActionEdit:
			t.Fatalf("offline Hints advertised live action %q", hint)
		}
	}
	_, cmd := press(t, p, "r")
	msgs := messages(cmd)
	if _, ok := msgs[0].(pages.Notify); !ok {
		t.Fatalf("offline refresh = %#v", msgs)
	}
	out := p.View(layout.Rect{W: 120, H: 40})
	if !strings.Contains(out, "Personal") {
		t.Fatal("offline snapshot did not retain last known rows")
	}
	if !strings.Contains(out, "DAEMON UNREACHABLE") {
		t.Fatal("offline state not visible")
	}
}

func TestNarrowDetailReplacesTableAndEscReturns(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 80, 24)
	press(t, p, "enter")
	if !p.showDetail {
		t.Fatal("Enter did not open detail in compact mode")
	}
	out := p.View(layout.Rect{W: 80, H: 24})
	if !strings.Contains(out, "Unique nodes") {
		t.Fatalf("detail not rendered:\n%s", out)
	}
	press(t, p, "esc")
	if p.showDetail {
		t.Fatal("Esc did not return to the table")
	}
}

func TestSourceOriginRedactsPathAndQuery(t *testing.T) {
	s := sub("s1", "Personal", true)
	s.RedactedURL = "https://user:pass@provider.example/private/token?secret=1"
	p := newPage(t, baseClient{}, snapshot(s), 150, 40)
	out := p.View(layout.Rect{W: 150, H: 40})
	for _, forbidden := range []string{"private", "token", "secret", "pass@"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("page leaked %q from the source URL:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "provider.example") {
		t.Fatal("safe origin missing from detail")
	}
}

func TestGeometryAtEverySizeAndTheme(t *testing.T) {
	sizes := [][2]int{{40, 12}, {60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}}
	snap := snapshot(sub("s1", "Personal", true), sub("s2", "Backup", false))
	for _, th := range theme.AllVariants() {
		deps := testDeps(baseClient{})
		deps.Theme = th
		p := New(deps).(*page)
		for _, size := range sizes {
			p.Resize(layout.Rect{W: size[0], H: size[1]})
			p.SetSnapshot(snap)
			out := p.View(layout.Rect{W: size[0], H: size[1]})
			assertBlock(t, out, size[0], size[1])
			if th.IsNoColor() && strings.Contains(out, "\x1b[") {
				t.Fatalf("no-color page emitted ANSI at %dx%d", size[0], size[1])
			}
		}
	}
}

func TestBoundaries119To120And95To96(t *testing.T) {
	snap := snapshot(sub("s1", "Personal", true))
	for _, size := range [][2]int{{119, 30}, {120, 30}, {95, 24}, {96, 24}} {
		p := newPage(t, baseClient{}, snap, size[0], size[1])
		out := p.View(layout.Rect{W: size[0], H: size[1]})
		assertBlock(t, out, size[0], size[1])
	}
}

func TestFormResizeWhileEditing(t *testing.T) {
	m := forms.NewAddSubscription(testDeps(baseClient{}), forms.SubscriptionOptions{ProxyAvailable: true})
	m.Resize(80, 24)
	assertBlock(t, m.View(80, 24), 80, 24)
	m.Resize(120, 40)
	assertBlock(t, m.View(120, 40), 120, 40)
}

func TestPageHintsNeverAdvertiseUnsupportedEdit(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	for _, h := range p.Hints() {
		if h == keymap.ActionEdit {
			t.Fatal("edit advertised without ExtendedAPI")
		}
	}
	p = newPage(t, extClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	found := false
	for _, h := range p.Hints() {
		found = found || h == keymap.ActionEdit
	}
	if !found {
		t.Fatal("edit not advertised with ExtendedAPI")
	}
}

func assertBlock(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("render height = %d, want %d", len(lines), h)
	}
	for i, line := range lines {
		if got := components.CellWidth(line); got != w {
			t.Fatalf("line %d width = %d, want %d: %q", i, got, w, line)
		}
	}
}

func TestRefreshOperationUsesRealProgressAndAggregate(t *testing.T) {
	snap := snapshot(sub("s1", "Personal", true), sub("s2", "Backup", true))
	snap.Operations = []viewmodel.OperationView{{
		ID: "refresh-1", Kind: viewmodel.OperationKindRefresh, State: viewmodel.OperationRunning,
		EntityIDs: []string{"s1", "s2"}, Completed: 1, Total: 2,
	}}
	p := newPage(t, baseClient{}, snap, 120, 40)
	out := p.View(layout.Rect{W: 120, H: 40})
	if !strings.Contains(out, "refreshing 1/2") {
		t.Fatalf("true aggregate progress missing:\n%s", out)
	}
	if !strings.Contains(out, "REFRESHING") {
		t.Fatalf("row refresh state missing:\n%s", out)
	}

	// Accepted-only operations must not fabricate progress percentages.
	snap.Operations[0].State = viewmodel.OperationAccepted
	snap.Operations[0].Completed = 0
	snap.Operations[0].Total = 0
	p.SetSnapshot(snap)
	out = p.View(layout.Rect{W: 120, H: 40})
	if strings.Contains(out, "refreshing 0/0") || strings.Contains(out, "%") {
		t.Fatalf("fabricated progress for an indeterminate operation:\n%s", out)
	}
	if !strings.Contains(out, "QUEUED") {
		t.Fatalf("accepted state not shown:\n%s", out)
	}
}

func TestActiveNodeImpactIsBasedOnSnapshotAssociations(t *testing.T) {
	s1 := sub("s1", "Personal", true)
	s2 := sub("s2", "Backup", true)
	snap := snapshot(s1, s2)
	snap.Nodes = []viewmodel.NodeView{{ID: "node-1", Name: "Finland 3", SourceIDs: []string{"s2"}}}
	snap.Status.Selection.NodeID = "node-1"
	p := newPage(t, baseClient{}, snap, 120, 40)
	// Select the source that does not own the active node.
	_, cmd := press(t, p, "d")
	open := messages(cmd)[0].(pages.OpenModal)
	view := open.Modal.View(64, 12)
	if !strings.Contains(view, "not associated") {
		t.Fatalf("confirmation should not claim the active node is affected:\n%s", view)
	}

	// Select the owning source and check the accurate warning.
	p.SetSnapshot(snap)
	press(t, p, "down")
	_, cmd = press(t, p, "d")
	open = messages(cmd)[0].(pages.OpenModal)
	view = open.Modal.View(64, 12)
	if !strings.Contains(view, "Finland 3") || !strings.Contains(view, "may be replaced") {
		t.Fatalf("confirmation did not name the affected active node:\n%s", view)
	}
}

func TestFocusedRowMarkerIsSemanticAndIndependentOfActive(t *testing.T) {
	s1 := sub("s1", "Personal", true)
	s2 := sub("s2", "Backup", true)
	snap := snapshot(s1, s2)
	snap.Nodes = []viewmodel.NodeView{{ID: "node-1", Name: "Finland 3", SourceIDs: []string{"s2"}}}
	snap.Status.Selection.NodeID = "node-1"
	p := newPage(t, baseClient{}, snap, 120, 40)
	out := p.View(layout.Rect{W: 120, H: 40})
	if !strings.Contains(out, "\x1b[") {
		t.Fatal("truecolor page has no semantic ANSI styling")
	}
	if !strings.Contains(out, "›") {
		t.Fatalf("focused-row marker missing:\n%s", out)
	}

	// No-color theme keeps the focus marker but strips all SGR sequences.
	deps := testDeps(baseClient{})
	deps.Theme = theme.NoColorTheme(theme.ModeDark)
	p2 := New(deps).(*page)
	p2.Resize(layout.Rect{W: 120, H: 40})
	p2.SetSnapshot(snap)
	out = p2.View(layout.Rect{W: 120, H: 40})
	if !strings.Contains(out, ">") {
		t.Fatalf("ASCII focus marker missing:\n%s", out)
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("no-color page emitted ANSI:\n%q", out)
	}
}

func TestServerErrorTextCannotLeakFullSubscriptionURL(t *testing.T) {
	s := sub("s1", "Personal", true)
	s.LastError = "refresh failed for https://user:pass@provider.example/private?token=abc (401)"
	s.LastSuccess = timePtr(testNow.Add(-time.Hour))
	// Assert on the detail pane's semantic text, with whitespace collapsed, so
	// the check is independent of wrapping at any pane width or theme.
	p := newPage(t, baseClient{}, snapshot(s), 150, 40)
	detail := collapseSpace(plainBlock(p.detailText(layout.Rect{W: 44, H: 24})))
	for _, secret := range []string{"pass@", "private", "token=abc", "user:"} {
		if strings.Contains(detail, secret) {
			t.Fatalf("detail leaked %q: %q", secret, detail)
		}
	}
	if !strings.Contains(detail, "provider.example") {
		t.Fatalf("safe origin missing from redacted error: %q", detail)
	}
	if !strings.Contains(detail, "Refresh failed — using last valid snapshot") {
		t.Fatalf("failed refresh did not explain snapshot retention: %q", detail)
	}
	out := p.View(layout.Rect{W: 150, H: 40})
	for _, secret := range []string{"pass@", "private", "token=abc"} {
		if strings.Contains(out, secret) {
			t.Fatalf("rendered page leaked %q", secret)
		}
	}
	assertBlock(t, out, 150, 40)
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func TestForeignMutationResultsDoNotProduceSubscriptionNotices(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 120, 40)
	p.notice = ""
	p.Update(pages.MutationResult{Kind: "node.add", EntityID: "n1"})
	if p.notice != "" {
		t.Fatalf("node.add produced notice %q", p.notice)
	}
	p.Update(pages.MutationResult{Kind: "node.disable", EntityID: "n1", Err: errors.New("boom")})
	if p.notice != "" {
		t.Fatalf("node.disable produced notice %q", p.notice)
	}
	p.Update(pages.MutationResult{Kind: "subscription.enable", EntityID: "s1"})
	if p.notice == "" {
		t.Fatal("matching subscription mutation did not produce a notice")
	}
}

func TestAddSuccessFocusesNewSourceWithoutFalseDisappearance(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("a", "A", true)), 120, 40)
	p.Update(pages.MutationResult{Kind: "subscription.add", EntityID: "c", Message: "imported 3 nodes"})
	if !strings.Contains(p.notice, "Subscription added") {
		t.Fatalf("add success notice = %q", p.notice)
	}
	p.SetSnapshot(snapshot(sub("a", "A", true), sub("c", "C", true)))
	if got := p.table.SelectedID(); got != "c" {
		t.Fatalf("selected = %q, want new source c", got)
	}
	if strings.Contains(p.notice, "disappeared") {
		t.Fatalf("false disappearance notice after add: %q", p.notice)
	}
}

func TestTickRefreshesAgeContext(t *testing.T) {
	clock := &mutableClock{at: testNow}
	deps := testDeps(baseClient{})
	deps.Clock = clock
	p := New(deps).(*page)
	p.Resize(layout.Rect{W: 120, H: 40})
	p.SetSnapshot(snapshot(sub("s1", "Personal", true)))
	before := p.now
	clock.at = testNow.Add(90 * time.Second)
	p.Update(pages.Tick{})
	if !p.now.Equal(clock.at) || p.now.Equal(before) {
		t.Fatalf("Tick did not refresh now: before=%v after=%v clock=%v", before, p.now, clock.at)
	}
}

type mutableClock struct{ at time.Time }

func (c *mutableClock) Now() time.Time { return c.at }

func TestMinimalViewSanitizesUntrustedNames(t *testing.T) {
	s := sub("s1", "evil\x1b[31mred\x07\nname", true)
	p := newPage(t, baseClient{}, snapshot(s), 40, 12)
	out := p.View(layout.Rect{W: 40, H: 12})
	if strings.ContainsAny(out, "\x1b\x07") {
		t.Fatalf("minimal view leaked control characters: %q", out)
	}
	if !strings.Contains(out, "evil") {
		t.Fatalf("sanitized name lost: %q", out)
	}
	assertBlock(t, out, 40, 12)
}

func TestDetailUniqueAndSharedCountsAreAccurate(t *testing.T) {
	s := sub("s1", "Personal", true)
	s.NodeCount = 10
	s.SharedNodeCount = 2
	p := newPage(t, baseClient{}, snapshot(s), 150, 40)
	out := p.View(layout.Rect{W: 150, H: 40})
	if !strings.Contains(out, "Unique nodes") || !strings.Contains(out, "10") {
		t.Fatalf("unique count is not node_count:\n%s", out)
	}
	if !strings.Contains(out, "Shared nodes") || !strings.Contains(out, "2") {
		t.Fatalf("shared count missing:\n%s", out)
	}
	if !strings.Contains(out, "Exclusive") || !strings.Contains(out, "8") {
		t.Fatalf("exclusive derived count missing:\n%s", out)
	}
}

func TestSchemeLessOriginNeverLeaksPathQueryToken(t *testing.T) {
	s := sub("s1", "Personal", true)
	s.RedactedURL = "provider.example/private?token=abc"
	p := newPage(t, baseClient{}, snapshot(s), 150, 40)
	out := p.View(layout.Rect{W: 150, H: 40})
	for _, secret := range []string{"provider.example", "private", "token=abc"} {
		if strings.Contains(out, secret) {
			t.Fatalf("scheme-less origin leaked %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "origin unavailable") {
		t.Fatalf("origin should render unavailable:\n%s", out)
	}
}

func TestOfflineHintsDoNotAdvertiseNoOpBack(t *testing.T) {
	snap := snapshot(sub("s1", "Personal", true))
	snap.RPCOffline = true
	p := newPage(t, baseClient{}, snap, 120, 40)
	for _, h := range p.Hints() {
		if h == keymap.ActionBack {
			t.Fatal("offline wide page advertised a no-op Back")
		}
	}
	// In compact detail mode Back does work, so it may be advertised.
	p = newPage(t, baseClient{}, snap, 80, 24)
	p.showDetail = true
	p.focus = keymap.FocusDetail
	found := false
	for _, h := range p.Hints() {
		found = found || h == keymap.ActionBack
	}
	if !found {
		t.Fatal("compact detail did not advertise working Back")
	}
}

func TestEditModalReturnedByPageIsHuhInitialized(t *testing.T) {
	p := newPage(t, extClient{}, snapshot(sub("s1", "Old", true)), 120, 40)
	_, cmd := press(t, p, "e")
	var modal pages.Modal
	for _, msg := range messages(cmd) {
		if open, ok := msg.(pages.OpenModal); ok {
			modal = open.Modal
		}
	}
	if modal == nil {
		t.Fatal("edit did not open a modal")
	}
	// page.edit batches the form Init command, so the first field must already
	// be functionally focused (not requiring a Tab-away-and-back workaround).
	modal.Update(tea.KeyPressMsg{Code: 'X', Text: "X"})
	fm, ok := modal.(pages.FormModal)
	if !ok {
		t.Fatalf("modal = %T", modal)
	}
	action, ok := fm.Submit().(pages.EditSubscription)
	if !ok || action.Name == nil || *action.Name != "OldX" {
		t.Fatalf("edit first field was not initialized: action=%+v", fm.Submit())
	}
}

func TestMinimalViewSanitizesAllBranches(t *testing.T) {
	cases := []viewmodel.Snapshot{
		snapshot(), // empty
		func() viewmodel.Snapshot {
			s := snapshot(sub("s1", "ok", true))
			s.RPCOffline = true
			return s
		}(),
		snapshot(sub("s1", "ok\x1b]8;;https://evil\x07link", true)),
	}
	for i, snap := range cases {
		p := newPage(t, baseClient{}, snap, 40, 12)
		out := p.View(layout.Rect{W: 40, H: 12})
		if strings.ContainsAny(out, "\x1b\x07") {
			t.Fatalf("case %d minimal view leaked control characters: %q", i, out)
		}
		assertBlock(t, out, 40, 12)
	}
}

func TestMetadataLabelsAreNeverTruncated(t *testing.T) {
	labels := []string{"Unique nodes", "Shared nodes", "Fetch mode", "Last attempt", "Last success", "Next refresh", "Last error"}
	for _, size := range [][2]int{{100, 30}, {96, 30}, {72, 24}, {60, 18}} {
		p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), size[0], size[1])
		if size[0] >= 96 {
			out := plainBlock(p.View(layout.Rect{W: size[0], H: size[1]}))
			for _, label := range labels {
				if !strings.Contains(out, label) {
					t.Fatalf("%dx%d truncated label %q:\n%s", size[0], size[1], label, out)
				}
			}
			assertNoClippedLabels(t, out, labels)
			assertBlock(t, p.View(layout.Rect{W: size[0], H: size[1]}), size[0], size[1])
			continue
		}
		// Compact/narrow replaces the table with the scrollable detail pane.
		press(t, p, "enter")
		for _, label := range labels {
			p.detailScroll = 0
			top := plainBlock(p.View(layout.Rect{W: size[0], H: size[1]}))
			p.detailScroll = p.maxDetailScroll()
			bottom := plainBlock(p.View(layout.Rect{W: size[0], H: size[1]}))
			if !strings.Contains(top, label) && !strings.Contains(bottom, label) {
				t.Fatalf("%dx%d label %q unreachable by scrolling", size[0], size[1], label)
			}
			assertNoClippedLabels(t, top, labels)
			assertNoClippedLabels(t, bottom, labels)
		}
		assertBlock(t, p.View(layout.Rect{W: size[0], H: size[1]}), size[0], size[1])
	}
}

func TestTableHeadersAndMetadataColumnsAtStandardAndCompact(t *testing.T) {
	for _, size := range [][2]int{{100, 30}, {96, 30}, {72, 24}, {60, 18}} {
		p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true), sub("s2", "Backup", false)), size[0], size[1])
		out := plainBlock(p.View(layout.Rect{W: size[0], H: size[1]}))
		for _, header := range []string{"NAME", "STATE", "NODES", "LAST REFRESH", "ERROR"} {
			if !strings.Contains(out, header) {
				t.Fatalf("%dx%d table header %q truncated:\n%s", size[0], size[1], header, out)
			}
		}
		row := ""
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "Personal") && strings.Contains(line, "ENABLED") {
				row = line
				break
			}
		}
		if row == "" {
			t.Fatalf("%dx%d table row missing:\n%s", size[0], size[1], out)
		}
		if !strings.Contains(row, "4m ago") {
			t.Fatalf("%dx%d compact age missing from LAST REFRESH row %q", size[0], size[1], row)
		}
		if strings.Contains(row, "11:56:00") {
			t.Fatalf("%dx%d table row uses a timestamp instead of a compact age: %q", size[0], size[1], row)
		}
	}
}

func TestFullSafeOriginReachableViaInspectWithoutSecrets(t *testing.T) {
	s := sub("s1", "", true) // no display name -> origin is the fallback name
	s.RedactedURL = "https://provider-with-a-long-name.example.net/private?token=abc"
	p := newPage(t, baseClient{}, snapshot(s), 72, 24)
	before := plainBlock(p.View(layout.Rect{W: 72, H: 24}))
	if strings.Contains(before, "provider-with-a-long-name.example.net") {
		t.Fatal("precondition: detail should be hidden before Enter")
	}
	press(t, p, "enter")
	out := plainBlock(p.View(layout.Rect{W: 72, H: 24}))
	joined := strings.Join(strings.Split(out, "\n"), "")
	if !strings.Contains(joined, "provider-with-a-long-name.example.net") {
		t.Fatalf("full safe origin not reachable in detail:\n%s", out)
	}
	for _, secret := range []string{"private", "token=abc", "?token"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("detail leaked %q:\n%s", secret, out)
		}
	}
}

func TestTimestampFullValueInDetailNotClipped(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("s1", "Personal", true)), 100, 30)
	out := plainBlock(p.View(layout.Rect{W: 100, H: 30}))
	if !strings.Contains(out, "4m ago · 11:56:00") {
		t.Fatalf("full last-success time not visible in detail:\n%s", out)
	}
	if strings.Contains(out, "11:56:0 \x1b") || strings.Contains(out, "11:56:0\u2026") {
		t.Fatal("timestamp clipped")
	}
}

// assertNoClippedLabels fails if any detail line shows a label prefix without
// its complete label (for example "Unique n" without "Unique nodes").
func assertNoClippedLabels(t *testing.T, block string, _ []string) {
	t.Helper()
	checks := []struct {
		prefix string
		full   []string
	}{
		{"Unique", []string{"Unique nodes"}},
		{"Shared", []string{"Shared nodes"}},
		{"Fetch", []string{"Fetch mode"}},
		{"Last", []string{"Last attempt", "Last success", "Last error"}},
		{"Next", []string{"Next refresh", "Next at"}},
	}
	for _, line := range strings.Split(block, "\n") {
		for _, c := range checks {
			if !strings.Contains(line, c.prefix) {
				continue
			}
			ok := false
			for _, full := range c.full {
				if strings.Contains(line, full) {
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("clipped label %q in line %q", c.prefix, line)
			}
		}
	}
}

func plainBlock(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = components.SanitizeLine(lines[i])
	}
	return strings.Join(lines, "\n")
}

func TestSchemeLessErrorWithCredentialsIsRedacted(t *testing.T) {
	for _, in := range []string{
		"user:pass@provider.example/private?token=abc",
		"provider.example/private?token=abc",
		"provider.example/a/b?x=1",
	} {
		out := redactText(in)
		for _, secret := range []string{"pass@", "private", "token=abc", "/a/b", "?x=1"} {
			if strings.Contains(out, secret) {
				t.Fatalf("redactText(%q) leaked %q: %q", in, secret, out)
			}
		}
	}
}

// modalHost mirrors root's ownership: it forwards a MutationResult to the open
// modal exactly once and separately lets the page update its own row notices.
// The page must never re-deliver the same result to the modal.
type modalHost struct {
	modal pages.Modal
}

func (h *modalHost) deliver(p *page, res pages.MutationResult) {
	if h.modal != nil {
		next, _ := h.modal.Update(res)
		h.modal = next
	}
	p.Update(res)
}

// completeForm drives the embedded form to completion through the returned
// command lifecycle (no command execution inside Update) and returns the typed
// action plus the now-pending modal.
func completeForm(t *testing.T, modal pages.Modal, keys ...tea.Msg) (tea.Msg, pages.Modal) {
	t.Helper()
	var action tea.Msg
	queue := []tea.Cmd{}
	dispatch := func(msg tea.Msg) {
		out, cmd := modal.Update(msg)
		modal = out
		if cmd != nil {
			queue = append(queue, cmd)
		}
	}
	for _, msg := range keys {
		dispatch(msg)
	}
	for steps := 0; steps < 64 && len(queue) > 0; steps++ {
		cmd := queue[0]
		queue = queue[1:]
		if cmd == nil {
			continue
		}
		ch := make(chan tea.Msg, 1)
		go func(c tea.Cmd) { ch <- c() }(cmd)
		var msg tea.Msg
		select {
		case msg = <-ch:
		case <-time.After(60 * time.Millisecond):
			continue // animation tick; runtime handles it
		}
		switch v := msg.(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, v...)
		default:
			switch v.(type) {
			case pages.EditSubscription, pages.AddSubscription:
				action = v
				continue
			}
			dispatch(v)
		}
	}
	return action, modal
}

func TestModalHostOwnsDeliveryAndPageDoesNotRedeliver(t *testing.T) {
	p := newPage(t, extClient{}, snapshot(sub("s1", "Old", true)), 120, 40)
	_, cmd := press(t, p, "e")
	host := &modalHost{}
	for _, msg := range messages(cmd) {
		if open, ok := msg.(pages.OpenModal); ok {
			host.modal = open.Modal
		}
	}
	if host.modal == nil {
		t.Fatal("edit did not open a modal")
	}
	// Make a real change and complete the form through returned commands.
	action, modal := completeForm(t, host.modal,
		tea.KeyPressMsg{Code: 'X', Text: "X"},
		keyPress("tab"), keyPress("tab"), keyPress("tab"), keyPress("tab"),
		keyPress("enter"),
	)
	host.modal = modal
	edit, ok := action.(pages.EditSubscription)
	if !ok {
		t.Fatalf("completion action = %T", action)
	}
	// The page must not have closed the form itself: root owns delivery.
	if host.modal.Closed() {
		t.Fatal("page closed the form without root delivering the result")
	}
	host.deliver(p, pages.MutationResult{Kind: "subscription.edit", EntityID: edit.ID})
	if !host.modal.Closed() {
		t.Fatal("modal did not close on the host-delivered success")
	}
	if p.notice == "" {
		t.Fatal("page did not record its own success notice")
	}
	// A second delivery to the already-closed modal is a no-op.
	host.deliver(p, pages.MutationResult{Kind: "subscription.edit", EntityID: edit.ID})
	if !host.modal.Closed() {
		t.Fatal("closed modal reopened on duplicate delivery")
	}
}

func TestWrongOperationResultDoesNotCloseOrNotify(t *testing.T) {
	p := newPage(t, extClient{}, snapshot(sub("s1", "Old", true)), 120, 40)
	_, cmd := press(t, p, "e")
	host := &modalHost{}
	for _, msg := range messages(cmd) {
		if open, ok := msg.(pages.OpenModal); ok {
			host.modal = open.Modal
		}
	}
	action, modal := completeForm(t, host.modal,
		tea.KeyPressMsg{Code: 'X', Text: "X"},
		keyPress("tab"), keyPress("tab"), keyPress("tab"), keyPress("tab"),
		keyPress("enter"),
	)
	host.modal = modal
	if _, ok := action.(pages.EditSubscription); !ok {
		t.Fatalf("completion action = %T", action)
	}
	// A foreign mutation kind and a wrong-entity edit must not close the form.
	host.deliver(p, pages.MutationResult{Kind: "node.add", EntityID: "n1"})
	if host.modal.Closed() {
		t.Fatal("foreign-kind result closed the edit form")
	}
	host.deliver(p, pages.MutationResult{Kind: "subscription.edit", EntityID: "other"})
	if host.modal.Closed() {
		t.Fatal("wrong-entity result closed the edit form")
	}
	if p.notice != "" {
		t.Fatalf("page notified for a foreign result: %q", p.notice)
	}
}

func TestAddSuccessClosesViaHostAndNotifiesOnce(t *testing.T) {
	p := newPage(t, baseClient{}, snapshot(sub("a", "A", true)), 120, 40)
	_, cmd := press(t, p, "a")
	host := &modalHost{}
	for _, msg := range messages(cmd) {
		if open, ok := msg.(pages.OpenModal); ok {
			host.modal = open.Modal
		}
	}
	if host.modal == nil {
		t.Fatal("add did not open a modal")
	}
	action, modal := completeForm(t, host.modal,
		tea.KeyPressMsg{Code: 'N', Text: "N"},
		keyPress("tab"),
		tea.PasteMsg{Content: "https://provider.example/sub"},
		keyPress("tab"), keyPress("tab"), keyPress("tab"),
		keyPress("enter"),
	)
	host.modal = modal
	add, ok := action.(pages.AddSubscription)
	if !ok {
		t.Fatalf("completion action = %T", action)
	}
	if add.URL != "https://provider.example/sub" || add.Name != "N" {
		t.Fatalf("add action = %+v", add)
	}
	// Page must not have closed it; root delivery does.
	if host.modal.Closed() {
		t.Fatal("page closed the add form without root delivering the result")
	}
	host.deliver(p, pages.MutationResult{Kind: "subscription.add", EntityID: "new-id", Message: "imported 3 nodes"})
	if !host.modal.Closed() {
		t.Fatal("add modal did not close on host-delivered success")
	}
	if !strings.Contains(p.notice, "Subscription added") {
		t.Fatalf("page notice = %q", p.notice)
	}
	before := p.notice
	host.deliver(p, pages.MutationResult{Kind: "subscription.add", EntityID: "new-id", Message: "imported 3 nodes"})
	if p.notice != before {
		t.Fatalf("duplicate delivery changed the page notice: %q -> %q", before, p.notice)
	}
	// Focus moves to the new source only once the updated snapshot arrives.
	p.SetSnapshot(snapshot(sub("a", "A", true), sub("new-id", "N", true)))
	if got := p.table.SelectedID(); got != "new-id" {
		t.Fatalf("selected = %q, want new-id", got)
	}
	if strings.Contains(p.notice, "disappeared") {
		t.Fatalf("false disappearance notice: %q", p.notice)
	}
}

// TestFormIsSnapshotAwareForRootConflictReload proves the modal can receive the
// latest projection from root's modal host without the page forwarding it.
func TestFormIsSnapshotAwareForRootConflictReload(t *testing.T) {
	p := newPage(t, extClient{}, snapshot(sub("s1", "Old", true)), 120, 40)
	_, cmd := press(t, p, "e")
	var modal pages.Modal
	for _, msg := range messages(cmd) {
		if open, ok := msg.(pages.OpenModal); ok {
			modal = open.Modal
		}
	}
	sa, ok := modal.(pages.SnapshotAware)
	if !ok {
		t.Fatalf("modal %T does not implement pages.SnapshotAware; root cannot deliver the latest snapshot", modal)
	}
	// Root delivers a newer revision after a conflict reload.
	sa.SetSnapshot(viewmodel.Snapshot{Subs: []viewmodel.SubscriptionView{{
		ID: "s1", Name: "New", Enabled: false, Revision: 9,
		RefreshInterval: 6 * time.Hour, FetchMode: "proxy",
	}}})
	// Baseline stays immutable; the form only records that the server moved.
	action := modal.(pages.FormModal).Submit()
	if action != nil {
		t.Fatalf("stale draft submitted after snapshot drift: %+v", action)
	}
}
