package subscription

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/subscription/parser"
)

// Manager coordinates bounded fetching, parsing and transactional persistence.
// It is safe for concurrent use.
type Manager struct {
	store   storage.Store
	fetcher Fetcher
	// optsMu guards opts so a live configuration reload can replace it while
	// refresh goroutines read it.
	optsMu sync.RWMutex
	opts   Options
	logger *slog.Logger
	locks  keyedLocker
}

// options returns the active options under the read lock.
func (m *Manager) options() Options {
	m.optsMu.RLock()
	defer m.optsMu.RUnlock()
	return m.opts
}

// UpdateOptions replaces the manager options in place. In-flight operations keep
// the options they started with; the next one uses the new values.
func (m *Manager) UpdateOptions(opts Options) error {
	opts = opts.withDefaults()
	if opts.Logger == nil {
		opts.Logger = m.logger
	}
	m.optsMu.Lock()
	m.opts = opts
	m.optsMu.Unlock()
	return nil
}

// New constructs a subscription manager.
func New(store storage.Store, fetcher Fetcher, opts Options) (*Manager, error) {
	if store == nil {
		return nil, fmt.Errorf("subscription: store is required")
	}
	if fetcher == nil {
		return nil, fmt.Errorf("subscription: fetcher is required")
	}
	opts = opts.withDefaults()
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Manager{
		store:   store,
		fetcher: fetcher,
		opts:    opts,
		logger:  logger,
		locks:   keyedLocker{locks: make(map[string]*keyedLock)},
	}, nil
}

// AddSubscription persists a new source. It does not fetch; call Refresh to
// import nodes. This keeps network I/O out of the persistence operation.
func (m *Manager) AddSubscription(ctx context.Context, req AddRequest) (SubscriptionView, error) {
	rawURL := strings.TrimSpace(req.URL)
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return SubscriptionView{}, fmt.Errorf("subscription URL must be an absolute http(s) URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return SubscriptionView{}, fmt.Errorf("subscription URL must use http or https")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = parsed.Hostname()
	}
	interval := req.RefreshInterval
	if interval <= 0 {
		interval = m.options().RefreshInterval
	}
	fetchMode := strings.TrimSpace(req.FetchMode)
	if fetchMode == "" {
		fetchMode = m.options().DefaultFetchMode
	}
	if err := m.validateFetchMode(fetchMode); err != nil {
		return SubscriptionView{}, err
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	sub := storage.Subscription{
		ID:              randomID(),
		Name:            name,
		URL:             rawURL,
		Enabled:         enabled,
		RefreshInterval: interval,
		FetchMode:       fetchMode,
		Revision:        1,
	}
	created, err := m.store.CreateSubscription(ctx, sub)
	if err != nil {
		return SubscriptionView{}, err
	}
	m.logger.Info("subscription added", "subscription_id", created.ID, "fetch_mode", created.FetchMode)
	return subscriptionView(created), nil
}

// EditSubscription applies a revision-checked metadata update. An unchanged URL
// is never round-tripped: only ReplaceURL with a non-empty replacement changes
// the stored secret.
func (m *Manager) EditSubscription(ctx context.Context, id string, req EditRequest) (SubscriptionView, error) {
	patch := storage.SubscriptionPatch{
		ExpectedRevision: req.ExpectedRevision,
		Enabled:          req.Enabled,
		RefreshInterval:  req.RefreshInterval,
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return SubscriptionView{}, fmt.Errorf("%w: subscription name must not be empty", storage.ErrInvalid)
		}
		patch.Name = &name
	}
	if req.ReplaceURL {
		if req.URL == nil || strings.TrimSpace(*req.URL) == "" {
			return SubscriptionView{}, fmt.Errorf("%w: replacement URL is required", storage.ErrInvalid)
		}
		raw := strings.TrimSpace(*req.URL)
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return SubscriptionView{}, fmt.Errorf("%w: subscription URL must be an absolute http(s) URL", storage.ErrInvalid)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return SubscriptionView{}, fmt.Errorf("%w: subscription URL must use http or https", storage.ErrInvalid)
		}
		patch.URL = &raw
		patch.ReplaceURL = true
	}
	if req.FetchMode != nil {
		mode := strings.TrimSpace(*req.FetchMode)
		if err := m.validateFetchMode(mode); err != nil {
			return SubscriptionView{}, err
		}
		patch.FetchMode = &mode
	}
	updated, err := m.store.UpdateSubscription(ctx, id, patch)
	if err != nil {
		return SubscriptionView{}, err
	}
	m.logger.Info("subscription edited", "subscription_id", id, "revision", updated.Revision)
	return subscriptionView(updated), nil
}

// GetSubscription returns a redacted source view.
func (m *Manager) GetSubscription(ctx context.Context, id string) (SubscriptionView, error) {
	sub, err := m.store.GetSubscription(ctx, id)
	if err != nil {
		return SubscriptionView{}, err
	}
	return subscriptionView(sub), nil
}

// ListSubscriptions returns redacted source views.
func (m *Manager) ListSubscriptions(ctx context.Context) ([]SubscriptionView, error) {
	subs, err := m.store.ListSubscriptions(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]SubscriptionView, len(subs))
	for i, sub := range subs {
		views[i] = subscriptionView(sub)
	}
	return views, nil
}

// SetSubscriptionEnabled flips a source's pool participation.
func (m *Manager) SetSubscriptionEnabled(ctx context.Context, id string, enabled bool) (SubscriptionView, error) {
	sub, err := m.store.SetSubscriptionEnabled(ctx, id, enabled)
	if err != nil {
		return SubscriptionView{}, err
	}
	m.logger.Info("subscription enabled state changed", "subscription_id", id, "enabled", enabled)
	return subscriptionView(sub), nil
}

// RemoveSubscription removes a source and collects nodes no longer referenced
// by any enabled source or manual import.
func (m *Manager) RemoveSubscription(ctx context.Context, id string, keepManual bool) (storage.DeleteSubscriptionResult, error) {
	result, err := m.store.DeleteSubscription(ctx, id, keepManual)
	if err != nil {
		return storage.DeleteSubscriptionResult{}, err
	}
	m.logger.Info("subscription removed", "subscription_id", id, "removed_nodes", result.RemovedNodes)
	return result, nil
}

// Refresh fetches, parses and atomically commits one source. Failures retain
// the last known good membership and record a sanitized error.
func (m *Manager) Refresh(ctx context.Context, id string) (RefreshResult, error) {
	unlock := m.locks.Lock(id)
	defer unlock()

	sub, err := m.store.GetSubscription(ctx, id)
	if err != nil {
		return RefreshResult{}, err
	}
	parsed, err := m.fetchAndParse(ctx, sub)
	now := m.options().Now().UTC()
	if err != nil {
		safe := sanitizeRefreshError(err)
		// Preserve the last successful refresh timestamp; record only the error.
		if recordErr := m.store.RecordSubscriptionRefresh(ctx, id, time.Time{}, safe); recordErr != nil {
			m.logger.Warn("failed to record subscription refresh failure", "subscription_id", id, "error", recordErr)
		}
		m.logger.Warn("subscription refresh failed", "subscription_id", id, "error", safe)
		return RefreshResult{}, errors.New(safe)
	}
	commit, err := m.store.ApplySubscriptionRefresh(ctx, id, parsed.Nodes, now)
	if err != nil {
		safe := sanitizeRefreshError(err)
		_ = m.store.RecordSubscriptionRefresh(ctx, id, time.Time{}, safe)
		m.logger.Warn("subscription commit failed", "subscription_id", id, "error", safe)
		return RefreshResult{}, errors.New(safe)
	}
	updated, err := m.store.GetSubscription(ctx, id)
	if err != nil {
		return RefreshResult{}, err
	}
	result := RefreshResult{
		Subscription:        subscriptionView(updated),
		Added:               commit.Added,
		Updated:             commit.Updated,
		Removed:             commit.Removed,
		Total:               commit.Total,
		Warnings:            parsed.Warnings,
		LastSelectedCleared: commit.LastSelectedCleared,
	}
	for _, rejected := range parsed.Rejected {
		result.Rejected = append(result.Rejected, rejected.Error())
	}
	m.logger.Info("subscription refreshed", "subscription_id", id, "total", commit.Total,
		"added", commit.Added, "updated", commit.Updated, "removed", commit.Removed,
		"rejected", len(result.Rejected))
	return result, nil
}

// RefreshAll refreshes every enabled source with bounded concurrency. The
// progress callback is serialized and may be nil.
func (m *Manager) RefreshAll(ctx context.Context, progress func(RefreshProgress)) (BatchRefreshResult, error) {
	subs, err := m.store.ListSubscriptions(ctx)
	if err != nil {
		return BatchRefreshResult{}, err
	}
	enabled := make([]storage.Subscription, 0, len(subs))
	for _, sub := range subs {
		if sub.Enabled {
			enabled = append(enabled, sub)
		}
	}
	sort.Slice(enabled, func(i, j int) bool { return enabled[i].ID < enabled[j].ID })
	total := len(enabled)
	result := BatchRefreshResult{}
	if total == 0 {
		return result, nil
	}

	workers := m.options().MaxConcurrentFetches
	if workers > total {
		workers = total
	}
	jobs := make(chan storage.Subscription)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var progressMu sync.Mutex
	completed := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sub := range jobs {
				refreshResult, err := m.Refresh(ctx, sub.ID)
				mu.Lock()
				if err != nil {
					result.Failures = append(result.Failures, RefreshFailure{SubscriptionID: sub.ID, Error: err.Error()})
				} else {
					result.Results = append(result.Results, refreshResult)
				}
				completed++
				done := completed
				mu.Unlock()
				if progress != nil {
					progressMu.Lock()
					progress(RefreshProgress{SubscriptionID: sub.ID, Completed: done, Total: total})
					progressMu.Unlock()
				}
			}
		}()
	}

	sendFailed := false
	for _, sub := range enabled {
		select {
		case jobs <- sub:
		case <-ctx.Done():
			sendFailed = true
		}
		if sendFailed {
			break
		}
	}
	close(jobs)
	wg.Wait()
	sort.Slice(result.Results, func(i, j int) bool {
		return result.Results[i].Subscription.ID < result.Results[j].Subscription.ID
	})
	sort.Slice(result.Failures, func(i, j int) bool {
		return result.Failures[i].SubscriptionID < result.Failures[j].SubscriptionID
	})
	if sendFailed {
		return result, ctx.Err()
	}
	return result, nil
}

// ListNodes returns stored nodes. includeDisabled=false applies pool semantics.
func (m *Manager) ListNodes(ctx context.Context, includeDisabled bool) ([]storage.NodeRecord, error) {
	return m.store.ListNodes(ctx, includeDisabled)
}

// Pool returns nodes currently eligible for selection.
func (m *Manager) Pool(ctx context.Context) ([]node.Node, error) {
	return m.store.Pool(ctx)
}

// SetNodeEnabled persists a user-level node enable flag.
func (m *Manager) SetNodeEnabled(ctx context.Context, id node.ID, enabled bool) error {
	return m.store.SetNodeEnabled(ctx, id, enabled)
}

// DeleteNode removes a node and its source associations.
func (m *Manager) DeleteNode(ctx context.Context, id node.ID) (bool, error) {
	return m.store.DeleteNode(ctx, id)
}

// AddManualNode parses and persists a manually imported URI. It deduplicates
// against subscription nodes by canonical ID.
func (m *Manager) AddManualNode(ctx context.Context, uri string) (storage.NodeRecord, bool, error) {
	n, err := parser.ParseURI(uri, m.parserOptions())
	if err != nil {
		return storage.NodeRecord{}, false, err
	}
	n.Metadata = node.SourceMetadata{ImportedFrom: "manual"}
	created, err := m.store.AddManualNode(ctx, n)
	if err != nil {
		return storage.NodeRecord{}, false, err
	}
	record, err := m.store.GetNode(ctx, n.ID)
	if err != nil {
		return storage.NodeRecord{}, false, err
	}
	return record, created, nil
}

func (m *Manager) fetchAndParse(ctx context.Context, sub storage.Subscription) (parser.Result, error) {
	fetcher, err := m.fetcherFor(sub.FetchMode)
	if err != nil {
		return parser.Result{}, err
	}
	fetched, err := fetcher.Fetch(ctx, sub.URL, FetchOptions{
		Timeout:      m.options().FetchTimeout,
		MaxBytes:     m.options().MaxResponseBytes,
		MaxAttempts:  m.options().MaxAttempts,
		RetryBackoff: m.options().RetryBackoff,
	})
	if err != nil {
		return parser.Result{}, fmt.Errorf("fetch failed: %w", err)
	}
	parsed, err := parser.Parse(fetched.Body, m.parserOptions())
	if err != nil {
		return parser.Result{}, fmt.Errorf("parse failed: %w", err)
	}
	if len(parsed.Nodes) == 0 {
		return parser.Result{}, fmt.Errorf("parse failed: no valid nodes")
	}
	// A malformed entry still fails closed: a transiently corrupt line must not
	// silently shrink a source or drop previously good nodes, and the last known
	// good membership is retained until a fully valid payload arrives.
	//
	// An entry rejected only because this build does not implement its protocol
	// or an option is a different case: the provider is well-formed, and failing
	// the whole subscription would make it permanently unimportable. Those are
	// reported as warnings while the supported nodes are imported.
	var malformed []parser.EntryError
	for _, rejected := range parsed.Rejected {
		if !rejected.Unsupported {
			malformed = append(malformed, rejected)
		}
	}
	if len(malformed) > 0 {
		return parser.Result{}, fmt.Errorf("parse failed: %d rejected entries; first: %s",
			len(malformed), malformed[0].Error())
	}
	if len(parsed.Rejected) > 0 {
		parsed.Warnings = append(parsed.Warnings, fmt.Sprintf(
			"skipped %d unsupported entries; first: %s", len(parsed.Rejected), parsed.Rejected[0].Error()))
	}
	for i := range parsed.Nodes {
		parsed.Nodes[i].Metadata = nodeMetadata(sub.ID)
	}
	return parsed, nil
}

func (m *Manager) validateFetchMode(mode string) error {
	switch mode {
	case "direct":
		return nil
	case "proxy":
		if m.options().ProxyFetcher == nil {
			return fmt.Errorf("%w: proxy fetch mode requires a working configured SOCKS fetch proxy", storage.ErrInvalid)
		}
		return nil
	default:
		return fmt.Errorf("%w: fetch mode must be direct or proxy", storage.ErrInvalid)
	}
}

func (m *Manager) fetcherFor(mode string) (Fetcher, error) {
	switch mode {
	case "", "direct":
		return m.fetcher, nil
	case "proxy":
		if m.options().ProxyFetcher == nil {
			return nil, fmt.Errorf("%w: proxy fetch mode requires a working configured SOCKS fetch proxy", storage.ErrInvalid)
		}
		return m.options().ProxyFetcher, nil
	default:
		return nil, fmt.Errorf("%w: fetch mode must be direct or proxy", storage.ErrInvalid)
	}
}

func (m *Manager) parserOptions() parser.Options {
	return parser.Options{
		MaxBytes:     m.options().MaxResponseBytes,
		MaxNodes:     m.opts.MaxNodes,
		MaxLineBytes: m.opts.MaxLineBytes,
	}
}

func subscriptionView(sub storage.Subscription) SubscriptionView {
	next := time.Time{}
	if sub.Enabled && !sub.LastSuccess.IsZero() && sub.RefreshInterval > 0 {
		next = sub.LastSuccess.Add(sub.RefreshInterval)
	}
	return SubscriptionView{
		ID:              sub.ID,
		Name:            sub.Name,
		RedactedURL:     storage.RedactURL(sub.URL),
		Enabled:         sub.Enabled,
		RefreshInterval: sub.RefreshInterval,
		FetchMode:       sub.FetchMode,
		Revision:        sub.Revision,
		LastRefresh:     sub.LastRefresh,
		LastAttempt:     sub.LastAttempt,
		LastSuccess:     sub.LastSuccess,
		NextRefresh:     next,
		LastError:       sub.LastError,
		NodeCount:       sub.NodeCount,
		SharedNodeCount: sub.SharedNodeCount,
	}
}

func sanitizeRefreshError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if index := strings.Index(message, "://"); index >= 0 {
		message = "<redacted source URL>"
	}
	return message
}

func randomID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("sub-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

type keyedLocker struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
}

type keyedLock struct {
	mu   sync.Mutex
	refs int
}

func (k *keyedLocker) Lock(key string) func() {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = make(map[string]*keyedLock)
	}
	lock, ok := k.locks[key]
	if !ok {
		lock = &keyedLock{}
		k.locks[key] = lock
	}
	lock.refs++
	k.mu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		k.mu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}
