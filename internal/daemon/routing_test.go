package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
)

type spyCore struct {
	*fake.Core
	mu       sync.Mutex
	starts   int
	stops    int
	reloads  int
	routeSet int

	blockRoute    <-chan struct{}
	failMode      core.RouteMode
	failNextRoute bool
	readbackMode  *core.RouteMode
	rejectHook    func()
	rejects       int
}

func (s *spyCore) Start(ctx context.Context, cfg core.RuntimeConfig) error {
	s.mu.Lock()
	s.starts++
	s.mu.Unlock()
	return s.Core.Start(ctx, cfg)
}

func (s *spyCore) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.stops++
	s.mu.Unlock()
	return s.Core.Stop(ctx)
}

func (s *spyCore) Reload(ctx context.Context, cfg core.RuntimeConfig) error {
	s.mu.Lock()
	s.reloads++
	s.mu.Unlock()
	return s.Core.Reload(ctx, cfg)
}

func (s *spyCore) SetRoutePolicy(ctx context.Context, policy core.RoutePolicy) error {
	s.mu.Lock()
	s.routeSet++
	block := s.blockRoute
	failMode := s.failMode
	failNext := s.failNextRoute
	s.failNextRoute = false
	s.mu.Unlock()
	if block != nil {
		<-block
	}
	if failNext || (failMode != "" && policy.Normalized().Mode == failMode) {
		return core.NewError(core.ErrorKindUnavailable, "spy.SetRoutePolicy", nil, "injected route apply failure")
	}
	return s.Core.SetRoutePolicy(ctx, policy)
}

func (s *spyCore) RoutePolicy(ctx context.Context) (core.RoutePolicy, error) {
	s.mu.Lock()
	override := s.readbackMode
	s.mu.Unlock()
	policy, err := s.Core.RoutePolicy(ctx)
	if err != nil {
		return policy, err
	}
	if override != nil {
		policy.Mode = *override
	}
	return policy, nil
}

func (s *spyCore) counts() (starts, stops, reloads int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts, s.stops, s.reloads
}

func (s *spyCore) Reject(ctx context.Context) error {
	s.mu.Lock()
	s.rejects++
	hook := s.rejectHook
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	return s.Core.Reject(ctx)
}

func (s *spyCore) rejectCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rejects
}

func (s *spyCore) setRejectHook(hook func()) {
	s.mu.Lock()
	s.rejectHook = hook
	s.mu.Unlock()
}

func (s *spyCore) blockNextRoute(block <-chan struct{}) {
	s.mu.Lock()
	s.blockRoute = block
	s.mu.Unlock()
}

func (s *spyCore) setFailMode(mode core.RouteMode) {
	s.mu.Lock()
	s.failMode = mode
	s.mu.Unlock()
}

func (s *spyCore) setReadbackMode(mode *core.RouteMode) {
	s.mu.Lock()
	s.readbackMode = mode
	s.mu.Unlock()
}

type routingStore struct {
	*fakeStore
	mu       sync.Mutex
	state    storage.RoutingState
	found    bool
	setErr   error
	setCalls int
}

func (s *routingStore) RoutingState(context.Context) (storage.RoutingState, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.found, nil
}

func (s *routingStore) SetRoutingState(_ context.Context, state storage.RoutingState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setCalls++
	if s.setErr != nil {
		return s.setErr
	}
	s.state = state
	s.found = true
	return nil
}

func (s *routingStore) setError(err error) {
	s.mu.Lock()
	s.setErr = err
	s.mu.Unlock()
}

func (s *routingStore) snapshot() (storage.RoutingState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.found
}

type routingHarness struct {
	svc    *Service
	core   *fake.Core
	spy    *spyCore
	store  storage.Store
	base   *fakeStore
	subs   *fakeSubs
	script *probeScript
	clock  *fakeClock
	ctx    context.Context
	cancel context.CancelFunc
}

func newRoutingHarness(t *testing.T, nodes []node.Node, persist bool, autoConnect bool, cfg func(*Config)) *routingHarness {
	t.Helper()
	base := newFakeStore()
	for _, n := range nodes {
		base.addNode(n)
	}
	var store storage.Store = base
	if persist {
		store = &routingStore{fakeStore: base}
	}
	return newRoutingHarnessWithStore(t, base, store, autoConnect, cfg)
}

func newRoutingHarnessWithStore(t *testing.T, base *fakeStore, store storage.Store, autoConnect bool, cfg func(*Config)) *routingHarness {
	t.Helper()
	script := &probeScript{}
	fakeCore := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
	spy := &spyCore{Core: fakeCore}
	subs := &fakeSubs{store: base}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))

	dcfg := DefaultConfig()
	dcfg.RetryInitial = time.Hour
	dcfg.RetryMax = time.Hour
	dcfg.SubscriptionTick = time.Hour
	dcfg.Health.ActiveInterval = time.Hour
	dcfg.Health.StandbyInterval = time.Hour
	dcfg.Selector.SelectionTimeout = 2 * time.Second
	if cfg != nil {
		cfg(&dcfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	svc, err := New(dcfg, Deps{
		Core:          spy,
		Store:         store,
		Subscriptions: subs,
		Clock:         clock,
		AutoConnect:   autoConnect,
	})
	if err != nil {
		cancel()
		t.Fatalf("New() error = %v", err)
	}
	return &routingHarness{svc: svc, core: fakeCore, spy: spy, store: store, base: base, subs: subs, script: script, clock: clock, ctx: ctx, cancel: cancel}
}

func (h *routingHarness) start(t *testing.T) {
	t.Helper()
	if err := h.svc.Start(h.ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		h.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.svc.Stop(ctx)
	})
}

func (h *routingHarness) stop(t *testing.T) {
	t.Helper()
	h.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.svc.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func (h *routingHarness) waitState(t *testing.T, want State) Status {
	t.Helper()
	return waitForState(t, h.svc, want, 3*time.Second)
}

func (h *routingHarness) retryAttempt() int {
	h.svc.mu.Lock()
	defer h.svc.mu.Unlock()
	return h.svc.retryAttempt
}

func (h *routingHarness) currentRoundRevision() uint64 {
	h.svc.mu.Lock()
	defer h.svc.mu.Unlock()
	return h.svc.roundRevision
}

// markRoundInFlight simulates a balanced round whose result is already queued
// but not yet applied by the control loop.
func (h *routingHarness) markRoundInFlight() uint64 {
	h.svc.mu.Lock()
	h.svc.roundRevision++
	revision := h.svc.roundRevision
	h.svc.roundActive = true
	h.svc.mu.Unlock()
	return revision
}

func waitRouting(t *testing.T, svc *Service, pred func(RoutingStatus) bool) Status {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, err := svc.Status(context.Background())
		if err == nil && pred(status.Routing) {
			return status
		}
		if time.Now().After(deadline) {
			got := "?"
			if err == nil {
				got = fmt.Sprintf("%s route=%s reason=%s lasterr=%s",
					status.State, status.Routing.State, status.Routing.Reason.Message, status.LastError)
			}
			t.Fatalf("timed out waiting for routing state (%s)", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func healthyScript(script *probeScript) {
	script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeSuccess(req, 10*time.Millisecond)
	})
}

func TestRoutingDefaultStickyPredeclared(t *testing.T) {
	a := testNode(t, "A")
	h := newRoutingHarness(t, []node.Node{a}, true, true, nil)
	healthyScript(h.script)
	h.start(t)

	status := h.waitState(t, StateConnected)
	if status.Routing.ConfiguredMode != core.RouteModeSticky {
		t.Fatalf("configured mode = %q, want sticky", status.Routing.ConfiguredMode)
	}
	if status.Routing.Generation == 0 {
		t.Fatal("daemon did not allocate a nonzero routing generation")
	}
	if status.Routing.State != RouteApplyApplied {
		t.Fatalf("route state = %q, want APPLIED", status.Routing.State)
	}
	config := h.core.LastConfig()
	if config.Route.IsZero() || config.Route.Mode != core.RouteModeSticky || config.Route.Generation == 0 {
		t.Fatalf("core start route = %+v, want nonzero sticky", config.Route)
	}
}

func TestRoutingSetSinglePersistsAndApplies(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)

	status, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	})
	if err != nil {
		t.Fatalf("SetRoutingPolicy(single) error = %v", err)
	}
	if status.Routing.ConfiguredMode != core.RouteModeSingle || status.Routing.PinnedID != a.ID {
		t.Fatalf("routing = %+v, want single pin A", status.Routing)
	}
	status = waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && r.ActiveID == a.ID
	})
	if status.Routing.Generation == 0 {
		t.Fatal("single mode generation is zero")
	}
	policy, err := h.spy.RoutePolicy(context.Background())
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if policy.Mode != core.RouteModeSingle || policy.PinnedID != a.ID {
		t.Fatalf("core route = %+v, want single A", policy)
	}
	store := h.store.(*routingStore)
	persisted, found := store.snapshot()
	if !found || persisted.Mode != "single" || persisted.PinnedID != a.ID {
		t.Fatalf("persisted routing = %+v found=%v, want single A", persisted, found)
	}
}

func TestRoutingSinglePersistsAcrossRestart(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	base := newFakeStore()
	base.addNode(a)
	base.addNode(b)
	store := &routingStore{fakeStore: base}

	h1 := newRoutingHarnessWithStore(t, base, store, true, nil)
	healthyScript(h1.script)
	h1.start(t)
	h1.waitState(t, StateConnected)
	if _, err := h1.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	}); err != nil {
		t.Fatalf("SetRoutingPolicy() error = %v", err)
	}
	waitRouting(t, h1.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && r.ActiveID == a.ID })
	h1.stop(t)

	h2 := newRoutingHarnessWithStore(t, base, store, true, nil)
	healthyScript(h2.script)
	h2.start(t)
	status := waitRouting(t, h2.svc, func(r RoutingStatus) bool {
		return r.ConfiguredMode == core.RouteModeSingle && r.State == RouteApplyApplied && r.ActiveID == a.ID
	})
	if status.Routing.PinnedID != a.ID {
		t.Fatalf("restarted pin = %q, want A", status.Routing.PinnedID)
	}
	policy, err := h2.spy.RoutePolicy(context.Background())
	if err != nil || policy.Mode != core.RouteModeSingle || policy.PinnedID != a.ID {
		t.Fatalf("restarted core route = %+v err=%v, want single A", policy, err)
	}
}

func TestRoutingSingleUnavailablePinRejectsWithoutFallback(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	}); err != nil {
		t.Fatalf("SetRoutingPolicy() error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && r.ActiveID == a.ID })

	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.NodeID == a.ID {
			return probeFailure(req, core.ProbeFailureNetwork)
		}
		return probeSuccess(req, 10*time.Millisecond)
	})
	if _, err := h.svc.Reconnect(context.Background(), ""); err != nil {
		t.Fatalf("Reconnect() error = %v", err)
	}
	status := waitForState(t, h.svc, StateNoAvailableNodes, 3*time.Second)
	if status.Selection != nil {
		t.Fatalf("selection = %+v, want none (no fallback to B)", status.Selection)
	}
	if status.Routing.PinnedID != a.ID || status.Routing.ConfiguredMode != core.RouteModeSingle {
		t.Fatalf("routing = %+v, want persisted single pin A", status.Routing)
	}
	if status.Routing.State != RouteApplyRejected {
		t.Fatalf("route state = %q, want REJECTED", status.Routing.State)
	}
	for _, selected := range h.core.SelectCalls() {
		if selected == b.ID {
			t.Fatal("single mode fell back to B")
		}
	}
}

func TestRoutingSingleDisabledPinPersistsRejected(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	}); err != nil {
		t.Fatalf("SetRoutingPolicy() error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && r.ActiveID == a.ID })

	if err := h.base.SetNodeEnabled(context.Background(), a.ID, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	h.svc.NotifyPoolChanged()
	status := waitForState(t, h.svc, StateNoAvailableNodes, 3*time.Second)
	if status.Routing.PinnedID != a.ID || status.Routing.State != RouteApplyRejected {
		t.Fatalf("routing = %+v, want rejected pin A", status.Routing)
	}
	persisted, found := h.store.(*routingStore).snapshot()
	if !found || persisted.Mode != "single" || persisted.PinnedID != a.ID {
		t.Fatalf("persisted routing = %+v found=%v, want single A", persisted, found)
	}
	if status.Selection != nil {
		t.Fatalf("selection = %+v, want none", status.Selection)
	}
}

func TestRoutingBalancedAppliesMembers(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	c := testNode(t, "C")
	h := newRoutingHarness(t, []node.Node{a, b, c}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)

	status, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin})
	if err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	if status.Routing.State != RouteApplyApplied {
		t.Fatalf("route state = %q, want APPLIED", status.Routing.State)
	}
	if status.Selection != nil {
		t.Fatalf("balanced selection = %+v, want none", status.Selection)
	}
	if len(status.Routing.Members) != 3 {
		t.Fatalf("members = %v, want A,B,C", status.Routing.Members)
	}
	policy, err := h.spy.RoutePolicy(context.Background())
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if policy.Mode != core.RouteModeRoundRobin || len(policy.Members) != 3 {
		t.Fatalf("core route = %+v, want round-robin A,B,C", policy)
	}
	views, err := h.svc.ListNodes(context.Background(), ListNodesOptions{})
	if err != nil {
		t.Fatalf("ListNodes() error = %v", err)
	}
	for _, view := range views {
		if !view.BalancedMember {
			t.Fatalf("node %s not projected as balanced member", view.Node.ID)
		}
		if view.Active {
			t.Fatalf("balanced node %s projected active", view.Node.ID)
		}
	}
}

func TestRoutingBalancedZeroMembersRejects(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)

	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	status, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin})
	if err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	if status.Routing.State != RouteApplyRejected || len(status.Routing.Members) != 0 {
		t.Fatalf("routing = %+v, want rejected zero members", status.Routing)
	}
	if status.State != StateNoAvailableNodes {
		t.Fatalf("state = %s, want NO_AVAILABLE_NODES", status.State)
	}
	policy, err := h.spy.RoutePolicy(context.Background())
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if policy.Mode != core.RouteModeRoundRobin || len(policy.Members) != 0 {
		t.Fatalf("core route = %+v, want empty round-robin", policy)
	}
}

func TestRoutingBalancedHealthThresholdRemoval(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin}); err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && len(r.Members) == 2 })

	// Stop the scheduler so the test controls the exact failure count.
	h.svc.sched.Stop()
	time.Sleep(20 * time.Millisecond)
	ctx := context.Background()
	healthyScript(h.script)
	if _, err := h.svc.checker.CheckConnectivity(ctx, a, 0); err != nil {
		t.Fatalf("CheckConnectivity(reset) error = %v", err)
	}

	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.NodeID == a.ID {
			return probeFailure(req, core.ProbeFailureNetwork)
		}
		return probeSuccess(req, 10*time.Millisecond)
	})
	if _, err := h.svc.checker.CheckConnectivity(ctx, a, 0); err != nil {
		t.Fatalf("CheckConnectivity(first) error = %v", err)
	}
	h.svc.handleHealthObservation(ctx, healthcheck.CycleResult{
		NodeID: a.ID, Status: selector.HealthUnhealthy, At: h.clock.Now(), Completed: true,
	})
	status, _ := h.svc.Status(ctx)
	if len(status.Routing.Members) != 2 {
		t.Fatalf("members after first failure = %v, want both (threshold not reached)", status.Routing.Members)
	}

	if _, err := h.svc.checker.CheckConnectivity(ctx, a, 0); err != nil {
		t.Fatalf("CheckConnectivity(second) error = %v", err)
	}
	h.svc.handleHealthObservation(ctx, healthcheck.CycleResult{
		NodeID: a.ID, Status: selector.HealthUnhealthy, At: h.clock.Now(), Completed: true,
	})
	status = waitRouting(t, h.svc, func(r RoutingStatus) bool { return len(r.Members) == 1 })
	if status.Routing.Members[0] != b.ID {
		t.Fatalf("members = %v, want only B", status.Routing.Members)
	}
	policy, err := h.spy.RoutePolicy(ctx)
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if len(policy.Members) != 1 || policy.Members[0] != b.ID {
		t.Fatalf("core members = %v, want only B", policy.Members)
	}
}

func TestRoutingDisconnectedIntentNoCoreStart(t *testing.T) {
	a := testNode(t, "A")
	h := newRoutingHarness(t, []node.Node{a}, true, false, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateIdle)
	startsBefore, stopsBefore, reloadsBefore := h.spy.counts()

	status, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin})
	if err != nil {
		t.Fatalf("SetRoutingPolicy() error = %v", err)
	}
	if status.State != StateIdle {
		t.Fatalf("state = %s, want IDLE", status.State)
	}
	if status.Routing.ConfiguredMode != core.RouteModeRoundRobin || status.Routing.State != RouteApplyInactive {
		t.Fatalf("routing = %+v, want inactive round-robin intent", status.Routing)
	}
	starts, stops, reloads := h.spy.counts()
	if starts != startsBefore || stops != stopsBefore || reloads != reloadsBefore {
		t.Fatalf("disconnected mode change touched core: starts %d->%d stops %d->%d reloads %d->%d",
			startsBefore, starts, stopsBefore, stops, reloadsBefore, reloads)
	}
	persisted, found := h.store.(*routingStore).snapshot()
	if !found || persisted.Mode != "round-robin" {
		t.Fatalf("persisted = %+v found=%v, want round-robin intent", persisted, found)
	}

	if _, err := h.svc.Connect(context.Background()); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	status = waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && len(r.Members) == 1
	})
	if status.State != StateConnected {
		t.Fatalf("state = %s, want CONNECTED", status.State)
	}
}

func TestRoutingCASConflictChangesNothing(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	status, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	})
	if err != nil {
		t.Fatalf("SetRoutingPolicy(A) error = %v", err)
	}
	expected := status.Routing.Generation + 1
	_, err = h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:               core.RouteModeSingle,
		PinnedID:           idPtr(b.ID),
		ExpectedGeneration: &expected,
	})
	if !errors.Is(err, storage.ErrRevisionConflict) {
		t.Fatalf("SetRoutingPolicy(stale CAS) error = %v, want ErrRevisionConflict", err)
	}
	status, _ = h.svc.Status(context.Background())
	if status.Routing.PinnedID != a.ID {
		t.Fatalf("pin changed after stale CAS: %+v", status.Routing)
	}
	persisted, _ := h.store.(*routingStore).snapshot()
	if persisted.PinnedID != a.ID {
		t.Fatalf("persisted pin changed after stale CAS: %+v", persisted)
	}
}

func TestRoutingPersistenceFailureRollsBack(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	store := h.store.(*routingStore)
	store.setError(errors.New("injected persistence failure"))

	_, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(b.ID),
	})
	if err == nil {
		t.Fatal("SetRoutingPolicy() error = nil, want persistence failure")
	}
	status, _ := h.svc.Status(context.Background())
	if status.Routing.ConfiguredMode != core.RouteModeSticky {
		t.Fatalf("configured mode = %q, want previous sticky", status.Routing.ConfiguredMode)
	}
	policy, policyErr := h.spy.RoutePolicy(context.Background())
	if policyErr != nil {
		t.Fatalf("RoutePolicy() error = %v", policyErr)
	}
	if policy.Mode != core.RouteModeSticky {
		t.Fatalf("core route = %+v, want previous sticky rollback", policy)
	}
	if status.Selection != nil {
		t.Fatalf("selection = %+v, want none after failed mode change", status.Selection)
	}
}

func TestRoutingApplyFailureRollsBack(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	before, _ := h.svc.Status(context.Background())
	previousGeneration := before.Routing.EffectiveGeneration
	h.spy.setFailMode(core.RouteModeSingle)

	_, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(b.ID),
	})
	if err == nil {
		t.Fatal("SetRoutingPolicy() error = nil, want apply failure")
	}
	status, _ := h.svc.Status(context.Background())
	if status.Routing.ConfiguredMode != core.RouteModeSticky {
		t.Fatalf("configured mode = %q, want sticky", status.Routing.ConfiguredMode)
	}
	if status.Routing.EffectiveGeneration <= previousGeneration {
		t.Fatalf("rollback generation = %d, want newer than %d", status.Routing.EffectiveGeneration, previousGeneration)
	}
	policy, policyErr := h.spy.RoutePolicy(context.Background())
	if policyErr != nil {
		t.Fatalf("RoutePolicy() error = %v", policyErr)
	}
	if policy.Mode != core.RouteModeSticky {
		t.Fatalf("core route = %+v, want previous sticky", policy)
	}
}

func TestRoutingReadbackMismatchRollsBack(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	mode := core.RouteModeRoundRobin
	h.spy.setReadbackMode(&mode)

	_, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(b.ID),
	})
	if err == nil {
		t.Fatal("SetRoutingPolicy() error = nil, want readback mismatch")
	}
	h.spy.setReadbackMode(nil)
	status, _ := h.svc.Status(context.Background())
	if status.Routing.ConfiguredMode != core.RouteModeSticky {
		t.Fatalf("configured mode = %q, want sticky", status.Routing.ConfiguredMode)
	}
}

func TestRoutingModeAndHealthNoReloadRestartStopStart(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	starts, stops, reloads := h.spy.counts()

	if _, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin}); err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && len(r.Members) == 2 })

	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		if req.NodeID == a.ID {
			return probeFailure(req, core.ProbeFailureNetwork)
		}
		return probeSuccess(req, 10*time.Millisecond)
	})
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := h.svc.checker.CheckConnectivity(ctx, a, 0); err != nil {
			t.Fatalf("CheckConnectivity() error = %v", err)
		}
		h.svc.handleHealthObservation(ctx, healthcheck.CycleResult{
			NodeID: a.ID, Status: selector.HealthUnhealthy, At: h.clock.Now(), Completed: true,
		})
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return len(r.Members) == 1 })

	afterStarts, afterStops, afterReloads := h.spy.counts()
	if afterStarts != starts || afterStops != stops || afterReloads != reloads {
		t.Fatalf("mode/health operations changed core lifecycle: starts %d->%d stops %d->%d reloads %d->%d",
			starts, afterStarts, stops, afterStops, reloads, afterReloads)
	}
}

func TestRoutingLegacyStoreRefusesModeChange(t *testing.T) {
	a := testNode(t, "A")
	h := newRoutingHarness(t, []node.Node{a}, false, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)

	_, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	})
	if !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("SetRoutingPolicy() error = %v, want core.ErrUnsupported", err)
	}
	status, _ := h.svc.Status(context.Background())
	if status.Routing.ConfiguredMode != core.RouteModeSticky {
		t.Fatalf("configured mode = %q, want legacy sticky", status.Routing.ConfiguredMode)
	}
}

func TestRoutingExplicitDisconnectWinsDelayedApply(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	}); err != nil {
		t.Fatalf("SetRoutingPolicy(single) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && r.ActiveID == a.ID })

	block := make(chan struct{})
	h.spy.blockNextRoute(block)
	roundDone := make(chan struct{})
	go func() {
		defer close(roundDone)
		_, _ = h.svc.Reconnect(context.Background(), "")
	}()
	// Give the round time to enter the blocked route apply.
	time.Sleep(50 * time.Millisecond)
	disconnectDone := make(chan error, 1)
	go func() {
		_, err := h.svc.Disconnect(context.Background())
		disconnectDone <- err
	}()
	time.Sleep(50 * time.Millisecond)
	close(block)
	select {
	case err := <-disconnectDone:
		if err != nil {
			t.Fatalf("Disconnect() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Disconnect did not complete")
	}
	select {
	case <-roundDone:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked round did not complete")
	}
	status := waitForState(t, h.svc, StateIdle, 3*time.Second)
	if status.Desired != storage.DesiredDisconnected {
		t.Fatalf("desired = %q, want disconnected", status.Desired)
	}
	if status.Selection != nil {
		t.Fatalf("selection = %+v after disconnect", status.Selection)
	}
	if _, err := h.core.Selected(context.Background()); err == nil {
		t.Fatal("core still has a production selection after disconnect")
	}
}

func TestRoutingBalancedStaleHealthKeepsMembership(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin}); err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && len(r.Members) == 2 })

	h.svc.sched.Stop()
	time.Sleep(20 * time.Millisecond)
	h.svc.checker.MarkStale()
	h.svc.handleHealthObservation(context.Background(), healthcheck.CycleResult{
		NodeID: a.ID, Status: selector.HealthUnknown, At: h.clock.Now(), Completed: true,
	})
	status, _ := h.svc.Status(context.Background())
	if len(status.Routing.Members) != 2 {
		t.Fatalf("stale health removed members: %v", status.Routing.Members)
	}
}

func TestRoutingBalancedSingleMemberAllowed(t *testing.T) {
	a := testNode(t, "A")
	h := newRoutingHarness(t, []node.Node{a}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	status, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin})
	if err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	if status.Routing.State != RouteApplyApplied || len(status.Routing.Members) != 1 || status.Routing.Members[0] != a.ID {
		t.Fatalf("routing = %+v, want one-member applied balancer", status.Routing)
	}
	if status.Selection != nil {
		t.Fatalf("balanced selection = %+v, want none", status.Selection)
	}
}

func TestRoutingRestartMissingPinnedIDRejects(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	base := newFakeStore()
	base.addNode(a)
	base.addNode(b)
	store := &routingStore{fakeStore: base}

	h1 := newRoutingHarnessWithStore(t, base, store, true, nil)
	healthyScript(h1.script)
	h1.start(t)
	h1.waitState(t, StateConnected)
	if _, err := h1.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	}); err != nil {
		t.Fatalf("SetRoutingPolicy() error = %v", err)
	}
	waitRouting(t, h1.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && r.ActiveID == a.ID })
	h1.stop(t)

	if _, err := base.DeleteNode(context.Background(), a.ID); err != nil {
		t.Fatalf("DeleteNode() error = %v", err)
	}
	h2 := newRoutingHarnessWithStore(t, base, store, true, nil)
	healthyScript(h2.script)
	h2.start(t)
	status := waitForState(t, h2.svc, StateNoAvailableNodes, 3*time.Second)
	if status.Routing.PinnedID != a.ID || status.Routing.ConfiguredMode != core.RouteModeSingle || status.Routing.State != RouteApplyRejected {
		t.Fatalf("restarted routing = %+v, want rejected single pin A", status.Routing)
	}
	if status.Selection != nil {
		t.Fatalf("selection = %+v, want no fallback", status.Selection)
	}
}

func TestRoutingUnpreparedCoreRefusesModeChangeWithoutReload(t *testing.T) {
	a := testNode(t, "A")
	base := newFakeStore()
	base.addNode(a)
	store := &routingStore{fakeStore: base}
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 10*time.Millisecond) })
	unprepared := fake.New(fake.Config{
		ID: "fake", Version: "fake-1", Probe: script.probe,
		Routing: &core.RoutingCapability{
			Supported:      true,
			LiveMembership: false,
			Modes:          []core.RouteMode{core.RouteModeSticky, core.RouteModeSingle, core.RouteModeRoundRobin},
			Reason:         "process started without routing machinery",
		},
	})
	spy := &spyCore{Core: unprepared}
	subs := &fakeSubs{store: base}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	cfg := DefaultConfig()
	cfg.RetryInitial = time.Hour
	cfg.RetryMax = time.Hour
	cfg.SubscriptionTick = time.Hour
	cfg.Health.ActiveInterval = time.Hour
	cfg.Health.StandbyInterval = time.Hour
	cfg.Selector.SelectionTimeout = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	svc, err := New(cfg, Deps{Core: spy, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: true})
	if err != nil {
		cancel()
		t.Fatalf("New() error = %v", err)
	}
	if err := svc.Start(ctx); err != nil {
		cancel()
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		cancel()
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		_ = svc.Stop(stopCtx)
	})
	waitForState(t, svc, StateConnected, 3*time.Second)
	starts, stops, reloads := spy.counts()
	_, err = svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{
		Mode:     core.RouteModeSingle,
		PinnedID: idPtr(a.ID),
	})
	if !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("SetRoutingPolicy() error = %v, want ErrUnsupported", err)
	}
	afterStarts, afterStops, afterReloads := spy.counts()
	if afterStarts != starts || afterStops != stops || afterReloads != reloads {
		t.Fatalf("unprepared core was reloaded/restarted: starts %d->%d stops %d->%d reloads %d->%d",
			starts, afterStarts, stops, afterStops, reloads, afterReloads)
	}
}

func TestRoutingInvalidRequestsChangeNothing(t *testing.T) {
	a := testNode(t, "A")
	h := newRoutingHarness(t, []node.Node{a}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	before, _ := h.svc.Status(context.Background())
	invalid := []RoutingPolicyRequest{
		{Mode: core.RouteModeSticky, PinnedID: idPtr(a.ID)},
		{Mode: core.RouteModeRoundRobin, PinnedID: idPtr(a.ID)},
		{Mode: core.RouteMode("bogus")},
	}
	for _, req := range invalid {
		if _, err := h.svc.SetRoutingPolicy(context.Background(), req); err == nil {
			t.Fatalf("SetRoutingPolicy(%+v) error = nil, want rejection", req)
		}
	}
	after, _ := h.svc.Status(context.Background())
	if after.Routing.ConfiguredMode != before.Routing.ConfiguredMode || after.Routing.Generation != before.Routing.Generation {
		t.Fatalf("invalid request changed routing: before=%+v after=%+v", before.Routing, after.Routing)
	}
}

func idPtr(id node.ID) *node.ID {
	return &id
}

// driveUnhealthy performs the configured number of failing connectivity checks
// for one node and forwards each completed observation to the control loop so
// balanced membership is reconciled deterministically.
func driveUnhealthy(t *testing.T, h *routingHarness, n node.Node, count int) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < count; i++ {
		if _, err := h.svc.checker.CheckConnectivity(ctx, n, 0); err != nil {
			t.Fatalf("CheckConnectivity(%s) error = %v", n.ID, err)
		}
		h.svc.handleHealthObservation(ctx, healthcheck.CycleResult{
			NodeID: n.ID, Status: selector.HealthUnhealthy, At: h.clock.Now(), Completed: true,
		})
	}
}

// Ordering A: a balanced round has already applied RR{A,B} and its result is
// queued when health removes every member. The queued result must not publish
// stale CONNECTED state, restore the old scheduler membership or change retry.
func TestRoutingStaleQueuedBalancedResultAfterEmptyReconcile(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	ctx := context.Background()
	if _, err := h.svc.SetRoutingPolicy(ctx, RoutingPolicyRequest{Mode: core.RouteModeRoundRobin}); err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && len(r.Members) == 2 })

	h.svc.sched.Stop()
	time.Sleep(20 * time.Millisecond)
	healthyScript(h.script)
	if _, err := h.svc.checker.CheckConnectivity(ctx, a, 0); err != nil {
		t.Fatalf("reset A error = %v", err)
	}
	if _, err := h.svc.checker.CheckConnectivity(ctx, b, 0); err != nil {
		t.Fatalf("reset B error = %v", err)
	}

	applied := h.svc.currentEffectiveRoute()
	revision := h.markRoundInFlight()
	queued := roundResult{revision: revision, balanced: true, routeApplied: applied, state: StateConnected}

	h.script.set(func(req core.ProbeRequest) core.ProbeResult {
		return probeFailure(req, core.ProbeFailureNetwork)
	})
	driveUnhealthy(t, h, a, 2)
	driveUnhealthy(t, h, b, 2)

	status, _ := h.svc.Status(ctx)
	if len(status.Routing.Members) != 0 || status.Routing.State != RouteApplyRejected {
		t.Fatalf("after empty reconcile routing = %+v, want rejected no members", status.Routing)
	}
	if status.State != StateNoAvailableNodes {
		t.Fatalf("state = %s, want NO_AVAILABLE_NODES", status.State)
	}
	retryBefore := h.retryAttempt()

	h.svc.applyRound(ctx, queued)

	status, _ = h.svc.Status(ctx)
	if len(status.Routing.Members) != 0 {
		t.Fatalf("stale queued result restored members: %v", status.Routing.Members)
	}
	if status.State != StateNoAvailableNodes || status.Routing.State != RouteApplyRejected {
		t.Fatalf("stale queued result published state: %s / %s", status.State, status.Routing.State)
	}
	if got := h.retryAttempt(); got != retryBefore {
		t.Fatalf("stale queued result changed retry attempt: %d -> %d", retryBefore, got)
	}
}

// Mirror: an old empty balanced result must not override a newer verified
// nonempty membership even when it is not revision-stale.
func TestRoutingOldEmptyBalancedResultCannotOverrideNewerMembers(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	ctx := context.Background()
	if _, err := h.svc.SetRoutingPolicy(ctx, RoutingPolicyRequest{Mode: core.RouteModeRoundRobin}); err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && len(r.Members) == 2 })

	applied := h.svc.currentEffectiveRoute()
	revision := h.currentRoundRevision()
	old := core.RoutePolicy{Mode: core.RouteModeRoundRobin, Generation: applied.Generation - 1}
	queued := roundResult{
		revision:     revision,
		balanced:     true,
		routeReject:  true,
		routeApplied: old,
		state:        StateNoAvailableNodes,
		errMsg:       "no verified balanced members",
		bumpRetry:    true,
	}
	retryBefore := h.retryAttempt()

	h.svc.applyRound(ctx, queued)

	status, _ := h.svc.Status(ctx)
	if len(status.Routing.Members) != 2 {
		t.Fatalf("old empty result overrode members: %v", status.Routing.Members)
	}
	if status.State != StateConnected || status.Routing.State != RouteApplyApplied {
		t.Fatalf("old empty result published state: %s / %s", status.State, status.Routing.State)
	}
	if got := h.retryAttempt(); got != retryBefore {
		t.Fatalf("old empty result changed retry attempt: %d -> %d", retryBefore, got)
	}
}

// Ordering B: a balanced round is blocked in its health probe while a real
// health-driven removal reconciles membership. When the probe resumes it must
// not re-add the removed member under a newer generation.
func TestRoutingBlockedBalancedProbeRemovalNotReadded(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := newRoutingHarness(t, []node.Node{a, b}, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	ctx := context.Background()
	if _, err := h.svc.SetRoutingPolicy(ctx, RoutingPolicyRequest{Mode: core.RouteModeRoundRobin}); err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool { return r.State == RouteApplyApplied && len(r.Members) == 2 })

	h.svc.sched.Stop()
	time.Sleep(20 * time.Millisecond)
	healthyScript(h.script)
	if _, err := h.svc.checker.CheckConnectivity(ctx, a, 0); err != nil {
		t.Fatalf("reset A error = %v", err)
	}
	if _, err := h.svc.checker.CheckConnectivity(ctx, b, 0); err != nil {
		t.Fatalf("reset B error = %v", err)
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var mu sync.Mutex
	aCalls := 0
	h.script.setCtx(func(probeCtx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
		if req.NodeID == a.ID {
			mu.Lock()
			aCalls++
			call := aCalls
			mu.Unlock()
			if call == 1 {
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
					return probeSuccess(req, 10*time.Millisecond), nil
				case <-probeCtx.Done():
					return core.ProbeResult{}, probeCtx.Err()
				}
			}
			return probeFailure(req, core.ProbeFailureNetwork), nil
		}
		return probeSuccess(req, 10*time.Millisecond), nil
	})

	h.svc.startRound("")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("balanced round did not enter the blocked A probe")
	}

	driveUnhealthy(t, h, a, 2)
	close(release)

	status := waitRouting(t, h.svc, func(r RoutingStatus) bool { return len(r.Members) == 1 })
	if status.Routing.Members[0] != b.ID {
		t.Fatalf("members = %v, want only B", status.Routing.Members)
	}
	// Let the aborted round finish and confirm it never re-added A.
	deadline := time.Now().Add(3 * time.Second)
	for {
		h.svc.mu.Lock()
		active := h.svc.roundActive
		h.svc.mu.Unlock()
		if !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("aborted balanced round did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	status, _ = h.svc.Status(ctx)
	if len(status.Routing.Members) != 1 || status.Routing.Members[0] != b.ID {
		t.Fatalf("aborted round re-added member: %v", status.Routing.Members)
	}
	policy, err := h.spy.RoutePolicy(ctx)
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if policy.Mode != core.RouteModeRoundRobin || len(policy.Members) != 1 || policy.Members[0] != b.ID {
		t.Fatalf("core route = %+v, want only B", policy)
	}
}

// assertLifecycleUnchanged fails when a policy/health operation touched core
// lifecycle. It is the central no-reload/no-restart assertion for B2.
func assertLifecycleUnchanged(t *testing.T, h *routingHarness, starts, stops, reloads int) {
	t.Helper()
	gotStarts, gotStops, gotReloads := h.spy.counts()
	if gotStarts != starts || gotStops != stops || gotReloads != reloads {
		t.Fatalf("policy operation changed core lifecycle: starts %d->%d stops %d->%d reloads %d->%d",
			starts, gotStarts, stops, gotStops, reloads, gotReloads)
	}
}

func waitRoundIdle(t *testing.T, svc *Service) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		svc.mu.Lock()
		active := svc.roundActive
		pending := svc.pendingRound
		svc.mu.Unlock()
		if !active && !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("selection round did not become idle")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func balancedHarness(t *testing.T, nodes []node.Node) *routingHarness {
	t.Helper()
	h := newRoutingHarness(t, nodes, true, true, nil)
	healthyScript(h.script)
	h.start(t)
	h.waitState(t, StateConnected)
	if _, err := h.svc.SetRoutingPolicy(context.Background(), RoutingPolicyRequest{Mode: core.RouteModeRoundRobin}); err != nil {
		t.Fatalf("SetRoutingPolicy(balancer) error = %v", err)
	}
	waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && len(r.Members) == len(nodes)
	})
	return h
}

func findNodeView(t *testing.T, svc *Service, id node.ID) NodeView {
	t.Helper()
	views, err := svc.ListNodes(context.Background(), ListNodesOptions{IncludeDisabled: true})
	if err != nil {
		t.Fatalf("ListNodes() error = %v", err)
	}
	for _, view := range views {
		if view.Node.ID == id {
			return view
		}
	}
	t.Fatalf("node %s not found", id)
	return NodeView{}
}

// B2 regression 1: disabling a balanced member shrinks live membership with no
// core lifecycle call.
func TestRoutingBalancedDisableMemberLiveShrinkNoLifecycle(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()
	starts, stops, reloads := h.spy.counts()

	if err := h.base.SetNodeEnabled(ctx, a.ID, false); err != nil {
		t.Fatalf("SetNodeEnabled(A) error = %v", err)
	}
	h.svc.NotifyPoolChanged()
	status := waitRouting(t, h.svc, func(r RoutingStatus) bool { return len(r.Members) == 1 })
	if status.Routing.Members[0] != b.ID {
		t.Fatalf("members = %v, want only B", status.Routing.Members)
	}
	if status.State != StateConnected {
		t.Fatalf("state = %s, want CONNECTED", status.State)
	}
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
	policy, err := h.spy.RoutePolicy(ctx)
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if policy.Mode != core.RouteModeRoundRobin || len(policy.Members) != 1 || policy.Members[0] != b.ID {
		t.Fatalf("core route = %+v, want only B", policy)
	}
}

// B2 regression 2: a subscription refresh that removes a balanced member shrinks
// live membership with no core lifecycle call.
func TestRoutingBalancedSubscriptionRemovalLiveShrinkNoLifecycle(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()
	starts, stops, reloads := h.spy.counts()

	h.subs.mu.Lock()
	h.subs.views = []subscription.SubscriptionView{{ID: "s1", Enabled: true}}
	h.subs.refreshFn = func(refreshCtx context.Context, _ string) (subscription.RefreshResult, error) {
		if _, err := h.base.DeleteNode(refreshCtx, a.ID); err != nil {
			return subscription.RefreshResult{}, err
		}
		return subscription.RefreshResult{}, nil
	}
	h.subs.mu.Unlock()

	h.svc.handleSubscriptionTick(ctx)
	status := waitRouting(t, h.svc, func(r RoutingStatus) bool { return len(r.Members) == 1 })
	if status.Routing.Members[0] != b.ID {
		t.Fatalf("members = %v, want only B", status.Routing.Members)
	}
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
}

// B2 regression 3: a desired-but-unloaded node is not auto-loaded by the
// membership handler, its loaded-only round or a subsequent retry.
func TestRoutingBalancedUnloadedNodeNotAutoLoaded(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	c := testNode(t, "C")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()
	starts, stops, reloads := h.spy.counts()

	h.base.addNode(c)
	h.svc.NotifyPoolChanged()
	status := waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && strings.Contains(r.Reason.Message, "not loaded")
	})
	if len(status.Routing.Members) != 2 || containsID(status.Routing.Members, c.ID) {
		t.Fatalf("members = %v, want A,B without unloaded C", status.Routing.Members)
	}
	if status.State != StateConnected {
		t.Fatalf("state = %s, want CONNECTED", status.State)
	}
	view := findNodeView(t, h.svc, c.ID)
	if view.Loaded {
		t.Fatalf("unloaded C projected as loaded")
	}
	joined := strings.Join(view.Warnings, "\n")
	if !strings.Contains(joined, "not loaded in the running core") {
		t.Fatalf("C warnings missing actionable reconfiguration reason: %v", view.Warnings)
	}
	assertLifecycleUnchanged(t, h, starts, stops, reloads)

	// Its own loaded-only round must not load C either.
	h.svc.startRoundOrigin("", originLoadedOnly)
	waitRoundIdle(t, h.svc)
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
	status, _ = h.svc.Status(ctx)
	if containsID(status.Routing.Members, c.ID) {
		t.Fatalf("loaded-only round added unloaded C: %v", status.Routing.Members)
	}

	// A subsequent retry must stay loaded-only (no reload) and keep B routing.
	if got := h.svc.retryOrigin(); got.reloadReady {
		t.Fatalf("retry origin = %+v, want no ready-core reload", got)
	}
	h.svc.mu.Lock()
	h.svc.state = StateNoAvailableNodes
	h.svc.mu.Unlock()
	h.svc.startRoundOrigin("", h.svc.retryOrigin())
	status = waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && len(r.Members) == 2
	})
	if containsID(status.Routing.Members, c.ID) {
		t.Fatalf("retry added unloaded C: %v", status.Routing.Members)
	}
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
}

// B2 regression 4: switching to sticky while the desired pool has an unloaded
// node must not reload through startRound; the selection stays on loaded nodes.
func TestRoutingSwitchStickyWithUnloadedNodeNoReload(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	c := testNode(t, "C")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()

	h.base.addNode(c)
	h.svc.NotifyPoolChanged()
	waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && strings.Contains(r.Reason.Message, "not loaded")
	})
	starts, stops, reloads := h.spy.counts()

	if _, err := h.svc.SetRoutingPolicy(ctx, RoutingPolicyRequest{Mode: core.RouteModeSticky}); err != nil {
		t.Fatalf("SetRoutingPolicy(sticky) error = %v", err)
	}
	status := waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.ConfiguredMode == core.RouteModeSticky && r.State == RouteApplyApplied
	})
	if status.Selection == nil {
		t.Fatal("sticky switch published CONNECTED with no selection")
	}
	if status.Selection.NodeID != a.ID && status.Selection.NodeID != b.ID {
		t.Fatalf("selection = %s, want a loaded node", status.Selection.NodeID)
	}
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
	policy, err := h.spy.RoutePolicy(ctx)
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if policy.Mode != core.RouteModeSticky {
		t.Fatalf("core route = %+v, want sticky", policy)
	}
	// The deferred unloaded node must also keep retry and health-failover
	// recovery loaded-only; it may not be silently loaded later.
	if h.svc.retryOrigin().reloadReady {
		t.Fatal("retry origin would reload while manual reconfiguration is pending")
	}
	if h.svc.failoverOrigin().reloadReady {
		t.Fatal("failover origin would reload while manual reconfiguration is pending")
	}
	h.svc.startRoundOrigin("", h.svc.failoverOrigin())
	waitRoundIdle(t, h.svc)
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
	status, _ = h.svc.Status(ctx)
	if status.Selection == nil || (status.Selection.NodeID != a.ID && status.Selection.NodeID != b.ID) {
		t.Fatalf("failover round selection = %+v, want a loaded node", status.Selection)
	}
}

// B2 regression 5: an explicit restart is the permitted manual reconfiguration
// that loads the new desired pool and acknowledges it.
func TestRoutingExplicitRestartLoadsUnloadedNode(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	c := testNode(t, "C")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()

	h.base.addNode(c)
	h.svc.NotifyPoolChanged()
	waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && strings.Contains(r.Reason.Message, "not loaded")
	})
	starts, _, _ := h.spy.counts()

	if _, _, err := h.svc.RestartCore(ctx, true); err != nil {
		t.Fatalf("RestartCore(restore=true) error = %v", err)
	}
	status := waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && len(r.Members) == 3
	})
	if !containsID(status.Routing.Members, c.ID) {
		t.Fatalf("explicit restart did not load C: %v", status.Routing.Members)
	}
	gotStarts, _, _ := h.spy.counts()
	if gotStarts <= starts {
		t.Fatalf("explicit restart did not start the core: %d -> %d", starts, gotStarts)
	}
	loaded := false
	for _, n := range h.core.LastConfig().Nodes {
		if n.ID == c.ID {
			loaded = true
		}
	}
	if !loaded {
		t.Fatal("explicit restart runtime config does not include C")
	}
}

// B2 late-reject hardening: the generation check and Reject are atomic under
// routeMu. A TryLock from inside Reject deterministically observes the lock.
func TestRejectLateRouteHoldsRouteMu(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := balancedHarness(t, []node.Node{a, b})
	applied := h.svc.currentEffectiveRoute()

	var held bool
	h.spy.setRejectHook(func() {
		if h.svc.routeMu.TryLock() {
			held = false
			h.svc.routeMu.Unlock()
			return
		}
		held = true
	})
	h.svc.rejectLateRouteIfCurrent(applied)
	h.spy.setRejectHook(nil)
	if !held {
		t.Fatal("rejectLateRouteIfCurrent did not hold routeMu across Reject")
	}
}

// B2 late-reject hardening: an old worker whose generation is older than the
// committed effective policy must not issue Reject at all.
func TestRejectLateRouteSkipsNewerPolicy(t *testing.T) {
	a := testNode(t, "A")
	b := testNode(t, "B")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()
	applied := h.svc.currentEffectiveRoute()
	newer := applied.Clone()
	newer.Generation = applied.Generation + 1
	if err := h.svc.applyLiveRoutePolicy(ctx, newer); err != nil {
		t.Fatalf("applyLiveRoutePolicy(newer) error = %v", err)
	}
	before := h.spy.rejectCount()
	h.svc.rejectLateRouteIfCurrent(applied)
	if got := h.spy.rejectCount(); got != before {
		t.Fatalf("old worker rejected a newer route: rejects %d -> %d", before, got)
	}
	policy, err := h.spy.RoutePolicy(ctx)
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	if policy.Generation != newer.Generation || policy.Mode != newer.Mode {
		t.Fatalf("route = %+v, want newer generation %d", policy, newer.Generation)
	}
}
