package selector_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Unix(1_700_000_000, 0)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type testProber struct {
	mu      sync.Mutex
	results map[node.ID]selector.CandidateProbe
	errs    map[node.ID]error
	calls   []node.ID
}

func newTestProber() *testProber {
	return &testProber{
		results: make(map[node.ID]selector.CandidateProbe),
		errs:    make(map[node.ID]error),
	}
}

func (p *testProber) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
	p.mu.Lock()
	p.calls = append(p.calls, n.ID)
	result, ok := p.results[n.ID]
	err := p.errs[n.ID]
	p.mu.Unlock()
	if err != nil {
		return selector.CandidateProbe{}, err
	}
	if !ok {
		return selector.CandidateProbe{}, errors.New("no test probe result")
	}
	return result, nil
}

func (p *testProber) set(id node.ID, result selector.CandidateProbe) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.results[id] = result
}

func (p *testProber) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

type testVerifier struct {
	mu       sync.Mutex
	failures map[node.ID]error
	calls    []core.Selection
}

func newTestVerifier() *testVerifier {
	return &testVerifier{failures: make(map[node.ID]error)}
}

func (v *testVerifier) Verify(ctx context.Context, selection core.Selection) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.calls = append(v.calls, selection)
	return v.failures[selection.NodeID]
}

func (v *testVerifier) fail(id node.ID) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.failures[id] = errors.New("production path verification failed")
}

func (v *testVerifier) clear(id node.ID) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.failures, id)
}

type harness struct {
	t        *testing.T
	clock    *testClock
	core     *fake.Core
	prober   *testProber
	verifier *testVerifier
	selector *selector.Selector
	nodes    map[string]node.Node
	target   string
}

func newHarness(t *testing.T, names ...string) *harness {
	t.Helper()
	clock := newTestClock()
	prober := newTestProber()
	verifier := newTestVerifier()
	nodes := make(map[string]node.Node, len(names))
	ordered := make([]node.Node, 0, len(names))
	for _, name := range names {
		n, err := node.New(name, node.Connection{
			Protocol:  node.ProtocolVLESS,
			Server:    name + ".example.net",
			Port:      443,
			Transport: node.TransportOptions{Type: node.TransportTCP},
			Security:  node.SecurityOptions{Mode: node.SecurityNone},
		})
		if err != nil {
			t.Fatalf("node.New(%q) error = %v", name, err)
		}
		nodes[name] = n
		ordered = append(ordered, n)
	}
	fakeCore := fake.New(fake.Config{ID: "fake"})
	if err := fakeCore.Start(context.Background(), core.RuntimeConfig{
		Generation: 1,
		Nodes:      ordered,
		Listener:   core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}); err != nil {
		t.Fatalf("fake Start() error = %v", err)
	}
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = 500 * time.Millisecond
	cfg.MaxResultAge = 2 * time.Minute
	cfg.CooldownInitial = 30 * time.Second
	cfg.CooldownMaximum = 5 * time.Minute
	cfg.FailureThreshold = 2
	cfg.ProbeConcurrency = 8
	s, err := selector.New(cfg, selector.Deps{
		Core:     fakeCore,
		Prober:   prober,
		Verifier: verifier,
		Clock:    clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}
	h := &harness{
		t: t, clock: clock, core: fakeCore, prober: prober,
		verifier: verifier, selector: s, nodes: nodes,
		target: cfg.PingTargets[0],
	}
	return h
}

func (h *harness) candidates(names ...string) []node.Node {
	out := make([]node.Node, 0, len(names))
	for _, name := range names {
		out = append(out, h.nodes[name])
	}
	return out
}

func (h *harness) healthy(name string, latency time.Duration) selector.CandidateProbe {
	return selector.CandidateProbe{
		Connectivity: selector.HealthHealthy,
		Ping: selector.PingSample{
			Valid:      true,
			Latency:    latency,
			MeasuredAt: h.clock.Now(),
			Target:     h.target,
		},
	}
}

func (h *harness) degraded(name string, latency time.Duration) selector.CandidateProbe {
	result := h.healthy(name, latency)
	result.Connectivity = selector.HealthDegraded
	return result
}

func (h *harness) unhealthy() selector.CandidateProbe {
	return selector.CandidateProbe{Connectivity: selector.HealthUnhealthy, Failure: "failed"}
}

func (h *harness) missingPing(name string) selector.CandidateProbe {
	_ = name
	return selector.CandidateProbe{Connectivity: selector.HealthHealthy}
}

func (h *harness) setProbe(name string, result selector.CandidateProbe) {
	h.prober.set(h.nodes[name].ID, result)
}

func (h *harness) active() node.ID {
	id, _ := h.selector.Active()
	return id
}

func assertActive(t *testing.T, h *harness, name string) {
	t.Helper()
	if got := h.active(); got != h.nodes[name].ID {
		t.Fatalf("active node = %q, want %q", got, h.nodes[name].ID)
	}
}

func assertNoActive(t *testing.T, h *harness) {
	t.Helper()
	if got := h.active(); got != "" {
		t.Fatalf("active node = %q, want none", got)
	}
}

func TestInitialConnectChoosesLowestLatencyAndStaysSticky(t *testing.T) {
	h := newHarness(t, "A", "B")
	h.setProbe("A", h.healthy("A", 24*time.Millisecond))
	h.setProbe("B", h.healthy("B", 42*time.Millisecond))

	outcome, err := h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != h.nodes["A"].ID {
		t.Fatalf("Connect() outcome = %+v, want A connected", outcome)
	}
	if outcome.Incomplete || outcome.DeadlineExceeded {
		t.Fatalf("successful round marked incomplete/deadline: %+v", outcome)
	}
	assertActive(t, h, "A")
	if h.core.RejectCount() == 0 {
		t.Fatalf("Connect() did not fail production closed before selecting")
	}
	selection, err := h.core.Selected(context.Background())
	if err != nil || selection.NodeID != h.nodes["A"].ID {
		t.Fatalf("core selection = %+v, %v", selection, err)
	}

	// B becoming faster must not preempt a healthy active node.
	h.setProbe("B", h.healthy("B", 19*time.Millisecond))
	decision, err := h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status:    selector.HealthHealthy,
		At:        h.clock.Now(),
		PrimaryOK: true, FallbackOK: true,
	})
	if err != nil {
		t.Fatalf("ObserveConnectivity() error = %v", err)
	}
	if decision.Failover {
		t.Fatalf("healthy active node triggered failover")
	}
	assertActive(t, h, "A")
	selectCalls := h.core.SelectCalls()
	if len(selectCalls) != 1 || selectCalls[0] != h.nodes["A"].ID {
		t.Fatalf("standby speed caused selection change: %v", selectCalls)
	}
}

func TestFallbackOnlySuccessKeepsActiveDegraded(t *testing.T) {
	h := newHarness(t, "A", "B")
	h.setProbe("A", h.healthy("A", 24*time.Millisecond))
	h.setProbe("B", h.healthy("B", 42*time.Millisecond))
	if _, err := h.selector.Connect(context.Background(), h.candidates("A", "B")); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	assertActive(t, h, "A")

	h.setProbe("B", h.healthy("B", 19*time.Millisecond))
	decision, err := h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status:     selector.HealthDegraded,
		PrimaryOK:  false,
		FallbackOK: true,
		At:         h.clock.Now(),
	})
	if err != nil {
		t.Fatalf("ObserveConnectivity() error = %v", err)
	}
	if decision.Failover {
		t.Fatalf("fallback success triggered failover")
	}
	assertActive(t, h, "A")
}

func TestRepeatedDualFailureFailsOverAndDoesNotFailBack(t *testing.T) {
	h := newHarness(t, "A", "B")
	h.setProbe("A", h.healthy("A", 24*time.Millisecond))
	h.setProbe("B", h.healthy("B", 42*time.Millisecond))
	if _, err := h.selector.Connect(context.Background(), h.candidates("A", "B")); err != nil {
		t.Fatalf("initial Connect() error = %v", err)
	}
	assertActive(t, h, "A")

	h.setProbe("A", h.unhealthy())
	h.setProbe("B", h.healthy("B", 19*time.Millisecond))
	rejectsBefore := h.core.RejectCount()

	decision, err := h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status: selector.HealthUnhealthy, At: h.clock.Now(),
	})
	if err != nil {
		t.Fatalf("first failure ObserveConnectivity() error = %v", err)
	}
	if decision.Failover {
		t.Fatalf("failover before failure threshold")
	}
	assertActive(t, h, "A")

	decision, err = h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status: selector.HealthUnhealthy, At: h.clock.Now(),
	})
	if err != nil {
		t.Fatalf("second failure ObserveConnectivity() error = %v", err)
	}
	if !decision.Failover {
		t.Fatalf("failover not triggered at threshold")
	}
	assertNoActive(t, h)
	if h.core.RejectCount() <= rejectsBefore {
		t.Fatalf("threshold failover did not reject production route")
	}
	if _, ok := h.selector.Cooldown(h.nodes["A"].ID); !ok {
		t.Fatalf("failed active node has no cooldown")
	}

	// A is healthy again but must stay in cooldown; B is selected.
	h.setProbe("A", h.healthy("A", 5*time.Millisecond))
	outcome, err := h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("failover Connect() error = %v", err)
	}
	if outcome.NodeID != h.nodes["B"].ID {
		t.Fatalf("failover selected %q, want B", outcome.NodeID)
	}
	assertActive(t, h, "B")

	// A recovering faster while B is healthy must not switch automatically.
	h.setProbe("A", h.healthy("A", 18*time.Millisecond))
	decision, err = h.selector.ObserveConnectivity(context.Background(), h.nodes["A"].ID, selector.ConnectivityResult{
		Status: selector.HealthHealthy, At: h.clock.Now(),
		PrimaryOK: true, FallbackOK: true,
	})
	if err != nil {
		t.Fatalf("recovery ObserveConnectivity() error = %v", err)
	}
	if decision.Failover {
		t.Fatalf("standby recovery triggered failover")
	}
	assertActive(t, h, "B")
}

func TestAllDownFailsClosedThenRecoversAfterCooldown(t *testing.T) {
	h := newHarness(t, "A", "B")
	h.setProbe("A", h.unhealthy())
	h.setProbe("B", h.unhealthy())

	outcome, err := h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeNoAvailableNodes || !outcome.FailClosed {
		t.Fatalf("outcome = %+v, want fail-closed no available nodes", outcome)
	}
	assertNoActive(t, h)
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection after all-down = %v, want no selection", err)
	}
	for _, name := range []string{"A", "B"} {
		if _, ok := h.selector.Cooldown(h.nodes[name].ID); !ok {
			t.Fatalf("%s has no cooldown after failed round", name)
		}
	}

	// Cooldown prevents an immediate uncontrolled retry storm.
	callsBefore := h.prober.callCount()
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	h.setProbe("B", h.healthy("B", 20*time.Millisecond))
	if outcome, err = h.selector.Connect(context.Background(), h.candidates("A", "B")); err != nil {
		t.Fatalf("immediate retry Connect() error = %v", err)
	} else if outcome.State != selector.OutcomeNoAvailableNodes {
		t.Fatalf("immediate retry outcome = %+v, want no available nodes", outcome)
	}
	if h.prober.callCount() != callsBefore {
		t.Fatalf("cooldown did not prevent probing: calls %d -> %d", callsBefore, h.prober.callCount())
	}

	h.clock.Advance(31 * time.Second)
	outcome, err = h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("recovery Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != h.nodes["A"].ID {
		t.Fatalf("recovery outcome = %+v, want A", outcome)
	}
	assertActive(t, h, "A")
}

func TestVerificationFailureRejectsCoolsDownAndTriesNext(t *testing.T) {
	h := newHarness(t, "A", "B")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	h.setProbe("B", h.healthy("B", 20*time.Millisecond))
	h.verifier.fail(h.nodes["A"].ID)

	outcome, err := h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != h.nodes["B"].ID {
		t.Fatalf("outcome = %+v, want B after A verification failure", outcome)
	}
	assertActive(t, h, "B")
	if h.core.RejectCount() < 2 {
		t.Fatalf("verification failure did not reject production route")
	}
	if _, ok := h.selector.Cooldown(h.nodes["A"].ID); !ok {
		t.Fatalf("verification failure did not cool down A")
	}
	selectCalls := h.core.SelectCalls()
	if len(selectCalls) < 2 || selectCalls[0] != h.nodes["A"].ID || selectCalls[1] != h.nodes["B"].ID {
		t.Fatalf("select calls = %v, want A then B", selectCalls)
	}

	// A now looks fastest but remains in cooldown.
	h.setProbe("A", h.healthy("A", 5*time.Millisecond))
	outcome, err = h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("cooldown Connect() error = %v", err)
	}
	if outcome.NodeID != h.nodes["B"].ID {
		t.Fatalf("cooldown candidate selected: %q", outcome.NodeID)
	}

	h.clock.Advance(31 * time.Second)
	h.verifier.clear(h.nodes["A"].ID)
	outcome, err = h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("post-cooldown Connect() error = %v", err)
	}
	if outcome.NodeID != h.nodes["A"].ID {
		t.Fatalf("post-cooldown selected %q, want A", outcome.NodeID)
	}
}

func TestSelectionConfirmationMismatchFailsClosedAndTriesNext(t *testing.T) {
	h := newHarness(t, "A", "B")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	h.setProbe("B", h.healthy("B", 20*time.Millisecond))
	h.core.SetSelectedOverride(h.nodes["B"].ID)

	outcome, err := h.selector.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != h.nodes["B"].ID {
		t.Fatalf("outcome = %+v, want B after confirmation mismatch on A", outcome)
	}
	if _, ok := h.selector.Cooldown(h.nodes["A"].ID); !ok {
		t.Fatalf("confirmation mismatch did not cool down A")
	}
}

func TestInvalidateRejectsProductionTraffic(t *testing.T) {
	h := newHarness(t, "A")
	h.setProbe("A", h.healthy("A", 10*time.Millisecond))
	if _, err := h.selector.Connect(context.Background(), h.candidates("A")); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	rejectsBefore := h.core.RejectCount()
	if err := h.selector.Invalidate(context.Background()); err != nil {
		t.Fatalf("Invalidate() error = %v", err)
	}
	assertNoActive(t, h)
	if h.core.RejectCount() <= rejectsBefore {
		t.Fatalf("Invalidate() did not reject production route")
	}
}
