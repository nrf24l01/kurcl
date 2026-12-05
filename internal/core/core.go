package core

import (
	"context"

	"github.com/Technik12345/kurcl/internal/node"
)

// Core is the mandatory backend-neutral contract. Optional features are
// advertised in Capabilities and return ErrUnsupported when unavailable.
type Core interface {
	ID() string
	Version(ctx context.Context) (string, error)
	Capabilities(ctx context.Context) (Capabilities, error)
	Supports(n node.Node) SupportResult

	Validate(ctx context.Context, cfg RuntimeConfig) error
	Start(ctx context.Context, cfg RuntimeConfig) error
	Stop(ctx context.Context) error
	Reload(ctx context.Context, cfg RuntimeConfig) error
	Status(ctx context.Context) (Status, error)

	Select(ctx context.Context, nodeID node.ID) error
	Selected(ctx context.Context) (Selection, error)
	Reject(ctx context.Context) error
	Probe(ctx context.Context, req ProbeRequest) (ProbeResult, error)

	WatchTraffic(ctx context.Context) (<-chan TrafficSample, error)
	WatchLogs(ctx context.Context) (<-chan LogEntry, error)
	WatchLifecycle(ctx context.Context) (<-chan LifecycleEvent, error)
}
