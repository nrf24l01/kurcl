// Package tui implements the Kurcl Bubble Tea terminal user interface.
//
// The TUI is a pure RPC client. It never opens the database, starts the core,
// renders core configuration or calls a proxy backend directly. All state shown
// here comes from the daemon through the generated kurcl.v1 protobuf services.
package tui

import (
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/pkg/client"
)

// Client is the narrow, typed RPC surface used by the TUI. It is the frozen
// pages.Client contract (see docs/redesign/PAGE-CONTRACT.md) so the root and
// every page agree on one interface. It intentionally mirrors the relevant
// subset of pkg/client.API, so *client.Client satisfies it directly and tests
// use a fake.
//
// It uses generated protobuf messages and pkg/client.Stream, not daemon,
// storage, core or backend types.
type Client = pages.Client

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
	// DiagnosticStream is the root-owned DIRECT endpoint diagnostic stream.
	DiagnosticStream = Stream[*kurclv1.EndpointDiagnosticEvent]
)

// Compile-time integration check: the Stage 5 shared client satisfies the TUI
// contract without an adapter.
var _ Client = (*client.Client)(nil)
