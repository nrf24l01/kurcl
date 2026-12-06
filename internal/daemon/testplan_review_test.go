package daemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// TestNodes(All) must probe only enabled, in-pool, compatible nodes and report
// typed skips for the rest, with probe totals counting only real candidates.
func TestNodesAllProbesOnlyEligibleAndReportsTypedSkips(t *testing.T) {
	enabled := testNode(t, "enabled")
	disabled := testNode(t, "disabled")
	incompatible := testNode(t, "incompatible")
	orphan := testNode(t, "orphan")

	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 5*time.Millisecond)
	})
	coreImpl := fake.New(fake.Config{
		ID: "fake", Version: "fake-1", Probe: script.probe,
		Supports: map[node.ID]core.SupportResult{
			incompatible.ID: {Supported: false, Reason: "transport unsupported by this build"},
		},
	})
	store := newFakeStore()
	store.addNode(enabled)
	store.addNode(disabled)
	store.addNode(incompatible)
	store.addNode(orphan)
	store.mu.Lock()
	record := store.nodes[disabled.ID]
	record.Node.Enabled = false
	store.nodes[disabled.ID] = record
	orphanRecord := store.nodes[orphan.ID]
	orphanRecord.InPool = false
	store.nodes[orphan.ID] = orphanRecord
	store.mu.Unlock()

	svc, err := New(DefaultConfig(), Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: &fakeSubs{store: store},
		Clock:         newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:   true,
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
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = svc.Stop(stopCtx)
	}()
	waitForState(t, svc, StateConnected, 3*time.Second)

	var events []TestEvent
	if err := svc.TestNodes(context.Background(), TestRequest{
		All:    true,
		Checks: []core.ProbeKind{core.ProbeVPNConnect},
	}, func(event TestEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("TestNodes(All) error = %v", err)
	}

	var done *TestEvent
	skipped := map[node.ID]core.Reason{}
	probed := map[node.ID]bool{}
	for i := range events {
		event := &events[i]
		if event.Done {
			done = event
		}
		if event.Result != nil && event.Result.Kind == "" {
			skipped[event.NodeID] = event.Result.FailureCode
			if event.Result.Outcome != core.CheckSkipped && event.Result.Outcome != core.CheckUnsupported {
				t.Fatalf("skip outcome for %s = %q", event.NodeID, event.Result.Outcome)
			}
			if event.Result.Outcome == core.CheckFail {
				t.Fatalf("skip reported as FAIL for %s", event.NodeID)
			}
		}
		if event.Result != nil && event.Result.Kind != "" {
			probed[event.NodeID] = true
		}
	}
	if done == nil || done.Operation == nil {
		t.Fatalf("no terminal operation in %+v", events)
	}
	if done.Operation.Progress.Total != 1 || done.Operation.Progress.Completed != 1 {
		t.Fatalf("probe totals = %+v, want 1/1 (only eligible candidate)", done.Operation.Progress)
	}
	if !probed[enabled.ID] {
		t.Fatal("eligible node was not probed")
	}
	for _, id := range []node.ID{disabled.ID, incompatible.ID, orphan.ID} {
		if probed[id] {
			t.Fatalf("ineligible node %s was probed", id)
		}
	}
	if skipped[disabled.ID].Code != core.ReasonNodeDisabled {
		t.Fatalf("disabled skip reason = %+v", skipped[disabled.ID])
	}
	if skipped[orphan.ID].Code != core.ReasonNodeNotInPool {
		t.Fatalf("orphan skip reason = %+v", skipped[orphan.ID])
	}
	if skipped[incompatible.ID].Code != core.ReasonNodeIncompatible {
		t.Fatalf("incompatible skip reason = %+v", skipped[incompatible.ID])
	}
}

// A manual test of an incompatible node returns the exact typed reason
// immediately and never calls the adapter probe.
func TestNodesManualIncompatibleReportsTypedReasonWithoutProbe(t *testing.T) {
	incompatible := testNode(t, "incompatible")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 5*time.Millisecond)
	})
	coreImpl := fake.New(fake.Config{
		ID: "fake", Version: "fake-1", Probe: script.probe,
		Supports: map[node.ID]core.SupportResult{
			incompatible.ID: {Supported: false, Reason: "protocol not supported by this build"},
		},
	})
	store := newFakeStore()
	store.addNode(incompatible)
	svc, err := New(DefaultConfig(), Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: &fakeSubs{store: store},
		Clock:         newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:   true,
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
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = svc.Stop(stopCtx)
	}()
	waitForState(t, svc, StateNoAvailableNodes, 3*time.Second)

	var events []TestEvent
	if err := svc.TestNodes(context.Background(), TestRequest{
		NodeIDs: []node.ID{incompatible.ID},
		Checks:  []core.ProbeKind{core.ProbeVPNConnect},
	}, func(event TestEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("TestNodes(incompatible) error = %v", err)
	}
	if calls := len(script.callsCopy()); calls != 0 {
		t.Fatalf("adapter probe called %d times for an incompatible node", calls)
	}
	var result *TestResult
	var done *TestEvent
	for i := range events {
		if events[i].Done {
			done = &events[i]
		}
		if events[i].Result != nil {
			result = events[i].Result
		}
	}
	if result == nil {
		t.Fatalf("no skip result in %+v", events)
	}
	if result.Outcome != core.CheckUnsupported {
		t.Fatalf("outcome = %q, want UNSUPPORTED", result.Outcome)
	}
	if result.FailureCode.Code != core.ReasonNodeIncompatible {
		t.Fatalf("failure code = %+v, want NODE_INCOMPATIBLE", result.FailureCode)
	}
	if result.Failure != "protocol not supported by this build" {
		t.Fatalf("failure message = %q", result.Failure)
	}
	if done == nil || done.Operation == nil || done.Operation.Progress.Total != 0 {
		t.Fatalf("terminal operation = %+v, want zero probe total", done)
	}
}

// Unknown requested node ids are typed not-found errors and do not begin an
// orphan operation.
func TestNodesUnknownIDIsTypedNotFound(t *testing.T) {
	svc, _ := newDisconnectedService(t, []node.Node{testNode(t, "A")}, fake.New(fake.Config{ID: "fake", Version: "fake-1"}))
	err := svc.TestNodes(context.Background(), TestRequest{
		NodeIDs: []node.ID{node.ID("missing")},
	}, func(TestEvent) error { return nil })
	if err == nil {
		t.Fatal("TestNodes(missing) returned nil")
	}
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("TestNodes(missing) error = %v, want storage.ErrNotFound", err)
	}
}
