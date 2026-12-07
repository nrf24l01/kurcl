package sqlite

import (
	"context"
	"errors"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

func TestRoutingStateRoundTripAndAtomicReplace(t *testing.T) {
	db, path := openTestDB(t)
	ctx := context.Background()

	if _, found, err := db.RoutingState(ctx); err != nil || found {
		t.Fatalf("initial RoutingState() = found=%v err=%v, want absent", found, err)
	}

	first := storage.RoutingState{Mode: "single", PinnedID: node.ID("node-a"), Generation: 7}
	if err := db.SetRoutingState(ctx, first); err != nil {
		t.Fatalf("SetRoutingState(single) error = %v", err)
	}
	got, found, err := db.RoutingState(ctx)
	if err != nil || !found {
		t.Fatalf("RoutingState() = found=%v err=%v", found, err)
	}
	if got != first {
		t.Fatalf("RoutingState() = %+v, want %+v", got, first)
	}

	second := storage.RoutingState{Mode: "round-robin", Generation: 8}
	if err := db.SetRoutingState(ctx, second); err != nil {
		t.Fatalf("SetRoutingState(round-robin) error = %v", err)
	}
	got, found, err = db.RoutingState(ctx)
	if err != nil || !found {
		t.Fatalf("RoutingState() after replace = found=%v err=%v", found, err)
	}
	if got != second {
		t.Fatalf("RoutingState() after replace = %+v, want %+v", got, second)
	}

	// Reopen: the logical intent survives a daemon restart.
	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	reopened, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	defer reopened.Close()
	got, found, err = reopened.RoutingState(ctx)
	if err != nil || !found || got != second {
		t.Fatalf("reopened RoutingState() = %+v found=%v err=%v, want %+v", got, found, err, second)
	}
}

func TestRoutingStateRejectsInvalidShapeWithoutPartialWrite(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	valid := storage.RoutingState{Mode: "sticky", Generation: 3}
	if err := db.SetRoutingState(ctx, valid); err != nil {
		t.Fatalf("SetRoutingState(valid) error = %v", err)
	}
	invalid := []storage.RoutingState{
		{Mode: "sticky", Generation: 0},
		{Mode: "sticky", PinnedID: "node-a", Generation: 4},
		{Mode: "single", Generation: 4},
		{Mode: "round-robin", PinnedID: "node-a", Generation: 4},
		{Mode: "unknown", Generation: 4},
	}
	for _, state := range invalid {
		if err := db.SetRoutingState(ctx, state); !errors.Is(err, storage.ErrInvalid) {
			t.Fatalf("SetRoutingState(%+v) error = %v, want ErrInvalid", state, err)
		}
	}
	got, found, err := db.RoutingState(ctx)
	if err != nil || !found || got != valid {
		t.Fatalf("RoutingState() after invalid writes = %+v found=%v err=%v, want %+v", got, found, err, valid)
	}
}
