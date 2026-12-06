package tui

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeStream[T any] struct {
	ctx    context.Context
	ch     chan T
	errCh  chan error
	closed chan struct{}
	once   sync.Once
}

func newFakeStream[T any](ctx context.Context) *fakeStream[T] {
	return &fakeStream[T]{
		ctx:    ctx,
		ch:     make(chan T, 64),
		errCh:  make(chan error, 4),
		closed: make(chan struct{}),
	}
}

func (s *fakeStream[T]) Recv() (T, error) {
	var zero T
	select {
	case v, ok := <-s.ch:
		if !ok {
			return zero, io.EOF
		}
		return v, nil
	case err := <-s.errCh:
		return zero, err
	case <-s.ctx.Done():
		return zero, s.ctx.Err()
	case <-s.closed:
		return zero, io.EOF
	}
}

func (s *fakeStream[T]) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

func (s *fakeStream[T]) send(v T) {
	select {
	case s.ch <- v:
	case <-s.closed:
	case <-s.ctx.Done():
	}
}

func (s *fakeStream[T]) fail(err error) {
	select {
	case s.errCh <- err:
	case <-s.closed:
	case <-s.ctx.Done():
	}
}

type fakeClient struct {
	mu sync.Mutex

	snapshotResp  *kurclv1.GetSnapshotResponse
	snapshotErr   error
	snapshotCalls int

	nodeDetails map[string]*kurclv1.NodeDetail
	nodeErr     error

	configResp *kurclv1.GetConfigResponse
	configErr  error

	coreResp *kurclv1.GetCoreStatusResponse

	connectResp    *kurclv1.ConnectResponse
	disconnectResp *kurclv1.DisconnectResponse
	reconnectResp  *kurclv1.ReconnectResponse
	restartResp    *kurclv1.RestartCoreResponse
	selectResp     *kurclv1.SelectNodeResponse
	enableResp     *kurclv1.EnableNodeResponse
	disableResp    *kurclv1.DisableNodeResponse
	addNodeResp    *kurclv1.AddNodeResponse
	addSubResp     *kurclv1.AddSubscriptionResponse
	addSubErr      error
	removeSubResp  *kurclv1.RemoveSubscriptionResponse
	enableSubResp  *kurclv1.EnableSubscriptionResponse
	disableSubResp *kurclv1.DisableSubscriptionResponse
	reloadResp     *kurclv1.ReloadConfigResponse

	eventStreamErr   error
	logStreamErr     error
	logResyncAbove   uint64
	logResyncErr     error
	logWatchAfters   []uint64
	logWatchReqs     []*kurclv1.WatchLogsRequest
	trafficStreamErr error
	testStreamErr    error
	refreshStreamErr error

	eventStreams   []*fakeStream[*kurclv1.Event]
	logStreams     []*fakeStream[*kurclv1.LogEntry]
	trafficStreams []*fakeStream[*kurclv1.TrafficSample]
	testStreams    []*fakeStream[*kurclv1.TestEvent]
	refreshStreams []*fakeStream[*kurclv1.RefreshEvent]

	calls                 []string
	addNodeURIs           []string
	reconnectNodeIDs      []string
	selectNodeIDs         []string
	addSubscriptionReqs   []*kurclv1.AddSubscriptionRequest
	removeSubscriptionIDs []string
	reloadConfigYAMLs     []string
	testRequests          []*kurclv1.TestNodesRequest
	refreshRequests       []*kurclv1.RefreshSubscriptionsRequest
}

func (f *fakeClient) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeClient) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeClient) hasCall(want string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		if call == want {
			return true
		}
	}
	return false
}

func (f *fakeClient) Snapshot(context.Context) (*kurclv1.GetSnapshotResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "Snapshot")
	f.snapshotCalls++
	resp, err := f.snapshotResp, f.snapshotErr
	f.mu.Unlock()
	return resp, err
}

func (f *fakeClient) Connect(context.Context) (*kurclv1.ConnectResponse, error) {
	f.record("Connect")
	if f.connectResp != nil {
		return f.connectResp, nil
	}
	return &kurclv1.ConnectResponse{DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO, Status: testSnapshot().GetStatus()}, nil
}

func (f *fakeClient) Disconnect(context.Context) (*kurclv1.DisconnectResponse, error) {
	f.record("Disconnect")
	if f.disconnectResp != nil {
		return f.disconnectResp, nil
	}
	return &kurclv1.DisconnectResponse{DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED, Status: testSnapshot().GetStatus()}, nil
}

func (f *fakeClient) Reconnect(_ context.Context, nodeID string) (*kurclv1.ReconnectResponse, error) {
	f.record("Reconnect")
	f.mu.Lock()
	f.reconnectNodeIDs = append(f.reconnectNodeIDs, nodeID)
	f.mu.Unlock()
	if f.reconnectResp != nil {
		return f.reconnectResp, nil
	}
	return &kurclv1.ReconnectResponse{Status: testSnapshot().GetStatus()}, nil
}

func (f *fakeClient) GetNode(_ context.Context, id string) (*kurclv1.GetNodeResponse, error) {
	f.record("GetNode:" + id)
	f.mu.Lock()
	detail := f.nodeDetails[id]
	err := f.nodeErr
	snap := f.snapshotResp
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if detail != nil {
		return &kurclv1.GetNodeResponse{Node: detail}, nil
	}
	if snap != nil {
		for _, n := range snap.GetNodes() {
			if n.GetId() == id {
				return &kurclv1.GetNodeResponse{Node: &kurclv1.NodeDetail{Summary: n}}, nil
			}
		}
	}
	return &kurclv1.GetNodeResponse{Node: &kurclv1.NodeDetail{Summary: &kurclv1.NodeSummary{Id: id, Name: id}}}, nil
}

func (f *fakeClient) AddNode(_ context.Context, uri string) (*kurclv1.AddNodeResponse, error) {
	f.record("AddNode")
	f.mu.Lock()
	f.addNodeURIs = append(f.addNodeURIs, uri)
	resp := f.addNodeResp
	f.mu.Unlock()
	if resp != nil {
		return resp, nil
	}
	return &kurclv1.AddNodeResponse{Node: &kurclv1.NodeSummary{Id: "manual", Name: "manual"}}, nil
}

func (f *fakeClient) SelectNode(_ context.Context, id string) (*kurclv1.SelectNodeResponse, error) {
	f.record("SelectNode")
	f.mu.Lock()
	f.selectNodeIDs = append(f.selectNodeIDs, id)
	resp := f.selectResp
	f.mu.Unlock()
	if resp != nil {
		return resp, nil
	}
	return &kurclv1.SelectNodeResponse{Status: testSnapshot().GetStatus()}, nil
}

func (f *fakeClient) EnableNode(_ context.Context, id string) (*kurclv1.EnableNodeResponse, error) {
	f.record("EnableNode:" + id)
	if f.enableResp != nil {
		return f.enableResp, nil
	}
	return &kurclv1.EnableNodeResponse{Node: &kurclv1.NodeSummary{Id: id, Name: "node", Enabled: true}}, nil
}

func (f *fakeClient) DisableNode(_ context.Context, id string) (*kurclv1.DisableNodeResponse, error) {
	f.record("DisableNode:" + id)
	if f.disableResp != nil {
		return f.disableResp, nil
	}
	return &kurclv1.DisableNodeResponse{Node: &kurclv1.NodeSummary{Id: id, Name: "node", Enabled: false}}, nil
}

func (f *fakeClient) TestNodes(ctx context.Context, req *kurclv1.TestNodesRequest) (Stream[*kurclv1.TestEvent], error) {
	f.record("TestNodes")
	f.mu.Lock()
	f.testRequests = append(f.testRequests, req)
	err := f.testStreamErr
	var stream *fakeStream[*kurclv1.TestEvent]
	if err == nil {
		stream = newFakeStream[*kurclv1.TestEvent](ctx)
		f.testStreams = append(f.testStreams, stream)
	}
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (f *fakeClient) AddSubscription(_ context.Context, req *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error) {
	f.record("AddSubscription")
	f.mu.Lock()
	f.addSubscriptionReqs = append(f.addSubscriptionReqs, req)
	resp, err := f.addSubResp, f.addSubErr
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if resp != nil {
		return resp, nil
	}
	return &kurclv1.AddSubscriptionResponse{ImportedNodes: 3, Subscription: &kurclv1.Subscription{Id: "s2", Name: req.GetName(), Enabled: true, NodeCount: 3}}, nil
}

func (f *fakeClient) RemoveSubscription(_ context.Context, req *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error) {
	f.record("RemoveSubscription")
	f.mu.Lock()
	f.removeSubscriptionIDs = append(f.removeSubscriptionIDs, req.GetSubscriptionId())
	resp := f.removeSubResp
	f.mu.Unlock()
	if resp != nil {
		return resp, nil
	}
	return &kurclv1.RemoveSubscriptionResponse{Removed: true, RemovedNodes: 2}, nil
}

func (f *fakeClient) EnableSubscription(_ context.Context, id string) (*kurclv1.EnableSubscriptionResponse, error) {
	f.record("EnableSubscription:" + id)
	if f.enableSubResp != nil {
		return f.enableSubResp, nil
	}
	return &kurclv1.EnableSubscriptionResponse{Subscription: &kurclv1.Subscription{Id: id, Name: "sub", Enabled: true}}, nil
}

func (f *fakeClient) DisableSubscription(_ context.Context, id string) (*kurclv1.DisableSubscriptionResponse, error) {
	f.record("DisableSubscription:" + id)
	if f.disableSubResp != nil {
		return f.disableSubResp, nil
	}
	return &kurclv1.DisableSubscriptionResponse{Subscription: &kurclv1.Subscription{Id: id, Name: "sub", Enabled: false}}, nil
}

func (f *fakeClient) RefreshSubscriptions(ctx context.Context, req *kurclv1.RefreshSubscriptionsRequest) (Stream[*kurclv1.RefreshEvent], error) {
	f.record("RefreshSubscriptions")
	f.mu.Lock()
	f.refreshRequests = append(f.refreshRequests, req)
	err := f.refreshStreamErr
	var stream *fakeStream[*kurclv1.RefreshEvent]
	if err == nil {
		stream = newFakeStream[*kurclv1.RefreshEvent](ctx)
		f.refreshStreams = append(f.refreshStreams, stream)
	}
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (f *fakeClient) CoreStatus(context.Context) (*kurclv1.GetCoreStatusResponse, error) {
	f.record("CoreStatus")
	if f.coreResp != nil {
		return f.coreResp, nil
	}
	snap := testSnapshot()
	return &kurclv1.GetCoreStatusResponse{Status: snap.GetStatus().GetCore(), Capabilities: snap.GetCoreCapabilities()}, nil
}

func (f *fakeClient) RestartCore(context.Context, bool) (*kurclv1.RestartCoreResponse, error) {
	f.record("RestartCore")
	if f.restartResp != nil {
		return f.restartResp, nil
	}
	return &kurclv1.RestartCoreResponse{Daemon: testSnapshot().GetStatus()}, nil
}

func (f *fakeClient) GetConfig(context.Context) (*kurclv1.GetConfigResponse, error) {
	f.record("GetConfig")
	if f.configErr != nil {
		return nil, f.configErr
	}
	if f.configResp != nil {
		return f.configResp, nil
	}
	return &kurclv1.GetConfigResponse{Yaml: defaultTestConfig, Path: "/tmp/kurcl/config.yaml"}, nil
}

func (f *fakeClient) ReloadConfig(_ context.Context, yaml string) (*kurclv1.ReloadConfigResponse, error) {
	f.record("ReloadConfig")
	f.mu.Lock()
	f.reloadConfigYAMLs = append(f.reloadConfigYAMLs, yaml)
	resp := f.reloadResp
	f.mu.Unlock()
	if resp != nil {
		return resp, nil
	}
	return &kurclv1.ReloadConfigResponse{Applied: true, Status: testSnapshot().GetStatus()}, nil
}

func (f *fakeClient) WatchEvents(ctx context.Context, _ *kurclv1.WatchEventsRequest) (Stream[*kurclv1.Event], error) {
	f.record("WatchEvents")
	f.mu.Lock()
	err := f.eventStreamErr
	var stream *fakeStream[*kurclv1.Event]
	if err == nil {
		stream = newFakeStream[*kurclv1.Event](ctx)
		f.eventStreams = append(f.eventStreams, stream)
	}
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (f *fakeClient) WatchLogs(ctx context.Context, req *kurclv1.WatchLogsRequest) (Stream[*kurclv1.LogEntry], error) {
	f.record("WatchLogs")
	f.mu.Lock()
	f.logWatchReqs = append(f.logWatchReqs, req)
	f.logWatchAfters = append(f.logWatchAfters, req.GetAfter().GetSequence())
	err := f.logStreamErr
	if err == nil && f.logResyncAbove > 0 && req.GetAfter().GetSequence() >= f.logResyncAbove {
		err = f.logResyncErr
	}
	var stream *fakeStream[*kurclv1.LogEntry]
	if err == nil {
		stream = newFakeStream[*kurclv1.LogEntry](ctx)
		f.logStreams = append(f.logStreams, stream)
	}
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (f *fakeClient) WatchTraffic(ctx context.Context, _ *kurclv1.WatchTrafficRequest) (Stream[*kurclv1.TrafficSample], error) {
	f.record("WatchTraffic")
	f.mu.Lock()
	err := f.trafficStreamErr
	var stream *fakeStream[*kurclv1.TrafficSample]
	if err == nil {
		stream = newFakeStream[*kurclv1.TrafficSample](ctx)
		f.trafficStreams = append(f.trafficStreams, stream)
	}
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (f *fakeClient) streamSnapshot(i int) *kurclv1.GetSnapshotResponse {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshotResp
}

func testSnapshot() *kurclv1.GetSnapshotResponse {
	now := timestamppb.New(time.Unix(1_800_000_000, 0))
	return &kurclv1.GetSnapshotResponse{
		Status: &kurclv1.DaemonStatus{
			State:               kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
			DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
			Core: &kurclv1.CoreStatus{
				Id:      "mihomo",
				Version: "v1.19.34",
				State:   kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_READY,
			},
			Selection:     &kurclv1.Selection{NodeId: "n1", Generation: 3, SelectedAt: now},
			Socks5Address: "127.0.0.1:1080",
			UptimeSeconds: 125,
			EventSequence: 10,
			AppVersion:    "0.1.0-test",
			ConfigPath:    "/tmp/kurcl/config.yaml",
		},
		Nodes: []*kurclv1.NodeSummary{
			{
				Id: "n1", Name: "Alpha", Enabled: true,
				Protocol: kurclv1.Protocol_PROTOCOL_VLESS, Transport: kurclv1.Transport_TRANSPORT_XHTTP,
				Security: kurclv1.SecurityMode_SECURITY_MODE_REALITY,
				Server:   "alpha.example", Port: 443,
				Health:    kurclv1.HealthState_HEALTH_STATE_HEALTHY,
				LatencyMs: proto.Float64(24), LastChecked: now,
				SourceIds: []string{"s1"}, Active: true,
			},
			{
				Id: "n2", Name: "Beta", Enabled: true,
				Protocol: kurclv1.Protocol_PROTOCOL_HYSTERIA2, Transport: kurclv1.Transport_TRANSPORT_QUIC,
				Server: "beta.example", Port: 443,
				Health:    kurclv1.HealthState_HEALTH_STATE_DEGRADED,
				LatencyMs: proto.Float64(42), LastChecked: now,
				SourceIds: []string{"s1"},
			},
			{
				Id: "n3", Name: "Gamma", Enabled: false,
				Protocol: kurclv1.Protocol_PROTOCOL_TROJAN, Transport: kurclv1.Transport_TRANSPORT_TCP,
				Server: "gamma.example", Port: 8443,
				Health:    kurclv1.HealthState_HEALTH_STATE_UNHEALTHY,
				SourceIds: []string{"s1"},
			},
		},
		Subscriptions: []*kurclv1.Subscription{
			{Id: "s1", Name: "Provider A", RedactedUrl: "https://provider.example/••••", Enabled: true, NodeCount: 3, LastRefresh: now},
		},
		CoreCapabilities: &kurclv1.CoreCapabilities{
			Streams: &kurclv1.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
			Probe:   &kurclv1.ProbeCapabilities{Supported: true, ExactHttpStatus: true, Latency: true},
			Select:  true,
			Reject:  &kurclv1.RejectCapability{Supported: true},
			Protocols: []*kurclv1.ProtocolCapability{
				{Protocol: kurclv1.Protocol_PROTOCOL_VLESS, Supported: true},
				{Protocol: kurclv1.Protocol_PROTOCOL_HYSTERIA2, Supported: true},
				{Protocol: kurclv1.Protocol_PROTOCOL_TUIC, Supported: false, Reason: "TUIC UDP support is not implemented"},
			},
		},
		Cursor: &kurclv1.EventCursor{Sequence: 10, SnapshotId: "snap-1"},
	}
}

const defaultTestConfig = `
daemon:
  auto_connect: true
core:
  type: mihomo
  binary: /usr/bin/mihomo
socks5:
  listen: 127.0.0.1
  port: 1080
healthcheck:
  active_interval: 10s
  standby_interval: 120s
  concurrency: 8
  failure_threshold: 2
  max_result_age: 120s
  vpn_connect:
    url: https://www.gstatic.com/generate_204
    expected_status: 204
    timeout: 5s
  fallback_connect:
    url: https://cp.cloudflare.com/generate_204
    expected_status: 204
    timeout: 5s
  ping:
    url: https://www.gstatic.com/generate_204
    samples: 3
    timeout: 5s
    aggregation: median
logging:
  level: info
  format: text
`

var _ Client = (*fakeClient)(nil)

func lipglossWidth(s string) int {
	return lipgloss.Width(s)
}

func keyRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func keyCode(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

func execCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, execCmd(sub)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func settle(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	for _, msg := range execCmd(cmd) {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

func press(t *testing.T, m Model, msg tea.KeyPressMsg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}
