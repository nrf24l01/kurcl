package fixtures

import (
	"context"
	"errors"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
)

func TestFixtureRoutingAPIDeterministicSingleAndBalanced(t *testing.T) {
	clock := FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	c := NewClient(MustLookup(F01), clock)
	ctx := context.Background()

	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r := snap.GetStatus().GetRouting(); !r.GetSupported() || r.GetConfiguredMode() != kurclv1.RouteMode_ROUTE_MODE_STICKY {
		t.Fatalf("initial routing = %+v", r)
	}

	expected := uint64(1)
	pin := "n-fi-3-alt"
	resp, err := c.SetRoutingPolicy(ctx, &kurclv1.SetRoutingPolicyRequest{
		Mode:               kurclv1.RouteMode_ROUTE_MODE_SINGLE,
		PinnedNodeId:       &pin,
		ExpectedGeneration: &expected,
	})
	if err != nil {
		t.Fatalf("single apply: %v", err)
	}
	r := resp.GetRouting()
	if r.GetConfiguredMode() != kurclv1.RouteMode_ROUTE_MODE_SINGLE || r.GetPinnedNodeId() != pin || r.GetActiveNodeId() != pin {
		t.Fatalf("single routing = %+v", r)
	}
	if r.GetGeneration() != 2 {
		t.Fatalf("generation = %d, want 2", r.GetGeneration())
	}
	if r.GetState() != kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED {
		t.Fatalf("state = %v, want APPLIED", r.GetState())
	}
	updated, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if updated.GetStatus().GetSelection().GetNodeId() != pin {
		t.Fatalf("selection = %q, want pin", updated.GetStatus().GetSelection().GetNodeId())
	}
	for _, n := range updated.GetNodes() {
		if n.GetPinned() != (n.GetId() == pin) {
			t.Fatalf("node %s pinned = %v", n.GetId(), n.GetPinned())
		}
	}

	expected = 2
	resp, err = c.SetRoutingPolicy(ctx, &kurclv1.SetRoutingPolicyRequest{
		Mode:               kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
		ExpectedGeneration: &expected,
	})
	if err != nil {
		t.Fatalf("balanced apply: %v", err)
	}
	r = resp.GetRouting()
	if r.GetConfiguredMode() != kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN || r.GetPinnedNodeId() != "" || r.GetActiveNodeId() != "" {
		t.Fatalf("balanced routing = %+v", r)
	}
	if len(r.GetBalancedMemberIds()) == 0 {
		t.Fatal("balanced members are empty")
	}
	updated, err = c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if updated.GetStatus().GetSelection().GetNodeId() != "" {
		t.Fatalf("balanced selection = %q, want none", updated.GetStatus().GetSelection().GetNodeId())
	}
	members := 0
	for _, n := range updated.GetNodes() {
		if n.GetBalancedMember() {
			members++
		}
		if n.GetActive() {
			t.Fatalf("balanced node %s is active", n.GetId())
		}
		if n.GetPinned() {
			t.Fatalf("balanced node %s is pinned", n.GetId())
		}
	}
	if members != len(r.GetBalancedMemberIds()) {
		t.Fatalf("member flags = %d, want %d", members, len(r.GetBalancedMemberIds()))
	}

	calls := c.RoutingCalls()
	if len(calls) != 2 || calls[0].GetMode() != kurclv1.RouteMode_ROUTE_MODE_SINGLE || calls[1].GetMode() != kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN {
		t.Fatalf("routing calls = %+v", calls)
	}
}

func TestFixtureRoutingStaleCASAndDisconnectedInactive(t *testing.T) {
	clock := FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	c := NewClient(MustLookup(F01), clock)
	ctx := context.Background()

	expected := uint64(1)
	if _, err := c.SetRoutingPolicy(ctx, &kurclv1.SetRoutingPolicyRequest{
		Mode: kurclv1.RouteMode_ROUTE_MODE_STICKY, ExpectedGeneration: &expected,
	}); err != nil {
		t.Fatal(err)
	}
	// Reusing the old generation must be a typed stale conflict, not a silent
	// success and not a newer policy.
	if _, err := c.SetRoutingPolicy(ctx, &kurclv1.SetRoutingPolicyRequest{
		Mode: kurclv1.RouteMode_ROUTE_MODE_STICKY, ExpectedGeneration: &expected,
	}); err == nil || !errors.Is(err, client.ErrResyncRequired) {
		t.Fatalf("stale error = %v, want resync", err)
	}

	disconnected := NewClient(MustLookup(F12), clock)
	resp, err := disconnected.SetRoutingPolicy(ctx, &kurclv1.SetRoutingPolicyRequest{
		Mode: kurclv1.RouteMode_ROUTE_MODE_SINGLE, PinnedNodeId: strPtr("n-fi-3-main"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetRouting().GetState() != kurclv1.RouteApplyState_ROUTE_APPLY_STATE_INACTIVE {
		t.Fatalf("disconnected state = %v, want INACTIVE", resp.GetRouting().GetState())
	}
	if disconnected.Calls()[len(disconnected.Calls())-1] != "SetRoutingPolicy" {
		t.Fatalf("fixture did not record the routing call: %v", disconnected.Calls())
	}
}

func TestFixtureRoutingRejectsInvalidPin(t *testing.T) {
	clock := FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	c := NewClient(MustLookup(F01), clock)
	_, err := c.SetRoutingPolicy(context.Background(), &kurclv1.SetRoutingPolicyRequest{
		Mode: kurclv1.RouteMode_ROUTE_MODE_SINGLE, PinnedNodeId: strPtr("n-ch-2"),
	})
	if err == nil {
		t.Fatal("disabled pin was accepted")
	}
}

func strPtr(s string) *string { return &s }
