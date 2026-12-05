package rpc_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/rpc/rpctest"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
	"github.com/Technik12345/kurcl/pkg/client"
)

func testNode(t *testing.T) node.Node {
	t.Helper()
	n, err := node.New("Node A", node.Connection{
		Protocol: node.ProtocolVLESS,
		Server:   "a.example.net",
		Port:     443,
		Credential: node.Credential{
			UUID:     "secret-uuid",
			Password: "secret-pass",
		},
		Transport: node.TransportOptions{
			Type:    node.TransportXHTTP,
			Host:    "cdn.example.net",
			Path:    "/x",
			Mode:    "auto",
			Headers: []node.Header{{Name: "Authorization", Value: "Bearer super-secret"}},
		},
		Security: node.SecurityOptions{
			Mode:       node.SecurityTLS,
			ServerName: "a.example.net",
			ALPN:       []string{"h2", "http/1.1"},
		},
		ProtocolOptions: node.ProtocolOptions{
			Flow:  "xtls-rprx-vision",
			Extra: map[string]string{"obfs-password": "secret-obfs", "udp": "true"},
		},
	})
	if err != nil {
		t.Fatalf("node.New: %v", err)
	}
	return n
}

func testStatus() contract.Status {
	return contract.Status{
		State:         contract.DaemonConnected,
		Desired:       storage.DesiredConnected,
		Core:          contract.CoreStatus{ID: "fake", Version: "fake-1", State: core.StateReady},
		Selection:     &contract.Selection{NodeID: "node-a", Generation: 1, SelectedAt: time.Now()},
		SOCKS5Address: "127.0.0.1:1080",
		AppVersion:    "test",
		ConfigPath:    "/tmp/config.yaml",
	}
}

func setup(t *testing.T, fake *rpctest.Fake) (*client.Client, string) {
	t.Helper()
	dir := t.TempDir()
	socketPath := dir + "/daemon.sock"
	startServer(t, socketPath, fake)
	return startClient(t, socketPath), socketPath
}

func TestDaemonNodeSubscriptionCoreConfigHandlers(t *testing.T) {
	fake := rpctest.New()
	n := testNode(t)
	fake.NodesValue = []contract.Node{{
		Node:      n,
		SourceIDs: []string{"sub-1"},
		Active:    true,
		Health: contract.Health{
			State:       selector.HealthHealthy,
			Latency:     durationPtr(24 * time.Millisecond),
			LastChecked: time.Now(),
			Checks: []contract.HealthResult{{
				NodeID: string(n.ID), Check: core.ProbeVPNConnect, State: selector.HealthHealthy,
				At: time.Now(), Duration: 20 * time.Millisecond, StatusCode: 204,
				Latency: durationPtr(24 * time.Millisecond), SamplesTotal: 1,
			}},
		},
	}}
	fake.SubscriptionsValue = []subscription.SubscriptionView{{
		ID: "sub-1", Name: "Provider", RedactedURL: "https://provider.example", Enabled: true,
		NodeCount: 1, RefreshInterval: 6 * time.Hour,
	}}
	fake.SnapshotValue = &contract.Snapshot{
		Status:           testStatus(),
		Nodes:            fake.NodesValue,
		Subscriptions:    fake.SubscriptionsValue,
		CoreCapabilities: fake.CapabilitiesValue,
		Cursor:           contract.EventCursor{Sequence: 7, SnapshotID: "snap-7"},
	}
	fake.ConfigValue = contract.ConfigView{YAML: "daemon:\n  auto_connect: true\n", Path: "/tmp/config.yaml"}

	cl, _ := setup(t, fake)
	ctx := context.Background()

	snapshot, err := cl.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snapshot.GetStatus().GetState() != kurclv1.DaemonState_DAEMON_STATE_CONNECTED {
		t.Fatalf("snapshot state = %v", snapshot.GetStatus().GetState())
	}
	if len(snapshot.GetNodes()) != 1 || snapshot.GetNodes()[0].GetName() != "Node A" {
		t.Fatalf("snapshot nodes = %+v", snapshot.GetNodes())
	}
	if snapshot.GetCursor().GetSequence() != 7 || snapshot.GetCursor().GetSnapshotId() != "snap-7" {
		t.Fatalf("cursor = %+v", snapshot.GetCursor())
	}

	status, err := cl.Status(ctx)
	if err != nil || status.GetSocks5Address() != "127.0.0.1:1080" {
		t.Fatalf("Status = %+v, %v", status, err)
	}
	if _, err := cl.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := cl.Disconnect(ctx); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if _, err := cl.Reconnect(ctx, string(n.ID)); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}

	list, err := cl.ListNodes(ctx, &kurclv1.ListNodesRequest{IncludeDisabled: true})
	if err != nil || len(list.GetNodes()) != 1 {
		t.Fatalf("ListNodes = %+v, %v", list, err)
	}
	detail, err := cl.GetNode(ctx, string(n.ID))
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	serialized, _ := protojson.Marshal(detail)
	for _, secret := range []string{"secret-uuid", "secret-pass", "secret-obfs", "Bearer super-secret"} {
		if strings.Contains(string(serialized), secret) {
			t.Fatalf("node detail leaked %q: %s", secret, serialized)
		}
	}
	options := detail.GetNode().GetConnection().GetProtocolOptions()
	redactedOption := false
	for _, option := range options {
		if option.GetKey() == "obfs-password" && option.GetValue() == "<redacted>" {
			redactedOption = true
		}
	}
	if !redactedOption {
		t.Fatalf("obfs-password was not redacted: %+v", options)
	}
	headers := detail.GetNode().GetConnection().GetHeaders()
	if len(headers) != 1 || headers[0].GetName() != "Authorization" || headers[0].GetValue() != "<redacted>" {
		t.Fatalf("authorization header was not redacted: %+v", headers)
	}
	if detail.GetNode().GetSummary().GetActive() != true {
		t.Fatalf("active node not reported")
	}

	if _, err := cl.AddNode(ctx, "vless://example"); err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	if _, err := cl.SelectNode(ctx, string(n.ID)); err != nil {
		t.Fatalf("SelectNode: %v", err)
	}
	if _, err := cl.EnableNode(ctx, string(n.ID)); err != nil {
		t.Fatalf("EnableNode: %v", err)
	}
	if _, err := cl.DisableNode(ctx, string(n.ID)); err != nil {
		t.Fatalf("DisableNode: %v", err)
	}

	subs, err := cl.ListSubscriptions(ctx)
	if err != nil || len(subs.GetSubscriptions()) != 1 {
		t.Fatalf("ListSubscriptions = %+v, %v", subs, err)
	}
	added, err := cl.AddSubscription(ctx, &kurclv1.AddSubscriptionRequest{
		Url: "https://provider.example/sub", Name: "Second", RefreshInterval: durationpb.New(time.Hour),
	})
	if err != nil || added.GetImportedNodes() != 1 {
		t.Fatalf("AddSubscription = %+v, %v", added, err)
	}
	if _, err := cl.EnableSubscription(ctx, "sub-1"); err != nil {
		t.Fatalf("EnableSubscription: %v", err)
	}
	if _, err := cl.DisableSubscription(ctx, "sub-1"); err != nil {
		t.Fatalf("DisableSubscription: %v", err)
	}
	if _, err := cl.RemoveSubscription(ctx, &kurclv1.RemoveSubscriptionRequest{SubscriptionId: "sub-1"}); err != nil {
		t.Fatalf("RemoveSubscription: %v", err)
	}

	coreStatus, err := cl.CoreStatus(ctx)
	if err != nil || coreStatus.GetStatus().GetId() != "fake" {
		t.Fatalf("CoreStatus = %+v, %v", coreStatus, err)
	}
	version, err := cl.CoreVersion(ctx)
	if err != nil || version.GetVersion() != "fake-1" {
		t.Fatalf("CoreVersion = %+v, %v", version, err)
	}
	capabilities, err := cl.CoreCapabilities(ctx)
	if err != nil || capabilities.GetCapabilities().GetMaxNodes() != 10 {
		t.Fatalf("CoreCapabilities = %+v, %v", capabilities, err)
	}
	if _, err := cl.RestartCore(ctx, true); err != nil {
		t.Fatalf("RestartCore: %v", err)
	}

	config, err := cl.GetConfig(ctx)
	if err != nil || !strings.Contains(config.GetYaml(), "auto_connect") {
		t.Fatalf("GetConfig = %+v, %v", config, err)
	}
	if reload, err := cl.ReloadConfig(ctx, ""); err != nil || !reload.GetApplied() {
		t.Fatalf("ReloadConfig = %+v, %v", reload, err)
	}

	for _, method := range []string{
		"Snapshot", "Status", "Connect", "Disconnect", "Reconnect", "ListNodes", "GetNode",
		"AddNode", "SelectNode", "EnableNode", "DisableNode", "ListSubscriptions",
		"AddSubscription", "EnableSubscription", "DisableSubscription", "RemoveSubscription",
		"CoreStatus", "CoreVersion", "CoreCapabilities", "RestartCore", "GetConfig", "ReloadConfig",
	} {
		if fake.CallCount(method) == 0 {
			t.Errorf("RPC handler did not call backend method %s", method)
		}
	}
}

func TestNodeTestAndSubscriptionRefreshProgress(t *testing.T) {
	fake := rpctest.New()
	fake.TestEvents = []contract.TestEvent{
		{NodeID: "node-a", Check: core.ProbeVPNConnect, Progress: contract.Progress{Completed: 1, Total: 3}, Result: &contract.HealthResult{NodeID: "node-a", Check: core.ProbeVPNConnect, State: selector.HealthHealthy, At: time.Now(), StatusCode: 204, SamplesTotal: 1}},
		{NodeID: "node-a", Check: core.ProbeFallbackConnect, Progress: contract.Progress{Completed: 2, Total: 3}, Result: &contract.HealthResult{NodeID: "node-a", Check: core.ProbeFallbackConnect, State: selector.HealthDegraded, At: time.Now(), StatusCode: 204, SamplesTotal: 1}},
		{NodeID: "node-a", Check: core.ProbePing, Progress: contract.Progress{Completed: 3, Total: 3}, Result: &contract.HealthResult{NodeID: "node-a", Check: core.ProbePing, State: selector.HealthHealthy, At: time.Now(), StatusCode: 204, Latency: durationPtr(18 * time.Millisecond), SamplesTotal: 3}, Done: true},
	}
	view := subscription.SubscriptionView{ID: "sub-1", Name: "Provider", RedactedURL: "https://provider.example", Enabled: true, NodeCount: 2}
	fake.RefreshEvents = []contract.RefreshEvent{
		{SubscriptionID: "sub-1", Progress: contract.Progress{Completed: 1, Total: 2}},
		{SubscriptionID: "sub-1", Progress: contract.Progress{Completed: 2, Total: 2}, Subscription: &view, Done: true},
	}
	cl, _ := setup(t, fake)
	ctx := context.Background()

	testStream, err := cl.TestNodes(ctx, &kurclv1.TestNodesRequest{
		Target: &kurclv1.TestNodesRequest_NodeId{NodeId: "node-a"},
	})
	if err != nil {
		t.Fatalf("TestNodes: %v", err)
	}
	var got []*kurclv1.TestEvent
	for {
		event, recvErr := testStream.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			t.Fatalf("test Recv: %v", recvErr)
		}
		got = append(got, event)
	}
	if len(got) != 3 {
		t.Fatalf("test events = %d, want 3", len(got))
	}
	for i, event := range got {
		if event.GetProgress().GetCompleted() != uint32(i+1) || event.GetProgress().GetTotal() != 3 {
			t.Fatalf("event %d progress = %+v", i, event.GetProgress())
		}
	}
	if !got[2].GetDone() {
		t.Fatalf("final test event is not done")
	}

	refreshStream, err := cl.RefreshSubscriptions(ctx, &kurclv1.RefreshSubscriptionsRequest{
		Target: &kurclv1.RefreshSubscriptionsRequest_All{All: true},
	})
	if err != nil {
		t.Fatalf("RefreshSubscriptions: %v", err)
	}
	var refresh []*kurclv1.RefreshEvent
	for {
		event, recvErr := refreshStream.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			t.Fatalf("refresh Recv: %v", recvErr)
		}
		refresh = append(refresh, event)
	}
	if len(refresh) != 2 || refresh[0].GetProgress().GetCompleted() != 1 || refresh[1].GetProgress().GetCompleted() != 2 {
		t.Fatalf("refresh progress = %+v", refresh)
	}
	if refresh[1].GetSubscription().GetId() != "sub-1" || !refresh[1].GetDone() {
		t.Fatalf("final refresh event = %+v", refresh[1])
	}
}

func TestNodeTestBackendSeesCancellation(t *testing.T) {
	fake := rpctest.New()
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	fake.TestFunc = func(ctx context.Context, _ contract.TestRequest, emit func(contract.TestEvent) error) error {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			canceled <- struct{}{}
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return nil
		}
	}
	cl, _ := setup(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := cl.TestNodes(ctx, &kurclv1.TestNodesRequest{Target: &kurclv1.TestNodesRequest_All{All: true}})
	if err != nil {
		t.Fatalf("TestNodes: %v", err)
	}
	<-started
	cancel()
	_, err = stream.Recv()
	if err == nil {
		t.Fatal("Recv after cancel succeeded")
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("backend did not observe client cancellation")
	}
}

// TestStreamCloseCancelsBackend proves Stream.Close cancels the server-side
// handler even when the caller's parent context stays alive (P3-1).
func TestStreamCloseCancelsBackend(t *testing.T) {
	fake := rpctest.New()
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	fake.TestFunc = func(ctx context.Context, _ contract.TestRequest, _ func(contract.TestEvent) error) error {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			canceled <- struct{}{}
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return nil
		}
	}
	cl, _ := setup(t, fake)
	// Deliberately keep the parent context alive; only Close must cancel.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := cl.TestNodes(ctx, &kurclv1.TestNodesRequest{Target: &kurclv1.TestNodesRequest_All{All: true}})
	if err != nil {
		t.Fatalf("TestNodes: %v", err)
	}
	<-started
	if err := stream.Close(); err != nil {
		t.Fatalf("stream.Close: %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("backend did not observe cancellation after stream.Close")
	}
	if ctx.Err() != nil {
		t.Fatalf("parent context was canceled by Close: %v", ctx.Err())
	}
}

// TestCoreUnavailableIsNotDaemonUnavailable proves a down core is a typed
// application error, not a daemon-unreachable transport failure (P1-4).
func TestCoreUnavailableIsNotDaemonUnavailable(t *testing.T) {
	fake := rpctest.New()
	fake.SetError("CoreStatus", core.ErrUnavailable)
	cl, _ := setup(t, fake)

	_, err := cl.CoreStatus(context.Background())
	if err == nil {
		t.Fatal("CoreStatus error = nil, want typed error")
	}
	if client.IsDaemonUnavailable(err) {
		t.Fatalf("core unavailable reported as daemon unavailable: %v", err)
	}
	if !client.IsCoreUnavailable(err) {
		t.Fatalf("IsCoreUnavailable(%v) = false", err)
	}
	var rpcErr *client.RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error = %T, want *client.RPCError", err)
	}
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_CORE_UNAVAILABLE {
		t.Fatalf("error code = %v, want CORE_UNAVAILABLE", rpcErr.Code)
	}
}

// TestNodeDetailRedactsTransportPath proves a token-bearing WS/XHTTP path is not
// echoed in node detail (P3-3).
func TestNodeDetailRedactsTransportPath(t *testing.T) {
	fake := rpctest.New()
	n, err := node.New("Tokened", node.Connection{
		Protocol:  node.ProtocolVLESS,
		Server:    "tokened.example.net",
		Port:      443,
		Transport: node.TransportOptions{Type: node.TransportWebSocket, Path: "/stream/abcdefghijklmnopqrstuvwxyz123456"},
		Security:  node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "tokened.example.net"},
	})
	if err != nil {
		t.Fatalf("node.New: %v", err)
	}
	fake.NodesValue = []contract.Node{{Node: n}}
	cl, _ := setup(t, fake)
	detail, err := cl.GetNode(context.Background(), string(n.ID))
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	if got := detail.GetNode().GetConnection().GetTransportPath(); got != "<redacted-path>" {
		t.Fatalf("transport path = %q, want <redacted-path>", got)
	}
	found := false
	for _, warning := range detail.GetNode().GetConnection().GetWarnings() {
		if strings.Contains(warning, "path redacted") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing path-redaction warning: %v", detail.GetNode().GetConnection().GetWarnings())
	}
}

// TestNodeDetailRedactionParityWithNodeRedacted proves the default RPC serializer
// does not maintain a weaker redaction policy: GetNode must equal
// node.Node.Redacted() for path, headers and protocol options, and no seeded
// secret may appear in the serialized response. This is the regression for the
// scoped re-review (docs/reports/stage-5-rereview.md).
func TestNodeDetailRedactionParityWithNodeRedacted(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string // expected redacted path
	}{
		{name: "query path", path: "/sub?id=opaque-secret-id", want: "<redacted-path>"},
		{name: "session path", path: "/p/session=sess-abcdef", want: "<redacted-path>"},
		{name: "fragment path", path: "/x#fragment-secret", want: "<redacted-path>"},
		{name: "ordinary short path preserved", path: "/api/v1", want: "/api/v1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, err := node.New("Seeded", node.Connection{
				Protocol: node.ProtocolVLESS,
				Server:   "seeded.example.net",
				Port:     443,
				Credential: node.Credential{
					UUID:     "seed-uuid-value",
					Password: "seed-password-value",
				},
				Transport: node.TransportOptions{
					Type: node.TransportWebSocket,
					Path: tc.path,
					Headers: []node.Header{
						{Name: "X-Custom", Value: "Bearer custom-token-value"},
						{Name: "X-Trace", Value: "keep-this-value"},
						{Name: "Authorization", Value: "Bearer header-secret"},
					},
				},
				Security: node.SecurityOptions{Mode: node.SecurityTLS, ServerName: "seeded.example.net"},
				ProtocolOptions: node.ProtocolOptions{
					Extra: map[string]string{
						"session":     "sess-option-secret",
						"private-key": "privkey-secret",
						"udp":         "true",
						"xhttp.mode":  "auto",
					},
				},
			})
			if err != nil {
				t.Fatalf("node.New: %v", err)
			}

			redacted := n.Redacted()

			fake := rpctest.New()
			fake.NodesValue = []contract.Node{{Node: n}}
			cl, _ := setup(t, fake)
			detail, err := cl.GetNode(context.Background(), string(n.ID))
			if err != nil {
				t.Fatalf("GetNode: %v", err)
			}
			connection := detail.GetNode().GetConnection()

			// Parity: the RPC view must equal node.Redacted() exactly.
			if got := connection.GetTransportPath(); got != redacted.Transport.Path {
				t.Fatalf("path = %q, want %q (node.Redacted parity)", got, redacted.Transport.Path)
			}
			if got := connection.GetTransportPath(); got != tc.want {
				t.Fatalf("path = %q, want %q", got, tc.want)
			}
			assertHeaderParity(t, connection.GetHeaders(), redacted.Transport.Headers)
			assertOptionParity(t, connection.GetProtocolOptions(), redacted.ProtocolOptions.Extra)

			// No seeded secret may survive anywhere in the response.
			serialized, err := protojson.Marshal(detail)
			if err != nil {
				t.Fatalf("protojson.Marshal: %v", err)
			}
			body := string(serialized)
			for _, secret := range []string{
				"opaque-secret-id", "sess-abcdef", "fragment-secret",
				"custom-token-value", "header-secret",
				"sess-option-secret", "privkey-secret",
				"seed-uuid-value", "seed-password-value",
			} {
				if strings.Contains(body, secret) {
					t.Fatalf("GetNode response leaked %q: %s", secret, body)
				}
			}
			if strings.Contains(body, "Bearer") {
				t.Fatalf("GetNode response leaked an auth scheme: %s", body)
			}

			// Useful non-secret metadata is preserved exactly.
			if !hasHeader(connection.GetHeaders(), "X-Trace", "keep-this-value") {
				t.Fatalf("non-secret header X-Trace not preserved: %v", connection.GetHeaders())
			}
			if !hasOption(connection.GetProtocolOptions(), "udp", "true") {
				t.Fatalf("non-secret option udp not preserved: %v", connection.GetProtocolOptions())
			}
			if !hasOption(connection.GetProtocolOptions(), "xhttp.mode", "auto") {
				t.Fatalf("non-secret option xhttp.mode not preserved: %v", connection.GetProtocolOptions())
			}
		})
	}
}

func assertHeaderParity(t *testing.T, got []*kurclv1.Header, want []node.Header) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("header count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].GetName() != want[i].Name || got[i].GetValue() != want[i].Value {
			t.Fatalf("header[%d] = %s:%s, want %s:%s",
				i, got[i].GetName(), got[i].GetValue(), want[i].Name, want[i].Value)
		}
	}
}

func assertOptionParity(t *testing.T, got []*kurclv1.KeyValue, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("option count = %d, want %d (%v)", len(got), len(want), got)
	}
	seen := make(map[string]string, len(got))
	for _, option := range got {
		seen[option.GetKey()] = option.GetValue()
	}
	for key, value := range want {
		if seen[key] != value {
			t.Fatalf("option %q = %q, want %q (node.Redacted parity)", key, seen[key], value)
		}
	}
}

func hasHeader(headers []*kurclv1.Header, name, value string) bool {
	for _, header := range headers {
		if header.GetName() == name && header.GetValue() == value {
			return true
		}
	}
	return false
}

func hasOption(options []*kurclv1.KeyValue, key, value string) bool {
	for _, option := range options {
		if option.GetKey() == key && option.GetValue() == value {
			return true
		}
	}
	return false
}

func TestEventReplayMultipleClientsGapAndCancellation(t *testing.T) {
	fake := rpctest.New()
	cl, socketPath := setup(t, fake)
	cl2 := startClient(t, socketPath)
	status := testStatus()
	for sequence := uint64(1); sequence <= 2; sequence++ {
		fake.PublishEvent(contract.Event{Sequence: sequence, Kind: contract.EventStatusChanged, Status: &status})
	}

	replayCtx, replayCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer replayCancel()
	replay, err := cl.WatchEvents(replayCtx, &kurclv1.WatchEventsRequest{})
	if err != nil {
		t.Fatalf("WatchEvents replay: %v", err)
	}
	for want := uint64(1); want <= 2; want++ {
		event, recvErr := replay.Recv()
		if recvErr != nil {
			t.Fatalf("replay Recv %d: %v", want, recvErr)
		}
		if event.GetSequence() != want {
			t.Fatalf("replay sequence = %d, want %d", event.GetSequence(), want)
		}
	}
	_ = replay.Close()

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	stream1, err := cl.WatchEvents(ctx1, &kurclv1.WatchEventsRequest{After: &kurclv1.EventCursor{Sequence: 2}})
	if err != nil {
		t.Fatalf("WatchEvents client 1: %v", err)
	}
	stream2, err := cl2.WatchEvents(ctx2, &kurclv1.WatchEventsRequest{After: &kurclv1.EventCursor{Sequence: 2}})
	if err != nil {
		t.Fatalf("WatchEvents client 2: %v", err)
	}
	waitWatchers(t, fake, 2)
	fake.PublishEvent(contract.Event{Sequence: 3, Kind: contract.EventStatusChanged, Status: &status})
	first, err := stream1.Recv()
	if err != nil || first.GetSequence() != 3 {
		t.Fatalf("client 1 event = %+v, %v", first, err)
	}
	second, err := stream2.Recv()
	if err != nil || second.GetSequence() != 3 {
		t.Fatalf("client 2 event = %+v, %v", second, err)
	}

	cancel1()
	if _, err := stream1.Recv(); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled client Recv error = %v, want context.Canceled", err)
	}
	fake.PublishEvent(contract.Event{Sequence: 4, Kind: contract.EventStatusChanged, Status: &status})
	third, err := stream2.Recv()
	if err != nil || third.GetSequence() != 4 {
		t.Fatalf("client 2 after other cancel = %+v, %v", third, err)
	}
}

func TestEventSequenceGapProducesResync(t *testing.T) {
	fake := rpctest.New()
	status := testStatus()
	fake.WatchEventsFunc = func(ctx context.Context, _ contract.EventCursor, _ uint32) (<-chan contract.Event, error) {
		ch := make(chan contract.Event, 2)
		ch <- contract.Event{Sequence: 3, Kind: contract.EventStatusChanged, Status: &status}
		ch <- contract.Event{Sequence: 4, Kind: contract.EventStatusChanged, Status: &status}
		close(ch)
		return ch, nil
	}
	cl, _ := setup(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stream, err := cl.WatchEvents(ctx, &kurclv1.WatchEventsRequest{})
	if err != nil {
		t.Fatalf("WatchEvents: %v", err)
	}
	resync, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv resync: %v", err)
	}
	if resync.GetResyncRequired() == nil {
		t.Fatalf("first event is not ResyncRequired: %+v", resync)
	}
	if resync.GetResyncRequired().GetLatest().GetSequence() != 3 {
		t.Fatalf("resync latest = %+v", resync.GetResyncRequired().GetLatest())
	}
	next, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv after resync: %v", err)
	}
	if next.GetSequence() != 4 || next.GetStatusChanged() == nil {
		t.Fatalf("event after resync = %+v", next)
	}
}

func TestTypedErrorsAndRedaction(t *testing.T) {
	fake := rpctest.New()
	cl, _ := setup(t, fake)

	fake.SetError("Status", fmt.Errorf("upstream failed https://user:pass@example.com/sub?token=abc password=hunter2"))
	_, err := cl.Status(context.Background())
	var rpcErr *client.RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("Status error = %v, want *client.RPCError", err)
	}
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_INTERNAL {
		t.Fatalf("error code = %v", rpcErr.Code)
	}
	for _, secret := range []string{"https://", "hunter2", "user:pass", "token=abc"} {
		if strings.Contains(rpcErr.Message, secret) {
			t.Fatalf("error message leaked %q: %s", secret, rpcErr.Message)
		}
	}

	fake.SetError("Status", nil)
	_, err = cl.GetNode(context.Background(), "missing")
	if !errors.As(err, &rpcErr) {
		t.Fatalf("GetNode error = %v, want *client.RPCError", err)
	}
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_NOT_FOUND || rpcErr.GRPCCode != codes.NotFound {
		t.Fatalf("not found mapping = code:%v grpc:%v", rpcErr.Code, rpcErr.GRPCCode)
	}
}

func TestUnsupportedTrafficAndLogsAreVisible(t *testing.T) {
	fake := rpctest.New()
	fake.MonitorCapsValue = contract.MonitorCapabilities{Traffic: false, Logs: false}
	cl, _ := setup(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	traffic, err := cl.WatchTraffic(ctx, &kurclv1.WatchTrafficRequest{})
	if err == nil {
		_, err = traffic.Recv()
	}
	var rpcErr *client.RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("WatchTraffic error = %v, want *client.RPCError", err)
	}
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_UNSUPPORTED || rpcErr.GRPCCode != codes.Unimplemented {
		t.Fatalf("traffic unsupported mapping = %+v", rpcErr)
	}

	logs, err := cl.WatchLogs(ctx, &kurclv1.WatchLogsRequest{})
	if err == nil {
		_, err = logs.Recv()
	}
	if !errors.As(err, &rpcErr) {
		t.Fatalf("WatchLogs error = %v, want *client.RPCError", err)
	}
	if rpcErr.Code != kurclv1.ErrorCode_ERROR_CODE_UNSUPPORTED || rpcErr.GRPCCode != codes.Unimplemented {
		t.Fatalf("logs unsupported mapping = %+v", rpcErr)
	}
}

func TestLogsAndTrafficStreams(t *testing.T) {
	fake := rpctest.New()
	fake.WatchLogsFunc = func(ctx context.Context, _ contract.EventCursor, _ core.LogLevel, _ string, _ bool, _ uint32) (<-chan contract.LogRecord, error) {
		ch := make(chan contract.LogRecord, 1)
		ch <- contract.LogRecord{At: time.Now(), Level: core.LogInfo, Source: "core", Message: "ready", Sequence: 1}
		close(ch)
		return ch, nil
	}
	fake.WatchTrafficFunc = func(ctx context.Context, _ time.Duration) (<-chan core.TrafficSample, error) {
		ch := make(chan core.TrafficSample, 1)
		ch <- core.TrafficSample{At: time.Now(), UpBytes: 10, DownBytes: 20, ActiveConnections: 2}
		close(ch)
		return ch, nil
	}
	cl, _ := setup(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	logs, err := cl.WatchLogs(ctx, &kurclv1.WatchLogsRequest{})
	if err != nil {
		t.Fatalf("WatchLogs: %v", err)
	}
	entry, err := logs.Recv()
	if err != nil || entry.GetMessage() != "ready" || entry.GetSequence() != 1 {
		t.Fatalf("log entry = %+v, %v", entry, err)
	}

	traffic, err := cl.WatchTraffic(ctx, &kurclv1.WatchTrafficRequest{})
	if err != nil {
		t.Fatalf("WatchTraffic: %v", err)
	}
	sample, err := traffic.Recv()
	if err != nil || sample.GetUpBytes() != 10 || sample.GetActiveConnections() != 2 {
		t.Fatalf("traffic sample = %+v, %v", sample, err)
	}
}

func durationPtr(value time.Duration) *time.Duration { return &value }

func waitWatchers(t *testing.T, fake *rpctest.Fake, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fake.WatcherCount() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("watcher count = %d, want %d", fake.WatcherCount(), want)
}
