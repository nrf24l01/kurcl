package subscription

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/storage/sqlite"
)

type fakeFetcher struct {
	mu        sync.Mutex
	bodies    map[string][]byte
	errs      map[string]error
	calls     int
	active    int
	maxActive int
	delay     time.Duration
}

func (f *fakeFetcher) Fetch(ctx context.Context, rawURL string, _ FetchOptions) (FetchResult, error) {
	f.mu.Lock()
	f.calls++
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	f.mu.Unlock()

	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			f.mu.Lock()
			f.active--
			f.mu.Unlock()
			return FetchResult{}, ctx.Err()
		}
	}

	f.mu.Lock()
	body, ok := f.bodies[rawURL]
	err := f.errs[rawURL]
	f.active--
	f.mu.Unlock()
	if err != nil {
		return FetchResult{}, err
	}
	if !ok {
		return FetchResult{}, errors.New("missing fake body")
	}
	return FetchResult{Body: body, StatusCode: 200, FetchedAt: time.Now().UTC()}, nil
}

func (f *fakeFetcher) stats() (calls, maxActive int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.maxActive
}

func testManager(t *testing.T, fetcher Fetcher, opts Options) (*Manager, *sqlite.DB, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	path := filepath.Join(dir, "state.db")
	store, err := sqlite.Open(context.Background(), path, sqlite.Options{})
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	manager, err := New(store, fetcher, opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return manager, store, path
}

func readFixture(t *testing.T, parts ...string) []byte {
	t.Helper()
	path := filepath.Join(append([]string{"parser", "testdata"}, parts...)...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", path, err)
	}
	return data
}

func TestAddListRemoveSubscriptionRedactsURL(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{})
	ctx := context.Background()

	view, err := manager.AddSubscription(ctx, AddRequest{
		URL:             "https://provider.example/sub?token=top-secret",
		Name:            "Provider",
		RefreshInterval: 2 * time.Hour,
	})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	if view.ID == "" || view.Name != "Provider" || !view.Enabled {
		t.Fatalf("view = %+v", view)
	}
	if strings.Contains(view.RedactedURL, "top-secret") {
		t.Fatalf("RedactedURL leaked token: %q", view.RedactedURL)
	}
	if view.RefreshInterval != 2*time.Hour {
		t.Fatalf("RefreshInterval = %v", view.RefreshInterval)
	}

	raw, err := store.GetSubscription(ctx, view.ID)
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if raw.URL != "https://provider.example/sub?token=top-secret" {
		t.Fatalf("stored URL = %q", raw.URL)
	}

	list, err := manager.ListSubscriptions(ctx)
	if err != nil {
		t.Fatalf("ListSubscriptions() error = %v", err)
	}
	if len(list) != 1 || strings.Contains(list[0].RedactedURL, "top-secret") {
		t.Fatalf("list = %+v", list)
	}

	if _, err := manager.SetSubscriptionEnabled(ctx, view.ID, false); err != nil {
		t.Fatalf("SetSubscriptionEnabled(false) error = %v", err)
	}
	list, err = manager.ListSubscriptions(ctx)
	if err != nil {
		t.Fatalf("ListSubscriptions() error = %v", err)
	}
	if list[0].Enabled {
		t.Fatalf("subscription still enabled")
	}

	if _, err := manager.RemoveSubscription(ctx, view.ID, true); err != nil {
		t.Fatalf("RemoveSubscription() error = %v", err)
	}
	list, err = manager.ListSubscriptions(ctx)
	if err != nil {
		t.Fatalf("ListSubscriptions() error = %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("list after remove = %+v", list)
	}
}

func TestRefreshCommitsParsedNodesAndReportsCounts(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{})
	ctx := context.Background()

	view, err := manager.AddSubscription(ctx, AddRequest{URL: "https://provider.example/sub", Name: "Provider"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	fetcher.bodies["https://provider.example/sub"] = readFixture(t, "uri-list.txt")

	result, err := manager.Refresh(ctx, view.ID)
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if result.Total != 2 || result.Added != 2 || result.Removed != 0 {
		t.Fatalf("result = %+v", result)
	}
	pool, err := store.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 2 {
		t.Fatalf("Pool() = %d, want 2", len(pool))
	}
	raw, err := store.GetSubscription(ctx, view.ID)
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if raw.LastRefresh.IsZero() || raw.LastError != "" || raw.NodeCount != 2 {
		t.Fatalf("subscription after refresh = %+v", raw)
	}
}

func TestRefreshRetainsLastKnownGoodOnEmptyOrInvalidPayload(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{})
	ctx := context.Background()

	view, err := manager.AddSubscription(ctx, AddRequest{URL: "https://provider.example/sub"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	fetcher.bodies["https://provider.example/sub"] = readFixture(t, "uri-list.txt")
	if _, err := manager.Refresh(ctx, view.ID); err != nil {
		t.Fatalf("Refresh(good) error = %v", err)
	}
	before, err := store.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	successful, err := store.GetSubscription(ctx, view.ID)
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if successful.LastRefresh.IsZero() {
		t.Fatalf("LastRefresh not set after successful refresh")
	}

	for _, body := range [][]byte{nil, []byte("   \n"), []byte("not a subscription"), readFixture(t, "malformed.yaml")} {
		fetcher.bodies["https://provider.example/sub"] = body
		if _, err := manager.Refresh(ctx, view.ID); err == nil {
			t.Fatalf("Refresh(%q) error = nil, want failure", body)
		}
		after, err := store.Pool(ctx)
		if err != nil {
			t.Fatalf("Pool() error = %v", err)
		}
		if len(after) != len(before) {
			t.Fatalf("membership changed after failed refresh: %d -> %d", len(before), len(after))
		}
		raw, err := store.GetSubscription(ctx, view.ID)
		if err != nil {
			t.Fatalf("GetSubscription() error = %v", err)
		}
		if raw.LastError == "" {
			t.Fatalf("LastError empty after failed refresh")
		}
		if !raw.LastRefresh.Equal(successful.LastRefresh) {
			t.Fatalf("LastRefresh changed after failed refresh: %v -> %v", successful.LastRefresh, raw.LastRefresh)
		}
		if strings.Contains(raw.LastError, "provider.example") || strings.Contains(raw.LastError, "vless://") {
			t.Fatalf("LastError leaked source: %q", raw.LastError)
		}
	}
}

func TestRefreshPartialPayloadFailsClosedAndRetainsLastKnownGood(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{})
	ctx := context.Background()
	view, err := manager.AddSubscription(ctx, AddRequest{URL: "https://provider.example/sub"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	fetcher.bodies["https://provider.example/sub"] = readFixture(t, "uri-list.txt")
	if _, err := manager.Refresh(ctx, view.ID); err != nil {
		t.Fatalf("Refresh(good) error = %v", err)
	}
	before, err := store.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	fetcher.bodies["https://provider.example/sub"] = []byte(strings.Join([]string{
		"vless://11111111-2222-3333-4444-121212121212@198.51.100.60:443?encryption=none&security=tls&type=tcp&sni=example.net#Good",
		// Genuinely malformed: no port, so this is a corrupt payload rather
		// than an unimplemented feature.
		"vless://11111111-2222-3333-4444-131313131313@198.51.100.61?encryption=none&security=tls&type=tcp&sni=example.net#Bad",
	}, "\n"))
	if _, err := manager.Refresh(ctx, view.ID); err == nil {
		t.Fatalf("Refresh(partial) error = nil, want fail-closed rejection")
	}
	after, err := store.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("pool changed after partial payload: %d -> %d", len(before), len(after))
	}
	for i := range before {
		if before[i].ID != after[i].ID {
			t.Fatalf("pool membership changed after partial payload")
		}
	}
}

// An entry this build cannot represent (unsupported protocol or option) is not
// a malformed payload: the supported entries are imported and the rest are
// reported, so a provider mixing node types stays usable.
func TestRefreshUnsupportedEntriesImportSupportedOnes(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{})
	ctx := context.Background()
	view, err := manager.AddSubscription(ctx, AddRequest{URL: "https://provider.example/sub"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	fetcher.bodies["https://provider.example/sub"] = []byte(strings.Join([]string{
		"vless://11111111-2222-3333-4444-121212121212@198.51.100.60:443?encryption=none&security=tls&type=tcp&sni=example.net#Good",
		"naive+https://user:pass@198.51.100.62:443#UnsupportedScheme",
	}, "\n"))
	result, err := manager.Refresh(ctx, view.ID)
	if err != nil {
		t.Fatalf("Refresh() error = %v, want partial success", err)
	}
	if len(result.Warnings) == 0 {
		t.Fatal("partial import produced no warning")
	}
	pool, err := store.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 1 {
		t.Fatalf("pool size = %d, want the one supported node", len(pool))
	}
}

func TestRefreshAllUsesBoundedConcurrency(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}, delay: 20 * time.Millisecond}
	manager, _, _ := testManager(t, fetcher, Options{MaxConcurrentFetches: 2})
	ctx := context.Background()
	for i := 0; i < 6; i++ {
		raw := fmt.Sprintf("https://provider-%d.example/sub", i)
		view, err := manager.AddSubscription(ctx, AddRequest{URL: raw})
		if err != nil {
			t.Fatalf("AddSubscription(%d) error = %v", i, err)
		}
		fetcher.bodies[raw] = []byte("vless://11111111-2222-3333-4444-" + fmt.Sprintf("%012d", i) + "@198.51.100.70:443?encryption=none&security=tls&type=tcp&sni=example.net#N" + fmt.Sprint(i))
		_ = view
	}

	result, err := manager.RefreshAll(ctx, nil)
	if err != nil {
		t.Fatalf("RefreshAll() error = %v", err)
	}
	if len(result.Results) != 6 || len(result.Failures) != 0 {
		t.Fatalf("result = %+v", result)
	}
	_, maxActive := fetcher.stats()
	if maxActive > 2 {
		t.Fatalf("max concurrent fetches = %d, want <= 2", maxActive)
	}
}

func TestAddManualNodeDeduplicatesAgainstSubscriptionNodes(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{})
	ctx := context.Background()
	view, err := manager.AddSubscription(ctx, AddRequest{URL: "https://provider.example/sub"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	fetcher.bodies["https://provider.example/sub"] = readFixture(t, "uri-list.txt")
	if _, err := manager.Refresh(ctx, view.ID); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	pool, err := store.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	uri := "vless://11111111-2222-3333-4444-777777777777@198.51.100.10:443?encryption=none&security=tls&type=ws&path=%2Fws&host=example.net&sni=example.net#Manual"
	record, created, err := manager.AddManualNode(ctx, uri)
	if err != nil {
		t.Fatalf("AddManualNode() error = %v", err)
	}
	if created {
		t.Fatalf("AddManualNode() created = true, want dedup against subscription node")
	}
	if record.Node.ID != pool[0].ID {
		t.Fatalf("manual node ID = %q, pool[0] = %q", record.Node.ID, pool[0].ID)
	}
	if !record.Manual {
		t.Fatalf("record.Manual = false")
	}
}

func TestHTTPFetcherRetriesBounded(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			http.Error(w, "temporary", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("payload"))
	}))
	defer server.Close()

	fetcher := NewHTTPFetcher(HTTPOptions{MaxAttempts: 3, RetryBackoff: time.Millisecond, Timeout: time.Second})
	res, err := fetcher.Fetch(context.Background(), server.URL, FetchOptions{})
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if string(res.Body) != "payload" || attempts != 3 {
		t.Fatalf("body = %q attempts = %d", res.Body, attempts)
	}
}

func TestHTTPFetcherDoesNotRetryClientErrorsAndSanitizesErrors(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer server.Close()

	fetcher := NewHTTPFetcher(HTTPOptions{MaxAttempts: 3, RetryBackoff: time.Millisecond, Timeout: time.Second})
	_, err := fetcher.Fetch(context.Background(), server.URL+"?token=secret-token", FetchOptions{})
	if err == nil {
		t.Fatalf("Fetch() error = nil")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
	if strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), server.URL) {
		t.Fatalf("error leaked URL: %q", err)
	}
}

func TestHTTPFetcherEnforcesSizeAndTimeout(t *testing.T) {
	large := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), 128))
	}))
	defer large.Close()
	fetcher := NewHTTPFetcher(HTTPOptions{Timeout: time.Second})
	_, err := fetcher.Fetch(context.Background(), large.URL, FetchOptions{MaxBytes: 32})
	if err == nil {
		t.Fatalf("Fetch(size) error = nil")
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte("late"))
	}))
	defer slow.Close()
	fetcher = NewHTTPFetcher(HTTPOptions{Timeout: 20 * time.Millisecond})
	_, err = fetcher.Fetch(context.Background(), slow.URL, FetchOptions{})
	if err == nil {
		t.Fatalf("Fetch(timeout) error = nil")
	}
}

func TestManagerErrorsAndLogsDoNotLeakSourceURL(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, _, _ := testManager(t, fetcher, Options{Logger: logger})
	ctx := context.Background()
	rawURL := "https://provider.example/sub?token=super-secret"
	view, err := manager.AddSubscription(ctx, AddRequest{URL: rawURL})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	fetcher.errs[rawURL] = errors.New("network down")
	_, err = manager.Refresh(ctx, view.ID)
	if err == nil {
		t.Fatalf("Refresh() error = nil")
	}
	if strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), rawURL) {
		t.Fatalf("error leaked URL: %q", err)
	}
	if strings.Contains(logs.String(), "super-secret") || strings.Contains(logs.String(), rawURL) {
		t.Fatalf("logs leaked URL:\n%s", logs.String())
	}
}

func TestRefreshYAMLErrorDoesNotLeakSecretScalars(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{Logger: logger})
	ctx := context.Background()
	view, err := manager.AddSubscription(ctx, AddRequest{URL: "https://provider.example/sub"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	secret := "super-secret-token-abc123"
	fetcher.bodies["https://provider.example/sub"] = []byte("proxies: " + secret + "\n")
	_, err = manager.Refresh(ctx, view.ID)
	if err == nil {
		t.Fatalf("Refresh() error = nil")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("Refresh error leaked secret: %q", err)
	}
	raw, err := store.GetSubscription(ctx, view.ID)
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if strings.Contains(raw.LastError, secret) {
		t.Fatalf("LastError leaked secret: %q", raw.LastError)
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatalf("logs leaked secret:\n%s", logs.String())
	}
}

func TestKeyedLockerReleasesEntries(t *testing.T) {
	var locker keyedLocker
	unlock := locker.Lock("sub")
	unlock()
	if len(locker.locks) != 0 {
		t.Fatalf("locks retained after unlock: %d", len(locker.locks))
	}
	// Concurrent waiters must not race the entry removal.
	first := locker.Lock("sub")
	done := make(chan struct{})
	go func() {
		second := locker.Lock("sub")
		second()
		close(done)
	}()
	first()
	<-done
	if len(locker.locks) != 0 {
		t.Fatalf("locks retained after concurrent unlock: %d", len(locker.locks))
	}
}

func TestAddSubscriptionRejectsInvalidURL(t *testing.T) {
	manager, _, _ := testManager(t, &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}, Options{})
	for _, raw := range []string{"", "file:///tmp/sub", "ftp://example.net/sub", "not-a-url"} {
		if _, err := manager.AddSubscription(context.Background(), AddRequest{URL: raw}); err == nil {
			t.Fatalf("AddSubscription(%q) error = nil", raw)
		}
	}
}

func TestPersistedDesiredStateAndSelectionAvailableThroughStore(t *testing.T) {
	manager, store, _ := testManager(t, &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}, Options{})
	ctx := context.Background()
	_ = manager
	got, created, err := store.InitDesiredConnectivity(ctx, true)
	if err != nil || !created || got != storage.DesiredConnected {
		t.Fatalf("InitDesiredConnectivity() = %q %v %v", got, created, err)
	}
	if err := store.SetDesiredConnectivity(ctx, storage.DesiredDisconnected); err != nil {
		t.Fatalf("SetDesiredConnectivity() error = %v", err)
	}
	if got, err := store.DesiredConnectivity(ctx); err != nil || got != storage.DesiredDisconnected {
		t.Fatalf("DesiredConnectivity() = %q %v", got, err)
	}
}
