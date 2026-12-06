// Package subscription provides the neutral subscription service used by the
// daemon and RPC layer. It imports no daemon, core adapter or Mihomo package.
package subscription

import (
	"context"
	"log/slog"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

// Options controls refresh, fetching and parser bounds. The zero value uses
// safe defaults.
type Options struct {
	RefreshInterval      time.Duration
	FetchTimeout         time.Duration
	MaxAttempts          int
	RetryBackoff         time.Duration
	MaxResponseBytes     int
	MaxNodes             int
	MaxLineBytes         int
	MaxConcurrentFetches int
	// DefaultFetchMode is used when a source does not specify one. Empty means
	// direct. Proxy mode is only usable when ProxyFetcher is configured.
	DefaultFetchMode string
	// ProxyFetcher fetches through the configured working SOCKS proxy. It must
	// never silently fall back to the direct fetcher.
	ProxyFetcher Fetcher
	Logger       *slog.Logger
	Now          func() time.Time
}

func (o Options) withDefaults() Options {
	if o.RefreshInterval <= 0 {
		o.RefreshInterval = 6 * time.Hour
	}
	if o.FetchTimeout <= 0 {
		o.FetchTimeout = 30 * time.Second
	}
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 3
	}
	if o.RetryBackoff <= 0 {
		o.RetryBackoff = 500 * time.Millisecond
	}
	if o.MaxResponseBytes <= 0 {
		o.MaxResponseBytes = 8 << 20
	}
	if o.MaxNodes <= 0 {
		o.MaxNodes = 5000
	}
	if o.MaxLineBytes <= 0 {
		o.MaxLineBytes = 64 << 10
	}
	if o.MaxConcurrentFetches <= 0 {
		o.MaxConcurrentFetches = 4
	}
	if o.DefaultFetchMode == "" {
		o.DefaultFetchMode = "direct"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// AddRequest creates a subscription source. RefreshInterval zero uses the
// manager default. Enabled nil defaults to true.
type AddRequest struct {
	URL             string
	Name            string
	RefreshInterval time.Duration
	Enabled         *bool
	FetchMode       string
}

// EditRequest is a revision-checked partial update. Nil fields are unchanged.
// URL is only applied when ReplaceURL is true; otherwise the stored server-side
// secret is retained even if the client sends a masked/empty value.
type EditRequest struct {
	ExpectedRevision uint64
	Name             *string
	URL              *string
	ReplaceURL       bool
	Enabled          *bool
	RefreshInterval  *time.Duration
	FetchMode        *string
}

// SubscriptionView is safe for RPC and CLI output: it never contains the raw
// source URL.
type SubscriptionView struct {
	ID              string
	Name            string
	RedactedURL     string
	Enabled         bool
	RefreshInterval time.Duration
	FetchMode       string
	Revision        uint64
	LastRefresh     time.Time
	LastAttempt     time.Time
	LastSuccess     time.Time
	NextRefresh     time.Time
	LastError       string
	NodeCount       int
	SharedNodeCount int
}

// RefreshResult reports one committed refresh.
type RefreshResult struct {
	Subscription        SubscriptionView
	Added               int
	Updated             int
	Removed             int
	Total               int
	Rejected            []string
	Warnings            []string
	LastSelectedCleared bool
}

// RefreshFailure reports one failed refresh without leaking the source URL.
type RefreshFailure struct {
	SubscriptionID string
	Error          string
}

// BatchRefreshResult reports a bounded refresh-all run.
type BatchRefreshResult struct {
	Results  []RefreshResult
	Failures []RefreshFailure
}

// RefreshProgress is a real completed/total counter for CLI/TUI progress.
type RefreshProgress struct {
	SubscriptionID string
	Completed      int
	Total          int
}

// Fetcher retrieves a subscription body. Implementations must respect context,
// bound response size and never include the raw URL in errors or logs.
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string, opts FetchOptions) (FetchResult, error)
}

// FetchOptions overrides fetcher defaults for one request.
type FetchOptions struct {
	Timeout      time.Duration
	MaxBytes     int
	MaxAttempts  int
	RetryBackoff time.Duration
}

// FetchResult is a successfully fetched subscription body.
type FetchResult struct {
	Body       []byte
	StatusCode int
	FetchedAt  time.Time
}

// nodeMetadata marks provenance without changing node identity.
func nodeMetadata(subscriptionID string) node.SourceMetadata {
	return node.SourceMetadata{
		SubscriptionIDs: []string{subscriptionID},
		ImportedFrom:    "subscription",
	}
}
