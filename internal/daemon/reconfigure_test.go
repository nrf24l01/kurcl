package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

func TestReconfigureAppliesHealthInterval(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	gen := h.core.LastConfig().Generation
	next := h.svc.config()
	next.Health.ActiveInterval = 3 * time.Second
	if err := h.svc.Reconfigure(context.Background(), next, nil); err != nil {
		t.Fatalf("Reconfigure() error = %v", err)
	}
	if got := h.svc.config().Health.ActiveInterval; got != 3*time.Second {
		t.Fatalf("active interval = %v", got)
	}
	h.svc.mu.Lock()
	live := h.svc.sched.Config().ActiveInterval
	h.svc.mu.Unlock()
	if live != 3*time.Second {
		t.Fatalf("live scheduler interval = %v", live)
	}
	// A Start or Reload would advance the fake core's runtime generation.
	if got := h.core.LastConfig().Generation; got != gen {
		t.Fatalf("reconfigure changed the core runtime generation: %d -> %d", gen, got)
	}
}

func TestReconfigureAppliesSelectorTimeout(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	next := h.svc.config()
	next.Selector.SelectionTimeout = 5 * time.Second
	if err := h.svc.Reconfigure(context.Background(), next, nil); err != nil {
		t.Fatalf("Reconfigure() error = %v", err)
	}
	if got := h.svc.config().Selector.SelectionTimeout; got != 5*time.Second {
		t.Fatalf("selector timeout = %v", got)
	}
}

func TestReconfigureRejectsInvalidConfigWithoutChangingState(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	before := h.svc.config()
	next := before
	next.Health.VPNConnect.URL = "not-a-url"
	if err := h.svc.Reconfigure(context.Background(), next, nil); err == nil {
		t.Fatal("expected a validation error")
	}
	if got := h.svc.config().Health.ActiveInterval; got != before.Health.ActiveInterval {
		t.Fatalf("invalid reconfigure changed the active config: %v", got)
	}
}

func TestReconfigureDoesNotConnectOrStartCore(t *testing.T) {
	a := testNode(t, "A")
	h := newHarness(t, []node.Node{a}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	h.start(t)
	h.waitState(t, StateConnected)

	gen := h.core.LastConfig().Generation
	next := h.svc.config()
	next.Health.StandbyInterval = 90 * time.Second
	if err := h.svc.Reconfigure(context.Background(), next, nil); err != nil {
		t.Fatalf("Reconfigure() error = %v", err)
	}
	waitRoundIdle(t, h.svc)
	if got := h.core.LastConfig().Generation; got != gen {
		t.Fatalf("policy reload changed the core runtime generation: %d -> %d", gen, got)
	}
}
