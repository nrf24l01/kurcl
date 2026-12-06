package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/pkg/client"
)

// The CLI passes a client.API value into a TUI callback. Interface-to-interface
// assignability must therefore hold, not just *client.Client.
func TestClientAPISatisfiesTUIClient(t *testing.T) {
	var api client.API
	var tuiClient Client = api
	if tuiClient != nil {
		t.Fatal("nil API should stay nil")
	}
}

// A canceled caller context shuts down the program without touching RPC state.
func TestRunStopsOnContextCancellation(t *testing.T) {
	clock := fixtures.FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, fake) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after context cancellation")
	}
	for _, call := range fake.Calls() {
		if call == "Disconnect" {
			t.Fatal("Run must not disconnect the daemon")
		}
	}
}
