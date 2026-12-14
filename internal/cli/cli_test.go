package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/cli"
	"github.com/nrf24l01/kurcl/pkg/client"
)

func TestCommandTreeContainsTaskCommands(t *testing.T) {
	root := cli.New(cli.Options{Client: &fakeAPI{}})
	paths := [][]string{
		{"status"}, {"connect"}, {"disconnect"}, {"reconnect"}, {"tui"},
		{"sub", "add"}, {"sub", "list"}, {"sub", "remove"}, {"sub", "enable"},
		{"sub", "disable"}, {"sub", "refresh"},
		{"nodes", "list"}, {"nodes", "show"}, {"nodes", "add"}, {"nodes", "test"},
		{"nodes", "select"}, {"nodes", "enable"}, {"nodes", "disable"},
		{"routing", "show"}, {"routing", "set"},
		{"core", "status"}, {"core", "version"}, {"core", "restart"}, {"core", "install-mihomo"},
		{"logs"}, {"traffic"}, {"config", "show"}, {"config", "reload"}, {"version"},
	}
	for _, path := range paths {
		cmd, remaining, err := root.Find(path)
		if err != nil || cmd == nil || len(remaining) != 0 || cmd.Name() != path[len(path)-1] {
			t.Errorf("command %v missing: cmd=%v remaining=%v err=%v", path, cmd, remaining, err)
		}
	}
}

func TestStatusJSONAndHuman(t *testing.T) {
	fake := &fakeAPI{snapshot: &kurclv1.GetSnapshotResponse{
		Status: &kurclv1.DaemonStatus{
			State:               kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
			DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
			Core:                &kurclv1.CoreStatus{Id: "fake", Version: "1", State: kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_READY},
			Socks5Address:       "127.0.0.1:1080",
			ConfigPath:          "/tmp/config.yaml",
			Selection:           &kurclv1.Selection{NodeId: "node-id"},
		},
		Nodes:  []*kurclv1.NodeSummary{{Id: "node-id", Name: "Node A", Active: true}},
		Cursor: &kurclv1.EventCursor{Sequence: 4, SnapshotId: "snap"},
	}}

	out, errOut, code := runCommand(t, fake, "status", "--json")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "DAEMON_STATE_CONNECTED") || !strings.Contains(out, "Node A") {
		t.Fatalf("json output = %s", out)
	}

	out, errOut, code = runCommand(t, fake, "status")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	for _, want := range []string{"State:", "CONNECTED", "SOCKS5/HTTP:", "Node A", "Selected:"} {
		if !strings.Contains(out, want) {
			t.Errorf("human output missing %q: %s", want, out)
		}
	}
}

func TestDaemonUnavailableDiagnostic(t *testing.T) {
	root := cli.New(cli.Options{
		Dial: func(context.Context, string) (client.API, error) {
			return nil, fmt.Errorf("%w: no such socket", client.ErrDaemonUnavailable)
		},
	})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"status"})
	code := cli.Execute(context.Background(), root)
	if code != 3 {
		t.Fatalf("exit = %d, want 3", code)
	}
	for _, want := range []string{"systemctl --user enable --now kurcld.service", "not reachable"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("diagnostic missing %q: %s", want, stderr.String())
		}
	}
}

func TestMissingPositionalArgumentExitsTwo(t *testing.T) {
	for _, args := range [][]string{
		{"nodes", "show"},
		{"nodes", "select"},
		{"sub", "add"},
		{"sub", "remove"},
	} {
		fake := &fakeAPI{}
		_, _, code := runCommand(t, fake, args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2 (usage)", args, code)
		}
		if len(fake.calls) != 0 {
			t.Errorf("%v made RPC calls on a usage error: %v", args, fake.calls)
		}
	}
}

func TestCoreUnavailableShowsCoreHintNotSystemctl(t *testing.T) {
	fake := &fakeAPI{coreErr: &client.RPCError{
		Code:     kurclv1.ErrorCode_ERROR_CODE_CORE_UNAVAILABLE,
		GRPCCode: codes.Unavailable,
		Message:  "core controller socket missing",
	}}
	out, errOut, code := runCommand(t, fake, "core", "status")
	if code != 4 {
		t.Fatalf("exit = %d, want 4; stdout=%s stderr=%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "core is not available") {
		t.Errorf("missing core hint: %s", errOut)
	}
	if strings.Contains(errOut, "systemctl") {
		t.Errorf("core-unavailable must not suggest restarting the daemon: %s", errOut)
	}
}

func TestSubAddUsesRPC(t *testing.T) {
	fake := &fakeAPI{addSubscription: &kurclv1.AddSubscriptionResponse{
		Subscription: &kurclv1.Subscription{
			Id: "sub-1", Name: "Provider", RedactedUrl: "https://provider.example", Enabled: true, NodeCount: 2,
		},
		ImportedNodes: 2,
	}}
	out, errOut, code := runCommand(t, fake, "sub", "add", "https://provider.example/sub?token=secret", "--name", "Provider", "--refresh-interval", "1h")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	if fake.addSubscriptionRequest == nil {
		t.Fatal("AddSubscription not called")
	}
	if fake.addSubscriptionRequest.GetUrl() != "https://provider.example/sub?token=secret" {
		t.Fatalf("url = %q", fake.addSubscriptionRequest.GetUrl())
	}
	if fake.addSubscriptionRequest.GetName() != "Provider" {
		t.Fatalf("name = %q", fake.addSubscriptionRequest.GetName())
	}
	if got := fake.addSubscriptionRequest.GetRefreshInterval().AsDuration(); got != time.Hour {
		t.Fatalf("interval = %v", got)
	}
	if strings.Contains(out, "token=secret") {
		t.Fatalf("output leaked raw URL: %s", out)
	}
	if !strings.Contains(out, "sub-1") || !strings.Contains(out, "imported 2") {
		t.Fatalf("output = %s", out)
	}
}

func TestNodeTestProgress(t *testing.T) {
	fake := &fakeAPI{testEvents: []*kurclv1.TestEvent{
		{NodeId: "node-a", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, Progress: &kurclv1.Progress{Completed: 1, Total: 2}},
		{NodeId: "node-a", Check: kurclv1.CheckType_CHECK_TYPE_PING, Progress: &kurclv1.Progress{Completed: 2, Total: 2}, Result: &kurclv1.HealthCheckResult{NodeId: "node-a", State: kurclv1.HealthState_HEALTH_STATE_HEALTHY, LatencyMs: floatPtr(18)}, Done: true},
	}}
	out, errOut, code := runCommand(t, fake, "nodes", "test", "node-a")
	if code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, errOut)
	}
	for _, want := range []string{"1/2", "2/2", "state=HEALTHY", "done"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q: %s", want, out)
		}
	}
}

func TestRefreshProgressAndFailureExit(t *testing.T) {
	fake := &fakeAPI{refreshEvents: []*kurclv1.RefreshEvent{
		{SubscriptionId: "sub-1", Progress: &kurclv1.Progress{Completed: 1, Total: 2}},
		{SubscriptionId: "sub-1", Progress: &kurclv1.Progress{Completed: 2, Total: 2}, Error: "fetch failed", Done: true},
	}}
	out, errOut, code := runCommand(t, fake, "sub", "refresh", "--all")
	if code != 4 {
		t.Fatalf("exit = %d, want 4; stderr=%s", code, errOut)
	}
	for _, want := range []string{"1/2", "2/2", "fetch failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q: %s", want, out)
		}
	}
}

func TestConnectionAndConfigCommandsUseRPC(t *testing.T) {
	fake := &fakeAPI{
		connect: &kurclv1.ConnectResponse{
			DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
			Status:              &kurclv1.DaemonStatus{State: kurclv1.DaemonState_DAEMON_STATE_CONNECTED, Core: &kurclv1.CoreStatus{}, Socks5Address: "127.0.0.1:1080"},
		},
		disconnect: &kurclv1.DisconnectResponse{
			DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED,
			Status:              &kurclv1.DaemonStatus{State: kurclv1.DaemonState_DAEMON_STATE_IDLE, Core: &kurclv1.CoreStatus{}},
		},
		config: &kurclv1.GetConfigResponse{Yaml: "daemon:\n  auto_connect: true\n", Path: "/tmp/config.yaml"},
		reload: &kurclv1.ReloadConfigResponse{Applied: true, Status: &kurclv1.DaemonStatus{State: kurclv1.DaemonState_DAEMON_STATE_IDLE}},
	}
	if _, errOut, code := runCommand(t, fake, "connect"); code != 0 {
		t.Fatalf("connect exit = %d, stderr=%s", code, errOut)
	}
	if fake.calls["Connect"] == 0 {
		t.Fatal("Connect not called")
	}
	if _, errOut, code := runCommand(t, fake, "disconnect"); code != 0 {
		t.Fatalf("disconnect exit = %d, stderr=%s", code, errOut)
	}
	if fake.calls["Disconnect"] == 0 {
		t.Fatal("Disconnect not called")
	}
	if _, errOut, code := runCommand(t, fake, "config", "show"); code != 0 {
		t.Fatalf("config show exit = %d, stderr=%s", code, errOut)
	}
	if fake.calls["GetConfig"] == 0 {
		t.Fatal("GetConfig not called")
	}
	out, errOut, code := runCommand(t, fake, "config", "reload")
	if code != 0 {
		t.Fatalf("config reload exit = %d, stderr=%s", code, errOut)
	}
	if fake.calls["ReloadConfig"] == 0 || !strings.Contains(out, "applied=true") {
		t.Fatalf("reload output = %s calls=%v", out, fake.calls)
	}
}

func TestCancellationExitCode(t *testing.T) {
	fake := &fakeAPI{logsErr: context.Canceled}
	_, _, code := runCommand(t, fake, "logs")
	if code != 130 {
		t.Fatalf("exit = %d, want 130", code)
	}
}

func TestVersionDoesNotNeedDaemon(t *testing.T) {
	root := cli.New(cli.Options{
		Version: "1.2.3",
		Commit:  "abc",
		Dial: func(context.Context, string) (client.API, error) {
			t.Fatal("version must not dial the daemon")
			return nil, nil
		},
	})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"version", "--json"})
	if code := cli.Execute(context.Background(), root); code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "1.2.3") {
		t.Fatalf("version output = %s", stdout.String())
	}
}

func TestLogsAndCompletion(t *testing.T) {
	fake := &fakeAPI{logEvents: []*kurclv1.LogEntry{
		{At: timestampNow(), Level: kurclv1.LogLevel_LOG_LEVEL_INFO, Source: "core", Message: "ready", Sequence: 1},
	}}
	out, errOut, code := runCommand(t, fake, "logs")
	if code != 0 {
		t.Fatalf("logs exit = %d, stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "ready") {
		t.Fatalf("logs output = %s", out)
	}

	root := cli.New(cli.Options{Client: &fakeAPI{}})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"completion", "bash"})
	if code := cli.Execute(context.Background(), root); code != 0 {
		t.Fatalf("completion exit = %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "bash completion") && !strings.Contains(stdout.String(), "__start_kurctctl") {
		t.Fatalf("completion output missing shell function: %s", stdout.String()[:min(200, stdout.Len())])
	}
}

func TestAllCommandsUseRPC(t *testing.T) {
	tests := []struct {
		args   []string
		method string
	}{
		{[]string{"status"}, "Snapshot"},
		{[]string{"connect"}, "Connect"},
		{[]string{"disconnect"}, "Disconnect"},
		{[]string{"reconnect"}, "Reconnect"},
		{[]string{"sub", "list"}, "ListSubscriptions"},
		{[]string{"sub", "add", "https://provider.example/sub"}, "AddSubscription"},
		{[]string{"sub", "remove", "sub-1"}, "RemoveSubscription"},
		{[]string{"sub", "enable", "sub-1"}, "EnableSubscription"},
		{[]string{"sub", "disable", "sub-1"}, "DisableSubscription"},
		{[]string{"sub", "refresh", "sub-1"}, "RefreshSubscriptions"},
		{[]string{"nodes", "list"}, "ListNodes"},
		{[]string{"nodes", "show", "node-a"}, "GetNode"},
		{[]string{"nodes", "add", "vless://example"}, "AddNode"},
		{[]string{"nodes", "test", "node-a"}, "TestNodes"},
		{[]string{"nodes", "select", "node-a"}, "SelectNode"},
		{[]string{"nodes", "enable", "node-a"}, "EnableNode"},
		{[]string{"nodes", "disable", "node-a"}, "DisableNode"},
		{[]string{"core", "status"}, "CoreStatus"},
		{[]string{"core", "version"}, "CoreVersion"},
		{[]string{"core", "restart"}, "RestartCore"},
		{[]string{"logs"}, "WatchLogs"},
		{[]string{"traffic"}, "WatchTraffic"},
		{[]string{"config", "show"}, "GetConfig"},
		{[]string{"config", "reload"}, "ReloadConfig"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, "_"), func(t *testing.T) {
			fake := &fakeAPI{}
			_, errOut, code := runCommand(t, fake, tt.args...)
			if code != 0 {
				t.Fatalf("exit = %d, stderr=%s", code, errOut)
			}
			if fake.calls[tt.method] == 0 {
				t.Fatalf("%v did not call %s; calls=%v", tt.args, tt.method, fake.calls)
			}
		})
	}
}

func runCommand(t *testing.T, fake client.API, args ...string) (string, string, int) {
	t.Helper()
	root := cli.New(cli.Options{Client: fake, Version: "test"})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	code := cli.Execute(context.Background(), root)
	return stdout.String(), stderr.String(), code
}

type fakeAPI struct {
	calls map[string]int

	snapshot   *kurclv1.GetSnapshotResponse
	connect    *kurclv1.ConnectResponse
	disconnect *kurclv1.DisconnectResponse
	reconnect  *kurclv1.ReconnectResponse
	config     *kurclv1.GetConfigResponse
	reload     *kurclv1.ReloadConfigResponse
	logsErr    error
	coreErr    error

	addSubscriptionRequest *kurclv1.AddSubscriptionRequest
	addSubscription        *kurclv1.AddSubscriptionResponse

	nodes         []*kurclv1.NodeSummary
	nodeDetail    *kurclv1.NodeDetail
	coreStatus    *kurclv1.GetCoreStatusResponse
	subscriptions []*kurclv1.Subscription
	nodeErr       error

	testEvents    []*kurclv1.TestEvent
	refreshEvents []*kurclv1.RefreshEvent
	logEvents     []*kurclv1.LogEntry
	trafficEvents []*kurclv1.TrafficSample

	routingRequest  *kurclv1.SetRoutingPolicyRequest
	routingResponse *kurclv1.SetRoutingPolicyResponse
	routingErr      error

	updateConfig   func(uint64, []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error)
	updateRevision uint64
	updateFields   []*kurclv1.ConfigFieldUpdate
}

func (f *fakeAPI) record(name string) {
	if f.calls == nil {
		f.calls = make(map[string]int)
	}
	f.calls[name]++
}

func (f *fakeAPI) Close() error { return nil }

func (f *fakeAPI) Status(context.Context) (*kurclv1.DaemonStatus, error) {
	f.record("Status")
	return f.snapshot.GetStatus(), nil
}

func (f *fakeAPI) Snapshot(context.Context) (*kurclv1.GetSnapshotResponse, error) {
	f.record("Snapshot")
	if f.snapshot == nil {
		return &kurclv1.GetSnapshotResponse{}, nil
	}
	return f.snapshot, nil
}

func (f *fakeAPI) Connect(context.Context) (*kurclv1.ConnectResponse, error) {
	f.record("Connect")
	if f.connect == nil {
		return &kurclv1.ConnectResponse{Status: &kurclv1.DaemonStatus{}}, nil
	}
	return f.connect, nil
}

func (f *fakeAPI) Disconnect(context.Context) (*kurclv1.DisconnectResponse, error) {
	f.record("Disconnect")
	if f.disconnect == nil {
		return &kurclv1.DisconnectResponse{Status: &kurclv1.DaemonStatus{}}, nil
	}
	return f.disconnect, nil
}

func (f *fakeAPI) Reconnect(context.Context, string) (*kurclv1.ReconnectResponse, error) {
	f.record("Reconnect")
	if f.reconnect == nil {
		return &kurclv1.ReconnectResponse{Status: &kurclv1.DaemonStatus{}}, nil
	}
	return f.reconnect, nil
}

func (f *fakeAPI) SetRoutingPolicy(_ context.Context, req *kurclv1.SetRoutingPolicyRequest) (*kurclv1.SetRoutingPolicyResponse, error) {
	f.record("SetRoutingPolicy")
	f.routingRequest = req
	if f.routingErr != nil {
		return nil, f.routingErr
	}
	if f.routingResponse == nil {
		return &kurclv1.SetRoutingPolicyResponse{Status: &kurclv1.DaemonStatus{}, Routing: &kurclv1.RoutingStatus{}}, nil
	}
	return f.routingResponse, nil
}

func (f *fakeAPI) ListNodes(context.Context, *kurclv1.ListNodesRequest) (*kurclv1.ListNodesResponse, error) {
	f.record("ListNodes")
	return &kurclv1.ListNodesResponse{Nodes: f.nodes}, nil
}

func (f *fakeAPI) GetNode(context.Context, string) (*kurclv1.GetNodeResponse, error) {
	f.record("GetNode")
	if f.nodeErr != nil {
		return nil, f.nodeErr
	}
	if f.nodeDetail == nil {
		return &kurclv1.GetNodeResponse{}, nil
	}
	return &kurclv1.GetNodeResponse{Node: f.nodeDetail}, nil
}

func (f *fakeAPI) AddNode(context.Context, string) (*kurclv1.AddNodeResponse, error) {
	f.record("AddNode")
	return &kurclv1.AddNodeResponse{}, nil
}

func (f *fakeAPI) SelectNode(context.Context, string) (*kurclv1.SelectNodeResponse, error) {
	f.record("SelectNode")
	return &kurclv1.SelectNodeResponse{}, nil
}

func (f *fakeAPI) EnableNode(context.Context, string) (*kurclv1.EnableNodeResponse, error) {
	f.record("EnableNode")
	return &kurclv1.EnableNodeResponse{}, nil
}

func (f *fakeAPI) DisableNode(context.Context, string) (*kurclv1.DisableNodeResponse, error) {
	f.record("DisableNode")
	return &kurclv1.DisableNodeResponse{}, nil
}

func (f *fakeAPI) TestNodes(context.Context, *kurclv1.TestNodesRequest) (client.Stream[*kurclv1.TestEvent], error) {
	f.record("TestNodes")
	return &sliceStream[*kurclv1.TestEvent]{values: f.testEvents}, nil
}

func (f *fakeAPI) ListSubscriptions(context.Context) (*kurclv1.ListSubscriptionsResponse, error) {
	f.record("ListSubscriptions")
	return &kurclv1.ListSubscriptionsResponse{Subscriptions: f.subscriptions}, nil
}

func (f *fakeAPI) AddSubscription(_ context.Context, req *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error) {
	f.record("AddSubscription")
	f.addSubscriptionRequest = req
	if f.addSubscription == nil {
		return &kurclv1.AddSubscriptionResponse{Subscription: &kurclv1.Subscription{}}, nil
	}
	return f.addSubscription, nil
}

func (f *fakeAPI) RemoveSubscription(context.Context, *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error) {
	f.record("RemoveSubscription")
	return &kurclv1.RemoveSubscriptionResponse{Removed: true}, nil
}

func (f *fakeAPI) EnableSubscription(context.Context, string) (*kurclv1.EnableSubscriptionResponse, error) {
	f.record("EnableSubscription")
	return &kurclv1.EnableSubscriptionResponse{Subscription: &kurclv1.Subscription{Enabled: true}}, nil
}

func (f *fakeAPI) DisableSubscription(context.Context, string) (*kurclv1.DisableSubscriptionResponse, error) {
	f.record("DisableSubscription")
	return &kurclv1.DisableSubscriptionResponse{Subscription: &kurclv1.Subscription{Enabled: false}}, nil
}

func (f *fakeAPI) RefreshSubscriptions(context.Context, *kurclv1.RefreshSubscriptionsRequest) (client.Stream[*kurclv1.RefreshEvent], error) {
	f.record("RefreshSubscriptions")
	return &sliceStream[*kurclv1.RefreshEvent]{values: f.refreshEvents}, nil
}

func (f *fakeAPI) CoreStatus(context.Context) (*kurclv1.GetCoreStatusResponse, error) {
	f.record("CoreStatus")
	if f.coreErr != nil {
		return nil, f.coreErr
	}
	if f.coreStatus != nil {
		return f.coreStatus, nil
	}
	return &kurclv1.GetCoreStatusResponse{}, nil
}

func (f *fakeAPI) CoreVersion(context.Context) (*kurclv1.GetCoreVersionResponse, error) {
	f.record("CoreVersion")
	return &kurclv1.GetCoreVersionResponse{}, nil
}

func (f *fakeAPI) CoreCapabilities(context.Context) (*kurclv1.GetCoreCapabilitiesResponse, error) {
	f.record("CoreCapabilities")
	return &kurclv1.GetCoreCapabilitiesResponse{}, nil
}

func (f *fakeAPI) RestartCore(context.Context, bool) (*kurclv1.RestartCoreResponse, error) {
	f.record("RestartCore")
	return &kurclv1.RestartCoreResponse{}, nil
}

func (f *fakeAPI) GetConfig(context.Context) (*kurclv1.GetConfigResponse, error) {
	f.record("GetConfig")
	if f.config == nil {
		return &kurclv1.GetConfigResponse{}, nil
	}
	return f.config, nil
}

func (f *fakeAPI) UpdateConfig(_ context.Context, revision uint64, updates []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error) {
	f.record("UpdateConfig")
	f.updateRevision = revision
	f.updateFields = append([]*kurclv1.ConfigFieldUpdate(nil), updates...)
	if f.updateConfig != nil {
		return f.updateConfig(revision, updates)
	}
	return &kurclv1.UpdateConfigResponse{Saved: true, Revision: revision + 1, ApplyState: kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED}, nil
}

func (f *fakeAPI) ReloadConfig(_ context.Context, _ string, confirm bool) (*kurclv1.ReloadConfigResponse, error) {
	f.record("ReloadConfig")
	if f.reload == nil {
		return &kurclv1.ReloadConfigResponse{Applied: true, Status: &kurclv1.DaemonStatus{}}, nil
	}
	return f.reload, nil
}

func (f *fakeAPI) WatchEvents(context.Context, *kurclv1.WatchEventsRequest) (client.Stream[*kurclv1.Event], error) {
	f.record("WatchEvents")
	return &sliceStream[*kurclv1.Event]{}, nil
}

func (f *fakeAPI) WatchTraffic(context.Context, *kurclv1.WatchTrafficRequest) (client.Stream[*kurclv1.TrafficSample], error) {
	f.record("WatchTraffic")
	return &sliceStream[*kurclv1.TrafficSample]{values: f.trafficEvents}, nil
}

func (f *fakeAPI) WatchLogs(context.Context, *kurclv1.WatchLogsRequest) (client.Stream[*kurclv1.LogEntry], error) {
	f.record("WatchLogs")
	if f.logsErr != nil {
		return nil, f.logsErr
	}
	return &sliceStream[*kurclv1.LogEntry]{values: f.logEvents}, nil
}

func TestRoutingSetAcceptsAutoAlias(t *testing.T) {
	fake := &fakeAPI{routingResponse: &kurclv1.SetRoutingPolicyResponse{
		Status:  &kurclv1.DaemonStatus{},
		Routing: &kurclv1.RoutingStatus{ConfiguredMode: kurclv1.RouteMode_ROUTE_MODE_STICKY, EffectiveMode: kurclv1.RouteMode_ROUTE_MODE_STICKY},
	}}
	out, errOut, code := runCommand(t, fake, "routing", "set", "auto")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s out=%s", code, errOut, out)
	}
	if fake.routingRequest == nil || fake.routingRequest.GetMode() != kurclv1.RouteMode_ROUTE_MODE_STICKY {
		t.Fatalf("auto alias request = %+v, want STICKY", fake.routingRequest)
	}
	if _, _, code := runCommand(t, fake, "routing", "set", "bogus"); code != 2 {
		t.Fatalf("unknown mode exit = %d, want 2", code)
	}
}

func TestRoutingLabelsSpeakUserVocabulary(t *testing.T) {
	fake := &fakeAPI{snapshot: &kurclv1.GetSnapshotResponse{Status: &kurclv1.DaemonStatus{
		State: kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
		Routing: &kurclv1.RoutingStatus{
			ConfiguredMode: kurclv1.RouteMode_ROUTE_MODE_STICKY,
			EffectiveMode:  kurclv1.RouteMode_ROUTE_MODE_STICKY,
			State:          kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED,
			Supported:      true,
		},
	}}}
	out, errOut, code := runCommand(t, fake, "routing", "show")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "Configured:   auto-switch") || !strings.Contains(out, "Effective:    auto-switch") {
		t.Fatalf("routing show labels = %s", out)
	}
}

func TestStatusPrintsAutoSwitchLine(t *testing.T) {
	fake := &fakeAPI{snapshot: &kurclv1.GetSnapshotResponse{Status: &kurclv1.DaemonStatus{
		State:   kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
		Routing: &kurclv1.RoutingStatus{ConfiguredMode: kurclv1.RouteMode_ROUTE_MODE_STICKY, EffectiveMode: kurclv1.RouteMode_ROUTE_MODE_STICKY, Supported: true},
	}}}
	out, _, code := runCommand(t, fake, "status")
	if code != 0 || !strings.Contains(out, "Auto-switch:  on") {
		t.Fatalf("status out=%s code=%d, want Auto-switch line", out, code)
	}

	fake.snapshot.Status.Routing.EffectiveMode = kurclv1.RouteMode_ROUTE_MODE_SINGLE
	out, _, _ = runCommand(t, fake, "status")
	if !strings.Contains(out, "Auto-switch:  off (pinned)") {
		t.Fatalf("status out=%s, want Auto-switch off (pinned)", out)
	}

	fake.snapshot.Status.State = kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES
	out, _, _ = runCommand(t, fake, "status")
	if !strings.Contains(out, "State:        NO WORKING PROXY") {
		t.Fatalf("status out=%s, want NO WORKING PROXY", out)
	}
}

func TestRoutingShowHumanAndJSON(t *testing.T) {
	fake := &fakeAPI{snapshot: &kurclv1.GetSnapshotResponse{Status: &kurclv1.DaemonStatus{
		State: kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
		Routing: &kurclv1.RoutingStatus{
			ConfiguredMode:    kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
			EffectiveMode:     kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
			State:             kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED,
			Generation:        4,
			BalancedMemberIds: []string{"node-a", "node-b"},
			SupportedModes:    []kurclv1.RouteMode{kurclv1.RouteMode_ROUTE_MODE_STICKY, kurclv1.RouteMode_ROUTE_MODE_SINGLE, kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN},
			LiveMembership:    true,
			Supported:         true,
		},
	}}}
	out, errOut, code := runCommand(t, fake, "routing", "show")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, errOut)
	}
	for _, want := range []string{"Configured:", "round-robin", "APPLIED", "Members:", "node-a, node-b", "Live changes: true"} {
		if !strings.Contains(out, want) {
			t.Errorf("routing show missing %q: %s", want, out)
		}
	}
	out, errOut, code = runCommand(t, fake, "routing", "show", "--json")
	if code != 0 {
		t.Fatalf("json exit = %d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "ROUTE_MODE_ROUND_ROBIN") || !strings.Contains(out, "node-a") {
		t.Fatalf("routing json = %s", out)
	}
}

func TestRoutingSetModesAndValidation(t *testing.T) {
	fake := &fakeAPI{routingResponse: &kurclv1.SetRoutingPolicyResponse{
		Status: &kurclv1.DaemonStatus{State: kurclv1.DaemonState_DAEMON_STATE_CONNECTED},
		Routing: &kurclv1.RoutingStatus{
			ConfiguredMode: kurclv1.RouteMode_ROUTE_MODE_SINGLE,
			EffectiveMode:  kurclv1.RouteMode_ROUTE_MODE_SINGLE,
			State:          kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED,
			PinnedNodeId:   "node-a",
			ActiveNodeId:   "node-a",
			Supported:      true,
			LiveMembership: true,
		},
	}}
	out, errOut, code := runCommand(t, fake, "routing", "set", "single", "--node", "node-a")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, errOut)
	}
	if fake.routingRequest == nil || fake.routingRequest.GetMode() != kurclv1.RouteMode_ROUTE_MODE_SINGLE ||
		fake.routingRequest.GetPinnedNodeId() != "node-a" {
		t.Fatalf("request = %+v", fake.routingRequest)
	}
	if !strings.Contains(out, "pinned") || !strings.Contains(out, "Pinned:       node-a") {
		t.Fatalf("human output = %s", out)
	}

	if _, _, code := runCommand(t, fake, "routing", "set", "single"); code != 2 {
		t.Fatalf("missing --node exit = %d, want 2", code)
	}
	if _, _, code := runCommand(t, fake, "routing", "set", "sticky", "--node", "node-a"); code != 2 {
		t.Fatalf("--node on sticky exit = %d, want 2", code)
	}
	if _, _, code := runCommand(t, fake, "routing", "set", "bogus"); code != 2 {
		t.Fatalf("unknown mode exit = %d, want 2", code)
	}

	if _, _, code := runCommand(t, fake, "routing", "set", "balancer"); code != 0 {
		t.Fatalf("balancer exit = %d stderr=%s", code, errOut)
	}
	if fake.routingRequest.GetMode() != kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN {
		t.Fatalf("balancer request = %+v", fake.routingRequest)
	}
	out, _, code = runCommand(t, fake, "routing", "set", "spread")
	if code != 0 || fake.routingRequest.GetMode() != kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN {
		t.Fatalf("spread exit=%d request=%+v, want ROUND_ROBIN", code, fake.routingRequest)
	}
}

func TestRoutingSetLegacyClientUnsupported(t *testing.T) {
	fake := &fakeAPI{}
	root := cli.New(cli.Options{Client: legacyRoutingClient{API: fake}})
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"routing", "set", "sticky"})
	code := cli.Execute(context.Background(), root)
	if code != 4 {
		t.Fatalf("exit = %d, want 4; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "does not support routing") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

type legacyRoutingClient struct{ client.API }

type sliceStream[T any] struct {
	values []T
	index  int
}

func (s *sliceStream[T]) Recv() (T, error) {
	if s.index >= len(s.values) {
		var zero T
		return zero, io.EOF
	}
	value := s.values[s.index]
	s.index++
	return value, nil
}

func (s *sliceStream[T]) Close() error { return nil }

func floatPtr(value float64) *float64 { return &value }

func timestampNow() *timestamppb.Timestamp { return timestamppb.Now() }
