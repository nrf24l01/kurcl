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

func TestCheckerProbeCandidateHealthyUsesPrimaryTargetsOnly(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		switch {
		case req.Kind == core.ProbeVPNConnect:
			return probeSuccess(req, 20*time.Millisecond)
		case req.Kind == core.ProbePing && req.URL == cfg.Ping.URL:
			return probeSuccess(req, 25*time.Millisecond)
		default:
			return probeFailure(req, core.ProbeFailureNetwork)
		}
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	clock := newFakeClock()
	checker, err := NewChecker(fakeCore, cfg, clock)
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	candidate, err := checker.ProbeCandidate(context.Background(), n)
	if err != nil {
		t.Fatalf("ProbeCandidate() error = %v", err)
	}
	if candidate.Connectivity != selector.HealthHealthy {
		t.Fatalf("Connectivity = %q, want HEALTHY", candidate.Connectivity)
	}
	if !candidate.Ping.Valid || candidate.Ping.Latency != 25*time.Millisecond {
		t.Fatalf("Ping = %+v, want valid 25ms", candidate.Ping)
	}
	if candidate.Ping.Target != cfg.Ping.URL {
		t.Fatalf("Ping.Target = %q, want %q", candidate.Ping.Target, cfg.Ping.URL)
	}
	if candidate.Ping.MeasuredAt.IsZero() {
		t.Fatal("Ping.MeasuredAt is zero")
	}

	calls := script.callsCopy()
	if len(calls) != 2 {
		t.Fatalf("probe calls = %d, want vpn_connect + ping only: %+v", len(calls), calls)
	}
	for _, call := range calls {
		if call.VerifyProductionPath {
			t.Fatalf("standby probe used production path: %+v", call)
		}
		if call.ExpectedStatus != 204 {
			t.Fatalf("ExpectedStatus = %d, want 204", call.ExpectedStatus)
		}
	}
	if calls[0].Kind != core.ProbeVPNConnect {
		t.Fatalf("first probe kind = %q, want vpn_connect", calls[0].Kind)
	}
	if calls[1].Kind != core.ProbePing || calls[1].Samples != 3 || calls[1].Aggregate != core.AggregateMedian {
		t.Fatalf("ping request = %+v, want 3-sample median", calls[1])
	}
}

func TestCheckerFallbackSuccessOnSameNodeIsDegraded(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		switch req.Kind {
		case core.ProbeVPNConnect:
			return probeFailure(req, core.ProbeFailureTimeout)
		case core.ProbeFallbackConnect:
			return probeSuccess(req, 30*time.Millisecond)
		default:
			return probeSuccess(req, 12*time.Millisecond)
		}
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	candidate, err := checker.ProbeCandidate(context.Background(), n)
	if err != nil {
		t.Fatalf("ProbeCandidate() error = %v", err)
	}
	if candidate.Connectivity != selector.HealthDegraded {
		t.Fatalf("Connectivity = %q, want DEGRADED", candidate.Connectivity)
	}

	calls := script.callsCopy()
	if len(calls) < 2 {
		t.Fatalf("probe calls = %d, want primary and fallback", len(calls))
	}
	if calls[0].Kind != core.ProbeVPNConnect || calls[1].Kind != core.ProbeFallbackConnect {
		t.Fatalf("probe order = %q, %q; want vpn_connect, fallback_connect", calls[0].Kind, calls[1].Kind)
	}
	for _, call := range calls[:2] {
		if call.NodeID != n.ID {
			t.Fatalf("fallback ran on node %q, want same node %q", call.NodeID, n.ID)
		}
	}
}

func TestCheckerDualFailureIsUnhealthyAndPingFailureIsNotZeroLatency(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	candidate, err := checker.ProbeCandidate(context.Background(), n)
	if err != nil {
		t.Fatalf("ProbeCandidate() error = %v", err)
	}
	if candidate.Connectivity != selector.HealthUnhealthy {
		t.Fatalf("Connectivity = %q, want UNHEALTHY", candidate.Connectivity)
	}
	if candidate.Failure == "" {
		t.Fatal("Failure reason is empty")
	}
	if candidate.Ping.Valid {
		t.Fatalf("Ping = %+v, want invalid", candidate.Ping)
	}
	if candidate.Ping.Latency != 0 {
		t.Fatalf("Ping.Latency = %v, want zero only while invalid", candidate.Ping.Latency)
	}

	snapshot, ok := checker.Snapshot(n.ID)
	if !ok || snapshot.ConsecutiveFailures != 1 {
		t.Fatalf("snapshot after ProbeCandidate = %+v, %v; want one dual failure", snapshot, ok)
	}
	outcome, err := checker.CheckConnectivity(context.Background(), n, 0)
	if err != nil {
		t.Fatalf("CheckConnectivity() error = %v", err)
	}
	if !outcome.Completed || outcome.Status != selector.HealthUnhealthy {
		t.Fatalf("outcome = %+v, want completed UNHEALTHY", outcome)
	}
	if outcome.ConsecutiveFailures != 2 || !outcome.ThresholdReached {
		t.Fatalf("second outcome = %+v, want threshold reached", outcome)
	}

	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 15*time.Millisecond)
	})
	outcome, err = checker.CheckConnectivity(context.Background(), n, 0)
	if err != nil {
		t.Fatalf("CheckConnectivity() recovery error = %v", err)
	}
	if outcome.Status != selector.HealthHealthy || outcome.ConsecutiveFailures != 0 {
		t.Fatalf("recovery outcome = %+v, want HEALTHY with reset failures", outcome)
	}
}

func TestCheckerProductionConnectivityUsesProductionPathForBothTargets(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		if !req.VerifyProductionPath {
			return probeFailure(req, core.ProbeFailureRejected)
		}
		if req.Kind == core.ProbeVPNConnect {
			return probeFailure(req, core.ProbeFailureTimeout)
		}
		return probeSuccess(req, 30*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	outcome, err := checker.CheckConnectivityProduction(context.Background(), n, 0)
	if err != nil {
		t.Fatalf("CheckConnectivityProduction() error = %v", err)
	}
	if outcome.Status != selector.HealthDegraded || !outcome.FallbackRan {
		t.Fatalf("outcome = %+v, want DEGRADED after production fallback", outcome)
	}
	calls := script.callsCopy()
	if len(calls) != 2 {
		t.Fatalf("production probe calls = %d, want 2", len(calls))
	}
	for _, call := range calls {
		if !call.VerifyProductionPath {
			t.Fatalf("production check used node-bound probe: %+v", call)
		}
	}
}

func TestCheckerFallbackSuccessResetsConsecutiveFailures(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	outcome, err := checker.CheckConnectivity(context.Background(), n, 0)
	if err != nil {
		t.Fatalf("dual failure CheckConnectivity() error = %v", err)
	}
	if outcome.ConsecutiveFailures != 1 {
		t.Fatalf("ConsecutiveFailures = %d, want 1", outcome.ConsecutiveFailures)
	}

	script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.Kind == core.ProbeVPNConnect {
			return probeFailure(req, core.ProbeFailureTimeout)
		}
		return probeSuccess(req, 20*time.Millisecond)
	})
	outcome, err = checker.CheckConnectivity(context.Background(), n, 0)
	if err != nil {
		t.Fatalf("fallback success CheckConnectivity() error = %v", err)
	}
	if outcome.Status != selector.HealthDegraded || outcome.ConsecutiveFailures != 0 {
		t.Fatalf("fallback outcome = %+v, want DEGRADED with failures reset", outcome)
	}
}

func TestCheckerPingUsesThreeSamplesAndFallbackEndpoint(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		switch req.Kind {
		case core.ProbeVPNConnect:
			return probeSuccess(req, 20*time.Millisecond)
		case core.ProbePing:
			if req.URL == cfg.Ping.URL {
				return probeFailure(req, core.ProbeFailureTimeout)
			}
			if req.URL == cfg.FallbackConnect.URL {
				return probeSuccess(req, 33*time.Millisecond)
			}
			return probeFailure(req, core.ProbeFailureNetwork)
		default:
			return probeFailure(req, core.ProbeFailureNetwork)
		}
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	clock := newFakeClock()
	checker, err := NewChecker(fakeCore, cfg, clock)
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	candidate, err := checker.ProbeCandidate(context.Background(), n)
	if err != nil {
		t.Fatalf("ProbeCandidate() error = %v", err)
	}
	if !candidate.Ping.Valid || candidate.Ping.Target != cfg.FallbackConnect.URL {
		t.Fatalf("Ping = %+v, want valid fallback target", candidate.Ping)
	}
	if candidate.Ping.Latency != 33*time.Millisecond {
		t.Fatalf("Ping.Latency = %v, want 33ms", candidate.Ping.Latency)
	}

	var pingCalls []core.ProbeRequest
	for _, call := range script.callsCopy() {
		if call.Kind == core.ProbePing {
			pingCalls = append(pingCalls, call)
		}
	}
	if len(pingCalls) != 2 {
		t.Fatalf("ping calls = %d, want primary then fallback", len(pingCalls))
	}
	for _, call := range pingCalls {
		if call.Samples != 3 || call.Aggregate != core.AggregateMedian {
			t.Fatalf("ping request = %+v, want 3-sample median", call)
		}
	}
}

func TestCheckerSeparatesInProgressFromLastKnownHealth(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	clock := newFakeClock()
	checker, err := NewChecker(fakeCore, cfg, clock)
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}

	if _, err := checker.CheckConnectivity(context.Background(), n, 0); err != nil {
		t.Fatalf("initial CheckConnectivity() error = %v", err)
	}
	before, ok := checker.Snapshot(n.ID)
	if !ok || before.Status != selector.HealthHealthy {
		t.Fatalf("initial snapshot = %+v, %v", before, ok)
	}

	started := make(chan core.ProbeRequest, 4)
	release := make(chan struct{})
	script.mu.Lock()
	script.started = started
	script.release = release
	script.fn = func(req core.ProbeRequest) core.ProbeResult {
		return probeFailure(req, core.ProbeFailureNetwork)
	}
	script.mu.Unlock()

	type checkResult struct {
		outcome ConnectivityOutcome
		err     error
	}
	done := make(chan checkResult, 1)
	go func() {
		outcome, err := checker.CheckConnectivity(context.Background(), n, 0)
		done <- checkResult{outcome: outcome, err: err}
	}()
	waitFor(t, started)

	during, ok := checker.Snapshot(n.ID)
	if !ok || !during.InProgress {
		t.Fatalf("in-progress snapshot = %+v, %v", during, ok)
	}
	if during.Status != selector.HealthHealthy {
		t.Fatalf("in-progress status = %q, want last known HEALTHY", during.Status)
	}
	if !during.ConnectivityAt.Equal(before.ConnectivityAt) {
		t.Fatalf("in-progress changed last-known timestamp: %v -> %v", before.ConnectivityAt, during.ConnectivityAt)
	}

	close(release)
	result := waitFor(t, done)
	if result.err != nil {
		t.Fatalf("CheckConnectivity() error = %v", result.err)
	}
	if !result.outcome.Completed || result.outcome.Status != selector.HealthUnhealthy {
		t.Fatalf("completed outcome = %+v, want UNHEALTHY", result.outcome)
	}
	after, _ := checker.Snapshot(n.ID)
	if after.InProgress {
		t.Fatalf("snapshot still in progress: %+v", after)
	}
	if after.Status != selector.HealthUnhealthy {
		t.Fatalf("status after completion = %q, want UNHEALTHY", after.Status)
	}
}

func TestCheckerMarkStaleInvalidatesConnectivityAndPingFreshness(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	if _, err := checker.CheckConnectivity(context.Background(), n, 0); err != nil {
		t.Fatalf("CheckConnectivity() error = %v", err)
	}
	if _, err := checker.CheckPing(context.Background(), n, 0); err != nil {
		t.Fatalf("CheckPing() error = %v", err)
	}
	before, _ := checker.Snapshot(n.ID)
	if !before.Fresh || before.Ping.Stale {
		t.Fatalf("snapshot before MarkStale = %+v, want fresh", before)
	}

	checker.MarkStale()
	after, _ := checker.Snapshot(n.ID)
	if after.Fresh {
		t.Fatalf("snapshot after MarkStale still fresh: %+v", after)
	}
	if !after.Ping.Stale {
		t.Fatalf("ping after MarkStale not marked stale: %+v", after.Ping)
	}
}

func TestCheckerCancellationDoesNotOverwriteLastKnownHealth(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	if _, err := checker.CheckConnectivity(context.Background(), n, 0); err != nil {
		t.Fatalf("initial CheckConnectivity() error = %v", err)
	}
	before, _ := checker.Snapshot(n.ID)

	started := make(chan core.ProbeRequest, 4)
	release := make(chan struct{})
	defer close(release)
	script.mu.Lock()
	script.started = started
	script.release = release
	script.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := checker.CheckConnectivity(ctx, n, 0)
		done <- err
	}()
	waitFor(t, started)
	cancel()
	if err := waitFor(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("CheckConnectivity() error = %v, want context.Canceled", err)
	}
	after, _ := checker.Snapshot(n.ID)
	if after.InProgress {
		t.Fatalf("canceled check left in-progress: %+v", after)
	}
	if after.Status != before.Status || !after.ConnectivityAt.Equal(before.ConnectivityAt) {
		t.Fatalf("canceled check overwrote last known: before=%+v after=%+v", before, after)
	}
}

func TestCheckerGenerationGuardDropsObsoleteCompletion(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	checker.SetGeneration(1)
	if _, err := checker.CheckConnectivity(context.Background(), n, 1); err != nil {
		t.Fatalf("initial CheckConnectivity() error = %v", err)
	}
	before, _ := checker.Snapshot(n.ID)

	started := make(chan core.ProbeRequest, 4)
	release := make(chan struct{})
	script.mu.Lock()
	script.started = started
	script.release = release
	script.mu.Unlock()

	done := make(chan ConnectivityOutcome, 1)
	go func() {
		outcome, _ := checker.CheckConnectivity(context.Background(), n, 1)
		done <- outcome
	}()
	waitFor(t, started)
	checker.SetGeneration(2)
	close(release)
	outcome := waitFor(t, done)
	if outcome.Completed {
		t.Fatalf("obsolete outcome marked completed: %+v", outcome)
	}
	if !outcome.Stale {
		t.Fatalf("obsolete outcome not marked stale: %+v", outcome)
	}
	after, _ := checker.Snapshot(n.ID)
	if after.Status != before.Status || !after.ConnectivityAt.Equal(before.ConnectivityAt) {
		t.Fatalf("obsolete completion overwrote snapshot: before=%+v after=%+v", before, after)
	}
}

func TestCheckerVerifyUsesProductionPathProbe(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		if !req.VerifyProductionPath {
			return probeFailure(req, core.ProbeFailureRejected)
		}
		return probeSuccess(req, 10*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	checker, err := NewChecker(fakeCore, cfg, newFakeClock())
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	if err := checker.Verify(context.Background(), core.Selection{NodeID: n.ID}); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	calls := script.callsCopy()
	if len(calls) != 1 {
		t.Fatalf("verify probe calls = %d, want 1", len(calls))
	}
	if !calls[0].VerifyProductionPath || calls[0].Kind != core.ProbeVPNConnect || calls[0].Samples != 1 {
		t.Fatalf("verify request = %+v, want production vpn_connect single sample", calls[0])
	}

	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeFailure(req, core.ProbeFailureRejected)
	})
	if err := checker.Verify(context.Background(), core.Selection{NodeID: n.ID}); err == nil {
		t.Fatal("Verify() = nil, want error for rejected production path")
	}
}

func TestCheckerInjectedPathVerifierIsUsed(t *testing.T) {
	cfg := DefaultConfig()
	n := newTestNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	fakeCore := newFakeCore(t, []node.Node{n}, script)
	var verified core.Selection
	verifier := selector.VerifyFunc(func(ctx context.Context, selection core.Selection) error {
		verified = selection
		return nil
	})
	checker, err := NewChecker(fakeCore, cfg, newFakeClock(), WithPathVerifier(verifier))
	if err != nil {
		t.Fatalf("NewChecker() error = %v", err)
	}
	if err := checker.Verify(context.Background(), core.Selection{NodeID: n.ID}); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if verified.NodeID != n.ID {
		t.Fatalf("injected verifier got %+v, want node %q", verified, n.ID)
	}
	if script.callCount() != 0 {
		t.Fatalf("core probe called %d times, want injected verifier only", script.callCount())
	}
}
