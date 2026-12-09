package fixtures

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
	"github.com/nrf24l01/kurcl/pkg/client"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Client is a deterministic fake implementing pages.Client and
// pages.ExtendedAPI. It records calls for assertions and never touches the
// network, disk, SQLite or a real daemon.
type Client struct {
	mu            sync.Mutex
	id            ID
	phases        []Phase
	phase         int
	snaps         []*kurclv1.GetSnapshotResponse
	details       map[string]*kurclv1.NodeDetail
	config        *kurclv1.GetConfigResponse
	calls         []string
	routing       []*kurclv1.SetRoutingPolicyRequest
	configUpdates []*kurclv1.UpdateConfigRequest
	// reloadNeedsConfirm makes ReloadConfig ask for confirmation until the
	// caller confirms, exercising the disruptive path in fixtures.
	reloadNeedsConfirm bool
	clock              pages.Clock
	logs               []*kurclv1.LogEntry
	traffic            []*kurclv1.TrafficSample
	eventSeq           uint64
	history            []*kurclv1.Event
	streams            []*eventStream
}

var (
	_ pages.Client                  = (*Client)(nil)
	_ pages.ExtendedAPI             = (*Client)(nil)
	_ client.EndpointDiagnosticAPI  = (*Client)(nil)
	_ client.RoutingAPI             = (*Client)(nil)
	_ client.Stream[*kurclv1.Event] = nil
)

// ErrDaemonUnreachable is the simulated RPC disconnect used by F10. The root
// observes a real client error and runs its normal stale/reconnect/resnapshot
// path; the fixture never mutates rendered state directly.
var ErrDaemonUnreachable = fmt.Errorf("fixtures: daemon unreachable (simulated disconnect)")

// NewClient builds the fake dataset for a scenario. The clock is fixed and all
// timestamps derive from it. Stateful scenarios start in their declared initial
// phase; Snapshot returns data for the current phase, never for a read count.
func NewClient(s Scenario, clock pages.Clock) *Client {
	now := clock.Now()
	phases := append([]Phase(nil), s.Phases...)
	if len(phases) == 0 {
		phases = []Phase{PhaseInitial}
	}
	c := &Client{details: map[string]*kurclv1.NodeDetail{}, clock: clock, id: s.ID, phases: phases}
	c.snaps = buildSnapshots(s, now)
	c.config = buildConfig()
	c.logs = buildLogs(s, now)
	c.traffic = buildTraffic(now)
	for _, snap := range c.snaps {
		for _, n := range snap.GetNodes() {
			if _, ok := c.details[n.GetId()]; !ok {
				c.details[n.GetId()] = buildDetail(n, now)
			}
		}
	}
	c.history = buildEventHistory(s, now)
	c.eventSeq = 43
	for _, ev := range c.history {
		ev.Sequence = c.eventSeq
		c.eventSeq++
	}
	return c
}

// Calls returns a copy of the recorded method calls.
func (c *Client) Calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

// RoutingCalls returns clones of every typed routing request the fixture
// received. It is test evidence only; production never imports fixtures.
func (c *Client) RoutingCalls() []*kurclv1.SetRoutingPolicyRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*kurclv1.SetRoutingPolicyRequest, 0, len(c.routing))
	for _, req := range c.routing {
		out = append(out, proto.Clone(req).(*kurclv1.SetRoutingPolicyRequest))
	}
	return out
}

func (c *Client) record(call string) {
	c.mu.Lock()
	c.calls = append(c.calls, call)
	c.mu.Unlock()
}

func (c *Client) Snapshot(ctx context.Context) (*kurclv1.GetSnapshotResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "Snapshot")
	if len(c.snaps) == 0 {
		return nil, fmt.Errorf("fixtures: no snapshot")
	}
	phase := c.phaseLocked()
	if c.id == F10 && phase == PhaseOffline {
		return nil, ErrDaemonUnreachable
	}
	idx := 0
	if c.id == F14 && phase == PhaseNodeRemoved {
		idx = 1
	}
	if idx >= len(c.snaps) {
		idx = len(c.snaps) - 1
	}
	resp := proto.Clone(c.snaps[idx]).(*kurclv1.GetSnapshotResponse)
	if resp.GetCursor() != nil {
		resp.Cursor.Sequence = c.cursorSequenceLocked(phase)
	}
	return resp, nil
}

// Phase reports the current fixture phase. It is safe for concurrent use.
func (c *Client) Phase() Phase {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.phaseLocked()
}

func (c *Client) phaseLocked() Phase {
	if c.phase < 0 || c.phase >= len(c.phases) {
		return PhaseInitial
	}
	return c.phases[c.phase]
}

// AdvanceScenario advances a stateful fixture to its next declared phase. It is
// safe for concurrent use. Returning false means the scenario is immutable or
// already at its final phase: repeated fixture signals are idempotent.
func (c *Client) AdvanceScenario() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase+1 >= len(c.phases) {
		return false
	}
	c.phase++
	next := c.phaseLocked()
	switch c.id {
	case F10:
		if next == PhaseOffline {
			// A real RPC disconnect closes the event stream. The root observes
			// EOF, schedules its normal reconnect, then gets a real Snapshot
			// error while the phase remains offline.
			c.closeStreamsLocked()
		}
	case F14:
		if next == PhaseNodeRemoved {
			// The pool changed on the daemon: emit a typed event so the real
			// root reloads the snapshot through its normal event handler.
			ev := &kurclv1.Event{
				Sequence:   c.eventSeq,
				At:         timestamppb.New(c.clock.Now()),
				SnapshotId: "fixture-" + string(c.id),
				Payload: &kurclv1.Event_NodesChanged{NodesChanged: &kurclv1.NodesChanged{
					Revision:       7,
					ChangedNodeIds: []string{"n-fi-3-main"},
				}},
			}
			c.eventSeq++
			c.history = append(c.history, ev)
			c.pushLocked(ev)
		}
	}
	return true
}

func (c *Client) cursorSequenceLocked(phase Phase) uint64 {
	switch c.id {
	case F10:
		if phase == PhaseRecovered {
			// The initial events were already consumed before the disconnect;
			// a fresh stream must not replay them as new activity.
			return c.eventSeq - 1
		}
	case F14:
		if phase == PhaseNodeRemoved {
			return c.eventSeq - 1
		}
	}
	return 42
}

func (c *Client) closeStreamsLocked() {
	for _, s := range c.streams {
		_ = s.Close()
	}
	c.streams = nil
}

func (c *Client) pushLocked(ev *kurclv1.Event) {
	live := c.streams[:0]
	for _, s := range c.streams {
		if s.push(ev) {
			live = append(live, s)
		}
	}
	c.streams = live
}

func (c *Client) Connect(context.Context) (*kurclv1.ConnectResponse, error) {
	c.record("Connect")
	return &kurclv1.ConnectResponse{DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO}, nil
}

func (c *Client) Disconnect(context.Context) (*kurclv1.DisconnectResponse, error) {
	c.record("Disconnect")
	return &kurclv1.DisconnectResponse{DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED}, nil
}

func (c *Client) Reconnect(context.Context, string) (*kurclv1.ReconnectResponse, error) {
	c.record("Reconnect")
	return &kurclv1.ReconnectResponse{}, nil
}

func (c *Client) GetNode(_ context.Context, id string) (*kurclv1.GetNodeResponse, error) {
	c.record("GetNode:" + id)
	d, ok := c.details[id]
	if !ok {
		return nil, fmt.Errorf("fixtures: node %q not found", id)
	}
	return &kurclv1.GetNodeResponse{Node: proto.Clone(d).(*kurclv1.NodeDetail)}, nil
}

func (c *Client) AddNode(context.Context, string) (*kurclv1.AddNodeResponse, error) {
	c.record("AddNode")
	return &kurclv1.AddNodeResponse{}, nil
}

func (c *Client) SelectNode(_ context.Context, id string) (*kurclv1.SelectNodeResponse, error) {
	c.record("SelectNode:" + id)
	return &kurclv1.SelectNodeResponse{}, nil
}

func (c *Client) EnableNode(_ context.Context, id string) (*kurclv1.EnableNodeResponse, error) {
	c.record("EnableNode:" + id)
	return &kurclv1.EnableNodeResponse{}, nil
}

func (c *Client) DisableNode(_ context.Context, id string) (*kurclv1.DisableNodeResponse, error) {
	c.record("DisableNode:" + id)
	return &kurclv1.DisableNodeResponse{}, nil
}

func (c *Client) TestNodes(ctx context.Context, req *kurclv1.TestNodesRequest) (client.Stream[*kurclv1.TestEvent], error) {
	c.record("TestNodes")
	var ids []string
	if req.GetAll() {
		for id := range c.details {
			ids = append(ids, id)
		}
	} else if req.GetNodeId() != "" {
		ids = []string{req.GetNodeId()}
	}
	items := make([]*kurclv1.TestEvent, 0, len(ids)*2)
	for i, id := range ids {
		items = append(items, &kurclv1.TestEvent{NodeId: id, Progress: &kurclv1.Progress{Completed: uint32(i), Total: uint32(len(ids))}})
		items = append(items, &kurclv1.TestEvent{NodeId: id, Progress: &kurclv1.Progress{Completed: uint32(i + 1), Total: uint32(len(ids))}, Done: i == len(ids)-1})
	}
	if len(items) == 0 {
		items = append(items, &kurclv1.TestEvent{Done: true})
	}
	return newStream(ctx, items, nil), nil
}

func (c *Client) AddSubscription(context.Context, *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error) {
	c.record("AddSubscription")
	return &kurclv1.AddSubscriptionResponse{}, nil
}

func (c *Client) RemoveSubscription(context.Context, *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error) {
	c.record("RemoveSubscription")
	return &kurclv1.RemoveSubscriptionResponse{}, nil
}

func (c *Client) EnableSubscription(_ context.Context, id string) (*kurclv1.EnableSubscriptionResponse, error) {
	c.record("EnableSubscription:" + id)
	return &kurclv1.EnableSubscriptionResponse{}, nil
}

func (c *Client) DisableSubscription(_ context.Context, id string) (*kurclv1.DisableSubscriptionResponse, error) {
	c.record("DisableSubscription:" + id)
	return &kurclv1.DisableSubscriptionResponse{}, nil
}

func (c *Client) RefreshSubscriptions(ctx context.Context, req *kurclv1.RefreshSubscriptionsRequest) (client.Stream[*kurclv1.RefreshEvent], error) {
	c.record("RefreshSubscriptions")
	items := []*kurclv1.RefreshEvent{
		{SubscriptionId: req.GetSubscriptionId(), Progress: &kurclv1.Progress{Completed: 0, Total: 1}},
		{SubscriptionId: req.GetSubscriptionId(), Progress: &kurclv1.Progress{Completed: 1, Total: 1}, Done: true},
	}
	return newStream(ctx, items, nil), nil
}

func (c *Client) CoreStatus(context.Context) (*kurclv1.GetCoreStatusResponse, error) {
	c.record("CoreStatus")
	return &kurclv1.GetCoreStatusResponse{}, nil
}

func (c *Client) RestartCore(context.Context, bool) (*kurclv1.RestartCoreResponse, error) {
	c.record("RestartCore")
	return &kurclv1.RestartCoreResponse{}, nil
}

func (c *Client) GetConfig(context.Context) (*kurclv1.GetConfigResponse, error) {
	c.record("GetConfig")
	return proto.Clone(c.config).(*kurclv1.GetConfigResponse), nil
}

func (c *Client) ReloadConfig(_ context.Context, _ string, confirm bool) (*kurclv1.ReloadConfigResponse, error) {
	c.mu.Lock()
	c.calls = append(c.calls, "ReloadConfig")
	needConfirm := c.reloadNeedsConfirm && !confirm
	c.mu.Unlock()
	if needConfirm {
		return &kurclv1.ReloadConfigResponse{
			RequiresConfirmation: true,
			Disruptive:           []string{"socks5.listener: existing connections will be closed"},
			ApplyState:           kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_NOT_APPLIED,
		}, nil
	}
	return &kurclv1.ReloadConfigResponse{Applied: true, ApplyState: kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_APPLIED}, nil
}

// UpdateConfig records an edited-settings save. The fixture pretends the file
// was written and reports the restart-required state without touching disk.
func (c *Client) UpdateConfig(_ context.Context, expectedRevision uint64, updates []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error) {
	c.mu.Lock()
	c.calls = append(c.calls, "UpdateConfig")
	c.configUpdates = append(c.configUpdates, proto.Clone(&kurclv1.UpdateConfigRequest{
		ExpectedRevision: expectedRevision,
		Updates:          updates,
	}).(*kurclv1.UpdateConfigRequest))
	c.mu.Unlock()
	response := &kurclv1.UpdateConfigResponse{
		Saved:      true,
		Revision:   expectedRevision + 1,
		ApplyState: kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED,
	}
	if len(c.snaps) > 0 {
		response.Status = proto.Clone(c.snaps[0].GetStatus()).(*kurclv1.DaemonStatus)
	}
	if c.config != nil {
		response.Yaml = c.config.GetYaml()
		response.Categories = append([]*kurclv1.ConfigCategory(nil), c.config.GetCategories()...)
	}
	return response, nil
}

// SetRoutingPolicy is the deterministic fixture implementation of the optional
// typed routing API. It validates the same typed request shape as the daemon,
// enforces the expected-generation CAS guard, and updates fixture-only routing
// status/node roles. It never represents production data.
func (c *Client) SetRoutingPolicy(ctx context.Context, req *kurclv1.SetRoutingPolicyRequest) (*kurclv1.SetRoutingPolicyResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "SetRoutingPolicy")
	c.routing = append(c.routing, proto.Clone(req).(*kurclv1.SetRoutingPolicyRequest))
	if len(c.snaps) == 0 || c.snaps[0].GetStatus() == nil {
		return nil, fmt.Errorf("fixtures: no snapshot status")
	}
	status := c.snaps[0].GetStatus()
	cur := status.GetRouting()
	if expected := req.GetExpectedGeneration(); expected != 0 && cur.GetGeneration() != 0 && expected != cur.GetGeneration() {
		return nil, fmt.Errorf("%w: stale routing generation", client.ErrResyncRequired)
	}
	mode := req.GetMode()
	switch mode {
	case kurclv1.RouteMode_ROUTE_MODE_STICKY,
		kurclv1.RouteMode_ROUTE_MODE_SINGLE,
		kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN:
	default:
		return nil, fmt.Errorf("fixtures: routing mode is required")
	}
	pin := req.GetPinnedNodeId()
	if mode == kurclv1.RouteMode_ROUTE_MODE_SINGLE && pin == "" {
		return nil, fmt.Errorf("fixtures: single mode requires a pinned node")
	}
	if mode != kurclv1.RouteMode_ROUTE_MODE_SINGLE && pin != "" {
		return nil, fmt.Errorf("fixtures: a pinned node is only valid for single mode")
	}
	nodes := c.snaps[0].GetNodes()
	if mode == kurclv1.RouteMode_ROUTE_MODE_SINGLE {
		eligible := false
		for _, n := range nodes {
			if n.GetId() == pin && n.GetEnabled() && n.GetEligibility() == kurclv1.NodeEligibility_NODE_ELIGIBILITY_ELIGIBLE {
				eligible = true
				break
			}
		}
		if !eligible {
			return nil, fmt.Errorf("fixtures: pinned node is not an eligible node")
		}
	}
	generation := cur.GetGeneration() + 1
	if generation == 0 {
		generation = 1
	}
	state := kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED
	if status.GetDesiredConnectivity() == kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED {
		state = kurclv1.RouteApplyState_ROUTE_APPLY_STATE_INACTIVE
	}
	active := ""
	var members []string
	switch mode {
	case kurclv1.RouteMode_ROUTE_MODE_SINGLE:
		active = pin
	case kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN:
		for _, n := range nodes {
			if n.GetEnabled() && n.GetEligibility() == kurclv1.NodeEligibility_NODE_ELIGIBILITY_ELIGIBLE {
				members = append(members, n.GetId())
			}
		}
	default:
		active = cur.GetActiveNodeId()
		if active == "" {
			active = status.GetSelection().GetNodeId()
		}
		if active == "" {
			for _, n := range nodes {
				if n.GetEnabled() && n.GetEligibility() == kurclv1.NodeEligibility_NODE_ELIGIBILITY_ELIGIBLE {
					active = n.GetId()
					break
				}
			}
		}
	}
	routing := &kurclv1.RoutingStatus{
		ConfiguredMode:      mode,
		EffectiveMode:       mode,
		Generation:          generation,
		EffectiveGeneration: generation,
		State:               state,
		PinnedNodeId:        pin,
		ActiveNodeId:        active,
		BalancedMemberIds:   members,
		SupportedModes: []kurclv1.RouteMode{
			kurclv1.RouteMode_ROUTE_MODE_STICKY,
			kurclv1.RouteMode_ROUTE_MODE_SINGLE,
			kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
		},
		LiveMembership: true,
		Supported:      true,
	}
	if mode != kurclv1.RouteMode_ROUTE_MODE_SINGLE {
		routing.PinnedNodeId = ""
	}
	for _, snap := range c.snaps {
		st := snap.GetStatus()
		if st == nil {
			continue
		}
		st.Routing = proto.Clone(routing).(*kurclv1.RoutingStatus)
		if st.Selection != nil {
			st.Selection.NodeId = active
			st.Selection.Generation = generation
		}
		for _, n := range snap.GetNodes() {
			n.Active = active != "" && n.GetId() == active
			n.Pinned = mode == kurclv1.RouteMode_ROUTE_MODE_SINGLE && n.GetId() == pin
			n.BalancedMember = mode == kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN && containsString(members, n.GetId())
		}
	}
	for id, d := range c.details {
		summary := d.GetSummary()
		if summary == nil {
			continue
		}
		summary.Active = active != "" && id == active
		summary.Pinned = mode == kurclv1.RouteMode_ROUTE_MODE_SINGLE && id == pin
		summary.BalancedMember = mode == kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN && containsString(members, id)
	}
	return &kurclv1.SetRoutingPolicyResponse{
		Status:  proto.Clone(c.snaps[0].GetStatus()).(*kurclv1.DaemonStatus),
		Routing: proto.Clone(routing).(*kurclv1.RoutingStatus),
	}, nil
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func (c *Client) WatchEvents(ctx context.Context, req *kurclv1.WatchEventsRequest) (client.Stream[*kurclv1.Event], error) {
	c.record("WatchEvents")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.id == F10 && c.phaseLocked() == PhaseOffline {
		return nil, ErrDaemonUnreachable
	}
	s := newEventStream(ctx)
	after := req.GetAfter().GetSequence()
	for _, ev := range c.history {
		if ev.GetSequence() > after {
			s.push(ev)
		}
	}
	c.streams = append(c.streams, s)
	if len(c.streams) > 16 {
		c.streams = c.streams[len(c.streams)-16:]
	}
	return s, nil
}

// buildEventHistory returns the deterministic initial events for a scenario.
// Stateful transition events (F14's NodesChanged) are appended by
// AdvanceScenario. The first event sequence is filled in by NewClient.
func buildEventHistory(s Scenario, now time.Time) []*kurclv1.Event {
	var msgs []string
	switch s.ID {
	case F06:
		msgs = []string{"daemon alive; core stopped", "proxy routing fail-closed"}
	case F10:
		// F10 starts online; the disconnect/recovery transition itself is
		// driven by client errors, not scripted activity text.
		msgs = []string{"proxy core ready", "selection verified", "SOCKS5 path verified"}
	default:
		msgs = []string{
			"proxy core ready",
			"initial probe completed: 12 healthy / 18 nodes",
			"selected Finland 3 · main (24 ms)",
		}
	}
	out := make([]*kurclv1.Event, 0, len(msgs))
	for i, msg := range msgs {
		out = append(out, &kurclv1.Event{
			Sequence:   0,
			At:         timestamppb.New(now.Add(-time.Duration(len(msgs)-i) * 2 * time.Second)),
			SnapshotId: "fixture-" + string(s.ID),
			Payload: &kurclv1.Event_CoreLifecycle{CoreLifecycle: &kurclv1.CoreLifecycleEvent{
				At: timestamppb.New(now), CoreId: "mihomo", Event: "fixture", Message: msg, Generation: 1,
			}},
		})
	}
	return out
}

func (c *Client) WatchLogs(ctx context.Context, req *kurclv1.WatchLogsRequest) (client.Stream[*kurclv1.LogEntry], error) {
	c.record("WatchLogs")
	after := req.GetAfter().GetSequence()
	items := make([]*kurclv1.LogEntry, 0, len(c.logs))
	for _, e := range c.logs {
		if e.GetSequence() > after {
			items = append(items, e)
		}
	}
	return newStream(ctx, items, nil), nil
}

func (c *Client) WatchTraffic(ctx context.Context, _ *kurclv1.WatchTrafficRequest) (client.Stream[*kurclv1.TrafficSample], error) {
	c.record("WatchTraffic")
	return newStream(ctx, c.traffic, nil), nil
}

func (c *Client) EditSubscription(context.Context, *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error) {
	c.record("EditSubscription")
	return &kurclv1.EditSubscriptionResponse{}, nil
}

func (c *Client) CoreDiagnostics(context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error) {
	c.record("CoreDiagnostics")
	diag := c.snaps[0].GetCoreDiagnostics()
	return &kurclv1.GetCoreDiagnosticsResponse{Diagnostics: diag}, nil
}

// DiagnoseEndpoint returns a deterministic, clearly fixture-labelled DIRECT
// endpoint trace for one stored node. It is not live network proof: HTTPS fails
// at TLS and HTTP receives a 403 endpoint response. A disabled node or a
// stopped core does not change the trace because diagnostics are independent of
// proxy health and selection.
func (c *Client) DiagnoseEndpoint(ctx context.Context, req *kurclv1.DiagnoseEndpointRequest) (client.Stream[*kurclv1.EndpointDiagnosticEvent], error) {
	id := req.GetNodeId()
	c.record("DiagnoseEndpoint:" + id)
	d, ok := c.details[id]
	if !ok {
		return nil, fmt.Errorf("fixtures: node %q not found", id)
	}
	name := d.GetSummary().GetName()
	address := d.GetSummary().GetServer()
	if address == "" {
		address = "198.51.100.10"
	}
	ms := func(v int64) *durationpb.Duration { return durationpb.New(time.Duration(v) * time.Millisecond) }
	status := int32(403)
	events := []*kurclv1.EndpointDiagnosticEvent{
		{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS, Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESOLVE,
			Address: address, Port: 443, Elapsed: ms(2), Text: "TEST FIXTURE synthetic trace — not live network output. Trying " + address + ":443..."},
		{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS, Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP,
			Address: address, Port: 443, Elapsed: ms(8), Text: "Connected to " + address + " port 443"},
		{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS, Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS,
			Address: address, Port: 443, Elapsed: ms(21), Text: "TLS handshake failed: certificate verify failed"},
		{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP, Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESOLVE,
			Address: address, Port: 80, Elapsed: ms(2), Text: "Trying " + address + ":80..."},
		{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP, Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP,
			Address: address, Port: 80, Elapsed: ms(7), Text: "Connected to " + address + " port 80"},
		{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP, Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_REQUEST,
			Address: address, Port: 80, Elapsed: ms(9), Text: "GET / HTTP/1.1"},
		{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP, Stage: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESPONSE,
			Address: address, Port: 80, Elapsed: ms(12), Text: "HTTP/1.1 403 Forbidden", HttpStatus: &status},
		{Final: &kurclv1.EndpointDiagnosticResult{
			NodeId: id, Name: name, Addresses: []string{address},
			Attempts: []*kurclv1.EndpointDiagnosticAttempt{
				{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS, Address: address, Port: 443,
					Outcome: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS, ExitCode: 60,
					Error: "certificate verify failed", Elapsed: ms(21), NameLookup: ms(2), Connect: ms(6), TlsHandshake: ms(13)},
				{Scheme: kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP, Address: address, Port: 80,
					Outcome: kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE, HttpStatus: &status,
					Elapsed: ms(12), NameLookup: ms(2), Connect: ms(5), FirstByte: ms(4)},
			},
			Elapsed: ms(33),
		}},
	}
	return newStream(ctx, events, nil), nil
}

// --- deterministic stream ---------------------------------------------------

type stream[T any] struct {
	ctx    context.Context
	items  []T
	index  int
	err    error
	closed chan struct{}
	once   sync.Once
}

func newStream[T any](ctx context.Context, items []T, err error) *stream[T] {
	return &stream[T]{ctx: ctx, items: items, err: err, closed: make(chan struct{})}
}

func (s *stream[T]) Recv() (T, error) {
	var zero T
	if s.index < len(s.items) {
		v := s.items[s.index]
		s.index++
		return v, nil
	}
	if s.err != nil {
		return zero, s.err
	}
	select {
	case <-s.ctx.Done():
		return zero, io.EOF
	case <-s.closed:
		return zero, io.EOF
	}
}

func (s *stream[T]) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// --- data builders ----------------------------------------------------------

type nodeSpec struct {
	id           string
	name         string
	protocol     kurclv1.Protocol
	transport    kurclv1.Transport
	security     kurclv1.SecurityMode
	server       string
	port         uint32
	health       kurclv1.HealthState
	latency      *float64
	enabled      bool
	active       bool
	eligibility  kurclv1.NodeEligibility
	load         kurclv1.NodeLoadState
	compat       kurclv1.CapabilitySupport
	compatReason kurclv1.ReasonCode
	sources      []string
	tested       bool
	cooldown     *time.Time
}

func f(v float64) *float64 { return &v }

func healthy(id, name string, proto kurclv1.Protocol, tr kurclv1.Transport, server string, port uint32, latency float64, sources ...string) nodeSpec {
	return nodeSpec{
		id: id, name: name, protocol: proto, transport: tr, security: kurclv1.SecurityMode_SECURITY_MODE_TLS,
		server: server, port: port, health: kurclv1.HealthState_HEALTH_STATE_HEALTHY, latency: f(latency),
		enabled: true, eligibility: kurclv1.NodeEligibility_NODE_ELIGIBILITY_ELIGIBLE,
		load: kurclv1.NodeLoadState_NODE_LOAD_STATE_LOADED, compat: kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
		sources: sources, tested: true,
	}
}

func buildSnapshots(s Scenario, now time.Time) []*kurclv1.GetSnapshotResponse {
	switch s.ID {
	case F01:
		return []*kurclv1.GetSnapshotResponse{buildConnected(F01, now, false)}
	case F10:
		// Online/recovered generation. The offline phase returns a client error
		// instead of data; Snapshot never advances a read-count phase machine.
		return []*kurclv1.GetSnapshotResponse{buildConnected(F10, now, false)}
	case F11:
		return []*kurclv1.GetSnapshotResponse{buildUnicodeLong(now)}
	case F14:
		return []*kurclv1.GetSnapshotResponse{buildConnected(F14, now, false), buildConnected(F14, now, true)}
	case F02:
		return []*kurclv1.GetSnapshotResponse{buildConnecting(now)}
	case F03:
		return []*kurclv1.GetSnapshotResponse{buildDegraded(now)}
	case F04:
		return []*kurclv1.GetSnapshotResponse{buildFailover(now)}
	case F05:
		return []*kurclv1.GetSnapshotResponse{buildNoLoadable(now)}
	case F06:
		return []*kurclv1.GetSnapshotResponse{buildCoreStopped(now)}
	case F07:
		return []*kurclv1.GetSnapshotResponse{buildCoreMissing(now)}
	case F08:
		return []*kurclv1.GetSnapshotResponse{buildFirstRun(now)}
	case F09:
		return []*kurclv1.GetSnapshotResponse{buildRefreshFailed(now)}
	case F12:
		return []*kurclv1.GetSnapshotResponse{buildDisconnected(now)}
	case F13:
		return []*kurclv1.GetSnapshotResponse{buildTrafficUnsupported(now)}
	default:
		return []*kurclv1.GetSnapshotResponse{buildConnected(F01, now, false)}
	}
}

func connectedSpecs() []nodeSpec {
	specs := []nodeSpec{
		healthy("n-fi-3-main", "Finland 3 · main", kurclv1.Protocol_PROTOCOL_VLESS, kurclv1.Transport_TRANSPORT_XHTTP, "198.51.100.10", 443, 24, "sub-personal"),
		healthy("n-fi-3-alt", "Finland 3 · alt", kurclv1.Protocol_PROTOCOL_VLESS, kurclv1.Transport_TRANSPORT_XHTTP, "198.51.100.11", 443, 31, "sub-personal"),
		healthy("n-nl-1", "Netherlands 1", kurclv1.Protocol_PROTOCOL_HYSTERIA2, kurclv1.Transport_TRANSPORT_QUIC, "198.51.100.20", 443, 41, "sub-personal"),
		healthy("n-se-3", "Sweden 3", kurclv1.Protocol_PROTOCOL_VLESS, kurclv1.Transport_TRANSPORT_XHTTP, "198.51.100.30", 443, 68, "sub-backup"),
	}
	degraded := healthy("n-de-1", "Germany 1", kurclv1.Protocol_PROTOCOL_HYSTERIA2, kurclv1.Transport_TRANSPORT_QUIC, "198.51.100.40", 8443, 88, "sub-backup")
	degraded.health = kurclv1.HealthState_HEALTH_STATE_DEGRADED
	specs = append(specs, degraded)

	incompat := healthy("n-pl-1", "Poland 1", kurclv1.Protocol_PROTOCOL_VLESS, kurclv1.Transport_TRANSPORT_XHTTP, "198.51.100.50", 443, 0, "sub-backup")
	incompat.health = kurclv1.HealthState_HEALTH_STATE_UNKNOWN
	incompat.latency = nil
	incompat.eligibility = kurclv1.NodeEligibility_NODE_ELIGIBILITY_INCOMPATIBLE
	incompat.load = kurclv1.NodeLoadState_NODE_LOAD_STATE_NOT_LOADED
	incompat.compat = kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNKNOWN
	incompat.compatReason = kurclv1.ReasonCode_REASON_CODE_VERSION_MISMATCH
	incompat.tested = false
	specs = append(specs, incompat)

	failed := healthy("n-at-2", "Austria 2", kurclv1.Protocol_PROTOCOL_TROJAN, kurclv1.Transport_TRANSPORT_TCP, "198.51.100.60", 443, 0, "sub-backup")
	failed.health = kurclv1.HealthState_HEALTH_STATE_UNHEALTHY
	failed.latency = nil
	failed.tested = true
	specs = append(specs, failed)

	disabled := healthy("n-ch-2", "Switzerland 2", kurclv1.Protocol_PROTOCOL_SHADOWSOCKS, kurclv1.Transport_TRANSPORT_TCP, "198.51.100.70", 8388, 0, "sub-backup")
	disabled.enabled = false
	disabled.health = kurclv1.HealthState_HEALTH_STATE_DISABLED
	disabled.latency = nil
	disabled.eligibility = kurclv1.NodeEligibility_NODE_ELIGIBILITY_DISABLED
	disabled.load = kurclv1.NodeLoadState_NODE_LOAD_STATE_NOT_LOADED
	disabled.tested = false
	specs = append(specs, disabled)

	cities := []string{"Denmark", "Norway", "France", "Spain", "Italy", "Japan", "Canada", "Brazil", "India", "Australia"}
	protos := []kurclv1.Protocol{kurclv1.Protocol_PROTOCOL_VLESS, kurclv1.Protocol_PROTOCOL_HYSTERIA2, kurclv1.Protocol_PROTOCOL_VMESS}
	transports := []kurclv1.Transport{kurclv1.Transport_TRANSPORT_XHTTP, kurclv1.Transport_TRANSPORT_QUIC, kurclv1.Transport_TRANSPORT_WS}
	for i, city := range cities {
		p := protos[i%len(protos)]
		tr := transports[i%len(transports)]
		src := "sub-personal"
		if i%2 == 1 {
			src = "sub-backup"
		}
		specs = append(specs, healthy(
			fmt.Sprintf("n-%02d", i+10), fmt.Sprintf("%s %d", city, i+1), p, tr,
			fmt.Sprintf("198.51.100.%d", 100+i), uint32(443+i%5), float64(90+i*13), src))
	}
	return specs
}

func buildConnected(id ID, now time.Time, dropFirst bool) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()
	if dropFirst {
		// F14: the previously selected node disappears; selection moves on.
		specs = specs[1:]
	}
	activeID := specs[0].id
	specs[0].active = true
	return assemble(id, now, assembleInput{
		state:    kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
		desired:  kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs:    specs,
		activeID: activeID,
		subs: []*kurclv1.Subscription{
			subscription("sub-personal", "Personal", "https://provider.example/personal", 12, 2, now),
			subscription("sub-backup", "Backup", "https://provider.example/backup", 8, 1, now),
		},
		core:    coreReady(now),
		socks:   socksVerified(now),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY),
		uptime:  1122,
	})
}

func buildConnecting(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()
	return assemble(F02, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_CONNECTING, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs: specs, subs: []*kurclv1.Subscription{subscription("sub-personal", "Personal", "https://provider.example/personal", 18, 2, now)},
		core: coreReady(now), socks: socksListening(now),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED),
		ops: []*kurclv1.Operation{{Id: "op-test-initial", Kind: kurclv1.OperationKind_OPERATION_KIND_TEST,
			State: kurclv1.OperationState_OPERATION_STATE_RUNNING, Progress: &kurclv1.Progress{Completed: 7, Total: 18}}},
		retry:  &kurclv1.DaemonStatus{RetryPhase: "selection", RetryAt: timestamppb.New(now.Add(12 * time.Second)), RetryAttempt: 1},
		uptime: 40,
	})
}

// buildUnicodeLong produces a pool with long names, CJK/emoji and a hostile
// control-sequence name so F11 exercises clipping and sanitization for real.
func buildUnicodeLong(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()
	if len(specs) > 0 {
		specs[0].name = "Finland 3 · main — a very long node name that must be clipped with an ellipsis and never overflow the table cell"
		specs[0].active = true
	}
	if len(specs) > 1 {
		specs[1].name = "日本 · 東京ノード · 非常に長い名前のテスト"
	}
	if len(specs) > 2 {
		specs[2].name = "Flag 🇫🇮 emoji name · combining ééé · zero​width"
	}
	if len(specs) > 3 {
		// A malicious name carrying an OSC/CSI payload must be neutralized.
		specs[3].name = "Evil\x1b]52;c;ZWNobw==\x07\x1b[31m node"
	}
	return assemble(F11, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_CONNECTED, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs: specs, activeID: specs[0].id,
		subs: []*kurclv1.Subscription{
			subscription("sub-personal", "Personal — 日本語 · very long source name that clips safely", "https://provider.example/personal", 12, 2, now),
			subscription("sub-backup", "Backup", "https://provider.example/backup", 8, 1, now),
		},
		core: coreReady(now), socks: socksVerified(now),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY),
		uptime:  1122,
	})
}

func buildDegraded(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()
	activeID := specs[0].id
	specs[0].active = true
	specs[0].health = kurclv1.HealthState_HEALTH_STATE_DEGRADED
	snap := assemble(F03, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_CONNECTED, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs: specs, activeID: activeID,
		subs: []*kurclv1.Subscription{
			subscription("sub-personal", "Personal", "https://provider.example/personal", 12, 2, now),
			subscription("sub-backup", "Backup", "https://provider.example/backup", 8, 1, now),
		},
		core: coreReady(now), socks: socksVerified(now),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY),
		uptime:  546,
	})
	d := snap.GetCoreDiagnostics()
	_ = d
	return snap
}

func buildFailover(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()
	activeID := specs[0].id
	specs[0].active = true
	specs[0].health = kurclv1.HealthState_HEALTH_STATE_UNHEALTHY
	specs[0].latency = nil
	return assemble(F04, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_FAILOVER, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs: specs, activeID: activeID,
		subs: []*kurclv1.Subscription{
			subscription("sub-personal", "Personal", "https://provider.example/personal", 12, 2, now),
			subscription("sub-backup", "Backup", "https://provider.example/backup", 8, 1, now),
		},
		core: coreReady(now), socks: socksListening(now),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED),
		retry:   &kurclv1.DaemonStatus{RetryPhase: "selection", RetryAt: timestamppb.New(now.Add(8 * time.Second)), RetryAttempt: 2},
		ops: []*kurclv1.Operation{{Id: "op-test-failover", Kind: kurclv1.OperationKind_OPERATION_KIND_TEST,
			State: kurclv1.OperationState_OPERATION_STATE_RUNNING, Progress: &kurclv1.Progress{Completed: 7, Total: 18}}},
		uptime: 903,
	})
}

func buildNoLoadable(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := make([]nodeSpec, 0, 4)
	for i := 1; i <= 4; i++ {
		n := healthy(fmt.Sprintf("n-xhttp-%d", i), fmt.Sprintf("XHTTP Node %d", i), kurclv1.Protocol_PROTOCOL_VLESS, kurclv1.Transport_TRANSPORT_XHTTP, fmt.Sprintf("203.0.113.%d", i), 443, 0, "sub-personal")
		n.health = kurclv1.HealthState_HEALTH_STATE_UNKNOWN
		n.latency = nil
		n.eligibility = kurclv1.NodeEligibility_NODE_ELIGIBILITY_BLOCKED
		n.load = kurclv1.NodeLoadState_NODE_LOAD_STATE_NOT_LOADED
		n.compat = kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNKNOWN
		n.compatReason = kurclv1.ReasonCode_REASON_CODE_VERSION_MISMATCH
		n.tested = false
		specs = append(specs, n)
	}
	return assemble(F05, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs:     specs,
		subs:      []*kurclv1.Subscription{subscription("sub-personal", "Personal", "https://provider.example/personal", 4, 0, now)},
		core:      coreVersionMismatch(now),
		socks:     socksStopped(),
		traffic:   capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED),
		diag:      coreDiagMismatch(now),
		lastError: "no nodes are loadable by the configured core",
		uptime:    61,
	})
}

func buildCoreStopped(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()
	return assemble(F06, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs: specs[:4], subs: []*kurclv1.Subscription{subscription("sub-personal", "Personal", "https://provider.example/personal", 4, 0, now)},
		core:      coreStopped(now),
		socks:     socksStopped(),
		traffic:   capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED),
		diag:      coreDiagStopped(now),
		lastError: "core is not running",
		uptime:    300,
	})
}

func buildCoreMissing(now time.Time) *kurclv1.GetSnapshotResponse {
	return assemble(F07, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_CORE_ERROR, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		subs:      []*kurclv1.Subscription{subscription("sub-personal", "Personal", "https://provider.example/personal", 4, 0, now)},
		core:      coreStopped(now),
		socks:     socksStopped(),
		traffic:   capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED),
		diag:      coreDiagMissing(now),
		lastError: "configured core executable was not found",
		uptime:    12,
	})
}

func buildFirstRun(now time.Time) *kurclv1.GetSnapshotResponse {
	return assemble(F08, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_IDLE, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		core: coreReady(now), socks: socksStopped(),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED),
		uptime:  3,
	})
}

func buildRefreshFailed(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()[:4]
	sub := subscription("sub-personal", "Personal", "https://provider.example/personal", 12, 2, now)
	sub.LastAttempt = timestamppb.New(now.Add(-2 * time.Minute))
	sub.LastSuccess = timestamppb.New(now.Add(-4 * time.Hour))
	sub.NextRefresh = timestamppb.New(now.Add(2 * time.Hour))
	sub.LastError = "refresh failed; using last valid snapshot"
	sub.LastErrorDetail = &kurclv1.Reason{Code: kurclv1.ReasonCode_REASON_CODE_VALIDATION_FAILED, Message: "provider returned an invalid payload"}
	return assemble(F09, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_CONNECTED, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs: specs, activeID: specs[0].id,
		subs: []*kurclv1.Subscription{sub},
		core: coreReady(now), socks: socksVerified(now),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY),
		uptime:  2400,
	})
}

func buildDisconnected(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()[:6]
	return assemble(F12, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_IDLE, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED,
		specs: specs, subs: []*kurclv1.Subscription{subscription("sub-personal", "Personal", "https://provider.example/personal", 12, 2, now)},
		core: coreReady(now), socks: socksStopped(),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED),
		uptime:  600,
	})
}

func buildTrafficUnsupported(now time.Time) *kurclv1.GetSnapshotResponse {
	specs := connectedSpecs()
	specs[0].active = true
	return assemble(F13, now, assembleInput{
		state: kurclv1.DaemonState_DAEMON_STATE_CONNECTED, desired: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
		specs: specs, activeID: specs[0].id,
		subs: []*kurclv1.Subscription{subscription("sub-personal", "Personal", "https://provider.example/personal", 12, 2, now)},
		core: coreReady(now), socks: socksVerified(now),
		traffic: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNSUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_UNKNOWN),
		uptime:  420,
	})
}

type assembleInput struct {
	state     kurclv1.DaemonState
	desired   kurclv1.DesiredConnectivity
	specs     []nodeSpec
	subs      []*kurclv1.Subscription
	core      *kurclv1.CoreStatus
	socks     *kurclv1.Socks5Status
	traffic   *kurclv1.CapabilityStatus
	diag      *kurclv1.CoreDiagnostics
	routing   *kurclv1.RoutingStatus
	activeID  string
	retry     *kurclv1.DaemonStatus
	ops       []*kurclv1.Operation
	lastError string
	uptime    int64
}

func assemble(id ID, now time.Time, in assembleInput) *kurclv1.GetSnapshotResponse {
	if in.core == nil {
		in.core = coreReady(now)
	}
	if in.socks == nil {
		in.socks = socksStopped()
	}
	if in.traffic == nil {
		in.traffic = capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY)
	}
	pool := &kurclv1.PoolSummary{}
	nodes := make([]*kurclv1.NodeSummary, 0, len(in.specs))
	for _, s := range in.specs {
		nodes = append(nodes, toProto(s, now))
		pool.Imported++
		if s.enabled {
			// enabled denominator
		}
		switch s.eligibility {
		case kurclv1.NodeEligibility_NODE_ELIGIBILITY_ELIGIBLE:
			pool.Eligible++
		case kurclv1.NodeEligibility_NODE_ELIGIBILITY_INCOMPATIBLE:
			pool.Incompatible++
		case kurclv1.NodeEligibility_NODE_ELIGIBILITY_DISABLED:
			pool.Disabled++
		}
		if s.load == kurclv1.NodeLoadState_NODE_LOAD_STATE_LOADED {
			pool.Loaded++
		}
		if s.tested {
			pool.Tested++
		} else {
			pool.Untested++
		}
		switch s.health {
		case kurclv1.HealthState_HEALTH_STATE_HEALTHY:
			pool.Healthy++
		case kurclv1.HealthState_HEALTH_STATE_DEGRADED:
			pool.Degraded++
		case kurclv1.HealthState_HEALTH_STATE_UNHEALTHY:
			pool.Failed++
		}
	}
	routing := in.routing
	if routing == nil {
		state := kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED
		if in.desired == kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED {
			state = kurclv1.RouteApplyState_ROUTE_APPLY_STATE_INACTIVE
		}
		routing = &kurclv1.RoutingStatus{
			ConfiguredMode:      kurclv1.RouteMode_ROUTE_MODE_STICKY,
			EffectiveMode:       kurclv1.RouteMode_ROUTE_MODE_STICKY,
			Generation:          1,
			EffectiveGeneration: 1,
			State:               state,
			ActiveNodeId:        in.activeID,
			SupportedModes: []kurclv1.RouteMode{
				kurclv1.RouteMode_ROUTE_MODE_STICKY,
				kurclv1.RouteMode_ROUTE_MODE_SINGLE,
				kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
			},
			LiveMembership: true,
			Supported:      true,
		}
	}
	selectionID := in.activeID
	if routing.GetEffectiveMode() == kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN {
		selectionID = ""
	}
	for _, n := range nodes {
		n.Active = selectionID != "" && n.GetId() == selectionID
		n.Pinned = routing.GetConfiguredMode() == kurclv1.RouteMode_ROUTE_MODE_SINGLE && n.GetId() == routing.GetPinnedNodeId()
		n.BalancedMember = routing.GetEffectiveMode() == kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN && containsString(routing.GetBalancedMemberIds(), n.GetId())
	}
	status := &kurclv1.DaemonStatus{
		State:               in.state,
		DesiredConnectivity: in.desired,
		Core:                in.core,
		Selection:           &kurclv1.Selection{NodeId: selectionID, Generation: 1, SelectedAt: timestamppb.New(now.Add(-18 * time.Minute))},
		Routing:             routing,
		Socks5Address:       in.socks.GetConfiguredAddress(),
		UptimeSeconds:       in.uptime,
		EventSequence:       42,
		AppVersion:          "v0.1.0-fixture",
		ConfigPath:          "/home/user/.config/kurcl/config.yaml",
		LastError:           in.lastError,
		Revision:            7,
		Socks5:              in.socks,
		Pool:                pool,
		Operations:          in.ops,
		TrafficStream:       in.traffic,
		LogStream:           capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY),
		LogHistory:          &kurclv1.LogHistory{Capacity: 2000, Retained: 128, FirstSequence: 1, LastSequence: 128},
		LogSources:          logSources(),
	}
	if in.retry != nil {
		status.RetryPhase = in.retry.GetRetryPhase()
		status.RetryAt = in.retry.GetRetryAt()
		status.RetryAttempt = in.retry.GetRetryAttempt()
	}
	return &kurclv1.GetSnapshotResponse{
		Status:          status,
		Nodes:           nodes,
		Subscriptions:   in.subs,
		Cursor:          &kurclv1.EventCursor{Sequence: 42, SnapshotId: "fixture-" + string(id)},
		Pool:            pool,
		Socks5:          in.socks,
		Operations:      in.ops,
		CoreDiagnostics: in.diag,
		Revision:        7,
		TrafficStream:   in.traffic,
		LogStream:       status.LogStream,
		LogHistory:      status.LogHistory,
		LogSources:      status.LogSources,
	}
}

func toProto(s nodeSpec, now time.Time) *kurclv1.NodeSummary {
	n := &kurclv1.NodeSummary{
		Id: s.id, Name: s.name, Enabled: s.enabled, Protocol: s.protocol, Transport: s.transport,
		Security: s.security, Server: s.server, Port: s.port, Health: s.health, LatencyMs: s.latency,
		SourceIds: s.sources, Active: s.active, Eligibility: s.eligibility, LoadState: s.load,
		CompatibilitySupport: s.compat, Tested: s.tested, Loaded: s.load == kurclv1.NodeLoadState_NODE_LOAD_STATE_LOADED,
		InPool: s.enabled && s.eligibility != kurclv1.NodeEligibility_NODE_ELIGIBILITY_NOT_IN_POOL,
	}
	if s.tested {
		n.LastChecked = timestamppb.New(now.Add(-3 * time.Second))
	}
	if s.compatReason != 0 {
		n.CompatibilityReason = &kurclv1.Reason{Code: s.compatReason, Message: "requires Mihomo v1.19.34; detected v1.19.3"}
	}
	if s.cooldown != nil {
		n.CooldownUntil = timestamppb.New(*s.cooldown)
	}
	return n
}

func buildDetail(n *kurclv1.NodeSummary, now time.Time) *kurclv1.NodeDetail {
	d := &kurclv1.NodeDetail{
		Summary: n,
		Connection: &kurclv1.NodeConnection{
			Protocol: n.GetProtocol(), Server: n.GetServer(), Port: n.GetPort(),
			Transport: n.GetTransport(), Security: n.GetSecurity(),
			ServerName: "example.net", Alpn: []string{"h2", "http/1.1"},
			TransportMode: "auto", Udp: n.GetProtocol() != kurclv1.Protocol_PROTOCOL_VLESS,
		},
	}
	mk := func(kind kurclv1.CheckType, outcome kurclv1.CheckOutcome, latency *float64) *kurclv1.HealthCheckResult {
		r := &kurclv1.HealthCheckResult{
			NodeId: n.GetId(), Check: kind, Outcome: outcome, At: timestamppb.New(now.Add(-3 * time.Second)),
			ExpectedStatus: 204, LatencyMs: latency,
		}
		switch outcome {
		case kurclv1.CheckOutcome_CHECK_OUTCOME_PASS:
			r.State = kurclv1.HealthState_HEALTH_STATE_HEALTHY
			r.StatusCode = 204
		case kurclv1.CheckOutcome_CHECK_OUTCOME_FAIL:
			r.State = kurclv1.HealthState_HEALTH_STATE_UNHEALTHY
			r.FailureCode = &kurclv1.Reason{Code: kurclv1.ReasonCode_REASON_CODE_VALIDATION_FAILED, Message: "expected HTTP 204, got timeout"}
		case kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_NEEDED:
			r.State = kurclv1.HealthState_HEALTH_STATE_UNKNOWN
			r.FailureCode = &kurclv1.Reason{Code: kurclv1.ReasonCode_REASON_CODE_PRIMARY_SUCCEEDED}
		default:
			r.State = kurclv1.HealthState_HEALTH_STATE_UNKNOWN
		}
		return r
	}
	switch n.GetHealth() {
	case kurclv1.HealthState_HEALTH_STATE_HEALTHY:
		d.Checks = []*kurclv1.HealthCheckResult{
			mk(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_PASS, n.LatencyMs),
			mk(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_NEEDED, nil),
			mk(kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.CheckOutcome_CHECK_OUTCOME_PASS, n.LatencyMs),
		}
	case kurclv1.HealthState_HEALTH_STATE_DEGRADED:
		d.Checks = []*kurclv1.HealthCheckResult{
			mk(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_FAIL, nil),
			mk(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_PASS, n.LatencyMs),
			mk(kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.CheckOutcome_CHECK_OUTCOME_PASS, n.LatencyMs),
		}
	case kurclv1.HealthState_HEALTH_STATE_UNHEALTHY:
		d.Checks = []*kurclv1.HealthCheckResult{
			mk(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_FAIL, nil),
			mk(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_FAIL, nil),
			mk(kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.CheckOutcome_CHECK_OUTCOME_FAIL, nil),
		}
	default:
		d.Checks = []*kurclv1.HealthCheckResult{
			mk(kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_RUN, nil),
			mk(kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_RUN, nil),
			mk(kurclv1.CheckType_CHECK_TYPE_PING, kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_RUN, nil),
		}
	}
	return d
}

func subscription(id, name, url string, nodes, shared uint32, now time.Time) *kurclv1.Subscription {
	return &kurclv1.Subscription{
		Id: id, Name: name, RedactedUrl: url, Enabled: true, NodeCount: nodes,
		LastRefresh: timestamppb.New(now.Add(-4 * time.Minute)), RefreshInterval: durationpb.New(6 * time.Hour),
		Revision: 2, LastAttempt: timestamppb.New(now.Add(-4 * time.Minute)), LastSuccess: timestamppb.New(now.Add(-4 * time.Minute)),
		NextRefresh: timestamppb.New(now.Add(5*time.Hour + 56*time.Minute)), FetchMode: "direct", SharedNodeCount: shared,
	}
}

func capStatus(s kurclv1.CapabilitySupport, a kurclv1.AvailabilityState) *kurclv1.CapabilityStatus {
	return &kurclv1.CapabilityStatus{Support: s, Availability: a}
}

func logSources() []*kurclv1.LogSourceStatus {
	return []*kurclv1.LogSourceStatus{
		{Source: "daemon", Status: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY)},
		{Source: "core", Status: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY)},
		{Source: "health", Status: capStatus(kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED, kurclv1.AvailabilityState_AVAILABILITY_STATE_READY)},
	}
}

func coreReady(now time.Time) *kurclv1.CoreStatus {
	return &kurclv1.CoreStatus{Id: "mihomo", Version: "1.19.34", State: kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_READY, Since: timestamppb.New(now.Add(-18 * time.Minute))}
}

func coreStopped(now time.Time) *kurclv1.CoreStatus {
	return &kurclv1.CoreStatus{Id: "mihomo", Version: "1.19.34", State: kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPED}
}

func coreVersionMismatch(now time.Time) *kurclv1.CoreStatus {
	return &kurclv1.CoreStatus{Id: "mihomo", Version: "", State: kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPED}
}

func socksVerified(now time.Time) *kurclv1.Socks5Status {
	return &kurclv1.Socks5Status{ConfiguredAddress: "127.0.0.1:1080", State: kurclv1.ListenerState_LISTENER_STATE_VERIFIED,
		VerifiedAt: timestamppb.New(now.Add(-18 * time.Minute)), LastResult: kurclv1.CheckOutcome_CHECK_OUTCOME_PASS}
}

func socksListening(now time.Time) *kurclv1.Socks5Status {
	return &kurclv1.Socks5Status{ConfiguredAddress: "127.0.0.1:1080", State: kurclv1.ListenerState_LISTENER_STATE_LISTENING}
}

func socksStopped() *kurclv1.Socks5Status {
	return &kurclv1.Socks5Status{ConfiguredAddress: "127.0.0.1:1080", State: kurclv1.ListenerState_LISTENER_STATE_STOPPED}
}

func coreDiagMismatch(now time.Time) *kurclv1.CoreDiagnostics {
	return &kurclv1.CoreDiagnostics{
		CoreId: "mihomo", BinaryPath: "/usr/bin/mihomo", InstalledVersion: "1.19.3",
		RequiredVersion: "1.19.34", ProcessState: kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPED,
		VersionCheck: &kurclv1.CapabilityStatus{Support: kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNKNOWN,
			Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_BLOCKED,
			Reason:       &kurclv1.Reason{Code: kurclv1.ReasonCode_REASON_CODE_VERSION_MISMATCH, Message: "requires Mihomo v1.19.34; detected v1.19.3"}},
	}
}

func coreDiagStopped(now time.Time) *kurclv1.CoreDiagnostics {
	return &kurclv1.CoreDiagnostics{
		CoreId: "mihomo", BinaryPath: "/usr/bin/mihomo", InstalledVersion: "1.19.34",
		RequiredVersion: "1.19.34", ProcessState: kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPED,
		VersionCheck: &kurclv1.CapabilityStatus{Support: kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
			Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_READY},
	}
}

func coreDiagMissing(now time.Time) *kurclv1.CoreDiagnostics {
	return &kurclv1.CoreDiagnostics{
		CoreId: "mihomo", BinaryPath: "/opt/kurcl/bin/mihomo",
		VersionDetectionError: "exec: no such file or directory", RequiredVersion: "1.19.34",
		ProcessState: kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPED,
		VersionCheck: &kurclv1.CapabilityStatus{Support: kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNKNOWN,
			Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_BLOCKED,
			Reason:       &kurclv1.Reason{Code: kurclv1.ReasonCode_REASON_CODE_BINARY_NOT_FOUND, Message: "core executable not found"}},
	}
}

func buildConfig() *kurclv1.GetConfigResponse {
	field := func(key, label, value, kind string, options ...string) *kurclv1.ConfigField {
		return &kurclv1.ConfigField{Key: key, Label: label, Value: value, Kind: kind, Options: options}
	}
	return &kurclv1.GetConfigResponse{
		Path: "/home/user/.config/kurcl/config.yaml", Revision: 3,
		Status: kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_APPLIED,
		Categories: []*kurclv1.ConfigCategory{
			{Name: "general", Label: "General", Fields: []*kurclv1.ConfigField{
				field("daemon.auto_connect", "Auto-connect (first initialization)", "true", "bool"),
				{Key: "config.path", Label: "Configuration path", Value: "/home/user/.config/kurcl/config.yaml", ReadOnly: true, Kind: "path"},
			}},
			{Name: "socks5", Label: "SOCKS5 listener", Fields: []*kurclv1.ConfigField{
				field("socks5.listen", "Listen address", "127.0.0.1", "listen"),
				field("socks5.port", "Port", "1080", "int"),
			}},
			{Name: "core", Label: "Core", Fields: []*kurclv1.ConfigField{
				field("core.type", "Adapter", "mihomo", "enum", "mihomo"),
				field("core.binary", "Executable", "/usr/bin/mihomo", "path"),
				field("core.max_nodes", "Max loaded nodes", "128", "int"),
			}},
			{Name: "selection", Label: "Selection", Fields: []*kurclv1.ConfigField{
				field("selector.strategy", "Strategy", "sticky-lowest-latency", "enum", "sticky-lowest-latency"),
				field("selector.failback", "Automatic failback", "false", "bool"),
				field("selector.selection_timeout", "Selection timeout", "1m0s", "duration"),
				field("selector.cooldown.initial", "Cooldown initial", "30s", "duration"),
				field("selector.cooldown.maximum", "Cooldown maximum", "5m0s", "duration"),
			}},
			{Name: "healthcheck", Label: "Health checks", Fields: []*kurclv1.ConfigField{
				field("healthcheck.active_interval", "Active interval", "10s", "duration"),
				field("healthcheck.standby_interval", "Standby interval", "2m0s", "duration"),
				field("healthcheck.concurrency", "Concurrency", "8", "int"),
				field("healthcheck.failure_threshold", "Failure threshold", "2", "int"),
				field("healthcheck.max_result_age", "Max result age", "2m0s", "duration"),
				field("healthcheck.vpn_connect.url", "VPN connect URL", "https://www.gstatic.com/generate_204", "url"),
				field("healthcheck.vpn_connect.expected_status", "VPN expected status", "204", "int"),
				field("healthcheck.vpn_connect.timeout", "VPN timeout", "5s", "duration"),
				field("healthcheck.fallback_connect.url", "Fallback URL", "https://cp.cloudflare.com/generate_204", "url"),
				field("healthcheck.fallback_connect.expected_status", "Fallback expected status", "204", "int"),
				field("healthcheck.fallback_connect.timeout", "Fallback timeout", "5s", "duration"),
				field("healthcheck.ping.url", "Ping URL", "https://www.gstatic.com/generate_204", "url"),
				field("healthcheck.ping.expected_status", "Ping expected status", "204", "int"),
				field("healthcheck.ping.samples", "Ping samples", "3", "int"),
				field("healthcheck.ping.timeout", "Ping timeout", "5s", "duration"),
				field("healthcheck.ping.aggregation", "Ping aggregation", "median", "enum", "median"),
			}},
			{Name: "subscriptions", Label: "Subscriptions", Fields: []*kurclv1.ConfigField{
				field("subscriptions.refresh_interval", "Default refresh interval", "6h0m0s", "duration"),
				field("subscriptions.fetch_mode", "Default fetch mode", "direct", "enum", "direct", "proxy"),
				{Key: "subscriptions.proxy_url", Label: "Fetch proxy", Value: "", Secret: true, Kind: "url"},
				field("subscriptions.fetch_timeout", "Fetch timeout", "30s", "duration"),
				field("subscriptions.max_concurrent_fetches", "Max concurrent fetches", "4", "int"),
				field("subscriptions.max_response_bytes", "Max response bytes", "8388608", "int"),
				field("subscriptions.max_nodes", "Max nodes", "5000", "int"),
				field("subscriptions.max_line_bytes", "Max line bytes", "65536", "int"),
				field("subscriptions.max_attempts", "Max attempts", "3", "int"),
			}},
			{Name: "logging", Label: "Logging", Fields: []*kurclv1.ConfigField{
				field("logging.level", "Level", "info", "enum", "debug", "info", "warn", "error"),
				field("logging.format", "Format", "text", "enum", "text", "json"),
			}},
		},
	}
}

func buildLogs(s Scenario, now time.Time) []*kurclv1.LogEntry {
	type logSpec struct {
		src    string
		lvl    kurclv1.LogLevel
		msg    string
		fields map[string]string
	}
	base := []logSpec{
		{"daemon", kurclv1.LogLevel_LOG_LEVEL_INFO, "daemon started", map[string]string{"phase": "startup"}},
		{"health", kurclv1.LogLevel_LOG_LEVEL_INFO, "initial probe completed: 12 healthy / 18 nodes", map[string]string{"healthy": "12", "total": "18"}},
		{"selector", kurclv1.LogLevel_LOG_LEVEL_INFO, "selected Finland 3 · main", map[string]string{"node": "Finland 3 · main", "latency_ms": "24"}},
		{"daemon", kurclv1.LogLevel_LOG_LEVEL_WARN, "node compatibility check rejected 1 node", map[string]string{"rejected": "1"}},
		{"subscription", kurclv1.LogLevel_LOG_LEVEL_INFO, "refreshed Personal", map[string]string{"source": "Personal"}},
		{"core", kurclv1.LogLevel_LOG_LEVEL_INFO, "listener started on 127.0.0.1:1080", map[string]string{"address": "127.0.0.1:1080"}},
		{"health", kurclv1.LogLevel_LOG_LEVEL_INFO, "fallback not needed; primary succeeded", map[string]string{"check": "fallback", "outcome": "NOT_NEEDED"}},
		{"daemon", kurclv1.LogLevel_LOG_LEVEL_INFO, "SOCKS5 production path verified", map[string]string{"check": "socks5", "outcome": "PASS"}},
	}
	if s.ID == F06 {
		base = []logSpec{
			{"daemon", kurclv1.LogLevel_LOG_LEVEL_INFO, "daemon alive; core is not running", map[string]string{"core": "STOPPED"}},
			{"daemon", kurclv1.LogLevel_LOG_LEVEL_WARN, "proxy routing is fail-closed", map[string]string{"fail_closed": "true"}},
			{"subscription", kurclv1.LogLevel_LOG_LEVEL_INFO, "using last valid snapshot", nil},
		}
	}
	if s.ID == F11 {
		base = append(base, logSpec{"core", kurclv1.LogLevel_LOG_LEVEL_ERROR, "upstream error: 界界界 repeated long message that must wrap safely without splitting graphemes", map[string]string{"node": "界界界", "reason": "timeout"}})
	}
	out := make([]*kurclv1.LogEntry, 0, len(base))
	for i, b := range base {
		out = append(out, &kurclv1.LogEntry{
			At:       timestamppb.New(now.Add(-time.Duration(len(base)-i) * 2 * time.Second)),
			Level:    b.lvl,
			Source:   b.src,
			Message:  b.msg,
			Sequence: uint64(i + 1),
			Fields:   b.fields,
		})
	}
	return out
}

// buildTraffic returns a contract-shaped sample sequence (TRAFFIC-CONTRACT.md):
// a priming sample with no interval, real 1s intervals, a skipped tick (2s
// interval), a duplicate-totals sample (true 0-byte delta with a valid 1s
// interval => a legitimate 0 rate), and a counter reset that starts a new epoch.
// Totals are monotonic within an epoch; session counters are coherent.
func buildTraffic(now time.Time) []*kurclv1.TrafficSample {
	type step struct {
		upDelta, downDelta uint64
		interval           time.Duration
		reset              bool
	}
	steps := []step{
		{0, 0, 0, false}, // priming: no interval
		{1200, 24000, time.Second, false},
		{1500, 26000, time.Second, false},
		{1300, 25000, time.Second, false},
		{0, 0, time.Second, false},            // duplicate totals: true 0 delta
		{1800, 30000, 2 * time.Second, false}, // skipped tick
		{1400, 27000, time.Second, false},
		{900, 12000, time.Second, true}, // counter reset -> new epoch
		{1100, 21000, time.Second, false},
		{1250, 23000, time.Second, false},
	}
	out := make([]*kurclv1.TrafficSample, 0, len(steps))
	var upTotal, downTotal, sessionUp, sessionDown uint64
	epoch := uint64(1)
	base := now.Add(-time.Duration(len(steps)) * time.Second)
	for i, st := range steps {
		if st.reset {
			epoch++
			upTotal, downTotal = 0, 0
		}
		upTotal += st.upDelta
		downTotal += st.downDelta
		sessionUp += st.upDelta
		sessionDown += st.downDelta
		sample := &kurclv1.TrafficSample{
			At:                timestamppb.New(base.Add(time.Duration(i) * time.Second)),
			UpBytes:           st.upDelta,
			DownBytes:         st.downDelta,
			HasTotals:         true,
			UpTotal:           upTotal,
			DownTotal:         downTotal,
			CounterReset:      st.reset,
			CounterEpoch:      epoch,
			SessionUpBytes:    sessionUp,
			SessionDownBytes:  sessionDown,
			ActiveConnections: 4,
		}
		if st.interval > 0 {
			sample.Interval = durationpb.New(st.interval)
		}
		out = append(out, sample)
	}
	return out
}

// TrafficViews returns deterministic traffic samples for fixture pages that are
// rendered without the root stream loop. Missing samples remain gaps.
func TrafficViews(clock pages.Clock, count int) []viewmodel.TrafficSampleView {
	now := clock.Now()
	out := make([]viewmodel.TrafficSampleView, 0, count)
	var upTotal, downTotal, sessionUp, sessionDown uint64
	epoch := uint64(1)
	for i := 0; i < count; i++ {
		u := uint64(1200 + i*180)
		d := uint64(24000 + (i%7)*900)
		s := viewmodel.TrafficSampleView{
			At:           now.Add(-time.Duration(count-i) * time.Second),
			Up:           u,
			Down:         d,
			Interval:     time.Second,
			ActiveConns:  4,
			HasTotals:    true,
			CounterEpoch: epoch,
		}
		if i == 0 {
			// Priming: no interval, no delta.
			s.Up, s.Down, s.Interval = 0, 0, 0
		}
		if i == 9 || i == 10 {
			s.Missing = true
		}
		upTotal += s.Up
		downTotal += s.Down
		sessionUp += s.Up
		sessionDown += s.Down
		s.UpTotal, s.DownTotal = upTotal, downTotal
		s.SessionUp, s.SessionDown = sessionUp, sessionDown
		out = append(out, s)
	}
	return out
}

// ActivityViews returns deterministic meaningful state changes for the
// Overview activity panel.
func ActivityViews(clock pages.Clock) []viewmodel.ActivityView {
	return ActivityFor(F01, clock)
}

// activityForScenario returns meaningful, scenario-specific events so F05/F06/
// F07/F08/F12/F14 do not display F01's connected-pool history (which would
// contradict their own hero and pool). F08 has none (nothing has happened yet).
// ActivityFor returns the deterministic, scenario-specific activity history.
func ActivityFor(id ID, clock pages.Clock) []viewmodel.ActivityView {
	now := clock.Now()
	at := func(sec int) time.Time { return now.Add(-time.Duration(sec) * time.Second) }
	ev := func(sec int, level viewmodel.LogLevel, source, msg string) viewmodel.ActivityView {
		return viewmodel.ActivityView{At: at(sec), Level: level, Source: source, Message: msg}
	}
	switch id {
	case F01:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelInfo, "selector", "Selected Finland 3 · main (24 ms)"),
			ev(4, viewmodel.LogLevelInfo, "health", "Initial probe completed: 12 healthy / 18 nodes"),
			ev(15, viewmodel.LogLevelInfo, "subscription", "Refreshed Personal"),
		}
	case F02:
		return []viewmodel.ActivityView{
			ev(1, viewmodel.LogLevelInfo, "selector", "Selection round started"),
			ev(3, viewmodel.LogLevelInfo, "health", "Testing 7 of 18 eligible nodes"),
		}
	case F03:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelWarn, "health", "Primary target failed; fallback passed"),
			ev(6, viewmodel.LogLevelInfo, "selector", "Staying on active node (degraded)"),
		}
	case F04:
		return []viewmodel.ActivityView{
			ev(1, viewmodel.LogLevelWarn, "health", "Active node failed both targets"),
			ev(2, viewmodel.LogLevelInfo, "selector", "Failover: selecting next candidate"),
		}
	case F05:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelWarn, "core", "Version check failed: installed 1.19.3, required 1.19.34"),
			ev(5, viewmodel.LogLevelWarn, "selector", "No eligible nodes (4 version-blocked)"),
		}
	case F06:
		return []viewmodel.ActivityView{
			ev(3, viewmodel.LogLevelWarn, "core", "Proxy core stopped"),
			ev(4, viewmodel.LogLevelInfo, "daemon", "Proxy routing is fail-closed"),
		}
	case F07:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelError, "core", "Core executable not found: /opt/kurcl/bin/mihomo"),
			ev(5, viewmodel.LogLevelWarn, "daemon", "No nodes loadable until the core is fixed"),
		}
	case F08:
		return nil // first run: nothing has happened yet
	case F09:
		return []viewmodel.ActivityView{
			ev(120, viewmodel.LogLevelWarn, "subscription", "Refresh failed; using last valid snapshot"),
			ev(240, viewmodel.LogLevelInfo, "subscription", "Last successful refresh retained"),
		}
	case F10:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelError, "daemon", "Daemon unreachable; reconnecting"),
			ev(8, viewmodel.LogLevelInfo, "daemon", "State marked stale; live actions disabled"),
		}
	case F11:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelInfo, "selector", "Selected 日本 · 東京ノード · 非常に長い名前のテスト"),
			ev(4, viewmodel.LogLevelWarn, "core", "Sanitized a control-sequence payload from an imported name"),
		}
	case F12:
		return []viewmodel.ActivityView{
			ev(3, viewmodel.LogLevelInfo, "daemon", "Proxy disconnected (manual)"),
			ev(4, viewmodel.LogLevelInfo, "daemon", "Auto-connect suspended until explicit connect"),
		}
	case F13:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelInfo, "core", "Connected; traffic metrics unsupported by this core"),
		}
	case F14:
		return []viewmodel.ActivityView{
			ev(2, viewmodel.LogLevelWarn, "selector", "Selected node removed from the pool"),
			ev(3, viewmodel.LogLevelInfo, "daemon", "Cursor moved to the nearest row; production selection unchanged"),
		}
	}
	return nil
}

// SeedFrame implements pages.FrameSeed. It returns deterministic stream-derived
// state (logs, traffic, activity, details) so a headless frame matches a settled
// live session. It is fixture-only and never used by production.
func (c *Client) SeedFrame() pages.FrameSeedData {
	c.mu.Lock()
	samples := make([]viewmodel.TrafficSampleView, 0, len(c.traffic))
	var up, down uint64
	for _, e := range c.traffic {
		up = e.GetSessionUpBytes()
		down = e.GetSessionDownBytes()
		samples = append(samples, viewmodel.ProjectTrafficSample(e))
	}
	logs := make([]viewmodel.LogEntryView, 0, len(c.logs))
	for _, e := range c.logs {
		logs = append(logs, viewmodel.ProjectLogEntry(e))
	}
	details := make(map[string]viewmodel.NodeDetailView, len(c.details))
	now := c.clock.Now()
	active := ""
	idx := 0
	if c.id == F14 && c.phaseLocked() == PhaseNodeRemoved {
		idx = 1
	}
	if idx < len(c.snaps) {
		active = c.snaps[idx].GetStatus().GetSelection().GetNodeId()
	}
	for id, d := range c.details {
		details[id] = viewmodel.ProjectNodeDetail(d, active, now)
	}
	id := c.id
	c.mu.Unlock()
	activity := ActivityFor(id, c.clock)
	return pages.FrameSeedData{
		Logs: logs, Traffic: samples, Activity: activity, Details: details,
		SessionUp: up, SessionDown: down,
	}
}
