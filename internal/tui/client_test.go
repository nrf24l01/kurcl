package tui

import (
	"context"
	"testing"
	"time"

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
	fake := &fakeClient{snapshotResp: testSnapshot()}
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
	if fake.hasCall("Disconnect") {
		t.Fatal("Run must not disconnect the daemon")
	}
}
