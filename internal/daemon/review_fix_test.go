package daemon

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

func newDisconnectedService(t *testing.T, nodes []node.Node, coreImpl core.Core) (*Service, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	for _, n := range nodes {
		store.addNode(n)
	}
	svc, err := New(DefaultConfig(), Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: &fakeSubs{store: store},
		Clock:         newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:   false,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return svc, store
}

// P1-1: a disconnected/manual-off snapshot still reports static eligibility.
func TestSnapshotDisconnectedComputesEligibility(t *testing.T) {
	nodes := []node.Node{testNode(t, "A"), testNode(t, "B"), testNode(t, "C"), testNode(t, "D")}
	svc, _ := newDisconnectedService(t, nodes, fake.New(fake.Config{ID: "fake", Version: "fake-1"}))

	snapshot, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if snapshot.Pool.Imported != 4 || snapshot.Pool.Eligible != 4 {
		t.Fatalf("pool = %+v, want imported=4 eligible=4", snapshot.Pool)
	}
	for _, view := range snapshot.Nodes {
		if view.Eligibility != EligibilityEligible {
			t.Fatalf("node %s eligibility = %q, want ELIGIBLE", view.Node.Name, view.Eligibility)
		}
	}
}

// P1-1: stale runtime exclusions from a previous pool generation must not leak
// into a fresh snapshot projection.
func TestSnapshotIgnoresStaleExclusionMaps(t *testing.T) {
	nodes := []node.Node{testNode(t, "A")}
	svc, _ := newDisconnectedService(t, nodes, fake.New(fake.Config{ID: "fake", Version: "fake-1"}))
	svc.mu.Lock()
	svc.excluded[nodes[0].ID] = "excluded: core node capacity reached (0 nodes)"
	svc.excludedState[nodes[0].ID] = core.SupportSupported
	svc.eligible = nil
	svc.mu.Unlock()

	snapshot, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if len(snapshot.Nodes) != 1 {
		t.Fatalf("nodes = %d", len(snapshot.Nodes))
	}
	if snapshot.Nodes[0].Eligibility != EligibilityEligible {
		t.Fatalf("eligibility = %q, want ELIGIBLE", snapshot.Nodes[0].Eligibility)
	}
	if snapshot.Nodes[0].EligibilityReason.Code == core.ReasonNodeCapacityExceeded {
		t.Fatal("stale capacity exclusion leaked into snapshot")
	}
}

// P1-1: a closed version gate is UNKNOWN + VERSION_MISMATCH, not NODE_INCOMPATIBLE.
func TestSnapshotVersionGateReasonIsVersionMismatch(t *testing.T) {
	n := testNode(t, "A")
	caps := core.Capabilities{
		Protocols: map[node.Protocol]core.ProtocolCapability{node.ProtocolVLESS: {Supported: true}},
		Reload:    core.ReloadCapability{Supported: true},
		Streams:   core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
		Probe:     core.ProbeCapabilities{Supported: true},
		Select:    true,
		Reject:    core.RejectCapability{Supported: true},
		MaxNodes:  10,
	}
	base := fake.New(fake.Config{
		ID: "mihomo", Version: "1.19.3", Capabilities: caps,
		Supports: map[node.ID]core.SupportResult{
			n.ID: {Supported: false, Reason: "requires Mihomo v1.19.34 (pinned/verified); detected v1.19.3"},
		},
	})
	coreImpl := &diagnosticsTestCore{
		Core: base,
		diag: core.Diagnostics{
			CoreID: "mihomo", InstalledVersion: "1.19.3", RequiredVersion: "1.19.34",
			ProcessState: core.StateStopped,
			VersionCheck: core.CapabilityStatus{
				Name: "version_check", Support: core.SupportSupported, Availability: core.AvailabilityBlocked,
				Reason: core.Reason{Code: core.ReasonVersionMismatch, Message: "requires v1.19.34; detected v1.19.3"},
			},
		},
	}
	svc, _ := newDisconnectedService(t, []node.Node{n}, coreImpl)
	snapshot, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	view := snapshot.Nodes[0]
	if view.Eligibility != EligibilityUnknown {
		t.Fatalf("eligibility = %q, want UNKNOWN", view.Eligibility)
	}
	if view.EligibilityReason.Code != core.ReasonVersionMismatch {
		t.Fatalf("eligibility reason = %+v, want VERSION_MISMATCH", view.EligibilityReason)
	}
	if view.Compatibility.Support != core.SupportUnknown {
		t.Fatalf("compatibility support = %q, want UNKNOWN", view.Compatibility.Support)
	}
	if view.Compatibility.Reason.Code != core.ReasonVersionMismatch {
		t.Fatalf("compatibility reason = %+v, want VERSION_MISMATCH", view.Compatibility.Reason)
	}
	if view.Compatibility.Reason.Code == core.ReasonNodeIncompatible {
		t.Fatal("compatibility reason still claims NODE_INCOMPATIBLE")
	}
}

// P1-3: an explicit fallback test after primary success is NOT_NEEDED, not FAIL.
func TestManualFallbackTestAfterPrimarySuccessIsNotNeeded(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	var events []TestEvent
	err := h.svc.TestNodes(context.Background(), TestRequest{
		NodeIDs: []node.ID{n.ID},
		Checks:  []core.ProbeKind{core.ProbeFallbackConnect},
	}, func(event TestEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("TestNodes() error = %v", err)
	}
	var fallback *TestResult
	for _, event := range events {
		if event.Result != nil && event.Result.Kind == core.ProbeFallbackConnect {
			result := *event.Result
			fallback = &result
		}
	}
	if fallback == nil {
		t.Fatalf("no fallback result in %+v", events)
	}
	if fallback.Outcome != core.CheckNotNeeded {
		t.Fatalf("fallback outcome = %q, want NOT_NEEDED", fallback.Outcome)
	}
	if fallback.Outcome == core.CheckFail {
		t.Fatal("fallback not executed was reported as FAIL")
	}
	if fallback.Failure != "" {
		t.Fatalf("fallback synthesized failure = %q", fallback.Failure)
	}
	if fallback.FailureCode.Code != core.ReasonPrimarySucceeded {
		t.Fatalf("fallback failure code = %+v", fallback.FailureCode)
	}
}

// P1-4 + P1-3: scheduled primary success is persisted and reconstructed as
// NOT_NEEDED in a snapshot (not FAIL).
func TestPersistedPrimarySuccessFallbackIsNotNeededInSnapshot(t *testing.T) {
	n := testNode(t, "A")
	store := newFakeStore()
	store.addNode(n)
	coreImpl := fake.New(fake.Config{ID: "fake", Version: "fake-1"})
	svc, err := New(DefaultConfig(), Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: &fakeSubs{store: store},
		Clock:         newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:   false,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	primary := probeSuccess(core.ProbeRequest{
		NodeID: n.ID, Kind: core.ProbeVPNConnect, URL: svc.cfg.Health.VPNConnect.URL,
		ExpectedStatus: svc.cfg.Health.VPNConnect.ExpectedStatus,
	}, 20*time.Millisecond)
	svc.persistHealth(context.Background(), healthcheck.CycleResult{
		NodeID:      n.ID,
		Status:      selector.HealthHealthy,
		PrimaryOK:   true,
		FallbackRan: false,
		Primary:     primary,
		At:          time.Unix(1_700_000_001, 0),
		Completed:   true,
		Ping: healthcheck.PingOutcome{
			Valid: true, Latency: 22 * time.Millisecond, At: time.Unix(1_700_000_001, 0),
			Target: svc.cfg.Health.Ping.URL, SamplesTotal: 3,
		},
	})

	snapshot, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	view := snapshot.Nodes[0]
	var fallback *HealthResult
	for i := range view.Health.Checks {
		if view.Health.Checks[i].Check == core.ProbeFallbackConnect {
			fallback = &view.Health.Checks[i]
		}
	}
	if fallback == nil {
		t.Fatalf("no fallback check in %+v", view.Health.Checks)
	}
	if fallback.Outcome != core.CheckNotNeeded {
		t.Fatalf("persisted fallback outcome = %q, want NOT_NEEDED", fallback.Outcome)
	}
	if fallback.FailureCode.Code != core.ReasonPrimarySucceeded {
		t.Fatalf("persisted fallback code = %+v", fallback.FailureCode)
	}
	if fallback.State == selector.HealthUnhealthy {
		t.Fatal("persisted fallback not-needed reconstructed as unhealthy")
	}
}

// P2-6: disconnect invalidates a previously verified SOCKS5 path.
func TestDisconnectInvalidatesSocksVerification(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	before, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if before.Status.SOCKS5.State != core.ListenerStateVerified {
		t.Fatalf("connected socks state = %q, want VERIFIED", before.Status.SOCKS5.State)
	}
	if before.Status.SOCKS5.LastResult != core.CheckPass {
		t.Fatalf("connected socks result = %q, want PASS", before.Status.SOCKS5.LastResult)
	}

	if _, err := h.svc.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}
	after, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot(after disconnect) error = %v", err)
	}
	if after.Status.SOCKS5.State == core.ListenerStateVerified {
		t.Fatal("SOCKS5 still VERIFIED after disconnect")
	}
	if after.Status.SOCKS5.LastResult == core.CheckPass {
		t.Fatal("SOCKS5 still PASS after disconnect")
	}
	if !after.Status.SOCKS5.VerifiedAt.IsZero() {
		t.Fatalf("SOCKS5 verified_at not cleared: %v", after.Status.SOCKS5.VerifiedAt)
	}
}

// P2-2: one daemon-owned traffic pump keeps session counters coherent across
// subscribers and subscriber cancellation.
func TestTrafficSessionCountersAreSharedAcrossSubscribers(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, nil)
	h.start(t)

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	stream1, err := h.svc.WatchTraffic(ctx1, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(1) error = %v", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	stream2, err := h.svc.WatchTraffic(ctx2, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(2) error = %v", err)
	}

	start := time.Unix(1_700_000_000, 0)
	h.core.EmitTraffic(core.TrafficSample{At: start, UpBytes: 100, DownBytes: 200})
	first1 := receiveSample(t, stream1)
	first2 := receiveSample(t, stream2)
	if first1.SessionUpBytes != 100 || first2.SessionUpBytes != 100 {
		t.Fatalf("first session counters = %d/%d, want both 100", first1.SessionUpBytes, first2.SessionUpBytes)
	}

	cancel1()
	h.core.EmitTraffic(core.TrafficSample{At: start.Add(time.Second), UpBytes: 50, DownBytes: 60})
	second2 := receiveSample(t, stream2)
	if second2.SessionUpBytes != 150 || second2.SessionDownBytes != 260 {
		t.Fatalf("second session counters = %d/%d, want 150/260", second2.SessionUpBytes, second2.SessionDownBytes)
	}
	if second2.Interval != time.Second {
		t.Fatalf("second interval = %s, want 1s", second2.Interval)
	}

	// A new subscriber after the first client cancelled must continue the same
	// daemon session, not restart at zero.
	cancel2()
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	stream3, err := h.svc.WatchTraffic(ctx3, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(3) error = %v", err)
	}
	h.core.EmitTraffic(core.TrafficSample{At: start.Add(2 * time.Second), UpBytes: 25, DownBytes: 30})
	third := receiveSample(t, stream3)
	if third.SessionUpBytes != 175 || third.SessionDownBytes != 290 {
		t.Fatalf("third session counters = %d/%d, want 175/290", third.SessionUpBytes, third.SessionDownBytes)
	}
}

func receiveSample(t *testing.T, stream <-chan core.TrafficSample) core.TrafficSample {
	t.Helper()
	select {
	case sample, ok := <-stream:
		if !ok {
			t.Fatal("traffic stream closed")
		}
		return sample
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for traffic sample")
	}
	return core.TrafficSample{}
}

// P2-3: operations never overwrite, never evict running entries, and retain
// message-only terminal errors.
func TestOperationsAreBoundedAndNeverEvictRunning(t *testing.T) {
	svc := &Service{clock: newFakeClock(time.Unix(1_700_000_000, 0)), operations: make(map[string]Operation)}

	first := svc.beginOperation(OperationTest, []string{"n1"}, "client-id")
	second := svc.beginOperation(OperationTest, []string{"n1"}, "client-id")
	if first.ID == second.ID {
		t.Fatal("colliding client operation id overwrote the first operation")
	}

	var ids []string
	ids = append(ids, first.ID, second.ID)
	for i := 0; i < maxTrackedOperations+10; i++ {
		op := svc.beginOperation(OperationRefresh, []string{"s1"}, "")
		ids = append(ids, op.ID)
	}
	if got := len(svc.listOperations()); got != len(ids) {
		t.Fatalf("running operations = %d, want all %d kept", got, len(ids))
	}

	// Complete all but the last four; running entries must survive eviction.
	for i := 0; i < len(ids)-4; i++ {
		reason := core.Reason{Code: core.ReasonNone}
		if i == 0 {
			reason = core.Reason{Message: "boom"}
		}
		completed := svc.completeOperation(ids[i], OperationFailed, Progress{Completed: 1, Total: 2}, reason)
		if i == 0 && completed.Error.Message != "boom" {
			t.Fatalf("message-only error lost: %+v", completed.Error)
		}
	}
	ops := svc.listOperations()
	if len(ops) > maxTrackedOperations {
		t.Fatalf("completed operations not bounded: %d", len(ops))
	}
	running := make(map[string]bool)
	for _, id := range ids[len(ids)-4:] {
		running[id] = true
	}
	for _, op := range ops {
		delete(running, op.ID)
	}
	if len(running) != 0 {
		t.Fatalf("running operations were evicted: %v", running)
	}
}

// P2-4: a canceled test stream always emits a terminal CANCELED operation.
func TestTestNodesCancellationEmitsTerminalCanceled(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 5*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var events []TestEvent
	err := h.svc.TestNodes(ctx, TestRequest{
		NodeIDs: []node.ID{n.ID},
		Checks:  []core.ProbeKind{core.ProbeVPNConnect},
	}, func(event TestEvent) error {
		events = append(events, event)
		return nil
	})
	if err == nil {
		t.Fatal("canceled TestNodes() returned nil")
	}
	last := events[len(events)-1]
	if !last.Done || last.Operation == nil || last.Operation.State != OperationCanceled {
		t.Fatalf("terminal event = %+v, want Done+CANCELED", last)
	}
}

func BenchmarkSnapshot5000Nodes(b *testing.B) {
	nodes := make([]node.Node, 0, 5000)
	for i := 0; i < 5000; i++ {
		n, err := node.New(fmt.Sprintf("node-%04d", i), node.Connection{
			Protocol:  node.ProtocolVLESS,
			Server:    fmt.Sprintf("n%d.example.net", i),
			Port:      443,
			Transport: node.TransportOptions{Type: node.TransportTCP},
			Security:  node.SecurityOptions{Mode: node.SecurityNone},
		})
		if err != nil {
			b.Fatalf("node.New() error = %v", err)
		}
		nodes = append(nodes, n)
	}
	svc, _ := newDisconnectedServiceB(b, nodes, fake.New(fake.Config{ID: "fake", Version: "fake-1"}))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Snapshot(context.Background()); err != nil {
			b.Fatalf("Snapshot() error = %v", err)
		}
	}
}

func newDisconnectedServiceB(b *testing.B, nodes []node.Node, coreImpl core.Core) (*Service, *fakeStore) {
	b.Helper()
	store := newFakeStore()
	for _, n := range nodes {
		store.addNode(n)
	}
	svc, err := New(DefaultConfig(), Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: &fakeSubs{store: store},
		Clock:         newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:   false,
	})
	if err != nil {
		b.Fatalf("New() error = %v", err)
	}
	return svc, store
}

// P2-8: removing a node prunes its in-memory health/check/load history.
func TestMembershipChangePrunesNodeState(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 5*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	h.svc.mu.Lock()
	h.svc.lastChecks[b.ID] = []HealthResult{{NodeID: b.ID, Check: core.ProbePing}}
	h.svc.lastHealth[b.ID] = healthcheck.NodeHealth{NodeID: b.ID, Status: selector.HealthHealthy}
	h.svc.loaded[b.ID] = true
	h.svc.mu.Unlock()

	if _, err := h.store.DeleteNode(context.Background(), b.ID); err != nil {
		t.Fatalf("DeleteNode() error = %v", err)
	}
	h.svc.NotifyPoolChanged()
	deadline := time.Now().Add(2 * time.Second)
	for {
		h.svc.mu.Lock()
		_, checks := h.svc.lastChecks[b.ID]
		_, health := h.svc.lastHealth[b.ID]
		_, loaded := h.svc.loaded[b.ID]
		h.svc.mu.Unlock()
		if !checks && !health && !loaded {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("node state not pruned: checks=%t health=%t loaded=%t", checks, health, loaded)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// P2-8 residual: pruning also happens on membership change while disconnected,
// so removed nodes cannot accumulate in-memory history in that state.
func TestMembershipChangePrunesNodeStateWhileDisconnected(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	svc, store := newDisconnectedService(t, []node.Node{a, b}, fake.New(fake.Config{ID: "fake", Version: "fake-1"}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = svc.Stop(stopCtx)
	}()

	svc.mu.Lock()
	svc.lastChecks[b.ID] = []HealthResult{{NodeID: b.ID, Check: core.ProbePing}}
	svc.lastHealth[b.ID] = healthcheck.NodeHealth{NodeID: b.ID, Status: selector.HealthHealthy}
	svc.loaded[b.ID] = true
	svc.mu.Unlock()

	if _, err := store.DeleteNode(ctx, b.ID); err != nil {
		t.Fatalf("DeleteNode() error = %v", err)
	}
	svc.NotifyPoolChanged()

	deadline := time.Now().Add(2 * time.Second)
	for {
		svc.mu.Lock()
		_, checks := svc.lastChecks[b.ID]
		_, health := svc.lastHealth[b.ID]
		_, loaded := svc.loaded[b.ID]
		svc.mu.Unlock()
		if !checks && !health && !loaded {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("disconnected node state not pruned: checks=%t health=%t loaded=%t", checks, health, loaded)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
