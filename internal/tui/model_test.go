package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func newTestModel(t *testing.T, fake *fakeClient) (Model, context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	m := newModel(ctx, cancel, fake)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	return next.(Model), ctx, cancel
}

func loadedModel(t *testing.T, fake *fakeClient) Model {
	t.Helper()
	resp := fake.snapshotResp
	if resp == nil {
		resp = testSnapshot()
	}
	m, _, _ := newTestModel(t, fake)
	next, cmd := m.Update(snapshotMsg{resp: resp})
	m = next.(Model)
	// Consume only the non-stream commands: the watches block on Recv.
	if cmd != nil {
		msgs := execCmd(cmd)
		for _, msg := range msgs {
			switch msg.(type) {
			case eventStreamReadyMsg, logStreamReadyMsg, trafficStreamReadyMsg, nodeDetailMsg:
				next, _ := m.Update(msg)
				m = next.(Model)
			}
		}
	}
	return m
}

func viewString(m Model) string {
	return m.View().Content
}

func TestSnapshotPopulatesDashboardAndStartsStreams(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m, _, cancel := newTestModel(t, fake)
	defer cancel()

	next, cmd := m.Update(snapshotMsg{resp: fake.snapshotResp})
	m = next.(Model)
	if !m.ready {
		t.Fatal("model should be ready after snapshot")
	}
	if got := m.status.GetState(); got != kurclv1.DaemonState_DAEMON_STATE_CONNECTED {
		t.Fatalf("daemon state = %v", got)
	}
	if m.activeNodeID() != "n1" {
		t.Fatalf("active node = %q", m.activeNodeID())
	}
	if len(m.nodeRows) != 3 || len(m.subRows) != 1 {
		t.Fatalf("rows = %d nodes %d subs", len(m.nodeRows), len(m.subRows))
	}
	if cmd == nil {
		t.Fatal("snapshot should start event, log, traffic and detail commands")
	}
	for _, msg := range execCmd(cmd) {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if m.eventStream == nil || m.logStream == nil || m.trafficStream == nil {
		t.Fatalf("streams not started: event=%v log=%v traffic=%v", m.eventStream, m.logStream, m.trafficStream)
	}
	if !fake.hasCall("WatchEvents") || !fake.hasCall("WatchLogs") || !fake.hasCall("WatchTraffic") {
		t.Fatalf("watch calls missing: %v", fake.calls)
	}
}

func TestDashboardShowsRealStatusCoreSocksProtocolTransportHealthUptime(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	view := viewString(m)
	for _, want := range []string{
		"CONNECTED", "AUTO", "mihomo", "v1.19.34", "127.0.0.1:1080",
		"VLESS/XHTTP", "REALITY", "Alpha", "OK", "24 ms", "2m 05s",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("dashboard missing %q:\n%s", want, view)
		}
	}
}

func TestUnsupportedTrafficAndLogsAreVisibleNotSimulated(t *testing.T) {
	snap := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	snap.CoreCapabilities.Streams = &kurclv1.StreamCapabilities{}
	fake := &fakeClient{snapshotResp: snap}
	m, _, cancel := newTestModel(t, fake)
	defer cancel()
	next, cmd := m.Update(snapshotMsg{resp: snap})
	m = next.(Model)
	for _, msg := range execCmd(cmd) {
		switch msg.(type) {
		case eventStreamReadyMsg, nodeDetailMsg:
			next, _ := m.Update(msg)
			m = next.(Model)
		}
	}
	if fake.hasCall("WatchTraffic") || fake.hasCall("WatchLogs") {
		t.Fatalf("unsupported streams must not be started: %v", fake.calls)
	}
	if !strings.Contains(viewString(m), "live throughput unsupported by core") {
		t.Fatalf("dashboard should show unsupported traffic:\n%s", viewString(m))
	}
	if !strings.Contains(viewString(m), "logs: unsupported") {
		t.Fatalf("dashboard should show unsupported logs:\n%s", viewString(m))
	}
}

func TestResizeNarrowTerminalKeepsFrameBounded(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	for _, size := range []tea.WindowSizeMsg{
		{Width: 120, Height: 40},
		{Width: 80, Height: 24},
		{Width: 40, Height: 12},
		{Width: 20, Height: 6},
	} {
		next, _ := m.Update(size)
		m = next.(Model)
		view := m.View()
		lines := strings.Split(view.Content, "\n")
		if len(lines) > size.Height {
			t.Fatalf("%dx%d frame has %d lines", size.Width, size.Height, len(lines))
		}
		for _, line := range lines {
			if w := lipglossWidth(line); w > size.Width {
				t.Fatalf("%dx%d line width %d too wide: %q", size.Width, size.Height, w, line)
			}
		}
		if m.nodeTable.Width() <= 0 || m.nodeTable.Height() <= 0 {
			t.Fatalf("%dx%d table not sized", size.Width, size.Height)
		}
	}
}

func TestTabCyclesViewsAndShiftTabReverses(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	if m.view != viewDashboard {
		t.Fatalf("initial view = %v", m.view)
	}
	for _, want := range []viewID{viewNodes, viewSubscriptions, viewLogs, viewSettings, viewDashboard} {
		m, _ = press(t, m, keyCode(tea.KeyTab))
		if m.view != want {
			t.Fatalf("view = %v, want %v", m.view, want)
		}
	}
	shiftTab := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	m, _ = press(t, m, shiftTab)
	if m.view != viewSettings {
		t.Fatalf("shift+tab view = %v", m.view)
	}
}

func TestQuitOnlyExitsUIIssuesNoDisconnect(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	next, cmd := press(t, m, keyRune('q'))
	if next.ctx.Err() == nil {
		t.Fatal("quit should cancel only the TUI RPC context")
	}
	if cmd == nil {
		t.Fatal("q should return tea.Quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("q command = %T", cmd())
	}
	if fake.hasCall("Disconnect") {
		t.Fatal("quitting the TUI must not disconnect the daemon")
	}
}

func TestTextInputFocusConsumesNavigationAndQuitKeys(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab)) // nodes
	m, cmd := press(t, m, keyRune('/'))
	if m.input != inputNodeFilter {
		t.Fatalf("input = %v after /", m.input)
	}
	if cmd == nil {
		t.Fatal("focus should return a cursor command")
	}
	// Typing q, j, k and t must land in the filter, not quit or navigate.
	for _, r := range []rune("qjk t") {
		m, _ = press(t, m, keyRune(r))
	}
	if m.ctx.Err() != nil {
		t.Fatal("typing q in a focused input must not quit")
	}
	if got := m.filterInput.Value(); got != "qjk t" {
		t.Fatalf("filter value = %q", got)
	}
	if m.view != viewNodes {
		t.Fatalf("typing tabless text changed view to %v", m.view)
	}
	m, _ = press(t, m, keyCode(tea.KeyEnter))
	if m.input != inputNone {
		t.Fatal("enter should blur the filter input")
	}
	if m.nodeFilter != "qjk t" {
		t.Fatalf("node filter = %q", m.nodeFilter)
	}
}

func TestFilterHidesNonMatchingNodes(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('/'))
	for _, r := range []rune("beta") {
		m, _ = press(t, m, keyRune(r))
	}
	m, _ = press(t, m, keyCode(tea.KeyEnter))
	if len(m.nodeRows) != 1 || m.nodeRows[0] != "n2" {
		t.Fatalf("filtered rows = %v", m.nodeRows)
	}
	view := viewString(m)
	if strings.Contains(view, "Alpha") || !strings.Contains(view, "Beta") {
		t.Fatalf("filtered view wrong:\n%s", view)
	}
}

func TestSortCyclesAndLatencyOrdering(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m, _ = press(t, m, keyCode(tea.KeyTab))
	if m.nodeSort != sortActiveName {
		t.Fatalf("initial sort = %v", m.nodeSort)
	}
	m, _ = press(t, m, keyRune('S'))
	if m.nodeSort != sortName {
		t.Fatalf("sort = %v", m.nodeSort)
	}
	m, _ = press(t, m, keyRune('S'))
	if m.nodeSort != sortHealth {
		t.Fatalf("sort = %v", m.nodeSort)
	}
	m, _ = press(t, m, keyRune('S'))
	if m.nodeSort != sortLatency {
		t.Fatalf("sort = %v", m.nodeSort)
	}
	if got := strings.Join(m.nodeRows, ","); got != "n1,n2,n3" {
		t.Fatalf("latency-sorted rows = %s", got)
	}
}

func TestSelectNodeRunsAsyncCommand(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m.nodeTable.SetCursor(1)
	m, cmd := press(t, m, keyRune('s'))
	if m.busy != true {
		t.Fatal("select should mark an operation busy")
	}
	if cmd == nil {
		t.Fatal("select should return an RPC command")
	}
	m = settle(t, m, cmd)
	if len(fake.selectNodeIDs) != 1 || fake.selectNodeIDs[0] != "n2" {
		t.Fatalf("selected ids = %v", fake.selectNodeIDs)
	}
	if m.busy {
		t.Fatal("operation should be finished")
	}
}

func TestEnableDisableNode(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m.nodeTable.SetCursor(0)
	m, cmd := press(t, m, keyRune('e'))
	m = settle(t, m, cmd)
	if !fake.hasCall("DisableNode:n1") {
		t.Fatalf("expected disable call, got %v", fake.calls)
	}
	m.nodeTable.SetCursor(2)
	m, cmd = press(t, m, keyRune('e'))
	m = settle(t, m, cmd)
	if !fake.hasCall("EnableNode:n3") {
		t.Fatalf("expected enable call, got %v", fake.calls)
	}
}

func TestNodeDetailLoadsViewport(t *testing.T) {
	detail := &kurclv1.NodeDetail{
		Summary: testSnapshot().GetNodes()[1],
		Connection: &kurclv1.NodeConnection{
			Protocol:      kurclv1.Protocol_PROTOCOL_VLESS,
			Server:        "alpha.example",
			Port:          443,
			Transport:     kurclv1.Transport_TRANSPORT_XHTTP,
			Security:      kurclv1.SecurityMode_SECURITY_MODE_REALITY,
			ServerName:    "alpha.example",
			AllowInsecure: true,
			Warnings:      []string{"insecure skip-cert-verify"},
		},
		Checks: []*kurclv1.HealthCheckResult{
			{Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, State: kurclv1.HealthState_HEALTH_STATE_HEALTHY, LatencyMs: proto.Float64(21), StatusCode: 204, At: testSnapshot().GetNodes()[0].GetLastChecked()},
			{Check: kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, State: kurclv1.HealthState_HEALTH_STATE_UNKNOWN},
		},
	}
	fake := &fakeClient{snapshotResp: testSnapshot(), nodeDetails: map[string]*kurclv1.NodeDetail{"n2": detail}}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m.nodeTable.SetCursor(1)
	m, cmd := press(t, m, keyCode(tea.KeyEnter))
	if !m.showDetail {
		t.Fatal("enter should open node detail")
	}
	if cmd == nil {
		t.Fatal("detail should issue GetNode when not cached")
	}
	m = settle(t, m, cmd)
	view := viewString(m)
	for _, want := range []string{"Beta", "REALITY", "vpn", "fallback", "certificate verification is disabled"} {
		if !strings.Contains(view, want) {
			t.Errorf("detail missing %q:\n%s", want, view)
		}
	}
}

func TestAddNodeURIInput(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('a'))
	if m.input != inputNodeURI {
		t.Fatalf("input = %v", m.input)
	}
	for _, r := range []rune("vless://example") {
		m, _ = press(t, m, keyRune(r))
	}
	m, cmd := press(t, m, keyCode(tea.KeyEnter))
	m = settle(t, m, cmd)
	if len(fake.addNodeURIs) != 1 || fake.addNodeURIs[0] != "vless://example" {
		t.Fatalf("add node URIs = %v", fake.addNodeURIs)
	}
}

func TestSubscriptionAddFlowURLThenName(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab)) // subscriptions
	if m.view != viewSubscriptions {
		t.Fatalf("view = %v", m.view)
	}
	m, _ = press(t, m, keyRune('a'))
	if m.input != inputSubURL {
		t.Fatalf("input = %v", m.input)
	}
	for _, r := range []rune("https://provider.example/sub") {
		m, _ = press(t, m, keyRune(r))
	}
	m, _ = press(t, m, keyCode(tea.KeyEnter))
	if m.input != inputSubName || m.subField != 1 {
		t.Fatalf("after URL enter: input=%v field=%d", m.input, m.subField)
	}
	for _, r := range []rune("Provider B") {
		m, _ = press(t, m, keyRune(r))
	}
	m, cmd := press(t, m, keyCode(tea.KeyEnter))
	m = settle(t, m, cmd)
	if len(fake.addSubscriptionReqs) != 1 {
		t.Fatalf("add subscription requests = %d", len(fake.addSubscriptionReqs))
	}
	req := fake.addSubscriptionReqs[0]
	if req.GetUrl() != "https://provider.example/sub" || req.GetName() != "Provider B" {
		t.Fatalf("request = %+v", req)
	}
}

func TestRemoveSubscriptionRequiresConfirmation(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('d'))
	if m.confirm == nil || m.confirm.kind != confirmRemoveSubscription {
		t.Fatal("d should open remove confirmation")
	}
	if fake.hasCall("RemoveSubscription") {
		t.Fatal("removal must wait for confirmation")
	}
	m, cmd := press(t, m, keyRune('n'))
	if m.confirm != nil || cmd != nil {
		t.Fatal("n should cancel confirmation")
	}
	m, _ = press(t, m, keyRune('d'))
	m, cmd = press(t, m, keyRune('y'))
	m = settle(t, m, cmd)
	if len(fake.removeSubscriptionIDs) != 1 || fake.removeSubscriptionIDs[0] != "s1" {
		t.Fatalf("removed IDs = %v", fake.removeSubscriptionIDs)
	}
}

func TestRefreshProgressUsesRealCounters(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, cmd := press(t, m, keyRune('r'))
	if !m.busy {
		t.Fatal("refresh should be busy")
	}
	msgs := execCmd(cmd)
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if len(fake.refreshStreams) != 1 {
		t.Fatalf("refresh streams = %d", len(fake.refreshStreams))
	}
	stream := fake.refreshStreams[0]
	stream.send(&kurclv1.RefreshEvent{Progress: &kurclv1.Progress{Completed: 0, Total: 4}})
	next, recvCmd := m.Update(recvRefreshEventCmd(m.opID, stream)())
	m = next.(Model)
	if recvCmd == nil {
		t.Fatal("non-done refresh event should schedule the next Recv")
	}
	if m.opCompleted != 0 || m.opTotal != 4 {
		t.Fatalf("progress = %d/%d", m.opCompleted, m.opTotal)
	}
	stream.send(&kurclv1.RefreshEvent{Progress: &kurclv1.Progress{Completed: 3, Total: 4}})
	next, _ = m.Update(recvRefreshEventCmd(m.opID, stream)())
	m = next.(Model)
	if m.opCompleted != 3 || m.opTotal != 4 {
		t.Fatalf("progress = %d/%d", m.opCompleted, m.opTotal)
	}
	if !strings.Contains(viewString(m), "3/4") {
		t.Fatalf("busy line should show real counters:\n%s", viewString(m))
	}
	stream.send(&kurclv1.RefreshEvent{
		Progress: &kurclv1.Progress{Completed: 4, Total: 4},
		Done:     true,
		Subscription: &kurclv1.Subscription{
			Id: "s1", Name: "Provider A", Enabled: true, NodeCount: 4,
		},
	})
	next, _ = m.Update(recvRefreshEventCmd(m.opID, stream)())
	m = next.(Model)
	if m.busy {
		t.Fatal("done event should finish refresh")
	}
	if m.subs[0].GetNodeCount() != 4 {
		t.Fatalf("subscription node count = %d", m.subs[0].GetNodeCount())
	}
}

func TestTestStreamUpdatesHealthAndFinishes(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, cmd := press(t, m, keyRune('T'))
	msgs := execCmd(cmd)
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if len(fake.testRequests) != 1 || !fake.testRequests[0].GetAll() {
		t.Fatalf("test request = %+v", fake.testRequests)
	}
	stream := fake.testStreams[0]
	at := timestamppb.New(time.Unix(1_800_000_100, 0))
	stream.send(&kurclv1.TestEvent{
		NodeId:   "n3",
		Check:    kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		Progress: &kurclv1.Progress{Completed: 1, Total: 3},
		Result: &kurclv1.HealthCheckResult{
			NodeId: "n3", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
			State: kurclv1.HealthState_HEALTH_STATE_HEALTHY, At: at,
			LatencyMs: proto.Float64(13), StatusCode: 204,
		},
	})
	next, recv := m.Update(recvTestEventCmd(m.opID, stream)())
	m = next.(Model)
	if recv == nil {
		t.Fatal("non-done test event should schedule the next Recv")
	}
	if m.opCompleted != 1 || m.opTotal != 3 {
		t.Fatalf("progress = %d/%d", m.opCompleted, m.opTotal)
	}
	if n := m.nodeByID("n3"); n.GetHealth() != kurclv1.HealthState_HEALTH_STATE_HEALTHY || n.GetLatencyMs() != 13 {
		t.Fatalf("node health not updated: %+v", n)
	}
	stream.send(&kurclv1.TestEvent{Done: true, Progress: &kurclv1.Progress{Completed: 3, Total: 3}})
	next, _ = m.Update(recvTestEventCmd(m.opID, stream)())
	m = next.(Model)
	if m.busy {
		t.Fatal("done test event should finish operation")
	}
}

func TestEventGapTriggersResyncSnapshot(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	if m.eventStream == nil {
		t.Fatal("expected event stream")
	}
	ev := &kurclv1.Event{Sequence: 20, SnapshotId: "snap-1", Payload: &kurclv1.Event_StatusChanged{StatusChanged: testSnapshot().GetStatus()}}
	m.lastEventSeq = 10
	next, cmd := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: ev})
	m = next.(Model)
	if m.connection != connReconnecting {
		t.Fatalf("connection = %v after gap", m.connection)
	}
	if !strings.Contains(m.errorMsg, "gap") {
		t.Fatalf("error = %q", m.errorMsg)
	}
	if cmd == nil {
		t.Fatal("gap should trigger a snapshot command")
	}
	msgs := execCmd(cmd)
	if len(msgs) != 1 {
		t.Fatalf("resync messages = %d", len(msgs))
	}
	if _, ok := msgs[0].(snapshotMsg); !ok {
		t.Fatalf("resync command = %T", msgs[0])
	}
	if !fake.hasCall("Snapshot") {
		t.Fatal("resync should call Snapshot")
	}
}

func TestEventStreamErrorSchedulesVisibleReconnect(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	next, cmd := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, err: status.Error(codes.Unavailable, "daemon restarting")})
	m = next.(Model)
	if m.connection != connReconnecting {
		t.Fatalf("connection = %v", m.connection)
	}
	if !strings.Contains(m.errorMsg, "Unavailable") {
		t.Fatalf("error = %q", m.errorMsg)
	}
	if cmd == nil {
		t.Fatal("stream error should schedule a reconnect tick")
	}
	if _, ok := cmd().(reconnectTickMsg); !ok {
		t.Fatalf("reconnect command = %T", cmd())
	}
	view := viewString(m)
	if !strings.Contains(view, "RECONNECTING") || !strings.Contains(view, "Unavailable") {
		t.Fatalf("reconnect state not visible:\n%s", view)
	}
}

func TestReconnectTickResnapshots(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m.eventStream.Close()
	m.eventStream = nil
	m.connection = connReconnecting
	m.reconnectScheduled = true
	next, cmd := m.Update(reconnectTickMsg{attempt: 1})
	m = next.(Model)
	if m.reconnectScheduled {
		t.Fatal("tick should clear scheduled flag")
	}
	msgs := execCmd(cmd)
	if len(msgs) != 1 {
		t.Fatalf("tick messages = %d", len(msgs))
	}
	if _, ok := msgs[0].(snapshotMsg); !ok {
		t.Fatalf("tick command = %T", msgs[0])
	}
}

func TestSnapshotErrorShowsOfflineAndRetries(t *testing.T) {
	fake := &fakeClient{snapshotErr: errors.New("daemon unavailable")}
	m, _, cancel := newTestModel(t, fake)
	defer cancel()
	next, cmd := m.Update(snapshotMsg{err: fake.snapshotErr})
	m = next.(Model)
	if m.connection != connOffline {
		t.Fatalf("connection = %v", m.connection)
	}
	if m.errorMsg == "" {
		t.Fatal("error should be visible")
	}
	if cmd == nil {
		t.Fatal("failed initial snapshot should schedule retry")
	}
	if !strings.Contains(viewString(m), "OFFLINE") {
		t.Fatalf("offline state not visible:\n%s", viewString(m))
	}
}

func TestCancellationClosesInFlightOperation(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m.nodeTable.SetCursor(1)
	m, _ = press(t, m, keyRune('s'))
	if !m.busy {
		t.Fatal("expected busy")
	}
	opCtx := m.opCancel
	if opCtx == nil {
		t.Fatal("operation context missing")
	}
	m, _ = press(t, m, keyCode(tea.KeyEscape))
	if m.busy {
		t.Fatal("escape should cancel in-flight operation")
	}
	if !strings.Contains(m.statusMsg, "canceled") {
		t.Fatalf("status = %q", m.statusMsg)
	}
}

func TestStaleStreamMessagesAreDropped(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	oldGen := m.eventGen
	oldStream := m.eventStream
	m.eventGen++ // simulate a reconnect generation bump
	next, cmd := m.Update(eventMsg{gen: oldGen, stream: oldStream, event: &kurclv1.Event{Sequence: 11}})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("stale stream should not produce commands, got %T", cmd())
	}
	if m.lastEventSeq != 10 {
		t.Fatalf("stale event advanced cursor to %d", m.lastEventSeq)
	}
}

func TestLogBufferBounded(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	for i := 0; i < maxLogEntries+250; i++ {
		entry := &kurclv1.LogEntry{
			At:       timestamppb.New(time.Unix(1_800_000_000+int64(i), 0)),
			Level:    kurclv1.LogLevel_LOG_LEVEL_INFO,
			Source:   "core",
			Message:  "log line",
			Sequence: uint64(i + 1),
		}
		m.appendLog(entry)
	}
	if len(m.logs) != maxLogEntries {
		t.Fatalf("log buffer = %d, want %d", len(m.logs), maxLogEntries)
	}
	if m.lastLogSeq != uint64(maxLogEntries+250) {
		t.Fatalf("last log seq = %d", m.lastLogSeq)
	}
	m.rebuildLogs()
	if m.logsViewport.TotalLineCount() == 0 {
		t.Fatal("logs viewport should have content")
	}
}

func TestLogPauseFollowLevelAndSearch(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m.appendLog(&kurclv1.LogEntry{Level: kurclv1.LogLevel_LOG_LEVEL_INFO, Source: "daemon", Message: "connected to node", Sequence: 11})
	m.appendLog(&kurclv1.LogEntry{Level: kurclv1.LogLevel_LOG_LEVEL_ERROR, Source: "core", Message: "handshake failed", Sequence: 12})
	m.appendLog(&kurclv1.LogEntry{Level: kurclv1.LogLevel_LOG_LEVEL_DEBUG, Source: "core", Message: "noise", Sequence: 13})
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab)) // logs
	if m.view != viewLogs {
		t.Fatalf("view = %v", m.view)
	}
	m, _ = press(t, m, keyRune('p'))
	if !m.logsPaused {
		t.Fatal("p should pause log updates")
	}
	m.appendLog(&kurclv1.LogEntry{Level: kurclv1.LogLevel_LOG_LEVEL_INFO, Source: "daemon", Message: "while paused", Sequence: 14})
	if len(m.logs) != 4 {
		t.Fatalf("paused log buffer = %d", len(m.logs))
	}
	m, _ = press(t, m, keyRune('f'))
	if m.logsPaused || !m.logsFollow {
		t.Fatal("f should resume follow")
	}
	// Level filter is a minimum level: cycle to INFO+, then WARN+.
	m, _ = press(t, m, keyRune('l'))
	if m.logLevel != kurclv1.LogLevel_LOG_LEVEL_DEBUG {
		t.Fatalf("level = %v", m.logLevel)
	}
	if view := viewString(m); !strings.Contains(view, "noise") {
		t.Fatalf("DEBUG filter should include DEBUG lines:\n%s", view)
	}
	m, _ = press(t, m, keyRune('l'))
	if m.logLevel != kurclv1.LogLevel_LOG_LEVEL_INFO {
		t.Fatalf("level = %v", m.logLevel)
	}
	if view := viewString(m); strings.Contains(view, "noise") || !strings.Contains(view, "handshake failed") {
		t.Fatalf("INFO filter should hide DEBUG and keep ERROR:\n%s", view)
	}
	m, _ = press(t, m, keyRune('l'))
	if m.logLevel != kurclv1.LogLevel_LOG_LEVEL_WARN {
		t.Fatalf("level = %v", m.logLevel)
	}
	view := viewString(m)
	if strings.Contains(view, "connected to node") || !strings.Contains(view, "handshake failed") {
		t.Fatalf("WARN filter should hide INFO and keep ERROR:\n%s", view)
	}
	m, _ = press(t, m, keyRune('/'))
	for _, r := range []rune("handshake") {
		m, _ = press(t, m, keyRune(r))
	}
	m, _ = press(t, m, keyCode(tea.KeyEnter))
	view = viewString(m)
	if !strings.Contains(view, "handshake failed") || strings.Contains(view, "noise") {
		t.Fatalf("search filter wrong:\n%s", view)
	}
}

func TestTrafficRateUsesCumulativeCounters(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	t0 := time.Unix(1_800_000_000, 0)
	m.applyTraffic(&kurclv1.TrafficSample{At: timestamppb.New(t0), UpBytes: 1000, DownBytes: 5000, ActiveConnections: 2})
	s1 := &kurclv1.TrafficSample{At: timestamppb.New(t0.Add(2 * time.Second)), UpBytes: 1200, DownBytes: 5400, ActiveConnections: 3}
	m.applyTraffic(s1)
	if !m.trafficValid {
		t.Fatal("monotonic counters should produce a rate")
	}
	if m.upRate != 100 || m.downRate != 200 {
		t.Fatalf("rate = %.1f/%.1f", m.upRate, m.downRate)
	}
	view := viewString(m)
	if !strings.Contains(view, "100 B/s") || !strings.Contains(view, "200 B/s") {
		t.Fatalf("rate not rendered:\n%s", view)
	}
	// Counter reset must not render a negative or fabricated rate.
	m.applyTraffic(&kurclv1.TrafficSample{At: timestamppb.New(t0.Add(4 * time.Second)), UpBytes: 10, DownBytes: 20, ActiveConnections: 0})
	if m.trafficValid || m.upRate != 0 || m.downRate != 0 {
		t.Fatalf("reset counters should invalidate rate: %.1f/%.1f", m.upRate, m.downRate)
	}
	if !strings.Contains(viewString(m), "cumulative counters") {
		t.Fatalf("reset state should be labeled:\n%s", viewString(m))
	}
}

func TestSettingsLoadsConfigAndShowsCapabilities(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	for i := 0; i < 4; i++ {
		m, _ = press(t, m, keyCode(tea.KeyTab))
	}
	if m.view != viewSettings {
		t.Fatalf("view = %v", m.view)
	}
	m, cmd := press(t, m, keyRune('r'))
	msgs := execCmd(cmd)
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if !fake.hasCall("GetConfig") {
		t.Fatal("settings should load config")
	}
	view := viewString(m)
	for _, want := range []string{"127.0.0.1:1080", "active 10s", "median", "protocol VLESS: supported", "TUIC: unsupported", "streams: traffic=yes logs=yes"} {
		if !strings.Contains(view, want) {
			t.Errorf("settings missing %q:\n%s", want, view)
		}
	}
}

func TestReloadConfigRequiresConfirmation(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	for i := 0; i < 4; i++ {
		m, _ = press(t, m, keyCode(tea.KeyTab))
	}
	m, _ = press(t, m, keyRune('L'))
	if m.confirm == nil || m.confirm.kind != confirmReloadConfig {
		t.Fatal("L should ask for confirmation")
	}
	m, cmd := press(t, m, keyRune('y'))
	m = settle(t, m, cmd)
	if len(fake.reloadConfigYAMLs) != 1 || fake.reloadConfigYAMLs[0] != "" {
		t.Fatalf("reload YAMLs = %v", fake.reloadConfigYAMLs)
	}
}

func TestDashboardConnectDisconnectConfirmation(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, cmd := press(t, m, keyRune('c'))
	m = settle(t, m, cmd)
	if !fake.hasCall("Connect") {
		t.Fatalf("connect not called: %v", fake.calls)
	}
	m, _ = press(t, m, keyRune('x'))
	if m.confirm == nil || m.confirm.kind != confirmDisconnect {
		t.Fatal("x should ask before disconnecting")
	}
	m, cmd = press(t, m, keyRune('y'))
	m = settle(t, m, cmd)
	if !fake.hasCall("Disconnect") {
		t.Fatalf("disconnect not called: %v", fake.calls)
	}
}

func TestHelpTogglesWithoutLeavingView(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('?'))
	if !m.help.ShowAll {
		t.Fatal("? should show full help")
	}
	if m.view != viewNodes {
		t.Fatalf("help changed view to %v", m.view)
	}
	view := viewString(m)
	for _, want := range []string{"test all", "filter", "quit TUI"} {
		if !strings.Contains(view, want) {
			t.Errorf("full help missing %q:\n%s", want, view)
		}
	}
}

func TestComponentsAreRealBubblesInstances(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	// Type-level assertions keep these fields from being replaced by custom
	// renderers during refactors.
	var _ table.Model = m.nodeTable
	var _ table.Model = m.subTable
	var _ viewport.Model = m.logsViewport
	var _ viewport.Model = m.detailViewport
	var _ viewport.Model = m.configViewport
	var _ spinner.Model = m.spinner
	var _ progress.Model = m.progress
	var _ help.Model = m.help
	var _ textinput.Model = m.filterInput
	var _ textinput.Model = m.uriInput
	var _ textinput.Model = m.urlInput
	var _ textinput.Model = m.nameInput
	var _ textinput.Model = m.logSearchInput
	// The table is focused in the nodes view and has real rows.
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('j'))
	if m.nodeTable.Cursor() != 1 {
		t.Fatalf("table cursor = %d, table navigation is not integrated", m.nodeTable.Cursor())
	}
}

func TestViewUsesAltScreenAndTitle(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	v := m.View()
	if !v.AltScreen {
		t.Fatal("View must request the alternate screen")
	}
	if v.WindowTitle != "Kurcl" {
		t.Fatalf("window title = %q", v.WindowTitle)
	}
}

func TestLogStreamErrorReconnectsAndIsVisible(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	next, cmd := m.Update(logEntryMsg{gen: m.logGen, stream: m.logStream, err: status.Error(codes.Unavailable, "log broker gone")})
	m = next.(Model)
	if m.logStream != nil {
		t.Fatal("failed log stream should be cleared")
	}
	if !strings.Contains(m.logErr, "Unavailable") {
		t.Fatalf("log error = %q", m.logErr)
	}
	if cmd == nil {
		t.Fatal("log stream error should schedule a reconnect")
	}
	if _, ok := cmd().(logReconnectTickMsg); !ok {
		t.Fatalf("log reconnect command = %T", cmd())
	}
	for i := 0; i < 3; i++ {
		m, _ = press(t, m, keyCode(tea.KeyTab))
	}
	if !strings.Contains(viewString(m), "stream reconnecting") || !strings.Contains(viewString(m), "Unavailable") {
		t.Fatalf("log reconnect not visible:\n%s", viewString(m))
	}
}

func TestTrafficStreamErrorReconnectsAndIsVisible(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	next, cmd := m.Update(trafficSampleMsg{gen: m.trafficGen, stream: m.trafficStream, err: status.Error(codes.Unavailable, "traffic broker gone")})
	m = next.(Model)
	if m.trafficStream != nil {
		t.Fatal("failed traffic stream should be cleared")
	}
	if cmd == nil {
		t.Fatal("traffic stream error should schedule a reconnect")
	}
	if _, ok := cmd().(trafficReconnectTickMsg); !ok {
		t.Fatalf("traffic reconnect command = %T", cmd())
	}
	view := viewString(m)
	if !strings.Contains(view, "traffic: reconnecting") || !strings.Contains(view, "Unavailable") {
		t.Fatalf("traffic reconnect not visible:\n%s", view)
	}
}

func TestCancellationClosesProbeStream(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, cmd := press(t, m, keyRune('t'))
	for _, msg := range execCmd(cmd) {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if m.testStream == nil {
		t.Fatal("expected test stream")
	}
	stream := fake.testStreams[0]
	m, _ = press(t, m, keyCode(tea.KeyEscape))
	if m.testStream != nil {
		t.Fatal("canceling should close and clear the test stream")
	}
	select {
	case <-stream.closed:
	default:
		t.Fatal("test stream was not closed")
	}
}

func TestSubscriptionToggleEnableDisable(t *testing.T) {
	enabled := testSnapshot().GetSubscriptions()[0]
	fake := &fakeClient{
		snapshotResp:   testSnapshot(),
		disableSubResp: &kurclv1.DisableSubscriptionResponse{Subscription: &kurclv1.Subscription{Id: enabled.GetId(), Name: enabled.GetName(), Enabled: false}},
		enableSubResp:  &kurclv1.EnableSubscriptionResponse{Subscription: &kurclv1.Subscription{Id: enabled.GetId(), Name: enabled.GetName(), Enabled: true}},
	}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, cmd := press(t, m, keyRune('e'))
	m = settle(t, m, cmd)
	if !fake.hasCall("DisableSubscription:" + enabled.GetId()) {
		t.Fatalf("expected disable call: %v", fake.calls)
	}
	if m.subs[0].GetEnabled() {
		t.Fatal("subscription should be disabled in the table")
	}
	m, cmd = press(t, m, keyRune('e'))
	m = settle(t, m, cmd)
	if !fake.hasCall("EnableSubscription:" + enabled.GetId()) {
		t.Fatalf("expected enable call: %v", fake.calls)
	}
	if !m.subs[0].GetEnabled() {
		t.Fatal("subscription should be enabled in the table")
	}
}

func TestProbeUnsupportedIsVisibleAndBlocksTest(t *testing.T) {
	snap := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	snap.CoreCapabilities.Probe = &kurclv1.ProbeCapabilities{Supported: false, Reason: "core cannot prove exact status"}
	fake := &fakeClient{snapshotResp: snap}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, cmd := press(t, m, keyRune('t'))
	if cmd != nil {
		t.Fatal("unsupported probe must not issue a test RPC")
	}
	if fake.hasCall("TestNodes") {
		t.Fatal("TestNodes called despite unsupported capability")
	}
	if !strings.Contains(m.errorMsg, "probe unsupported") {
		t.Fatalf("error = %q", m.errorMsg)
	}
}

func TestRunRejectsNilClient(t *testing.T) {
	if err := Run(context.Background(), nil); err == nil {
		t.Fatal("Run(nil) should fail clearly")
	}
}

func TestPinnedCharmVersions(t *testing.T) {
	data, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		"charm.land/bubbletea/v2 v2.2.0",
		"charm.land/bubbles/v2 v2.2.2",
		"charm.land/lipgloss/v2 v2.1.1",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("go.mod missing pinned dependency %q", want)
		}
	}
}

func TestStatusAndSelectionEventsUpdateDashboard(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	status := proto.Clone(testSnapshot().GetStatus()).(*kurclv1.DaemonStatus)
	status.State = kurclv1.DaemonState_DAEMON_STATE_FAILOVER
	next, _ := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 11, SnapshotId: "snap-1", Payload: &kurclv1.Event_StatusChanged{StatusChanged: status},
	}})
	m = next.(Model)
	if got := m.status.GetState(); got != kurclv1.DaemonState_DAEMON_STATE_FAILOVER {
		t.Fatalf("state = %v", got)
	}
	if !strings.Contains(viewString(m), "FAILOVER") {
		t.Fatalf("dashboard should show FAILOVER:\n%s", viewString(m))
	}
	next, _ = m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 12, SnapshotId: "snap-1", Payload: &kurclv1.Event_SelectionChanged{SelectionChanged: &kurclv1.Selection{NodeId: "n2"}},
	}})
	m = next.(Model)
	if m.activeNodeID() != "n2" || m.status.GetSelection().GetNodeId() != "n2" {
		t.Fatalf("active node = %q selection = %+v", m.activeNodeID(), m.status.GetSelection())
	}
}

func TestChangedSnapshotIDTriggersResync(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	next, cmd := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 11, SnapshotId: "snap-other",
	}})
	m = next.(Model)
	if !strings.Contains(m.eventErr, "snapshot changed") {
		t.Fatalf("event error = %q", m.eventErr)
	}
	if cmd == nil {
		t.Fatal("snapshot id change should trigger a resnapshot")
	}
}

func TestCanceledOperationIgnoresLateResult(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('s'))
	oldOp := m.opID
	m, _ = press(t, m, keyCode(tea.KeyEscape))
	if m.busy {
		t.Fatal("expected operation canceled")
	}
	next, _ := m.Update(selectNodeResultMsg{op: oldOp, resp: &kurclv1.SelectNodeResponse{Status: testSnapshot().GetStatus()}})
	got := next.(Model)
	if got.status.GetState() != kurclv1.DaemonState_DAEMON_STATE_CONNECTED {
		// Snapshot state is unchanged either way; the meaningful assertion is
		// that the stale result did not clear the cancellation notice.
		t.Log("status accepted from stale message")
	}
	if !strings.Contains(got.statusMsg, "canceled") {
		t.Fatalf("stale result overwrote status: %q", got.statusMsg)
	}
}

func TestConfigReloadFailureIsVisibleAndKeepsConfig(t *testing.T) {
	reloadErrResp := &kurclv1.ReloadConfigResponse{Applied: false, Warnings: "validation failed; kept running config"}
	fake := &fakeClient{snapshotResp: testSnapshot(), reloadResp: reloadErrResp}
	m := loadedModel(t, fake)
	for i := 0; i < 4; i++ {
		m, _ = press(t, m, keyCode(tea.KeyTab))
	}
	m, _ = press(t, m, keyRune('L'))
	m, cmd := press(t, m, keyRune('y'))
	m = settle(t, m, cmd)
	if m.errorMsg != "" {
		t.Fatalf("applied=false with warnings should not be a hard error: %q", m.errorMsg)
	}
	if m.statusMsg != "config reload not applied" {
		t.Fatalf("status = %q", m.statusMsg)
	}
	if len(m.configWarnings) == 0 || !strings.Contains(m.configWarnings[len(m.configWarnings)-1], "validation failed") {
		t.Fatalf("warnings = %v", m.configWarnings)
	}
}

func TestDashboardReconnectAndRestartConfirmation(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, cmd := press(t, m, keyRune('R'))
	m = settle(t, m, cmd)
	if !fake.hasCall("Reconnect") {
		t.Fatalf("reconnect not called: %v", fake.calls)
	}
	if ids := fake.reconnectNodeIDs; len(ids) != 1 || ids[0] != "" {
		t.Fatalf("reconnect IDs = %v", ids)
	}
	m, _ = press(t, m, keyRune('C'))
	if m.confirm == nil || m.confirm.kind != confirmRestartCore {
		t.Fatal("C should confirm core restart")
	}
	m, cmd = press(t, m, keyRune('y'))
	m = settle(t, m, cmd)
	if !fake.hasCall("RestartCore") {
		t.Fatalf("restart core not called: %v", fake.calls)
	}
}

func TestDisconnectedStatusClearsActiveMarker(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	status := proto.Clone(testSnapshot().GetStatus()).(*kurclv1.DaemonStatus)
	status.State = kurclv1.DaemonState_DAEMON_STATE_IDLE
	status.Selection = nil
	next, _ := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 11, SnapshotId: "snap-1", Payload: &kurclv1.Event_StatusChanged{StatusChanged: status},
	}})
	m = next.(Model)
	if got := m.activeNodeID(); got != "" {
		t.Fatalf("active node = %q after nil selection", got)
	}
	for _, n := range m.nodes {
		if n.GetActive() {
			t.Fatalf("node %s still marked active", n.GetId())
		}
	}
	if strings.Contains(viewString(m), "ACTIVE") {
		t.Fatalf("dashboard still shows active marker:\n%s", viewString(m))
	}
}

func TestInProgressProbeDoesNotOverwriteCompletedHealth(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	completed := m.nodeByID("n1").GetHealth()
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_PING,
		State: kurclv1.HealthState_HEALTH_STATE_UNHEALTHY, InProgress: true,
	})
	if got := m.nodeByID("n1").GetHealth(); got != completed {
		t.Fatalf("in-progress result overwrote health: %v -> %v", completed, got)
	}
}

func TestUnimplementedLogTrafficStreamsAreMarkedUnsupported(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	next, cmd := m.Update(logEntryMsg{gen: m.logGen, stream: m.logStream, err: status.Error(codes.Unimplemented, "logs not implemented")})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("unimplemented log stream should not reconnect, got %T", cmd())
	}
	if m.capabilities.GetStreams().GetLogs() {
		t.Fatal("logs capability should be marked false")
	}
	if !strings.Contains(m.logErr, "unsupported") {
		t.Fatalf("log error = %q", m.logErr)
	}
	next, cmd = m.Update(trafficSampleMsg{gen: m.trafficGen, stream: m.trafficStream, err: status.Error(codes.Unimplemented, "traffic not implemented")})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("unimplemented traffic stream should not reconnect, got %T", cmd())
	}
	if m.capabilities.GetStreams().GetTraffic() {
		t.Fatal("traffic capability should be marked false")
	}
	if !strings.Contains(m.trafficErr, "unsupported") {
		t.Fatalf("traffic error = %q", m.trafficErr)
	}
}

func TestStaleSnapshotResponseIsIgnored(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m, _, cancel := newTestModel(t, fake)
	defer cancel()
	m.snapshotGen = 5
	m.snapshotInFlight = true
	stale := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	stale.Status.State = kurclv1.DaemonState_DAEMON_STATE_IDLE
	next, cmd := m.Update(snapshotMsg{gen: 4, resp: stale})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("stale snapshot should not produce commands, got %T", cmd())
	}
	if !m.snapshotInFlight {
		t.Fatal("stale snapshot must not clear the in-flight flag")
	}
	if m.status != nil {
		t.Fatal("stale snapshot must not overwrite status")
	}
}

func TestSnapshotFailureWithLiveEventStreamStaysConnected(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	if m.eventStream == nil {
		t.Fatal("expected event stream")
	}
	next, cmd := m.Update(snapshotMsg{err: errors.New("temporary snapshot failure")})
	m = next.(Model)
	if m.connection != connConnected {
		t.Fatalf("connection = %v; live event stream should keep it connected", m.connection)
	}
	if cmd != nil {
		t.Fatalf("should not schedule a duplicate reconnect tick, got %T", cmd())
	}
	if !strings.Contains(m.errorMsg, "snapshot") {
		t.Fatalf("error = %q", m.errorMsg)
	}
}

func TestHealthResultUpdatesCachedDetail(t *testing.T) {
	detail := &kurclv1.NodeDetail{
		Summary: testSnapshot().GetNodes()[0],
		Checks: []*kurclv1.HealthCheckResult{
			{NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, State: kurclv1.HealthState_HEALTH_STATE_UNKNOWN},
		},
	}
	fake := &fakeClient{snapshotResp: testSnapshot(), nodeDetails: map[string]*kurclv1.NodeDetail{"n1": detail}}
	m := loadedModel(t, fake)
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		State: kurclv1.HealthState_HEALTH_STATE_HEALTHY, StatusCode: 204,
		LatencyMs: proto.Float64(17), At: timestamppb.Now(),
	})
	if got := m.nodeDetails["n1"].GetChecks()[0].GetState(); got != kurclv1.HealthState_HEALTH_STATE_HEALTHY {
		t.Fatalf("cached check state = %v", got)
	}
	if !strings.Contains(viewString(m), "vpn: OK") {
		t.Fatalf("dashboard should show updated check:\n%s", viewString(m))
	}
}

func TestSubscriptionFormShiftTabReturnsToURL(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('a'))
	if m.input != inputSubURL {
		t.Fatalf("input = %v", m.input)
	}
	m, _ = press(t, m, keyCode(tea.KeyTab))
	if m.input != inputSubName {
		t.Fatalf("input = %v after tab", m.input)
	}
	shiftTab := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	m, _ = press(t, m, shiftTab)
	if m.input != inputSubURL || m.subField != 0 {
		t.Fatalf("input = %v field = %d after shift+tab", m.input, m.subField)
	}
}

func TestFailedAddSubscriptionPreservesInputAndRefocuses(t *testing.T) {
	fake := &fakeClient{
		snapshotResp: testSnapshot(),
		addSubResp:   nil,
	}
	fake.addSubResp = &kurclv1.AddSubscriptionResponse{}
	// Make the fake return an error through a custom hook.
	fake.addSubErr = errors.New("provider rejected the URL")
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('a'))
	for _, r := range []rune("https://provider.example/sub") {
		m, _ = press(t, m, keyRune(r))
	}
	m, _ = press(t, m, keyCode(tea.KeyEnter))
	m, cmd := press(t, m, keyCode(tea.KeyEnter))
	m = settle(t, m, cmd)
	if m.input != inputSubURL {
		t.Fatalf("input = %v, want URL field refocused", m.input)
	}
	if got := m.urlInput.Value(); got != "https://provider.example/sub" {
		t.Fatalf("URL input = %q, want preserved value", got)
	}
	if !strings.Contains(m.errorMsg, "add subscription") {
		t.Fatalf("error = %q", m.errorMsg)
	}
}

func TestUnimplementedTestStreamMarksProbeUnsupported(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, cmd := press(t, m, keyRune('t'))
	for _, msg := range execCmd(cmd) {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if m.testStream == nil {
		t.Fatal("expected test stream")
	}
	next, _ := m.Update(testEventMsg{op: m.opID, stream: m.testStream, err: status.Error(codes.Unimplemented, "probes not implemented")})
	m = next.(Model)
	if m.busy {
		t.Fatal("unimplemented test stream should finish the operation")
	}
	if m.capabilities.GetProbe().GetSupported() {
		t.Fatal("probe capability should be marked unsupported")
	}
	if !strings.Contains(m.errorMsg, "probe unsupported") {
		t.Fatalf("error = %q", m.errorMsg)
	}
}

func TestNodeDetailContentIsBounded(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	options := make([]*kurclv1.KeyValue, 0, 5000)
	for i := 0; i < 5000; i++ {
		options = append(options, &kurclv1.KeyValue{Key: "option", Value: strings.Repeat("x", 40)})
	}
	detail := &kurclv1.NodeDetail{
		Summary:    testSnapshot().GetNodes()[0],
		Connection: &kurclv1.NodeConnection{ProtocolOptions: options},
	}
	m.setDetailContent(detail)
	if got := len(m.detailViewport.GetContent()); got > maxDetailBytes {
		t.Fatalf("detail content = %d bytes, want <= %d", got, maxDetailBytes)
	}
	if !strings.Contains(m.detailViewport.GetContent(), "truncated") {
		t.Fatal("truncated detail should say so")
	}
}

func TestNewSnapshotIDResetsEventCursorForDaemonRestart(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	if m.lastEventSeq != 10 || m.snapshotID != "snap-1" {
		t.Fatalf("initial cursor = %d/%q", m.lastEventSeq, m.snapshotID)
	}
	restarted := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	restarted.Cursor = &kurclv1.EventCursor{Sequence: 2, SnapshotId: "snap-2"}
	next, _ := m.Update(snapshotMsg{resp: restarted})
	m = next.(Model)
	if m.snapshotID != "snap-2" || m.lastEventSeq != 2 {
		t.Fatalf("restarted cursor = %d/%q, want 2/snap-2", m.lastEventSeq, m.snapshotID)
	}
	// The next event from the restarted daemon must be accepted, not treated as
	// an old sequence.
	status := proto.Clone(testSnapshot().GetStatus()).(*kurclv1.DaemonStatus)
	status.State = kurclv1.DaemonState_DAEMON_STATE_IDLE
	next, _ = m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 3, SnapshotId: "snap-2", Payload: &kurclv1.Event_StatusChanged{StatusChanged: status},
	}})
	m = next.(Model)
	if m.status.GetState() != kurclv1.DaemonState_DAEMON_STATE_IDLE {
		t.Fatalf("post-restart event was ignored: state = %v, seq = %d", m.status.GetState(), m.lastEventSeq)
	}
}

func TestDaemonRestartRestartsLogAndTrafficStreams(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	oldLog := m.logStream
	oldTraffic := m.trafficStream
	m.appendLog(&kurclv1.LogEntry{Sequence: 100, Message: "old daemon"})
	if m.lastLogSeq != 100 {
		t.Fatalf("last log seq = %d", m.lastLogSeq)
	}
	restarted := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	restarted.Cursor = &kurclv1.EventCursor{Sequence: 1, SnapshotId: "snap-2"}
	next, cmd := m.Update(snapshotMsg{resp: restarted})
	m = next.(Model)
	for _, msg := range execCmd(cmd) {
		switch msg.(type) {
		case eventStreamReadyMsg, logStreamReadyMsg, trafficStreamReadyMsg, nodeDetailMsg:
			next, _ := m.Update(msg)
			m = next.(Model)
		}
	}
	if m.lastLogSeq != 0 {
		t.Fatalf("last log seq = %d after restart, want 0", m.lastLogSeq)
	}
	if m.logStream == oldLog || m.logStream == nil {
		t.Fatal("log stream should be recreated after daemon restart")
	}
	if m.trafficStream == oldTraffic || m.trafficStream == nil {
		t.Fatal("traffic stream should be recreated after daemon restart")
	}
}
