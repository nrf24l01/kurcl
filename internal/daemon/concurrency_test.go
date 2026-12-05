package daemon

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// TestInitialSelectionAcceptsDegradedNode verifies that a node whose primary
// target fails but whose fallback succeeds is selected (DEGRADED) rather than
// treated as unusable, end-to-end through the real health checker and selector.
func TestInitialSelectionAcceptsDegradedNode(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		switch req.Kind {
		case core.ProbeVPNConnect:
			return probeFailure(req, core.ProbeFailureTimeout)
		case core.ProbeFallbackConnect:
			return probeSuccess(req, 20*time.Millisecond)
		case core.ProbePing:
			return probeSuccess(req, 25*time.Millisecond)
		}
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	h.start(t)

	status := h.waitState(t, StateConnected)
	if status.Selection == nil || status.Selection.NodeID != a.ID {
		t.Fatalf("selection = %+v, want degraded A connected", status.Selection)
	}
	// The candidate probe must have exercised the same-node fallback target,
	// proving the node was accepted as DEGRADED rather than rejected.
	sawFallback := false
	for _, call := range h.script.callsCopy() {
		if call.NodeID == a.ID && call.Kind == core.ProbeFallbackConnect {
			sawFallback = true
		}
	}
	if !sawFallback {
		t.Fatal("degraded node selection did not run the fallback connectivity check")
	}
}

// TestConcurrentCommandsAreSerialized hammers Connect/Disconnect/Reconnect from
// many goroutines and asserts the daemon remains consistent and shuts down
// cleanly with no data races.
func TestConcurrentCommandsAreSerialized(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		return probeSuccess(req, 15*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			switch i % 3 {
			case 0:
				_, _ = h.svc.Connect(ctx)
			case 1:
				_, _ = h.svc.Reconnect(ctx, "")
			case 2:
				_, _ = h.svc.Reconnect(ctx, string(b.ID))
			}
		}(i)
	}
	wg.Wait()

	// The service must still answer and eventually settle into a valid state.
	status, err := h.svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	switch status.State {
	case StateConnected, StateConnecting, StateFailover, StateNoAvailableNodes:
	default:
		t.Fatalf("unexpected state after concurrent commands: %s", status.State)
	}
}

// TestDisconnectCancelsInFlightRoundDeterministically ensures a newer explicit
// disconnect always wins over an older slow selection round.
func TestDisconnectCancelsInFlightRoundDeterministically(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		time.Sleep(150 * time.Millisecond)
		return probeSuccess(req, 10*time.Millisecond)
	})
	// Start connected first, then force a reconnect that will be slow.
	h.start(t)
	// Disconnect immediately while the initial round may still be running.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := h.svc.Disconnect(ctx); err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}
	// After the slow round would have finished, the service must still be IDLE.
	time.Sleep(250 * time.Millisecond)
	status, _ := h.svc.Status(context.Background())
	if status.State != StateIdle || status.Selection != nil {
		t.Fatalf("disconnect did not win over in-flight round: %+v", status)
	}
}
