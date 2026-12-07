// Package storage defines Kurcl's neutral persistence contracts.
//
// It deliberately contains no SQL, backend, daemon or core-adapter imports.
// The SQLite implementation lives in internal/storage/sqlite and higher-level
// services depend only on Store.
package storage

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

// Sentinel errors are safe to wrap and map to RPC status codes.
var (
	ErrNotFound         = errors.New("storage: not found")
	ErrConflict         = errors.New("storage: conflict")
	ErrRevisionConflict = errors.New("storage: revision conflict")
	ErrInvalid          = errors.New("storage: invalid")
)

// DesiredConnectivity is the persisted user intent, distinct from the current
// runtime state. It survives daemon restarts.
type DesiredConnectivity string

const (
	DesiredConnected    DesiredConnectivity = "connected"
	DesiredDisconnected DesiredConnectivity = "disconnected"
)

// Valid reports whether d is a known desired state.
func (d DesiredConnectivity) Valid() bool {
	return d == DesiredConnected || d == DesiredDisconnected
}

// Subscription is a persisted subscription source. URL is a secret: it must
// never be logged or returned by default RPC responses. Use RedactedURL.
type Subscription struct {
	ID              string
	Name            string
	URL             string
	Enabled         bool
	RefreshInterval time.Duration
	FetchMode       string
	// Revision changes only when editable subscription metadata changes. Refresh
	// attempt/success timestamps do not bump it.
	Revision    uint64
	LastRefresh time.Time
	// LastAttempt is the most recent refresh attempt (success or failure).
	LastAttempt time.Time
	// LastSuccess is the most recent successful refresh. It is preserved on a
	// failed attempt.
	LastSuccess time.Time
	LastError   string
	NodeCount   int
	// SharedNodeCount counts this source's nodes that also belong to another
	// source. It is display metadata, not an eligibility decision.
	SharedNodeCount int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// SubscriptionPatch is a partial editable subscription update. Nil fields are
// unchanged. URL is a secret and is only applied when ReplaceURL is true.
type SubscriptionPatch struct {
	ExpectedRevision uint64
	Name             *string
	URL              *string
	ReplaceURL       bool
	Enabled          *bool
	RefreshInterval  *time.Duration
	FetchMode        *string
}

// RedactedURL returns a display-only URL with credentials, query and fragment
// removed. It is safe for logs, CLI output and RPC responses.
func (s Subscription) RedactedURL() string {
	return RedactURL(s.URL)
}

// Redacted returns a copy with the raw URL removed.
func (s Subscription) Redacted() Subscription {
	s.URL = s.RedactedURL()
	return s
}

// RedactURL removes userinfo, query and fragment from an absolute URL. Invalid
// or non-absolute input yields a non-sensitive placeholder.
func RedactURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "<redacted>"
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	// Tokens are frequently embedded in the path. Keep only scheme and host so
	// display output cannot leak them.
	parsed.Path = ""
	parsed.RawPath = ""
	return parsed.String()
}

// NodeRecord is a stored node plus provenance that is not identity-bearing.
type NodeRecord struct {
	Node   node.Node
	Manual bool
	// InPool reports effective-pool eligibility: the node is enabled and is
	// either manual or referenced by at least one enabled subscription.
	InPool    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// RefreshCommit describes a successfully committed subscription membership
// update.
type RefreshCommit struct {
	Added               int
	Updated             int
	Removed             int
	Total               int
	LastSelectedCleared bool
}

// DeleteSubscriptionResult describes source removal and orphan collection.
type DeleteSubscriptionResult struct {
	Removed      bool
	RemovedNodes int
}

// RoutingState is the persisted logical routing intent. Members are not
// persisted: balanced membership is derived from fresh health and applied live.
// Generation is the daemon-owned logical generation and is nonzero for any
// explicitly persisted state.
type RoutingState struct {
	// Mode is "sticky", "single" or "round-robin". It is a string so this
	// low-level package does not import internal/core.
	Mode       string
	PinnedID   node.ID
	Generation uint64
}

// RoutingStateStore is the optional persistence surface for routing intent.
// Stores that do not implement it keep legacy sticky behavior but must refuse
// mode changes rather than silently claim persistence.
type RoutingStateStore interface {
	// RoutingState returns the persisted state and whether one exists.
	RoutingState(ctx context.Context) (RoutingState, bool, error)
	// SetRoutingState atomically replaces mode, pin and generation.
	SetRoutingState(ctx context.Context, state RoutingState) error
}

// HealthRecord is one persisted health observation. A completed result and the
// latest in-progress marker for the same check type are stored separately;
// ListHealth may return both, distinguished by InProgress. Consumers must not
// treat the in-progress marker as a completed health state. It is intentionally
// independent of internal/core so storage remains a low-level package.
type HealthRecord struct {
	NodeID    node.ID
	CheckType string
	State     string
	// Outcome is the per-check result (NOT_RUN/PASS/FAIL/...); State remains the
	// node-level aggregate health. Consumers must not treat Outcome as aggregate.
	Outcome        string
	At             time.Time
	Duration       time.Duration
	Latency        time.Duration
	HasLatency     bool
	StatusCode     int
	ExpectedStatus int
	ErrorCategory  string
	Target         string
	// FailureCode is the persisted typed reason code (e.g. PROBE_UNAVAILABLE).
	// Empty for legacy rows; consumers derive it from outcome/state/category.
	FailureCode   string
	InProgress    bool
	SamplesTotal  int
	SamplesFailed int
	FailureReason string
}

// Store is the persistence contract used by the subscription service and the
// daemon. Implementations must be safe for concurrent use and must not log
// secret values.
type Store interface {
	Close() error
	SchemaVersion(ctx context.Context) (int, error)

	InitDesiredConnectivity(ctx context.Context, autoConnect bool) (DesiredConnectivity, bool, error)
	DesiredConnectivity(ctx context.Context) (DesiredConnectivity, error)
	SetDesiredConnectivity(ctx context.Context, desired DesiredConnectivity) error

	LastSelectedNode(ctx context.Context) (node.ID, error)
	SetLastSelectedNode(ctx context.Context, id node.ID) error

	CreateSubscription(ctx context.Context, sub Subscription) (Subscription, error)
	GetSubscription(ctx context.Context, id string) (Subscription, error)
	ListSubscriptions(ctx context.Context) ([]Subscription, error)
	UpdateSubscription(ctx context.Context, id string, patch SubscriptionPatch) (Subscription, error)
	SetSubscriptionEnabled(ctx context.Context, id string, enabled bool) (Subscription, error)
	DeleteSubscription(ctx context.Context, id string, keepManual bool) (DeleteSubscriptionResult, error)
	RecordSubscriptionRefresh(ctx context.Context, id string, at time.Time, lastErr string) error
	ApplySubscriptionRefresh(ctx context.Context, id string, nodes []node.Node, at time.Time) (RefreshCommit, error)

	AddManualNode(ctx context.Context, n node.Node) (bool, error)
	ListNodes(ctx context.Context, includeDisabled bool) ([]NodeRecord, error)
	Pool(ctx context.Context) ([]node.Node, error)
	GetNode(ctx context.Context, id node.ID) (NodeRecord, error)
	SetNodeEnabled(ctx context.Context, id node.ID, enabled bool) error
	DeleteNode(ctx context.Context, id node.ID) (bool, error)

	RecordHealth(ctx context.Context, record HealthRecord) error
	ListHealth(ctx context.Context, nodeID node.ID) ([]HealthRecord, error)
}
