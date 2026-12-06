package subscriptions

import (
	"context"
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
	p := newPage(t, baseClient{}, snapshot(s), 150, 40)
	out := p.View(layout.Rect{W: 150, H: 40})
	for _, secret := range []string{"pass@", "private", "token=abc"} {
		if strings.Contains(out, secret) {
			t.Fatalf("detail leaked %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "provider.example") {
		t.Fatalf("safe origin missing from redacted error:\n%s", out)
	}
	if !strings.Contains(out, "last valid snapshot") {
		t.Fatalf("failed refresh did not explain snapshot retention:\n%s", out)
	}
}
