package subscription

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/storage"
)

func TestManagerEditRetainsURLAndRejectsUnavailableProxyMode(t *testing.T) {
	fetcher := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	manager, store, _ := testManager(t, fetcher, Options{DefaultFetchMode: "direct"})
	ctx := context.Background()
	raw := "https://provider.example/sub?token=top-secret"
	view, err := manager.AddSubscription(ctx, AddRequest{URL: raw, Name: "Provider"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	if view.FetchMode != "direct" || view.Revision != 1 {
		t.Fatalf("view = %+v", view)
	}

	name := "Renamed"
	edited, err := manager.EditSubscription(ctx, view.ID, EditRequest{
		ExpectedRevision: view.Revision,
		Name:             &name,
	})
	if err != nil {
		t.Fatalf("EditSubscription() error = %v", err)
	}
	if edited.Name != "Renamed" || edited.Revision != view.Revision+1 {
		t.Fatalf("edited = %+v", edited)
	}
	stored, err := store.GetSubscription(ctx, view.ID)
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if stored.URL != raw {
		t.Fatalf("URL changed without explicit replacement: %q", stored.URL)
	}
	if strings.Contains(stored.RedactedURL(), "top-secret") {
		t.Fatalf("redacted URL leaked token: %q", stored.RedactedURL())
	}

	proxyMode := "proxy"
	if _, err := manager.EditSubscription(ctx, view.ID, EditRequest{
		ExpectedRevision: edited.Revision,
		FetchMode:        &proxyMode,
	}); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("proxy mode without working SOCKS error = %v, want ErrInvalid", err)
	}
	if _, err := manager.AddSubscription(ctx, AddRequest{
		URL: "https://other.example/sub", FetchMode: "proxy",
	}); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("Add proxy mode without working SOCKS error = %v, want ErrInvalid", err)
	}

	replacement := "https://replacement.example/new?token=other"
	replaced, err := manager.EditSubscription(ctx, view.ID, EditRequest{
		ExpectedRevision: edited.Revision,
		URL:              &replacement,
		ReplaceURL:       true,
	})
	if err != nil {
		t.Fatalf("replacement edit error = %v", err)
	}
	stored, err = store.GetSubscription(ctx, replaced.ID)
	if err != nil {
		t.Fatalf("GetSubscription(replaced) error = %v", err)
	}
	if stored.URL != replacement {
		t.Fatalf("replacement URL = %q", stored.URL)
	}

	if _, err := manager.EditSubscription(ctx, view.ID, EditRequest{
		ExpectedRevision: view.Revision, // stale
		Name:             &name,
	}); !errors.Is(err, storage.ErrRevisionConflict) {
		t.Fatalf("stale edit error = %v, want ErrRevisionConflict", err)
	}
}

func TestManagerEditProxyModeUsesProxyFetcherWithoutFallback(t *testing.T) {
	direct := &fakeFetcher{bodies: map[string][]byte{}, errs: map[string]error{}}
	proxy := &fakeFetcher{
		bodies: map[string][]byte{},
		errs:   map[string]error{"https://provider.example/sub": errors.New("proxy unreachable")},
	}
	manager, _, _ := testManager(t, direct, Options{DefaultFetchMode: "direct", ProxyFetcher: proxy})
	ctx := context.Background()
	view, err := manager.AddSubscription(ctx, AddRequest{URL: "https://provider.example/sub", FetchMode: "proxy"})
	if err != nil {
		t.Fatalf("AddSubscription() error = %v", err)
	}
	if _, err := manager.Refresh(ctx, view.ID); err == nil {
		t.Fatal("proxy refresh succeeded despite proxy failure")
	}
	if direct.statsCalls() != 0 {
		t.Fatalf("proxy fetch fell back to direct fetcher (%d calls)", direct.statsCalls())
	}
	if proxy.statsCalls() != 1 {
		t.Fatalf("proxy fetcher calls = %d, want 1", proxy.statsCalls())
	}
}

func (f *fakeFetcher) statsCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}
