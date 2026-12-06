package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/storage/sqlite"
	"github.com/Technik12345/kurcl/internal/subscription"
)

type selectiveFetcher struct {
	goodURL string
	body    []byte
}

func (f selectiveFetcher) Fetch(_ context.Context, rawURL string, _ subscription.FetchOptions) (subscription.FetchResult, error) {
	if rawURL == f.goodURL {
		return subscription.FetchResult{Body: f.body, StatusCode: 200}, nil
	}
	return subscription.FetchResult{}, errors.New("upstream unavailable")
}

// P2-4: refresh-all always emits one terminal Done event with the real terminal
// operation state and actual progress; partial failures are FAILED, not a fake
// success, and per-source result events are not terminal.
func TestRefreshAllEmitsTerminalOperationWithRealProgress(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	store, err := sqlite.Open(ctx, filepath.Join(dir, "state.db"), sqlite.Options{})
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer store.Close()

	body, err := os.ReadFile(filepath.Join("..", "subscription", "parser", "testdata", "uri-list.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	fetcher := selectiveFetcher{goodURL: "https://good.example/sub", body: body}
	manager, err := subscription.New(store, fetcher, subscription.Options{})
	if err != nil {
		t.Fatalf("subscription.New() error = %v", err)
	}
	if _, err := manager.AddSubscription(ctx, subscription.AddRequest{URL: fetcher.goodURL, Name: "Good"}); err != nil {
		t.Fatalf("add good: %v", err)
	}
	if _, err := manager.AddSubscription(ctx, subscription.AddRequest{URL: "https://bad.example/sub", Name: "Bad"}); err != nil {
		t.Fatalf("add bad: %v", err)
	}
	service, err := daemon.New(daemon.DefaultConfig(), daemon.Deps{
		Core:          fake.New(fake.Config{ID: "fake", Version: "fake-1"}),
		Store:         store,
		Subscriptions: manager,
	})
	if err != nil {
		t.Fatalf("daemon.New() error = %v", err)
	}

	rt := &Runtime{
		manager:    manager,
		store:      store,
		service:    service,
		logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		operations: make(map[string]daemon.Operation),
	}
	var events []contract.RefreshEvent
	if err := rt.RefreshSubscriptions(ctx, contract.RefreshRequest{All: true}, func(event contract.RefreshEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("RefreshSubscriptions() error = %v", err)
	}

	doneCount := 0
	var terminal *contract.RefreshEvent
	for i := range events {
		if !events[i].Done {
			continue
		}
		doneCount++
		terminal = &events[i]
	}
	if doneCount != 1 {
		t.Fatalf("terminal Done events = %d, want exactly 1", doneCount)
	}
	if terminal.Operation == nil {
		t.Fatal("terminal event has no operation")
	}
	if terminal.Operation.State != string(daemon.OperationFailed) {
		t.Fatalf("terminal operation state = %q, want FAILED (one source failed)", terminal.Operation.State)
	}
	if terminal.Operation.Progress.Completed != 2 || terminal.Operation.Progress.Total != 2 {
		t.Fatalf("terminal progress = %+v, want 2/2 attempts", terminal.Operation.Progress)
	}
	if terminal.Error == "" || terminal.Operation.Error.Message == "" {
		t.Fatalf("terminal failure has no error detail: event=%q op=%+v", terminal.Error, terminal.Operation.Error)
	}
	for _, event := range events {
		if event.Done {
			continue
		}
		if event.Operation == nil {
			t.Fatalf("non-terminal event has no operation: %+v", event)
		}
		state := event.Operation.State
		if state != string(daemon.OperationAccepted) && state != string(daemon.OperationRunning) {
			t.Fatalf("non-terminal event operation state = %q", state)
		}
	}
}

// P2-4: a canceled refresh-all still emits exactly one terminal CANCELED Done
// with the actual progress and no fabricated completion.
func TestRefreshAllCancellationEmitsTerminalCanceled(t *testing.T) {
	ctxStore := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	store, err := sqlite.Open(ctxStore, filepath.Join(dir, "state.db"), sqlite.Options{})
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer store.Close()
	manager, err := subscription.New(store, selectiveFetcher{}, subscription.Options{})
	if err != nil {
		t.Fatalf("subscription.New() error = %v", err)
	}
	rt := &Runtime{manager: manager, store: store, operations: make(map[string]daemon.Operation)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var events []contract.RefreshEvent
	err = rt.RefreshSubscriptions(ctx, contract.RefreshRequest{All: true}, func(event contract.RefreshEvent) error {
		events = append(events, event)
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RefreshSubscriptions(canceled) error = %v, want context.Canceled", err)
	}
	if len(events) == 0 {
		t.Fatal("no events emitted")
	}
	last := events[len(events)-1]
	if !last.Done || last.Operation == nil || last.Operation.State != string(daemon.OperationCanceled) {
		t.Fatalf("terminal event = %+v, want Done+CANCELED", last)
	}
	if last.Operation.Progress.Completed == last.Operation.Progress.Total && last.Operation.Progress.Total != 0 {
		t.Fatalf("canceled operation reported fake full progress: %+v", last.Operation.Progress)
	}
}

// An invalid single-refresh request returns a typed error before creating an
// operation, so the UI never shows a permanently pending operation.
func TestRefreshInvalidTargetCreatesNoOperation(t *testing.T) {
	rt := &Runtime{operations: make(map[string]daemon.Operation)}
	err := rt.RefreshSubscriptions(context.Background(), contract.RefreshRequest{SubscriptionID: "  "}, func(contract.RefreshEvent) error {
		return nil
	})
	if !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("RefreshSubscriptions(invalid) error = %v, want storage.ErrInvalid", err)
	}
	if ops := rt.appOperations(); len(ops) != 0 {
		t.Fatalf("invalid refresh created %d operations", len(ops))
	}
}
