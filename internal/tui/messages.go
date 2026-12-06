package tui

import (
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

type snapshotMsg struct {
	gen  uint64
	resp *kurclv1.GetSnapshotResponse
	err  error
}

type connectResultMsg struct {
	op   uint64
	resp *kurclv1.ConnectResponse
	err  error
}

type disconnectResultMsg struct {
	op   uint64
	resp *kurclv1.DisconnectResponse
	err  error
}

type reconnectResultMsg struct {
	op   uint64
	resp *kurclv1.ReconnectResponse
	err  error
}

type restartCoreResultMsg struct {
	op   uint64
	resp *kurclv1.RestartCoreResponse
	err  error
}

type selectNodeResultMsg struct {
	op   uint64
	resp *kurclv1.SelectNodeResponse
	err  error
}

type nodeUpdatedMsg struct {
	op   uint64
	node *kurclv1.NodeSummary
	err  error
}

type nodeDetailMsg struct {
	id     string
	detail *kurclv1.NodeDetail
	err    error
}

type addNodeResultMsg struct {
	op   uint64
	resp *kurclv1.AddNodeResponse
	err  error
}

type addSubscriptionResultMsg struct {
	op   uint64
	resp *kurclv1.AddSubscriptionResponse
	err  error
}

type removeSubscriptionResultMsg struct {
	op   uint64
	resp *kurclv1.RemoveSubscriptionResponse
	err  error
}

type subscriptionUpdatedMsg struct {
	op  uint64
	sub *kurclv1.Subscription
	err error
}

type configMsg struct {
	resp *kurclv1.GetConfigResponse
	err  error
}

type reloadConfigResultMsg struct {
	op   uint64
	resp *kurclv1.ReloadConfigResponse
	err  error
}

type coreStatusMsg struct {
	resp *kurclv1.GetCoreStatusResponse
	err  error
}

type testStreamReadyMsg struct {
	op     uint64
	stream TestStream
	err    error
}

type testEventMsg struct {
	op     uint64
	stream TestStream
	event  *kurclv1.TestEvent
	err    error
}

type refreshStreamReadyMsg struct {
	op     uint64
	stream RefreshStream
	err    error
}

type refreshEventMsg struct {
	op     uint64
	stream RefreshStream
	event  *kurclv1.RefreshEvent
	err    error
}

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

type reconnectTickMsg struct{ attempt int }

// refreshTickMsg triggers the bounded background health/config refresh.
type refreshTickMsg struct{}

type logReconnectTickMsg struct{ attempt int }

type trafficReconnectTickMsg struct{ attempt int }
