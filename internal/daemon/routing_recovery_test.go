package daemon

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

func TestRoutingAutomaticRecoveryCannotInheritLifecyclePermission(t *testing.T) {
	for _, mode := range []core.RouteMode{core.RouteModeSticky, core.RouteModeSingle, core.RouteModeRoundRobin} {
		for _, deferred := range []bool{false, true} {
			s := &Service{
				routeConfigured: core.RoutePolicy{Mode: mode},
				roundOrigin:     originBaseline, state: StateCoreError,
				deferredReconfig: deferred,
			}
			want := originLoadedOnly
			if mode == core.RouteModeSticky && !deferred {
				want = originBaseline
			}
			if got := s.retryOrigin(); got != want {
				t.Errorf("retry mode=%s deferred=%t: %+v, want %+v", mode, deferred, got, want)
			}
			if got := s.failoverOrigin(); got != want {
				t.Errorf("failover mode=%s deferred=%t: %+v, want %+v", mode, deferred, got, want)
			}
		}
	}
}

func TestRoutingDeferredBalancedRetryCannotStartStoppedCore(t *testing.T) {
	a, b, c := testNode(t, "A"), testNode(t, "B"), testNode(t, "C")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()
	h.base.addNode(c)
	h.svc.NotifyPoolChanged()
	waitRouting(t, h.svc, func(r RoutingStatus) bool {
		return r.State == RouteApplyApplied && strings.Contains(r.Reason.Message, "not loaded")
	})
	waitRoundIdle(t, h.svc)
	// Stop the fixture core explicitly to model an exit. Preserve the earlier
	// explicit-connect origin: an automatic retry must not inherit its budget.
	if err := h.spy.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	starts, stops, reloads := h.spy.counts()
	if err := h.svc.submit(ctx, func(context.Context) {
		h.svc.mu.Lock()
		h.svc.roundOrigin = originBaseline
		h.svc.state = StateCoreError
		h.svc.mu.Unlock()
		h.svc.startRoundOrigin("", h.svc.retryOrigin())
	}); err != nil {
		t.Fatal(err)
	}
	waitRoundIdle(t, h.svc)
	gotStarts, gotStops, gotReloads := h.spy.counts()
	// The invariant under test is that an automatic retry never starts or
	// reloads the core (which is what would silently load deferred C). A Stop is
	// permitted: the core was stopped behind the daemon's back, so a concurrent
	// local health fault legitimately re-asserts fail-closed on an already
	// stopped core.
	if gotStarts != starts {
		t.Fatalf("automatic retry started the stopped core: starts %d->%d", starts, gotStarts)
	}
	if gotReloads != reloads {
		t.Fatalf("automatic retry reloaded the core: reloads %d->%d", reloads, gotReloads)
	}
	if gotStops < stops {
		t.Fatalf("stop counter went backwards: %d->%d", stops, gotStops)
	}
	if findNodeView(t, h.svc, c.ID).Loaded {
		t.Fatal("automatic retry loaded deferred C")
	}
}

func TestRoutingLastBalancedMemberDisabledPublishesEmptyRejectedPolicy(t *testing.T) {
	a := testNode(t, "A")
	h := balancedHarness(t, []node.Node{a})
	ctx := context.Background()
	starts, stops, reloads := h.spy.counts()
	if err := h.base.SetNodeEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	h.svc.NotifyPoolChanged()
	status := h.waitState(t, StateNoAvailableNodes)
	if status.Routing.State != RouteApplyRejected || len(status.Routing.Members) != 0 {
		t.Fatalf("disabled last member leaves stale routing status: %+v", status.Routing)
	}
	policy, err := h.spy.RoutePolicy(ctx)
	if err != nil || len(policy.Members) != 0 {
		t.Fatalf("effective policy after final disable = %+v, %v; want empty", policy, err)
	}
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
}

func TestRoutingFailedMemberShrinkRejectsInsteadOfRestoringDisabledMember(t *testing.T) {
	a, b := testNode(t, "A"), testNode(t, "B")
	h := balancedHarness(t, []node.Node{a, b})
	ctx := context.Background()
	starts, stops, reloads := h.spy.counts()
	rejects := h.spy.rejectCount()
	var rejectedBeforeApply atomic.Bool
	h.spy.setRejectHook(func() {
		h.spy.mu.Lock()
		pendingFailure := h.spy.failNextRoute
		h.spy.mu.Unlock()
		if pendingFailure {
			rejectedBeforeApply.Store(true)
		}
	})
	var status Status
	if err := h.svc.submit(ctx, func(opCtx context.Context) {
		h.spy.mu.Lock()
		h.spy.failNextRoute = true
		h.spy.mu.Unlock()
		if err := h.base.SetNodeEnabled(opCtx, a.ID, false); err != nil {
			t.Error(err)
			return
		}
		h.svc.handleMembershipChanged(opCtx)
		status, _ = h.svc.Status(opCtx)
	}); err != nil {
		t.Fatal(err)
	}
	if !rejectedBeforeApply.Load() || h.spy.rejectCount() <= rejects {
		t.Fatal("failed shrink could restore routing through a disabled member instead of remaining rejected")
	}
	if status.State == StateConnected || status.Routing.State != RouteApplyRejected {
		t.Fatalf("failed shrink reports connected or applied: %+v", status)
	}
	assertLifecycleUnchanged(t, h, starts, stops, reloads)
}
