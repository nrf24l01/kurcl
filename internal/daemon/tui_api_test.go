package daemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/core/fake"
	"github.com/nrf24l01/kurcl/internal/healthcheck"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
)

type diagnosticsTestCore struct {
	*fake.Core
	diag core.Diagnostics
	caps *core.Capabilities
}

func (c *diagnosticsTestCore) Diagnostics(context.Context) (core.Diagnostics, error) {
	return c.diag, nil
}

func (c *diagnosticsTestCore) Capabilities(ctx context.Context) (core.Capabilities, error) {
	if c.caps != nil {
		return *c.caps, nil
	}
	return c.Core.Capabilities(ctx)
}

func TestCoreDiagnosticsSeparatesSupportFromStoppedAvailability(t *testing.T) {
	base := fake.New(fake.Config{ID: "mihomo", Version: "1.19.34"})
	coreImpl := &diagnosticsTestCore{
		Core: base,
		diag: core.Diagnostics{
			CoreID:           "mihomo",
			BinaryPath:       "/usr/bin/mihomo",
			InstalledVersion: "1.19.34",
			RequiredVersion:  "1.19.34",
			ProcessState:     core.StateStopped,
			VersionCheck: core.CapabilityStatus{
				Name: "version_check", Support: core.SupportSupported, Availability: core.AvailabilityReady,
				Reason: core.Reason{Code: core.ReasonNone},
			},
			Capabilities: []core.CapabilityStatus{{
				Name: "select", Support: core.SupportSupported, Availability: core.AvailabilityStopped,
				Reason: core.Reason{Code: core.ReasonCoreStopped},
			}},
		},
	}
	svc := &Service{core: coreImpl}
	svc.setConfig(Config{CoreBinaryPath: "/usr/bin/mihomo"})
	diag, err := svc.CoreDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("CoreDiagnostics() error = %v", err)
	}
	if diag.BinaryPath != "/usr/bin/mihomo" || diag.InstalledVersion != "1.19.34" || diag.RequiredVersion != "1.19.34" {
		t.Fatalf("diagnostics identity = %+v", diag)
	}
	if len(diag.Capabilities) != 1 {
		t.Fatalf("capabilities = %+v", diag.Capabilities)
	}
	status := diag.Capabilities[0]
	if status.Support != core.SupportSupported {
		t.Fatalf("support = %q, want SUPPORTED", status.Support)
	}
	if status.Availability != core.AvailabilityStopped {
		t.Fatalf("availability = %q, want STOPPED", status.Availability)
	}
	if status.Reason.Code != core.ReasonCoreStopped {
		t.Fatalf("reason = %+v, want CORE_STOPPED", status.Reason)
	}
}

func TestCoreDiagnosticsWithoutProviderIsTypedUnknown(t *testing.T) {
	base := fake.New(fake.Config{ID: "fake", Version: "fake-1"})
	svc := &Service{core: base}
	svc.setConfig(Config{CoreBinaryPath: "/usr/bin/mihomo"})
	diag, err := svc.CoreDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("CoreDiagnostics() error = %v", err)
	}
	if diag.VersionCheck.Support != core.SupportUnknown {
		t.Fatalf("version check support = %q, want UNKNOWN", diag.VersionCheck.Support)
	}
	if diag.VersionCheck.Reason.Code != core.ReasonDiagnosticsUnavailable {
		t.Fatalf("version check reason = %+v, want DIAGNOSTICS_UNAVAILABLE", diag.VersionCheck.Reason)
	}
}

func TestVersionGateDoesNotLabelEveryNodeIncompatible(t *testing.T) {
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
		ID:           "mihomo",
		Version:      "1.19.3",
		Capabilities: caps,
		Supports: map[node.ID]core.SupportResult{
			n.ID: {Supported: false, Reason: "requires Mihomo v1.19.34 (pinned/verified); detected v1.19.3"},
		},
	})
	coreImpl := &diagnosticsTestCore{
		Core: base,
		diag: core.Diagnostics{
			CoreID:           "mihomo",
			BinaryPath:       "/usr/bin/mihomo",
			InstalledVersion: "1.19.3",
			RequiredVersion:  "1.19.34",
			ProcessState:     core.StateStopped,
			VersionCheck: core.CapabilityStatus{
				Name: "version_check", Support: core.SupportSupported, Availability: core.AvailabilityBlocked,
				Reason: core.Reason{Code: core.ReasonVersionMismatch, Message: "requires v1.19.34; detected v1.19.3"},
			},
		},
	}
	store := newFakeStore()
	store.addNode(n)
	svc, err := New(DefaultConfig(), Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: &fakeSubs{store: store},
		Clock:         newFakeClock(time.Unix(1_700_000_000, 0)),
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, _, _, err := svc.filterSupported(context.Background(), []node.Node{n}); err != nil {
		t.Fatalf("filterSupported() error = %v", err)
	}
	snapshot, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if len(snapshot.Nodes) != 1 {
		t.Fatalf("nodes = %d", len(snapshot.Nodes))
	}
	view := snapshot.Nodes[0]
	if view.Eligibility == EligibilityIncompatible {
		t.Fatalf("version-blocked node was falsely labeled INCOMPATIBLE: %+v", view)
	}
	if view.Eligibility != EligibilityUnknown {
		t.Fatalf("eligibility = %q, want UNKNOWN", view.Eligibility)
	}
	if view.Compatibility.Support != core.SupportUnknown {
		t.Fatalf("compatibility = %+v, want UNKNOWN", view.Compatibility)
	}
	if snapshot.Pool.Imported != 1 || snapshot.Pool.Eligible != 0 || snapshot.Pool.Loaded != 0 || snapshot.Pool.Tested != 0 {
		t.Fatalf("pool = %+v, want imported=1 eligible/loaded/tested=0", snapshot.Pool)
	}
	if snapshot.CoreDiagnostics.InstalledVersion != "1.19.3" || snapshot.CoreDiagnostics.RequiredVersion != "1.19.34" {
		t.Fatalf("diagnostics = %+v", snapshot.CoreDiagnostics)
	}
	if snapshot.CoreDiagnostics.VersionCheck.Reason.Code != core.ReasonVersionMismatch {
		t.Fatalf("version reason = %+v", snapshot.CoreDiagnostics.VersionCheck.Reason)
	}
}

func TestFallbackNotNeededIsNotFailure(t *testing.T) {
	store := newFakeStore()
	svc := &Service{
		store: store,
		clock: newFakeClock(time.Unix(1_700_000_000, 0)),
	}
	svc.setConfig(Config{Health: healthcheck.Config{
		VPNConnect:      healthcheck.TargetConfig{URL: "https://vpn.example/204", ExpectedStatus: 204},
		FallbackConnect: healthcheck.TargetConfig{URL: "https://fallback.example/204", ExpectedStatus: 204},
		Ping:            healthcheck.TargetConfig{URL: "https://vpn.example/204", ExpectedStatus: 204},
	}})
	n := testNode(t, "A")
	primary := probeSuccess(core.ProbeRequest{
		NodeID: n.ID, Kind: core.ProbeVPNConnect, URL: "https://vpn.example/204", ExpectedStatus: 204,
	}, 20*time.Millisecond)
	svc.persistHealth(context.Background(), healthcheck.CycleResult{
		NodeID:      n.ID,
		Status:      selector.HealthHealthy,
		PrimaryOK:   true,
		FallbackOK:  false,
		Primary:     primary,
		FallbackRan: false,
		At:          time.Unix(1_700_000_001, 0),
		Completed:   true,
		Ping:        healthcheck.PingOutcome{Valid: true, Latency: 22 * time.Millisecond, At: time.Unix(1_700_000_001, 0), Target: "https://vpn.example/204", SamplesTotal: 3},
	})

	svc.mu.Lock()
	checks := append([]HealthResult(nil), svc.lastChecks[n.ID]...)
	svc.mu.Unlock()
	if len(checks) != 3 {
		t.Fatalf("checks = %+v", checks)
	}
	fallback := checks[1]
	if fallback.Check != core.ProbeFallbackConnect {
		t.Fatalf("fallback check = %+v", fallback)
	}
	if fallback.Outcome != core.CheckNotNeeded {
		t.Fatalf("fallback outcome = %q, want NOT_NEEDED", fallback.Outcome)
	}
	if fallback.Outcome == core.CheckFail {
		t.Fatal("fallback not executed was reported as failure")
	}
	if fallback.State == selector.HealthUnhealthy {
		t.Fatal("fallback not executed was reported unhealthy")
	}
	if fallback.ExpectedStatus != 204 {
		t.Fatalf("fallback expected status = %d", fallback.ExpectedStatus)
	}
	primaryCheck := checks[0]
	if primaryCheck.Outcome != core.CheckPass || primaryCheck.StatusCode != 204 || primaryCheck.ExpectedStatus != 204 {
		t.Fatalf("primary check = %+v", primaryCheck)
	}
	if primaryCheck.Duration <= 0 || primaryCheck.SamplesTotal != 1 {
		t.Fatalf("primary duration/samples = %+v", primaryCheck)
	}
}

func TestDaemonLogsRemainAvailableWhenCoreLogStreamUnsupported(t *testing.T) {
	caps := core.Capabilities{
		Protocols: map[node.Protocol]core.ProtocolCapability{node.ProtocolVLESS: {Supported: true}},
		Reload:    core.ReloadCapability{Supported: true},
		Streams:   core.StreamCapabilities{Traffic: true, Logs: false, Lifecycle: true},
		Probe:     core.ProbeCapabilities{Supported: true},
		Select:    true,
		Reject:    core.RejectCapability{Supported: true},
		MaxNodes:  10,
	}
	coreImpl := fake.New(fake.Config{ID: "fake", Version: "fake-1", Capabilities: caps})
	store := newFakeStore()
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		_ = svc.Stop(stopCtx)
	}()

	monitor, err := svc.MonitorCapabilities(context.Background())
	if err != nil {
		t.Fatalf("MonitorCapabilities() error = %v", err)
	}
	if !monitor.Logs {
		t.Fatal("daemon logs reported unavailable")
	}
	if monitor.LogStatus.Support != core.SupportSupported || monitor.LogStatus.Availability != core.AvailabilityReady {
		t.Fatalf("daemon log status = %+v", monitor.LogStatus)
	}
	if monitor.CoreLogsStatus.Support != core.SupportUnsupported {
		t.Fatalf("core log support = %+v, want UNSUPPORTED", monitor.CoreLogsStatus)
	}
	if monitor.LogHistory.Capacity <= 0 || monitor.LogHistory.Retained == 0 {
		t.Fatalf("log history metadata = %+v", monitor.LogHistory)
	}
	foundCoreUnavailable := false
	for _, source := range monitor.LogSources {
		if source.Source == "core" && source.Status.Support == core.SupportUnsupported {
			foundCoreUnavailable = true
		}
	}
	if !foundCoreUnavailable {
		t.Fatalf("log sources did not distinguish core unavailable: %+v", monitor.LogSources)
	}

	logs, err := svc.WatchLogs(context.Background(), EventCursor{}, "", "", false, 20)
	if err != nil {
		t.Fatalf("WatchLogs() error = %v", err)
	}
	foundDaemonLog := false
	for record := range logs {
		if record.Source == "daemon" && strings.Contains(record.Message, "started") {
			foundDaemonLog = true
		}
	}
	if !foundDaemonLog {
		t.Fatal("daemon start log was not available with an unsupported core log stream")
	}
}

func TestOperationAcceptedAndProgressAreDistinct(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, func(cfg *Config) { cfg.RetryMax = 2 * time.Second })
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	var events []TestEvent
	err := h.svc.TestNodes(context.Background(), TestRequest{
		NodeIDs: []node.ID{n.ID},
		Checks:  []core.ProbeKind{core.ProbeVPNConnect, core.ProbePing},
	}, func(event TestEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("TestNodes() error = %v", err)
	}
	if len(events) < 3 {
		t.Fatalf("events = %+v", events)
	}
	first := events[0]
	if first.Operation == nil || first.Operation.State != OperationAccepted {
		t.Fatalf("first event operation = %+v, want ACCEPTED", first.Operation)
	}
	if first.Operation.Progress.Total != 2 || first.Operation.Progress.Completed != 0 {
		t.Fatalf("accepted progress = %+v", first.Operation.Progress)
	}
	sawRunningProgress := false
	for _, event := range events {
		if event.Operation == nil {
			continue
		}
		if event.Operation.State == OperationRunning && event.Operation.Progress.Completed > 0 {
			sawRunningProgress = true
		}
	}
	if !sawRunningProgress {
		t.Fatalf("no real running progress in %+v", events)
	}
	last := events[len(events)-1]
	if !last.Done || last.Operation == nil || last.Operation.State != OperationSucceeded {
		t.Fatalf("final event = %+v", last)
	}
	if last.Operation.Progress.Completed != 2 || last.Operation.Progress.Total != 2 {
		t.Fatalf("final progress = %+v", last.Operation.Progress)
	}
	if last.Operation.AcceptedAt.IsZero() || last.Operation.CompletedAt.IsZero() {
		t.Fatalf("operation timestamps = %+v", last.Operation)
	}
	snapshot, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	found := false
	for _, op := range snapshot.Operations {
		if op.ID == last.Operation.ID {
			found = true
			if op.State != OperationSucceeded || op.Progress.Completed != 2 || op.Progress.Total != 2 {
				t.Fatalf("snapshot operation = %+v", op)
			}
		}
	}
	if !found {
		t.Fatalf("operation %q missing from snapshot operations", last.Operation.ID)
	}
}

func TestTrafficSamplesCarryRealIntervalAndSessionCounters(t *testing.T) {
	n := testNode(t, "A")
	h := newHarness(t, []node.Node{n}, nil)
	h.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	samples, err := h.svc.WatchTraffic(ctx, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic() error = %v", err)
	}
	start := time.Unix(1_700_000_000, 0)
	h.core.EmitTraffic(core.TrafficSample{At: start, UpBytes: 100, DownBytes: 200, ActiveConnections: 1})
	h.core.EmitTraffic(core.TrafficSample{At: start.Add(time.Second), UpBytes: 50, DownBytes: 60, ActiveConnections: 2})

	first := <-samples
	second := <-samples
	if first.Interval != 0 || first.SessionUpBytes != 100 || first.SessionDownBytes != 200 {
		t.Fatalf("first sample = %+v", first)
	}
	if second.Interval != time.Second {
		t.Fatalf("second interval = %s, want 1s", second.Interval)
	}
	if second.SessionUpBytes != 150 || second.SessionDownBytes != 260 {
		t.Fatalf("second session counters = %d/%d, want 150/260", second.SessionUpBytes, second.SessionDownBytes)
	}
	if second.UpBytes != 50 || second.DownBytes != 60 {
		t.Fatalf("second deltas = %d/%d", second.UpBytes, second.DownBytes)
	}
}

func TestSnapshotPoolDistinguishesImportedFromLoaded(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newHarness(t, []node.Node{a, b}, nil)
	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 5*time.Millisecond)
	})
	h.start(t)
	h.waitState(t, StateConnected)

	// Import one more node without reconciling: it is imported but not loaded,
	// and eligibility must not be inferred from the imported count.
	late := testNode(t, "C")
	h.store.addNode(late)
	snapshot, err := h.svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if snapshot.Pool.Imported != 3 {
		t.Fatalf("imported = %d, want 3", snapshot.Pool.Imported)
	}
	if snapshot.Pool.Loaded != 2 {
		t.Fatalf("loaded = %d, want 2 (loaded set, not imported count)", snapshot.Pool.Loaded)
	}
	if snapshot.Pool.Loaded >= snapshot.Pool.Imported {
		t.Fatalf("loaded (%d) must not equal imported (%d)", snapshot.Pool.Loaded, snapshot.Pool.Imported)
	}
}
