package healthcheck

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

func TestCheckerDoesNotMixPrimaryAndFallbackPingTargetsInSelection(t *testing.T) {
	cfg := DefaultConfig()
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		switch req.Kind {
		case core.ProbeVPNConnect:
			return probeSuccess(req, 20*time.Millisecond)
		case core.ProbePing:
			switch req.NodeID {
			case a.ID:
				if req.URL == cfg.Ping.URL {
					return probeSuccess(req, 40*time.Millisecond)
				}
				return probeSuccess(req, 1*time.Millisecond)
			case b.ID:
				if req.URL == cfg.Ping.URL {
					return probeFailure(req, core.ProbeFailureTimeout)
				}
				return probeSuccess(req, 5*time.Millisecond)
			}
		}
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	fakeCore := newFakeCore(t, []node.Node{a, b}, script)
	clock := newFakeClock()
	checker, err := NewChecker(fakeCore, cfg, clock)
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	s, err := selector.New(selector.DefaultConfig(), selector.Deps{
		Core:     fakeCore,
		Prober:   checker,
		Verifier: checker,
		Clock:    clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	outcome, err := s.Connect(context.Background(), []node.Node{a, b})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != a.ID {
		t.Fatalf("outcome = %+v, want A selected using primary ping target", outcome)
	}
}

func TestCheckerUsesOneFallbackPingTargetWhenPrimaryIsGloballyDown(t *testing.T) {
	cfg := DefaultConfig()
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.VerifyProductionPath {
			return probeSuccess(req, 5*time.Millisecond)
		}
		switch req.Kind {
		case core.ProbeVPNConnect:
			return probeSuccess(req, 20*time.Millisecond)
		case core.ProbePing:
			if req.URL == cfg.Ping.URL {
				return probeFailure(req, core.ProbeFailureTimeout)
			}
			if req.NodeID == a.ID {
				return probeSuccess(req, 30*time.Millisecond)
			}
			return probeSuccess(req, 10*time.Millisecond)
		}
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	fakeCore := newFakeCore(t, []node.Node{a, b}, script)
	clock := newFakeClock()
	checker, err := NewChecker(fakeCore, cfg, clock)
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	s, err := selector.New(selector.DefaultConfig(), selector.Deps{
		Core:     fakeCore,
		Prober:   checker,
		Verifier: checker,
		Clock:    clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	outcome, err := s.Connect(context.Background(), []node.Node{a, b})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != b.ID {
		t.Fatalf("outcome = %+v, want B selected using the shared fallback target", outcome)
	}
}

func TestCheckerImplementsSelectorInterfaces(t *testing.T) {
	var _ selector.Prober = (*Checker)(nil)
	var _ selector.PathVerifier = (*Checker)(nil)
}

// P1-4: a typed Fault from ProbeCandidate must abort the selector round as a
// backend fault and must not cool down the node.
func TestCheckerFaultAbortsSelectorRoundWithoutCooldown(t *testing.T) {
	cfg := DefaultConfig()
	a := newTestNode(t, "A")
	script := &probeScript{}
	script.setError(func(core.ProbeRequest) error {
		return core.NewError(core.ErrorKindNotReady, "probe", nil, "core not ready")
	})
	fakeCore := newFakeCore(t, []node.Node{a}, script)
	clock := newFakeClock()
	checker, err := NewChecker(fakeCore, cfg, clock)
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	s, err := selector.New(selector.DefaultConfig(), selector.Deps{
		Core: fakeCore, Prober: checker, Verifier: checker, Clock: clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	outcome, err := s.Connect(context.Background(), []node.Node{a})
	if err == nil {
		t.Fatalf("Connect() error = nil, want typed backend fault")
	}
	if outcome.State != selector.OutcomeBackendFault {
		t.Fatalf("outcome state = %q, want backend fault (%+v)", outcome.State, outcome)
	}
	if _, cooling := s.Cooldown(a.ID); cooling {
		t.Fatal("core fault cooled down the node")
	}
	if !errors.Is(err, core.ErrNotReady) {
		t.Fatalf("Connect() error = %v, want wrapped core.ErrNotReady", err)
	}
}
