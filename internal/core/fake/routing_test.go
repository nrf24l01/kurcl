package fake_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
)

var _ core.RoutingController = (*fake.Core)(nil)

func startRoutingFake(t *testing.T) (*fake.Core, node.Node, node.Node) {
	t.Helper()
	coreImpl := fake.New(fake.Config{ID: "fake"})
	a := testNode(t, "A", "a.example")
	b := testNode(t, "B", "b.example")
	if err := coreImpl.Start(context.Background(), core.RuntimeConfig{Generation: 1, Nodes: []node.Node{a, b}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	return coreImpl, a, b
}

func TestFakeRoutePolicyModes(t *testing.T) {
	ctx := context.Background()
	coreImpl, a, b := startRoutingFake(t)
	if caps, err := coreImpl.Capabilities(ctx); err != nil || !caps.Routing.Supported || !caps.Routing.LiveMembership {
		t.Fatalf("Capabilities().Routing = %+v, %v", caps.Routing, err)
	}

	balanced := core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID, b.ID}, Generation: 2}
	if err := coreImpl.SetRoutePolicy(ctx, balanced); err != nil {
		t.Fatalf("SetRoutePolicy(round-robin) error = %v", err)
	}
	got, err := coreImpl.RoutePolicy(ctx)
	if err != nil || got.Mode != core.RouteModeRoundRobin || len(got.Members) != 2 || got.Generation != 2 {
		t.Fatalf("RoutePolicy() = %+v, %v", got, err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() while balanced error = %v, want ErrNoSelection", err)
	}
	if err := coreImpl.Select(ctx, a.ID); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Select() while balanced error = %v, want ErrUnsupported", err)
	}

	single := core.RoutePolicy{Mode: core.RouteModeSingle, PinnedID: b.ID, Generation: 3}
	if err := coreImpl.SetRoutePolicy(ctx, single); err != nil {
		t.Fatalf("SetRoutePolicy(single) error = %v", err)
	}
	selection, err := coreImpl.Selected(ctx)
	if err != nil || selection.NodeID != b.ID {
		t.Fatalf("Selected() = %+v, %v, want B", selection, err)
	}
	if err := coreImpl.Select(ctx, a.ID); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Select(other) while pinned error = %v, want ErrUnsupported", err)
	}

	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeSticky, Generation: 4}); err != nil {
		t.Fatalf("SetRoutePolicy(sticky) error = %v", err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after sticky error = %v, want ErrNoSelection", err)
	}
	if err := coreImpl.Select(ctx, a.ID); err != nil {
		t.Fatalf("Select() in sticky mode error = %v", err)
	}
}

func TestFakeRoutePolicyGenerationAndMembership(t *testing.T) {
	ctx := context.Background()
	coreImpl, a, b := startRoutingFake(t)
	base := core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID}, Generation: 5}
	if err := coreImpl.SetRoutePolicy(ctx, base); err != nil {
		t.Fatalf("SetRoutePolicy() error = %v", err)
	}
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{b.ID}, Generation: 4}); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("stale SetRoutePolicy() error = %v, want ErrInvalidConfig", err)
	}
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{b.ID}, Generation: 5}); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("conflicting SetRoutePolicy() error = %v, want ErrInvalidConfig", err)
	}
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{"missing"}, Generation: 6}); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("missing member SetRoutePolicy() error = %v, want ErrInvalidConfig", err)
	}
	got, err := coreImpl.RoutePolicy(ctx)
	if err != nil || len(got.Members) != 1 || got.Members[0] != a.ID {
		t.Fatalf("RoutePolicy() = %+v, %v", got, err)
	}
}

func TestFakeRoutePolicyFailureHooksAndCapability(t *testing.T) {
	ctx := context.Background()
	coreImpl, a, _ := startRoutingFake(t)

	failure := core.NewError(core.ErrorKindUnavailable, "SetRoutePolicy", nil, "injected")
	coreImpl.SetRoutePolicyError(failure)
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeSingle, PinnedID: a.ID}); !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("SetRoutePolicy() error = %v, want injected ErrUnavailable", err)
	}
	coreImpl.SetRoutePolicyError(nil)
	coreImpl.SetRoutePolicyReadError(failure)
	if _, err := coreImpl.RoutePolicy(ctx); !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("RoutePolicy() error = %v, want injected ErrUnavailable", err)
	}
	coreImpl.SetRoutePolicyReadError(nil)

	unsupported := fake.New(fake.Config{
		ID:      "fake",
		Routing: &core.RoutingCapability{Supported: false, Reason: "test-only unsupported"},
	})
	if err := unsupported.Start(ctx, core.RuntimeConfig{Nodes: []node.Node{a}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := unsupported.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeSingle, PinnedID: a.ID}); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("unsupported SetRoutePolicy() error = %v, want ErrUnsupported", err)
	}
	if _, err := unsupported.RoutePolicy(ctx); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("unsupported RoutePolicy() error = %v, want ErrUnsupported", err)
	}
}

func TestFakeRoutePolicyReadbackIsDeepCopy(t *testing.T) {
	ctx := context.Background()
	coreImpl, a, b := startRoutingFake(t)
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{a.ID, b.ID}}); err != nil {
		t.Fatalf("SetRoutePolicy() error = %v", err)
	}
	got, err := coreImpl.RoutePolicy(ctx)
	if err != nil {
		t.Fatalf("RoutePolicy() error = %v", err)
	}
	got.Members[0] = "mutated"
	again, err := coreImpl.RoutePolicy(ctx)
	if err != nil || again.Members[0] != a.ID {
		t.Fatalf("RoutePolicy() shares state: %+v, %v", again, err)
	}
}
