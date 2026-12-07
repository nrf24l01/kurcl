package tui

import (
	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// snapshotMsg carries the authoritative snapshot response. req identifies the
// exact request and epoch identifies the connection generation, so a late or
// duplicate response can be ignored without ever wedging the pending slot.
type snapshotMsg struct {
	req   uint64
	epoch uint64
	resp  *kurclv1.GetSnapshotResponse
	err   error
}

// detailMsg carries a GetNode response for one node at a snapshot revision and
// connection epoch, so late/duplicate/older responses can be discarded.
type detailMsg struct {
	id     string
	rev    uint64
	epoch  uint64
	detail *kurclv1.NodeDetail
	err    error
}

// configMsg carries a GetConfig response.
type configMsg struct {
	resp *kurclv1.GetConfigResponse
	err  error
}

// mutationMsg completes a short mutation (add/edit/remove subscription, node
// enable/disable/add). key correlates it with the page that requested it.
type mutationMsg struct {
	pages.MutationResult
}

// opEndMsg completes a root-executed operation tracked by ID.
type opEndMsg struct {
	id  string
	err error
	// notify is shown on success when non-empty.
	notify string
}

// connectResultMsg, disconnectResultMsg, reconnectResultMsg, selectNodeResultMsg,
// restartCoreResultMsg and reloadConfigResultMsg complete root actions.
type connectResultMsg struct {
	resp *kurclv1.ConnectResponse
	err  error
}
type disconnectResultMsg struct {
	resp *kurclv1.DisconnectResponse
	err  error
}
type reconnectResultMsg struct {
	resp *kurclv1.ReconnectResponse
	err  error
}
type selectNodeResultMsg struct {
	nodeID string
	err    error
}
type restartCoreResultMsg struct {
	resp *kurclv1.RestartCoreResponse
	err  error
}
type reloadConfigResultMsg struct {
	resp *kurclv1.ReloadConfigResponse
	err  error
}

// stream lifecycle messages.
type eventStreamReadyMsg struct {
	gen    uint64
	stream EventStream
	err    error
}
type eventMsg struct {
	gen    uint64
	stream EventStream
	event  *kurclv1.Event
	err    error
}
type logStreamReadyMsg struct {
	gen    uint64
	stream LogStream
	err    error
}
type logEntryMsg struct {
	gen    uint64
	stream LogStream
	entry  *kurclv1.LogEntry
	err    error
}
type trafficStreamReadyMsg struct {
	gen    uint64
	stream TrafficStream
	err    error
}
type trafficSampleMsg struct {
	gen    uint64
	stream TrafficStream
	sample *kurclv1.TrafficSample
	err    error
}

// testStreamReadyMsg/refreshStreamReadyMsg and their event messages carry the
// root-assigned operation ID.
type testStreamReadyMsg struct {
	op     string
	stream TestStream
	err    error
}
type testEventMsg struct {
	op     string
	stream TestStream
	event  *kurclv1.TestEvent
	err    error
}
type refreshStreamReadyMsg struct {
	op     string
	stream RefreshStream
	err    error
}
type refreshEventMsg struct {
	op     string
	stream RefreshStream
	event  *kurclv1.RefreshEvent
	err    error
}

// diagnosticOpenMsg and diagnosticEventMsg carry the root-assigned diagnostic
// request identity. A late open/event whose id is no longer active is closed
// and ignored; it can never reopen a dialog or attach to another node.
type diagnosticOpenMsg struct {
	id     uint64
	nodeID string
	stream DiagnosticStream
	err    error
}
type diagnosticEventMsg struct {
	id     uint64
	stream DiagnosticStream
	event  *kurclv1.EndpointDiagnosticEvent
	err    error
}

// routingApplyRequestMsg is emitted by the routing dialog when the user
// explicitly applies a draft. Root validates capability/connectivity, captures
// the request identity and performs the RPC asynchronously.
type routingApplyRequestMsg struct {
	id       uint64
	mode     viewmodel.RouteMode
	pinnedID string
	expected uint64
	retry    bool
}

// routingApplyMsg completes one routing apply request. A late result whose id
// is no longer active is ignored and cannot mutate a newer dialog or snapshot.
type routingApplyMsg struct {
	id   uint64
	resp *kurclv1.SetRoutingPolicyResponse
	err  error
}

// reconnectTickMsg retries the snapshot/event loop with bounded backoff.
type reconnectTickMsg struct{ attempt int }

// streamRetryMsg retries one auxiliary stream.
type streamRetryMsg struct {
	which   string // logs | traffic
	attempt int
}

// clockTickMsg advances age labels about once per second while visible.
type clockTickMsg struct{}

// toastExpireMsg clears a transient notification.
type toastExpireMsg struct{ seq uint64 }

// spinnerTickMsg advances the spinner only while real work is pending.
type spinnerTickMsg struct{}

// pendingOp tracks one root-executed long-running request.
type pendingOp struct {
	id        string
	kind      string
	entityIDs []string
	completed uint32
	total     uint32
	started   bool

	testStream    TestStream
	refreshStream RefreshStream
}

// Ensure the concrete message types implement the root operation contract when
// used by pages.
var _ tea.Msg = connectResultMsg{}
