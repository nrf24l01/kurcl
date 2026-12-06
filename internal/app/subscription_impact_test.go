package app

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/storage/sqlite"
	"github.com/Technik12345/kurcl/internal/subscription"
)

type anyBodyFetcher struct{ body []byte }

func (f anyBodyFetcher) Fetch(context.Context, string, subscription.FetchOptions) (subscription.FetchResult, error) {
	return subscription.FetchResult{Body: f.body, StatusCode: 200}, nil
}

type impactHarness struct {
	store   *sqlite.DB
	manager *subscription.Manager
	service *daemon.Service
	rt      *Runtime
	cancel  context.CancelFunc
}

func newImpactHarness(t *testing.T, subscriptions int) *impactHarness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	store, err := sqlite.Open(ctx, filepath.Join(dir, "state.db"), sqlite.Options{})
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	body, err := os.ReadFile(filepath.Join("..", "subscription", "parser", "testdata", "uri-list.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	manager, err := subscription.New(store, anyBodyFetcher{body: body}, subscription.Options{})
	if err != nil {
		t.Fatalf("subscription.New() error = %v", err)
	}
	probe := func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
		return core.ProbeResult{
			NodeID: req.NodeID, Kind: req.Kind, Target: req.URL,
			StartedAt: time.Now(), FinishedAt: time.Now().Add(5 * time.Millisecond),
			StatusCode: req.ExpectedStatus, Latency: 5 * time.Millisecond, HasLatency: true,
			Samples: []core.ProbeSample{{Latency: 5 * time.Millisecond, StatusCode: req.ExpectedStatus, OK: true}},
		}, nil
	}
	coreImpl := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: probe})
	service, err := daemon.New(daemon.DefaultConfig(), daemon.Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: manager,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		AutoConnect:   true,
	})
	if err != nil {
		t.Fatalf("daemon.New() error = %v", err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	if err := service.Start(runCtx); err != nil {
		cancel()
		t.Fatalf("service.Start() error = %v", err)
	}
	h := &impactHarness{store: store, manager: manager, service: service, cancel: cancel}
	h.rt = &Runtime{
		store:      store,
		manager:    manager,
		service:    service,
		logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		operations: make(map[string]daemon.Operation),
	}
	t.Cleanup(func() {
		h.cancel()
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		_ = service.Stop(stopCtx)
		_ = store.Close()
	})
	for i := 0; i < subscriptions; i++ {
		view, err := manager.AddSubscription(ctx, subscription.AddRequest{
			URL:  "https://provider-" + string(rune('a'+i)) + ".example/sub",
			Name: "provider",
		})
		if err != nil {
			t.Fatalf("AddSubscription(%d) error = %v", i, err)
		}
		if _, err := manager.Refresh(ctx, view.ID); err != nil {
			t.Fatalf("Refresh(%d) error = %v", i, err)
		}
	}
	service.NotifyPoolChanged()
	return h
}

func (h *impactHarness) views(t *testing.T) []subscription.SubscriptionView {
	t.Helper()
	views, err := h.manager.ListSubscriptions(context.Background())
	if err != nil {
		t.Fatalf("ListSubscriptions() error = %v", err)
	}
	return views
}

func (h *impactHarness) waitActive(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := h.service.Status(context.Background())
		if err == nil && status.Selection != nil {
			return string(status.Selection.NodeID)
		}
		if time.Now().After(deadline) {
			t.Fatalf("no active node (state=%s err=%s)", status.State, status.LastError)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Removing a source that leaves the active node only in a disabled source must
// report the actual impact (true), not a false negative from "sole source".
func TestRemoveSubscriptionReportsImpactWhenOtherSourceDisabled(t *testing.T) {
	h := newImpactHarness(t, 2)
	activeID := h.waitActive(t)
	views := h.views(t)
	first, second := views[0], views[1]
	if _, err := h.manager.SetSubscriptionEnabled(context.Background(), second.ID, false); err != nil {
		t.Fatalf("disable second source: %v", err)
	}
	h.service.NotifyPoolChanged()

	result, err := h.rt.RemoveSubscription(context.Background(), first.ID, false)
	if err != nil {
		t.Fatalf("RemoveSubscription() error = %v", err)
	}
	if !result.ActiveNodeImpactKnown {
		t.Fatal("impact reported unknown")
	}
	if !result.ActiveNodeAffected {
		t.Fatal("active node impact = false; node remains only in a disabled source")
	}
	if result.ActiveNodeID != activeID {
		t.Fatalf("active node id = %q, want %q", result.ActiveNodeID, activeID)
	}
}

// Removing one of two enabled sources leaves the active node in the pool; the
// impact must be false and known.
func TestRemoveSubscriptionNoImpactWithEnabledRemainingSource(t *testing.T) {
	h := newImpactHarness(t, 2)
	h.waitActive(t)
	views := h.views(t)
	result, err := h.rt.RemoveSubscription(context.Background(), views[0].ID, false)
	if err != nil {
		t.Fatalf("RemoveSubscription() error = %v", err)
	}
	if !result.ActiveNodeImpactKnown {
		t.Fatal("impact reported unknown")
	}
	if result.ActiveNodeAffected {
		t.Fatal("active node reported affected although another enabled source remains")
	}
}
