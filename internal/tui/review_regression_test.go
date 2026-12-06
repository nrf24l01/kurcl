package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// P1-1: a ping result must not overwrite the aggregate connectivity health.
func TestReviewPingResultDoesNotMaskConnectivityFailure(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	at := timestamppb.Now()

	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		State: kurclv1.HealthState_HEALTH_STATE_UNHEALTHY, FailureReason: "tls handshake failed", At: at,
	})
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_PING,
		State: kurclv1.HealthState_HEALTH_STATE_HEALTHY, LatencyMs: proto.Float64(12), At: at,
	})
	n := m.nodeByID("n1")
	if got := n.GetHealth(); got != kurclv1.HealthState_HEALTH_STATE_UNHEALTHY {
		t.Fatalf("aggregate health = %v after ping success, want UNHEALTHY", got)
	}
	if n.GetLatencyMs() != 12 {
		t.Fatalf("ping latency = %v, want 12", n.GetLatencyMs())
	}
	if !strings.Contains(n.GetHealthReason(), "tls handshake failed") {
		t.Fatalf("health reason = %q", n.GetHealthReason())
	}

	// A healthy primary connectivity check makes the aggregate healthy.
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		State: kurclv1.HealthState_HEALTH_STATE_HEALTHY, At: at,
	})
	if got := n.GetHealth(); got != kurclv1.HealthState_HEALTH_STATE_HEALTHY {
		t.Fatalf("aggregate health = %v after primary success", got)
	}
	if n.GetHealthReason() != "" {
		t.Fatalf("healthy node kept reason %q", n.GetHealthReason())
	}

	// Primary failure with fallback success is DEGRADED, matching the daemon.
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		State: kurclv1.HealthState_HEALTH_STATE_UNHEALTHY, FailureReason: "primary down", At: at,
	})
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT,
		State: kurclv1.HealthState_HEALTH_STATE_HEALTHY, At: at,
	})
	if got := n.GetHealth(); got != kurclv1.HealthState_HEALTH_STATE_DEGRADED {
		t.Fatalf("aggregate health = %v after fallback-only success, want DEGRADED", got)
	}
}

// P1-2: a snapshot response captured before a live event must not revert newer
// event state for the same snapshot generation.
func TestReviewSnapshotInFlightDoesNotRevertNewerEventState(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	if m.eventStream == nil {
		t.Fatal("expected event stream")
	}
	older := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	older.Nodes[0].Name = "stale-snapshot-name"

	idle := proto.Clone(testSnapshot().GetStatus()).(*kurclv1.DaemonStatus)
	idle.State = kurclv1.DaemonState_DAEMON_STATE_IDLE
	next, _ := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 11, SnapshotId: "snap-1", Payload: &kurclv1.Event_StatusChanged{StatusChanged: idle},
	}})
	m = next.(Model)
	if got := m.status.GetState(); got != kurclv1.DaemonState_DAEMON_STATE_IDLE {
		t.Fatalf("event state = %v", got)
	}

	next, _ = m.Update(snapshotMsg{resp: older})
	m = next.(Model)
	if got := m.status.GetState(); got != kurclv1.DaemonState_DAEMON_STATE_IDLE {
		t.Fatalf("stale snapshot reverted state to %v; want IDLE", got)
	}
	if m.lastEventSeq != 11 {
		t.Fatalf("cursor regressed to %d", m.lastEventSeq)
	}
	if got := m.nodeByID("n1").GetName(); got != "Alpha" {
		t.Fatalf("stale snapshot replaced node list: name = %q", got)
	}
}

// P1-3: entering the Logs view must render entries buffered while another view
// was active.
func TestReviewLogsViewShowsBufferedLogsOnSwitch(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.appendLog(&kurclv1.LogEntry{
		At: timestamppb.Now(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
		Source: "core", Message: "buffered-on-dashboard", Sequence: 11,
	})
	for i := 0; i < 3; i++ {
		m, _ = press(t, m, keyCode(tea.KeyTab))
	}
	if m.view != viewLogs {
		t.Fatalf("view = %v", m.view)
	}
	if !strings.Contains(viewString(m), "buffered-on-dashboard") {
		t.Fatalf("logs view did not render buffered entry:\n%s", viewString(m))
	}
}

// P1-4: untrusted daemon strings must not inject terminal escape sequences.
func TestReviewTerminalEscapesAreSanitized(t *testing.T) {
	evil := "evil\x1b]0;pwned\x07node\x1b[31mred\x9b2J\u202Egnp"
	snap := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	snap.Nodes[0].Name = evil
	snap.Nodes[0].HealthReason = evil
	snap.Nodes[0].Warnings = []string{evil}
	snap.Subscriptions[0].Name = evil
	snap.Subscriptions[0].RedactedUrl = evil
	snap.Subscriptions[0].LastError = evil
	snap.Status.LastError = evil
	snap.Status.AppVersion = evil
	snap.Status.ConfigPath = evil
	snap.CoreCapabilities.Protocols[0].Reason = evil
	fake := &fakeClient{
		snapshotResp: snap,
		configResp: &kurclv1.GetConfigResponse{
			Yaml: "name: " + evil + "\nlogging:\n  level: info\n", Path: evil, Warnings: []string{evil},
		},
	}
	m := loadedModel(t, fake)
	m.appendLog(&kurclv1.LogEntry{
		At: timestamppb.Now(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
		Source: evil, Message: evil, Fields: map[string]string{"k": evil}, Sequence: 11,
	})
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		State: kurclv1.HealthState_HEALTH_STATE_UNHEALTHY, FailureReason: evil, At: timestamppb.Now(),
	})

	assertSafe := func(label, content string) {
		t.Helper()
		for _, bad := range []string{"\x1b]", "\x07", "\x9b", "\u202e", "\x1b[31m"} {
			if strings.Contains(content, bad) {
				t.Fatalf("%s still contains unsafe sequence %q:\n%q", label, bad, content)
			}
		}
	}
	assertSafe("dashboard", viewString(m))

	m, _ = press(t, m, keyCode(tea.KeyTab))
	assertSafe("nodes", viewString(m))

	m, _ = press(t, m, keyCode(tea.KeyEnter))
	m = settle(t, m, nil)
	assertSafe("detail", viewString(m))

	m, _ = press(t, m, keyCode(tea.KeyTab))
	assertSafe("subscriptions", viewString(m))

	m, _ = press(t, m, keyCode(tea.KeyTab))
	assertSafe("logs", viewString(m))

	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, cmd := press(t, m, keyRune('r'))
	m = settle(t, m, cmd)
	assertSafe("settings", viewString(m))

	// The text itself is still visible; only terminal controls were removed.
	if !strings.Contains(viewString(m), "evil") {
		t.Fatalf("sanitizer removed the plain text too:\n%s", viewString(m))
	}
}

// P2-2: a changed snapshot id or ResyncRequired must be honored even when its
// sequence is not newer than the last seen sequence.
func TestReviewSnapshotIDChangeWithLowerSequenceTriggersResync(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	status := proto.Clone(testSnapshot().GetStatus()).(*kurclv1.DaemonStatus)
	status.State = kurclv1.DaemonState_DAEMON_STATE_IDLE
	next, cmd := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 5, SnapshotId: "snap-2", Payload: &kurclv1.Event_StatusChanged{StatusChanged: status},
	}})
	m = next.(Model)
	if m.connection != connReconnecting {
		t.Fatalf("connection = %v, want RECONNECTING after snapshot id change", m.connection)
	}
	if !strings.Contains(m.errorMsg, "snapshot changed") {
		t.Fatalf("error = %q", m.errorMsg)
	}
	if cmd == nil {
		t.Fatal("snapshot id change should request a resnapshot")
	}
	msgs := execCmd(cmd)
	if len(msgs) != 1 {
		t.Fatalf("resync messages = %d", len(msgs))
	}
	if _, ok := msgs[0].(snapshotMsg); !ok {
		t.Fatalf("resync command = %T", msgs[0])
	}
}

func TestReviewResyncRequiredWithLowerSequenceTriggersResync(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	next, cmd := m.Update(eventMsg{gen: m.eventGen, stream: m.eventStream, event: &kurclv1.Event{
		Sequence: 5, SnapshotId: "snap-1",
		Payload: &kurclv1.Event_ResyncRequired{ResyncRequired: &kurclv1.ResyncRequired{Reason: "overflow"}},
	}})
	m = next.(Model)
	if m.connection != connReconnecting {
		t.Fatalf("connection = %v", m.connection)
	}
	if cmd == nil {
		t.Fatal("ResyncRequired should request a resnapshot")
	}
}

// P2-1: TrafficSample bytes are deltas since the previous sample, not
// cumulative totals.
func TestReviewTrafficDeltaSemantics(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	t0 := time.Unix(1_800_000_000, 0)
	m.applyTraffic(&kurclv1.TrafficSample{At: timestamppb.New(t0), UpBytes: 100, DownBytes: 200, ActiveConnections: 2})
	if m.trafficUpTotal != 100 || m.trafficDownTotal != 200 {
		t.Fatalf("totals = %d/%d after first sample", m.trafficUpTotal, m.trafficDownTotal)
	}
	m.applyTraffic(&kurclv1.TrafficSample{At: timestamppb.New(t0.Add(time.Second)), UpBytes: 50, DownBytes: 100, ActiveConnections: 3})
	if m.upRate != 50 || m.downRate != 100 {
		t.Fatalf("rates = %.1f/%.1f, want 50/100 from deltas", m.upRate, m.downRate)
	}
	if m.trafficUpTotal != 150 || m.trafficDownTotal != 300 {
		t.Fatalf("totals = %d/%d, want 150/300", m.trafficUpTotal, m.trafficDownTotal)
	}
	view := viewString(m)
	if !strings.Contains(view, "50 B/s") || !strings.Contains(view, "150 B") {
		t.Fatalf("dashboard traffic wrong:\n%s", view)
	}
}

// P2-3: a failed node-detail load must be visible instead of an endless
// "loading" line.
func TestReviewDetailErrorIsVisibleNotLoading(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot(), nodeErr: errors.New("node lookup failed")}
	m := loadedModel(t, fake)
	view := viewString(m)
	if strings.Contains(view, "loading node detail") {
		t.Fatalf("dashboard still shows loading after detail error:\n%s", view)
	}
	if !strings.Contains(view, "unavailable") {
		t.Fatalf("dashboard does not show detail error:\n%s", view)
	}
}

// P2-3: a bounded periodic refresh keeps background health from going stale.
func TestReviewPeriodicRefreshRequestsSnapshot(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	before := fake.snapshotCalls
	next, cmd := m.handleRefreshTick()
	m = next.(Model)
	if cmd == nil {
		t.Fatal("refresh tick should return a command")
	}
	if !m.snapshotInFlight {
		t.Fatal("refresh tick should request a snapshot")
	}
	msg := loadSnapshotCmd(m.ctx, fake, m.snapshotGen)()
	next, _ = m.Update(msg)
	m = next.(Model)
	if fake.snapshotCalls != before+1 {
		t.Fatalf("snapshot calls = %d, want %d", fake.snapshotCalls, before+1)
	}
}

func TestReviewLogsPreserveNewlineAndTab(t *testing.T) {
	// The sanitizer preserves newline/tab for multi-line fields; Lip Gloss
	// expands tabs to spaces at render time, which is still safe.
	if got := sanitizeMultiline("line1\nline2\ttabbed"); got != "line1\nline2\ttabbed" {
		t.Fatalf("sanitizeMultiline changed allowed whitespace: %q", got)
	}
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.appendLog(&kurclv1.LogEntry{
		At: timestamppb.Now(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
		Message: "line1\nline2\ttabbed", Sequence: 11,
	})
	for i := 0; i < 3; i++ {
		m, _ = press(t, m, keyCode(tea.KeyTab))
	}
	content := viewString(m)
	if !strings.Contains(content, "line1") || !strings.Contains(content, "line2") || !strings.Contains(content, "tabbed") {
		t.Fatalf("log newline content not preserved:\n%q", content)
	}
	if strings.Index(content, "line1") > strings.Index(content, "line2") {
		t.Fatal("log newline order was not preserved")
	}
}

func TestReviewRPCErrorAndConfigAreSanitized(t *testing.T) {
	evil := "boom\x1b]2;title\x07\x9b31m"
	text := rpcErrorText(errors.New(evil))
	for _, bad := range []string{"\x1b]", "\x07", "\x9b"} {
		if strings.Contains(text, bad) {
			t.Fatalf("rpcErrorText kept %q: %q", bad, text)
		}
	}
	fake := &fakeClient{
		snapshotResp: testSnapshot(),
		configResp: &kurclv1.GetConfigResponse{
			Yaml: "core:\n  type: " + evil + "\n", Path: evil, Warnings: []string{evil},
		},
	}
	m := loadedModel(t, fake)
	for i := 0; i < 4; i++ {
		m, _ = press(t, m, keyCode(tea.KeyTab))
	}
	m, cmd := press(t, m, keyRune('r'))
	m = settle(t, m, cmd)
	content := viewString(m)
	for _, bad := range []string{"\x1b]", "\x07", "\x9b"} {
		if strings.Contains(content, bad) {
			t.Fatalf("settings kept %q:\n%q", bad, content)
		}
	}
}

func TestReviewTextInputSanitizesControlCharacters(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('a'))
	for _, r := range "vless://host\x07\x9b" {
		m, _ = press(t, m, keyRune(r))
	}
	content := viewString(m)
	if strings.Contains(content, "\x07") || strings.Contains(content, "\x9b") {
		t.Fatalf("input displayed control characters:\n%q", content)
	}
}

func TestReviewTextInputSubmissionPreservesEncodedCredentials(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('a'))
	uri := "vless://uuid:pa%40ss@host.example:443?type=xhttp&path=%2Fapi"
	for _, r := range uri {
		m, _ = press(t, m, keyRune(r))
	}
	m, cmd := press(t, m, keyCode(tea.KeyEnter))
	m = settle(t, m, cmd)
	if len(fake.addNodeURIs) != 1 || fake.addNodeURIs[0] != uri {
		t.Fatalf("submitted URI = %q, want raw %q", fake.addNodeURIs, uri)
	}
	if strings.Contains(viewString(m), "\x1b]") || strings.Contains(viewString(m), "\x07") {
		t.Fatal("typed input rendered terminal controls")
	}
}

func TestReviewSubscriptionURLNotEchoedInStatusOrLogs(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyCode(tea.KeyTab))
	m, _ = press(t, m, keyRune('a'))
	url := "https://user:supersecret@provider.example/sub"
	for _, r := range url {
		m, _ = press(t, m, keyRune(r))
	}
	m, _ = press(t, m, keyCode(tea.KeyEnter))
	m, cmd := press(t, m, keyCode(tea.KeyEnter))
	m = settle(t, m, cmd)
	if len(fake.addSubscriptionReqs) != 1 || fake.addSubscriptionReqs[0].GetUrl() != url {
		t.Fatalf("raw URL not preserved for submission: %+v", fake.addSubscriptionReqs)
	}
	if strings.Contains(m.statusMsg, "supersecret") || strings.Contains(m.errorMsg, "supersecret") {
		t.Fatalf("secret leaked into status: %q / %q", m.statusMsg, m.errorMsg)
	}
	if strings.Contains(viewString(m), "supersecret") {
		t.Fatal("secret leaked into rendered view")
	}
	for _, entry := range m.logs {
		if entry == nil {
			continue
		}
		if strings.Contains(entry.GetMessage(), "supersecret") {
			t.Fatal("secret leaked into log buffer")
		}
	}
}

// P1-1 residual: the daemon emits the aggregate connectivity outcome on both
// connectivity checks. A fallback-only node therefore arrives as
// vpn=DEGRADED, fallback=DEGRADED, not vpn=UNHEALTHY/fallback=HEALTHY.
func TestReviewRealAggregateDegradedConnectivity(t *testing.T) {
	at := timestamppb.Now()
	result := func(check kurclv1.CheckType, state kurclv1.HealthState) *kurclv1.HealthCheckResult {
		return &kurclv1.HealthCheckResult{NodeId: "n1", Check: check, State: state, At: at}
	}
	cases := []struct {
		name    string
		results []*kurclv1.HealthCheckResult
	}{
		{
			name: "real vpn degraded, fallback degraded, ping healthy",
			results: []*kurclv1.HealthCheckResult{
				result(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
				result(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
				result(kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.HealthState_HEALTH_STATE_HEALTHY),
			},
		},
		{
			name: "ping first, then real degraded pair",
			results: []*kurclv1.HealthCheckResult{
				result(kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.HealthState_HEALTH_STATE_HEALTHY),
				result(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
				result(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
			},
		},
		{
			name: "fallback degraded first, then primary failure must not erase degraded",
			results: []*kurclv1.HealthCheckResult{
				result(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
				result(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.HealthState_HEALTH_STATE_UNHEALTHY),
				result(kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.HealthState_HEALTH_STATE_HEALTHY),
			},
		},
		{
			name: "primary failure first, then fallback degraded",
			results: []*kurclv1.HealthCheckResult{
				result(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.HealthState_HEALTH_STATE_UNHEALTHY),
				result(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
			},
		},
		{
			name: "partial state: only fallback degraded",
			results: []*kurclv1.HealthCheckResult{
				result(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
			},
		},
		{
			name: "partial state: only primary degraded",
			results: []*kurclv1.HealthCheckResult{
				result(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.HealthState_HEALTH_STATE_DEGRADED),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
			for _, r := range tc.results {
				m.applyHealthResult(r)
			}
			if got := m.nodeByID("n1").GetHealth(); got != kurclv1.HealthState_HEALTH_STATE_DEGRADED {
				t.Fatalf("aggregate health = %v, want DEGRADED", got)
			}
		})
	}
}

func TestReviewPingOnlyNeverChangesAggregateHealth(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	before := m.nodeByID("n1").GetHealth()
	m.applyHealthResult(&kurclv1.HealthCheckResult{
		NodeId: "n1", Check: kurclv1.CheckType_CHECK_TYPE_PING,
		State: kurclv1.HealthState_HEALTH_STATE_UNHEALTHY, At: timestamppb.Now(),
	})
	if got := m.nodeByID("n1").GetHealth(); got != before {
		t.Fatalf("ping-only result changed aggregate health %v -> %v", before, got)
	}
}

// P1-1 residual via the real TestEvent wire shape: the daemon emits the
// aggregate outcome on both connectivity checks and real Progress counters.
func TestReviewRealTestStreamAggregateDegraded(t *testing.T) {
	orders := []struct {
		name  string
		first kurclv1.CheckType
		next  kurclv1.CheckType
	}{
		{name: "vpn then fallback", first: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, next: kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT},
		{name: "fallback then vpn", first: kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, next: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT},
	}
	for _, order := range orders {
		t.Run(order.name, func(t *testing.T) {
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
			at := timestamppb.Now()
			send := func(index, total uint32, check kurclv1.CheckType, state kurclv1.HealthState, target string) {
				t.Helper()
				ev := &kurclv1.TestEvent{
					NodeId:   "n1",
					Check:    check,
					Progress: &kurclv1.Progress{Completed: index, Total: total},
					Result: &kurclv1.HealthCheckResult{
						NodeId: "n1", Check: check, State: state, At: at,
						StatusCode: 204, Target: target, FailureReason: "",
					},
					Done: false,
				}
				next, _ := m.Update(testEventMsg{op: m.opID, stream: m.testStream, event: ev})
				m = next.(Model)
				if m.opCompleted != index || m.opTotal != total {
					t.Fatalf("progress = %d/%d, want %d/%d", m.opCompleted, m.opTotal, index, total)
				}
				if got := m.nodeByID("n1").GetHealth(); got != kurclv1.HealthState_HEALTH_STATE_DEGRADED {
					t.Fatalf("health after %s = %v, want DEGRADED", orderLabel(check), got)
				}
			}
			send(1, 3, order.first, kurclv1.HealthState_HEALTH_STATE_DEGRADED, "https://www.gstatic.com/generate_204")
			send(2, 3, order.next, kurclv1.HealthState_HEALTH_STATE_DEGRADED, "https://cp.cloudflare.com/generate_204")
			send(3, 3, kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.HealthState_HEALTH_STATE_HEALTHY, "https://www.gstatic.com/generate_204")
			next, _ := m.Update(testEventMsg{op: m.opID, stream: m.testStream, event: &kurclv1.TestEvent{
				Progress: &kurclv1.Progress{Completed: 3, Total: 3}, Done: true,
			}})
			m = next.(Model)
			if m.busy {
				t.Fatal("done event should finish the test")
			}
			if got := m.nodeByID("n1").GetHealth(); got != kurclv1.HealthState_HEALTH_STATE_DEGRADED {
				t.Fatalf("final health = %v, want DEGRADED", got)
			}
		})
	}
}

func orderLabel(check kurclv1.CheckType) string {
	switch check {
	case kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT:
		return "vpn"
	case kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT:
		return "fallback"
	default:
		return "ping"
	}
}

// M1: a log cursor beyond the daemon replay window returns resync. The TUI
// must reset to 0, show a bounded gap marker, and resubscribe once on the real
// stream instead of retrying the same stale cursor forever.
func TestReviewLogResyncResetsCursorAndResubscribes(t *testing.T) {
	fake := &fakeClient{
		snapshotResp:   testSnapshot(),
		logResyncAbove: 1024,
		logResyncErr:   status.Error(codes.Internal, "events: resync required"),
	}
	m := loadedModel(t, fake)
	if m.logStream == nil {
		t.Fatal("expected initial log stream")
	}
	m.lastEventSeq = 42
	m.lastLogSeq = 1500
	m.logsPaused = true
	m.logsFollow = false

	// The next real subscribe with the stale cursor fails with resync.
	_ = m.logStream.Close()
	m.logStream = nil
	next, _ := m.Update(watchLogsCmd(m.ctx, fake, m.logGen, 1500)())
	m = next.(Model)
	if m.lastLogSeq != 0 {
		t.Fatalf("lastLogSeq = %d, want 0 after resync", m.lastLogSeq)
	}
	if !strings.Contains(m.logErr, "resync") {
		t.Fatalf("logErr = %q", m.logErr)
	}
	if m.lastEventSeq != 42 {
		t.Fatalf("event cursor changed to %d by log resync", m.lastEventSeq)
	}
	if !m.logsPaused || m.logsFollow {
		t.Fatal("pause/follow state was not preserved")
	}
	var marker *kurclv1.LogEntry
	for _, entry := range m.logs {
		if entry != nil && entry.GetSource() == "tui" && strings.Contains(entry.GetMessage(), "resync") {
			marker = entry
			break
		}
	}
	if marker == nil {
		t.Fatal("no visible gap marker in the bounded log buffer")
	}
	if marker.GetLevel() != kurclv1.LogLevel_LOG_LEVEL_WARN {
		t.Fatalf("gap marker level = %v, want WARN", marker.GetLevel())
	}
	if !m.logReconnectScheduled {
		t.Fatal("resync should schedule a bounded reconnect")
	}

	// Reconnect tick performs a one-shot subscribe from cursor 0.
	next, cmd := m.handleLogReconnectTick(logReconnectTickMsg{attempt: 1})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("reconnect tick should subscribe")
	}
	for _, msg := range execCmd(cmd) {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if len(fake.logWatchAfters) == 0 || fake.logWatchAfters[len(fake.logWatchAfters)-1] != 0 {
		t.Fatalf("log watch cursors = %v, want last 0", fake.logWatchAfters)
	}
	if m.logStream == nil {
		t.Fatal("resubscribe did not install the real stream")
	}
	if m.logReconnectScheduled {
		t.Fatal("successful resubscribe should clear reconnect scheduling")
	}

	// A real new entry from the fresh stream is accepted and advances cursor.
	next, _ = m.Update(logEntryMsg{gen: m.logGen, stream: m.logStream, entry: &kurclv1.LogEntry{
		At: timestamppb.Now(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
		Source: "core", Message: "after-resync", Sequence: 1,
	}})
	m = next.(Model)
	if m.lastLogSeq != 1 {
		t.Fatalf("lastLogSeq = %d, want 1 after real entry", m.lastLogSeq)
	}
	if !strings.Contains(viewString(m), "after-resync") && m.view == viewLogs {
		t.Fatal("new entry not visible in logs")
	}
}

func TestReviewLogResyncDoesNotLoopOnReplayDuplicates(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.lastLogSeq = 10
	m.appendLog(&kurclv1.LogEntry{At: timestamppb.Now(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO, Message: "ten", Sequence: 10})
	m.lastLogSeq = 0 // simulated resync reset
	m.appendLog(&kurclv1.LogEntry{At: timestamppb.Now(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO, Message: "one", Sequence: 1})
	m.appendLog(&kurclv1.LogEntry{At: timestamppb.Now(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO, Message: "one-dup", Sequence: 1})
	if m.lastLogSeq != 1 {
		t.Fatalf("lastLogSeq = %d, want 1", m.lastLogSeq)
	}
	count := 0
	for _, entry := range m.logs {
		if entry.GetMessage() == "one" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("replayed duplicate accepted %d times", count)
	}
}

func TestReviewLogResyncStopsOnCancel(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	m := loadedModel(t, fake)
	m.cancel()
	m.logStream = nil
	m.logReconnectScheduled = true
	before := len(fake.logWatchAfters)
	next, cmd := m.handleLogReconnectTick(logReconnectTickMsg{attempt: 1})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("canceled TUI should not reconnect, got %T", cmd())
	}
	if len(fake.logWatchAfters) != before {
		t.Fatal("canceled TUI subscribed to logs")
	}
}

func TestReviewIsLogResyncErrorTyped(t *testing.T) {
	if !isLogResyncError(&client.RPCError{Message: "events: resync required"}) {
		t.Fatal("typed RPCError resync message not detected")
	}
	if !isLogResyncError(status.Error(codes.Internal, "events: resync required")) {
		t.Fatal("gRPC status resync message not detected")
	}
	if isLogResyncError(errors.New("permission denied")) {
		t.Fatal("unrelated error misclassified as resync")
	}
}

func TestReviewPersistentLogResyncStopsRetrying(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.lastLogSeq = 0
	m.logResyncResets = 2
	m.logStream = nil
	m.logConnecting = false
	next, cmd := m.Update(logStreamReadyMsg{
		gen: m.logGen, err: status.Error(codes.Internal, "events: resync required"),
	})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("persistent resync should stop retrying, got %T", cmd())
	}
	if m.logReconnectScheduled {
		t.Fatal("persistent resync should not schedule another reconnect")
	}
	if !strings.Contains(m.logErr, "persists") {
		t.Fatalf("logErr = %q", m.logErr)
	}
}
