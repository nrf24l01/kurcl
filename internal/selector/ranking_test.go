package selector_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

func TestSelectionRequiresFreshComparablePing(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(*harness)
		expected func(*harness) node.ID
	}{
		{
			name: "valid fresh ping beats missing ping",
			setup: func(h *harness) {
				h.setProbe("A", h.missingPing("A"))
				h.setProbe("B", h.healthy("B", 80*time.Millisecond))
			},
			expected: func(h *harness) node.ID { return h.nodes["B"].ID },
		},
		{
			name: "stale ping is treated as missing",
			setup: func(h *harness) {
				stale := h.healthy("A", time.Millisecond)
				stale.Ping.MeasuredAt = h.clock.Now().Add(-3 * time.Minute)
				h.setProbe("A", stale)
				h.setProbe("B", h.healthy("B", 80*time.Millisecond))
			},
			expected: func(h *harness) node.ID { return h.nodes["B"].ID },
		},
		{
			name: "different ping target is not comparable",
			setup: func(h *harness) {
				mismatched := h.healthy("A", time.Millisecond)
				mismatched.Ping.Target = "https://other.example/generate_204"
				h.setProbe("A", mismatched)
				h.setProbe("B", h.healthy("B", 80*time.Millisecond))
			},
			expected: func(h *harness) node.ID { return h.nodes["B"].ID },
		},
		{
			name: "future ping timestamp is not valid",
			setup: func(h *harness) {
				future := h.healthy("A", time.Millisecond)
				future.Ping.MeasuredAt = h.clock.Now().Add(time.Minute)
				h.setProbe("A", future)
				h.setProbe("B", h.healthy("B", 80*time.Millisecond))
			},
			expected: func(h *harness) node.ID { return h.nodes["B"].ID },
		},
		{
			name: "zero latency is not valid",
			setup: func(h *harness) {
				zero := h.healthy("A", time.Millisecond)
				zero.Ping.Latency = 0
				h.setProbe("A", zero)
				h.setProbe("B", h.healthy("B", 80*time.Millisecond))
			},
			expected: func(h *harness) node.ID { return h.nodes["B"].ID },
		},
		{
			name: "all missing ping uses stable node id tie-break",
			setup: func(h *harness) {
				h.setProbe("A", h.missingPing("A"))
				h.setProbe("B", h.missingPing("B"))
			},
			expected: func(h *harness) node.ID {
				want := h.nodes["A"].ID
				if h.nodes["B"].ID < want {
					want = h.nodes["B"].ID
				}
				return want
			},
		},
		{
			name: "degraded fallback success is eligible when healthy candidate fails",
			setup: func(h *harness) {
				h.setProbe("A", h.degraded("A", 5*time.Millisecond))
				h.setProbe("B", h.unhealthy())
			},
			expected: func(h *harness) node.ID { return h.nodes["A"].ID },
		},
		{
			name: "missing ping selected only after valid candidate fails verification",
			setup: func(h *harness) {
				h.setProbe("A", h.missingPing("A"))
				h.setProbe("B", h.healthy("B", 80*time.Millisecond))
				h.verifier.fail(h.nodes["B"].ID)
			},
			expected: func(h *harness) node.ID { return h.nodes["A"].ID },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, "A", "B")
			tt.setup(h)
			outcome, err := h.selector.Connect(context.Background(), h.candidates("A", "B"))
			if err != nil {
				t.Fatalf("Connect() error = %v", err)
			}
			if outcome.State != selector.OutcomeConnected {
				t.Fatalf("outcome = %+v, want connected (attempts %+v)", outcome, outcome.Attempts)
			}
			want := tt.expected(h)
			if outcome.NodeID != want {
				t.Fatalf("selected node = %q, want %q", outcome.NodeID, want)
			}
			if got := h.active(); got != want {
				t.Fatalf("active node = %q, want %q", got, want)
			}
		})
	}
}

type gatedProber struct {
	b       node.ID
	target  string
	clock   *testClock
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (p *gatedProber) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
	if n.ID != p.b {
		return selector.CandidateProbe{
			Connectivity: selector.HealthHealthy,
			Ping: selector.PingSample{
				Valid: true, Latency: 42 * time.Millisecond,
				MeasuredAt: p.clock.Now(), Target: p.target,
			},
		}, nil
	}
	p.once.Do(func() { close(p.started) })
	select {
	case <-p.release:
		return selector.CandidateProbe{
			Connectivity: selector.HealthHealthy,
			Ping: selector.PingSample{
				Valid: true, Latency: 19 * time.Millisecond,
				MeasuredAt: p.clock.Now(), Target: p.target,
			},
		}, nil
	case <-ctx.Done():
		return selector.CandidateProbe{}, ctx.Err()
	}
}

func TestSelectionRoundWaitsForAllCandidatesNotFirstSuccess(t *testing.T) {
	h := newHarness(t, "A", "B")
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = 500 * time.Millisecond
	cfg.MaxResultAge = 2 * time.Minute
	prober := &gatedProber{
		b:       h.nodes["B"].ID,
		target:  cfg.PingTargets[0],
		clock:   h.clock,
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	verifier := newTestVerifier()
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: prober, Verifier: verifier, Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}

	type result struct {
		outcome selector.Outcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
		done <- result{outcome: outcome, err: err}
	}()

	select {
	case <-prober.started:
	case <-time.After(time.Second):
		t.Fatalf("slow candidate was not probed")
	}
	select {
	case got := <-done:
		t.Fatalf("Connect() returned before the round finished: %+v, %v", got.outcome, got.err)
	case <-time.After(20 * time.Millisecond):
	}

	close(prober.release)
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("Connect() error = %v", got.err)
		}
		if got.outcome.State != selector.OutcomeConnected || got.outcome.NodeID != h.nodes["B"].ID {
			t.Fatalf("outcome = %+v, want faster B after full round", got.outcome)
		}
	case <-time.After(time.Second):
		t.Fatalf("Connect() did not finish")
	}
}
