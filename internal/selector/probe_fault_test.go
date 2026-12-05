package selector_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

type faultProber struct {
	mu      sync.Mutex
	errs    map[node.ID]error
	healthy map[node.ID]selector.CandidateProbe
}

func newFaultProber() *faultProber {
	return &faultProber{
		errs:    make(map[node.ID]error),
		healthy: make(map[node.ID]selector.CandidateProbe),
	}
}

func (p *faultProber) ProbeCandidate(ctx context.Context, n node.Node) (selector.CandidateProbe, error) {
	p.mu.Lock()
	err := p.errs[n.ID]
	probe := p.healthy[n.ID]
	p.mu.Unlock()
	if err != nil {
		return selector.CandidateProbe{}, err
	}
	if probe.Connectivity == "" {
		probe = selector.CandidateProbe{Connectivity: selector.HealthHealthy}
	}
	return probe, nil
}

// nodeFailureError opts into the neutral marker as a real remote node failure.
type nodeFailureError struct{ err error }

func (e *nodeFailureError) Error() string     { return "node failure: " + e.err.Error() }
func (e *nodeFailureError) Unwrap() error     { return e.err }
func (e *nodeFailureError) NodeFailure() bool { return true }

// controlPlaneFault mirrors healthcheck.Fault's neutral marker.
type controlPlaneFault struct {
	kind string
	err  error
}

func (f *controlPlaneFault) Error() string {
	return "control-plane fault " + f.kind + ": " + f.err.Error()
}
func (f *controlPlaneFault) Unwrap() error     { return f.err }
func (f *controlPlaneFault) NodeFailure() bool { return false }

func newFaultHarness(t *testing.T, names ...string) (*harness, *faultProber, *selector.Selector) {
	t.Helper()
	h := newHarness(t, names...)
	prober := newFaultProber()
	for _, name := range names {
		prober.healthy[h.nodes[name].ID] = h.healthy(name, 10*time.Millisecond)
	}
	cfg := selector.DefaultConfig()
	cfg.SelectionTimeout = time.Second
	cfg.RejectTimeout = time.Second
	s, err := selector.New(cfg, selector.Deps{
		Core: h.core, Prober: prober, Verifier: newTestVerifier(), Clock: h.clock,
	})
	if err != nil {
		t.Fatalf("selector.New() error = %v", err)
	}
	return h, prober, s
}

func TestProbeBackendFaultAbortsRoundWithoutCooldown(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"not ready", core.NewError(core.ErrorKindNotReady, "Probe", nil, "core starting")},
		{"unavailable", core.NewError(core.ErrorKindUnavailable, "Probe", nil, "core transport down")},
		{"unsupported", core.NewError(core.ErrorKindUnsupported, "Probe", nil, "probe not supported")},
		{"rejected", core.NewError(core.ErrorKindRejected, "Probe", nil, "production path rejected")},
		{"timeout", core.NewError(core.ErrorKindTimeout, "Probe", context.DeadlineExceeded, "core timeout")},
		{"health fault", &controlPlaneFault{kind: "core", err: core.ErrNotReady}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, prober, s := newFaultHarness(t, "A", "B")
			prober.errs[h.nodes["A"].ID] = tt.err

			outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
			if err == nil {
				t.Fatalf("Connect() error = nil, want typed backend fault")
			}
			if outcome.State != selector.OutcomeBackendFault {
				t.Fatalf("outcome state = %q, want %q (outcome %+v)", outcome.State, selector.OutcomeBackendFault, outcome)
			}
			if !outcome.FailClosed {
				t.Fatalf("outcome not fail-closed: %+v", outcome)
			}
			if !errors.Is(err, tt.err) {
				t.Fatalf("Connect() error = %v, want it to preserve %v", err, tt.err)
			}
			for _, name := range []string{"A", "B"} {
				if until, ok := s.Cooldown(h.nodes[name].ID); ok {
					t.Fatalf("%s cooled down by a backend fault until %v", name, until)
				}
			}
			if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
				t.Fatalf("core selection = %v, want fail-closed", err)
			}
			if got := h.core.SelectCalls(); len(got) != 0 {
				t.Fatalf("core Select calls = %v, want none on backend fault", got)
			}
			assertAttemptStage(t, outcome, h.nodes["B"].ID, selector.AttemptAborted)
		})
	}
}

func TestProbeBackendFaultDoesNotCooldownAlreadyFailedNode(t *testing.T) {
	h, prober, s := newFaultHarness(t, "A", "B", "C")
	prober.healthy[h.nodes["A"].ID] = selector.CandidateProbe{
		Connectivity: selector.HealthUnhealthy,
		Failure:      "primary and fallback failed",
	}
	prober.errs[h.nodes["B"].ID] = core.NewError(core.ErrorKindNotReady, "Probe", nil, "core starting")
	// C is healthy; the round must still abort and must not select it.
	outcome, err := s.Connect(context.Background(), h.candidates("A", "B", "C"))
	if err == nil || !errors.Is(err, core.ErrNotReady) {
		t.Fatalf("Connect() error = %v, want ErrNotReady", err)
	}
	if outcome.State != selector.OutcomeBackendFault {
		t.Fatalf("outcome = %+v, want backend fault", outcome)
	}
	for _, name := range []string{"A", "B", "C"} {
		if _, ok := s.Cooldown(h.nodes[name].ID); ok {
			t.Fatalf("%s cooled down despite backend fault abort", name)
		}
	}
}

func TestProbeNodeFailureErrorCoolsDownAndContinues(t *testing.T) {
	h, prober, s := newFaultHarness(t, "A", "B")
	prober.errs[h.nodes["A"].ID] = &nodeFailureError{err: errors.New("dial failed")}

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != h.nodes["B"].ID {
		t.Fatalf("outcome = %+v, want B connected", outcome)
	}
	if _, ok := s.Cooldown(h.nodes["A"].ID); !ok {
		t.Fatalf("marked node failure did not cool down A")
	}
	if _, ok := s.Cooldown(h.nodes["B"].ID); ok {
		t.Fatalf("healthy B cooled down")
	}
}

func TestProbeCanceledErrorDoesNotCooldownOrPublish(t *testing.T) {
	h, prober, s := newFaultHarness(t, "A", "B")
	prober.errs[h.nodes["A"].ID] = fmt.Errorf("probe aborted: %w", context.Canceled)

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Connect() error = %v, want canceled", err)
	}
	if outcome.State == selector.OutcomeConnected {
		t.Fatalf("canceled round published: %+v", outcome)
	}
	if !outcome.Incomplete || !outcome.FailClosed {
		t.Fatalf("outcome = %+v, want incomplete fail-closed", outcome)
	}
	for _, name := range []string{"A", "B"} {
		if _, ok := s.Cooldown(h.nodes[name].ID); ok {
			t.Fatalf("%s cooled down by cancellation", name)
		}
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection = %v, want fail-closed", err)
	}
}

func TestRemoteDualFailureStillCoolsDown(t *testing.T) {
	h, prober, s := newFaultHarness(t, "A", "B")
	prober.healthy[h.nodes["A"].ID] = selector.CandidateProbe{
		Connectivity: selector.HealthUnhealthy,
		Failure:      "vpn_connect and fallback_connect failed through the node",
	}

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if outcome.State != selector.OutcomeConnected || outcome.NodeID != h.nodes["B"].ID {
		t.Fatalf("outcome = %+v, want B", outcome)
	}
	if _, ok := s.Cooldown(h.nodes["A"].ID); !ok {
		t.Fatalf("remote dual failure did not cool down A")
	}
}

func TestClassifyProbeError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want selector.ProbeFailureClass
	}{
		{"nil", nil, selector.ProbeFailureNone},
		{"context canceled", context.Canceled, selector.ProbeFailureCanceled},
		{"wrapped context canceled", fmt.Errorf("x: %w", context.Canceled), selector.ProbeFailureCanceled},
		{"context deadline", context.DeadlineExceeded, selector.ProbeFailureCanceled},
		{"typed canceled", core.NewError(core.ErrorKindCanceled, "Probe", nil, ""), selector.ProbeFailureCanceled},
		{"not ready", core.NewError(core.ErrorKindNotReady, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"unavailable", core.NewError(core.ErrorKindUnavailable, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"unsupported", core.NewError(core.ErrorKindUnsupported, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"rejected", core.NewError(core.ErrorKindRejected, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"no selection", core.NewError(core.ErrorKindNoSelection, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"not found", core.NewError(core.ErrorKindNotFound, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"invalid config", core.NewError(core.ErrorKindInvalidConfig, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"internal", core.NewError(core.ErrorKindInternal, "Probe", nil, ""), selector.ProbeFailureBackend},
		{"timeout", core.NewError(core.ErrorKindTimeout, "Probe", context.DeadlineExceeded, ""), selector.ProbeFailureBackend},
		{"fault marker false", &controlPlaneFault{kind: "core", err: errors.New("down")}, selector.ProbeFailureBackend},
		{"fault marker true", &nodeFailureError{err: errors.New("dial")}, selector.ProbeFailureNode},
		{"unknown error is backend", errors.New("unexpected"), selector.ProbeFailureBackend},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := selector.ClassifyProbeError(tt.err); got != tt.want {
				t.Fatalf("ClassifyProbeError(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

func assertAttemptStage(t *testing.T, outcome selector.Outcome, id node.ID, stage selector.AttemptStage) {
	t.Helper()
	for _, attempt := range outcome.Attempts {
		if attempt.NodeID == id {
			if attempt.Stage != stage {
				t.Fatalf("attempt for %q stage = %q, want %q (attempts %+v)", id, attempt.Stage, stage, outcome.Attempts)
			}
			return
		}
	}
	t.Fatalf("no attempt for %q in %+v", id, outcome.Attempts)
}

func TestProbeDeadlineFaultPreservesTimeoutCause(t *testing.T) {
	h, prober, s := newFaultHarness(t, "A", "B")
	prober.errs[h.nodes["A"].ID] = fmt.Errorf("probe deadline: %w", context.DeadlineExceeded)

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Connect() error = %v, want wrapped context.DeadlineExceeded", err)
	}
	if !core.IsTimeout(err) {
		t.Fatalf("Connect() error = %v, want typed timeout", err)
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("deadline error also matched context.Canceled: %v", err)
	}
	if outcome.State == selector.OutcomeConnected {
		t.Fatalf("deadline round published: %+v", outcome)
	}
	if !outcome.Incomplete || !outcome.DeadlineExceeded {
		t.Fatalf("outcome = %+v, want incomplete and deadline exceeded", outcome)
	}
	if !outcome.FailClosed {
		t.Fatalf("outcome not fail-closed: %+v", outcome)
	}
	for _, name := range []string{"A", "B"} {
		if _, ok := s.Cooldown(h.nodes[name].ID); ok {
			t.Fatalf("%s cooled down by a probe deadline", name)
		}
	}
	if _, err := h.core.Selected(context.Background()); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("core selection = %v, want fail-closed", err)
	}
}

func TestProbeCanceledFaultKeepsCanceledCause(t *testing.T) {
	h, prober, s := newFaultHarness(t, "A", "B")
	prober.errs[h.nodes["A"].ID] = fmt.Errorf("probe aborted: %w", context.Canceled)

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Connect() error = %v, want wrapped context.Canceled", err)
	}
	if errors.Is(err, context.DeadlineExceeded) || core.IsTimeout(err) {
		t.Fatalf("canceled error reported as timeout: %v", err)
	}
	if outcome.DeadlineExceeded {
		t.Fatalf("outcome marked deadline-exceeded for plain cancellation: %+v", outcome)
	}
	if !outcome.Incomplete || !outcome.FailClosed {
		t.Fatalf("outcome = %+v, want incomplete fail-closed", outcome)
	}
	for _, name := range []string{"A", "B"} {
		if _, ok := s.Cooldown(h.nodes[name].ID); ok {
			t.Fatalf("%s cooled down by cancellation", name)
		}
	}
}

func TestBackendAbortDoesNotMarkCompletedAttemptsIncomplete(t *testing.T) {
	h, prober, s := newFaultHarness(t, "A", "B", "C")
	prober.healthy[h.nodes["A"].ID] = selector.CandidateProbe{
		Connectivity: selector.HealthUnhealthy,
		Failure:      "vpn_connect and fallback_connect failed through the node",
	}
	prober.errs[h.nodes["B"].ID] = core.NewError(core.ErrorKindNotReady, "Probe", nil, "core starting")
	// C is healthy and simply never applied because the round aborted.

	outcome, err := s.Connect(context.Background(), h.candidates("A", "B", "C"))
	if err == nil || !errors.Is(err, core.ErrNotReady) {
		t.Fatalf("Connect() error = %v, want ErrNotReady", err)
	}
	if outcome.State != selector.OutcomeBackendFault {
		t.Fatalf("outcome = %+v, want backend fault", outcome)
	}
	if outcome.Incomplete {
		t.Fatalf("backend abort marked the round Incomplete (deadline semantics): %+v", outcome)
	}
	if outcome.DeadlineExceeded {
		t.Fatalf("backend abort marked DeadlineExceeded: %+v", outcome)
	}

	stages := make(map[node.ID]selector.Attempt)
	for _, attempt := range outcome.Attempts {
		if attempt.Incomplete {
			t.Fatalf("attempt %+v marked Incomplete on backend abort", attempt)
		}
		stages[attempt.NodeID] = attempt
	}
	if got := stages[h.nodes["A"].ID].Stage; got != selector.AttemptProbe {
		t.Fatalf("completed remote-unhealthy attempt stage = %q, want probe", got)
	}
	if got := stages[h.nodes["B"].ID].Stage; got != selector.AttemptProbe {
		t.Fatalf("backend-faulted attempt stage = %q, want probe", got)
	}
	if got := stages[h.nodes["C"].ID].Stage; got != selector.AttemptAborted {
		t.Fatalf("unprobed healthy attempt stage = %q, want aborted", got)
	}
}
