// Package client provides the shared typed gRPC client used by the CLI and TUI.
// It never reads the database, renders core configuration or imports a core
// adapter.
package client

import (
	"context"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
)

// Stream is a server-streaming RPC. Recv returns io.EOF after a clean close.
// Close releases the stream; cancellation is driven by the stream context.
type Stream[T any] interface {
	Recv() (T, error)
	Close() error
}

// API is the complete client surface. *Client implements it; CLI/TUI tests use
// a fake implementation.
type API interface {
	Close() error

	Status(ctx context.Context) (*kurclv1.DaemonStatus, error)
	Snapshot(ctx context.Context) (*kurclv1.GetSnapshotResponse, error)
	Connect(ctx context.Context) (*kurclv1.ConnectResponse, error)
	Disconnect(ctx context.Context) (*kurclv1.DisconnectResponse, error)
	Reconnect(ctx context.Context, nodeID string) (*kurclv1.ReconnectResponse, error)

	ListNodes(ctx context.Context, req *kurclv1.ListNodesRequest) (*kurclv1.ListNodesResponse, error)
	GetNode(ctx context.Context, id string) (*kurclv1.GetNodeResponse, error)
	AddNode(ctx context.Context, uri string) (*kurclv1.AddNodeResponse, error)
	SelectNode(ctx context.Context, id string) (*kurclv1.SelectNodeResponse, error)
	EnableNode(ctx context.Context, id string) (*kurclv1.EnableNodeResponse, error)
	DisableNode(ctx context.Context, id string) (*kurclv1.DisableNodeResponse, error)
	TestNodes(ctx context.Context, req *kurclv1.TestNodesRequest) (Stream[*kurclv1.TestEvent], error)

	ListSubscriptions(ctx context.Context) (*kurclv1.ListSubscriptionsResponse, error)
	AddSubscription(ctx context.Context, req *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error)
	RemoveSubscription(ctx context.Context, req *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error)
	EnableSubscription(ctx context.Context, id string) (*kurclv1.EnableSubscriptionResponse, error)
	DisableSubscription(ctx context.Context, id string) (*kurclv1.DisableSubscriptionResponse, error)
	RefreshSubscriptions(ctx context.Context, req *kurclv1.RefreshSubscriptionsRequest) (Stream[*kurclv1.RefreshEvent], error)

	CoreStatus(ctx context.Context) (*kurclv1.GetCoreStatusResponse, error)
	CoreVersion(ctx context.Context) (*kurclv1.GetCoreVersionResponse, error)
	CoreCapabilities(ctx context.Context) (*kurclv1.GetCoreCapabilitiesResponse, error)
	RestartCore(ctx context.Context, restoreConnectivity bool) (*kurclv1.RestartCoreResponse, error)

	GetConfig(ctx context.Context) (*kurclv1.GetConfigResponse, error)
	ReloadConfig(ctx context.Context, yaml string, confirm bool) (*kurclv1.ReloadConfigResponse, error)
	UpdateConfig(ctx context.Context, expectedRevision uint64, updates []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error)

	WatchEvents(ctx context.Context, req *kurclv1.WatchEventsRequest) (Stream[*kurclv1.Event], error)
	WatchTraffic(ctx context.Context, req *kurclv1.WatchTrafficRequest) (Stream[*kurclv1.TrafficSample], error)
	WatchLogs(ctx context.Context, req *kurclv1.WatchLogsRequest) (Stream[*kurclv1.LogEntry], error)
}

// ExtendedAPI is the additive typed surface for the redesigned TUI. It embeds
// API so existing fake clients and callers that only use API still compile.
type ExtendedAPI interface {
	API
	EditSubscription(ctx context.Context, req *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error)
	CoreDiagnostics(ctx context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error)
}

// EndpointDiagnosticAPI is the optional direct endpoint/SNI diagnostic stream.
// It is deliberately separate from API and ExtendedAPI so legacy fake clients
// and node dependencies do not have to implement it.
type EndpointDiagnosticAPI interface {
	DiagnoseEndpoint(ctx context.Context, req *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error)
}

// RoutingAPI is the optional typed routing-mode control surface. It is
// deliberately separate from API/ExtendedAPI so legacy fakes still compile.
type RoutingAPI interface {
	SetRoutingPolicy(ctx context.Context, req *kurclv1.SetRoutingPolicyRequest) (*kurclv1.SetRoutingPolicyResponse, error)
}

var (
	_ API                   = (*Client)(nil)
	_ ExtendedAPI           = (*Client)(nil)
	_ EndpointDiagnosticAPI = (*Client)(nil)
	_ RoutingAPI            = (*Client)(nil)
)
