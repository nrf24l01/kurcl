package daemon

import (
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// EventKind identifies the Event payload.
type EventKind string

const (
	EventStatusChanged        EventKind = "status_changed"
	EventSelectionChanged     EventKind = "selection_changed"
	EventNodesChanged         EventKind = "nodes_changed"
	EventSubscriptionsChanged EventKind = "subscriptions_changed"
	EventCoreLifecycle        EventKind = "core_lifecycle"
	EventLog                  EventKind = "log"
	EventTraffic              EventKind = "traffic"
	EventResyncRequired       EventKind = "resync_required"
)

// Event is the sequenced, neutral event envelope published by the daemon. The
// RPC adapter converts it to its transport DTO. Sequence and SnapshotID are
// filled in by the hub.
type Event struct {
	Sequence   uint64
	At         time.Time
	SnapshotID string
	Kind       EventKind

	Status               *Status
	Selection            *Selection
	NodesChanged         *NodesChanged
	SubscriptionsChanged *SubscriptionsChanged
	CoreLifecycle        *CoreLifecycleEvent
	Log                  *LogRecord
	Traffic              *core.TrafficSample
	Resync               *ResyncRequired
}

// NodesChanged reports a node membership/state revision.
type NodesChanged struct {
	Revision       uint64
	ChangedNodeIDs []node.ID
	FullResync     bool
}

// SubscriptionsChanged reports a subscription membership revision.
type SubscriptionsChanged struct {
	Revision               uint64
	ChangedSubscriptionIDs []string
	FullResync             bool
}

// CoreLifecycleEvent is a normalized core lifecycle transition.
type CoreLifecycleEvent struct {
	At         time.Time
	CoreID     string
	Event      string
	Generation uint64
	Message    string
}

// ResyncRequired tells a client to call Snapshot and resume from Latest.
type ResyncRequired struct {
	Reason string
	Latest EventCursor
}

// LogRecord is a sanitized daemon/core log line with a monotonic sequence.
type LogRecord struct {
	At            time.Time
	Level         core.LogLevel
	Source        string
	Message       string
	Fields        map[string]string
	Sequence      uint64
	Truncated     bool
	DroppedBefore uint64
}
