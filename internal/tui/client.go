// Package tui implements the Kurcl Bubble Tea terminal user interface.
//
// The TUI is a pure RPC client. It never opens the database, starts the core,
// renders core configuration or calls a proxy backend directly. All state shown
// here comes from the daemon through the generated kurcl.v1 protobuf services.
package tui

import (
	"context"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
)

// Client is the narrow, typed RPC surface used by the TUI. Its method signatures
// intentionally mirror the relevant subset of pkg/client.API, so the shared
// Stage 5 *client.Client satisfies it directly (and tests use a fake).
//
// It uses generated protobuf messages and pkg/client.Stream, not daemon,
// storage, core or backend types. The exact contract is also recorded in
// docs/reports/tui-contract.md.
type Client interface {
	Snapshot(context.Context) (*kurclv1.GetSnapshotResponse, error)
	Connect(context.Context) (*kurclv1.ConnectResponse, error)
	Disconnect(context.Context) (*kurclv1.DisconnectResponse, error)
	Reconnect(context.Context, string) (*kurclv1.ReconnectResponse, error)

	GetNode(context.Context, string) (*kurclv1.GetNodeResponse, error)
	AddNode(context.Context, string) (*kurclv1.AddNodeResponse, error)
	SelectNode(context.Context, string) (*kurclv1.SelectNodeResponse, error)
	EnableNode(context.Context, string) (*kurclv1.EnableNodeResponse, error)
	DisableNode(context.Context, string) (*kurclv1.DisableNodeResponse, error)
	TestNodes(context.Context, *kurclv1.TestNodesRequest) (Stream[*kurclv1.TestEvent], error)

	AddSubscription(context.Context, *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error)
	RemoveSubscription(context.Context, *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error)
	EnableSubscription(context.Context, string) (*kurclv1.EnableSubscriptionResponse, error)
	DisableSubscription(context.Context, string) (*kurclv1.DisableSubscriptionResponse, error)
	RefreshSubscriptions(context.Context, *kurclv1.RefreshSubscriptionsRequest) (Stream[*kurclv1.RefreshEvent], error)

	CoreStatus(context.Context) (*kurclv1.GetCoreStatusResponse, error)
	RestartCore(context.Context, bool) (*kurclv1.RestartCoreResponse, error)

	GetConfig(context.Context) (*kurclv1.GetConfigResponse, error)
	ReloadConfig(context.Context, string) (*kurclv1.ReloadConfigResponse, error)

	WatchEvents(context.Context, *kurclv1.WatchEventsRequest) (Stream[*kurclv1.Event], error)
	WatchLogs(context.Context, *kurclv1.WatchLogsRequest) (Stream[*kurclv1.LogEntry], error)
	WatchTraffic(context.Context, *kurclv1.WatchTrafficRequest) (Stream[*kurclv1.TrafficSample], error)
}

// Stream is the shared pkg/client stream shape. Streams are cancelled through
// the context passed to the Watch/Test/Refresh call; Close releases resources.
type Stream[T any] = client.Stream[T]

// Convenience aliases used by the model messages.
type (
	EventStream   = Stream[*kurclv1.Event]
	LogStream     = Stream[*kurclv1.LogEntry]
	TrafficStream = Stream[*kurclv1.TrafficSample]
	TestStream    = Stream[*kurclv1.TestEvent]
	RefreshStream = Stream[*kurclv1.RefreshEvent]
)

// Compile-time integration check: the Stage 5 shared client satisfies the TUI
// contract without an adapter.
var _ Client = (*client.Client)(nil)
