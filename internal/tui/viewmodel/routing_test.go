package viewmodel

import (
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

func TestProjectRoutingPresent(t *testing.T) {
	resp := &kurclv1.GetSnapshotResponse{
		Status: &kurclv1.DaemonStatus{
			Routing: &kurclv1.RoutingStatus{
				ConfiguredMode:      kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
				EffectiveMode:       kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
				Generation:          7,
				EffectiveGeneration: 6,
				State:               kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED,
				PinnedNodeId:        "n-pin",
				ActiveNodeId:        "",
				BalancedMemberIds:   []string{"n-a", "n-b"},
				SupportedModes: []kurclv1.RouteMode{
					kurclv1.RouteMode_ROUTE_MODE_STICKY,
					kurclv1.RouteMode_ROUTE_MODE_SINGLE,
					kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
				},
				LiveMembership:   true,
				Supported:        true,
				CapabilityReason: "live",
			},
		},
	}
	snap := Project(resp, time.Unix(0, 0))
	r := snap.Status.Routing
	if !r.Present || r.Legacy {
		t.Fatalf("routing presence/legacy = %v/%v, want present non-legacy", r.Present, r.Legacy)
	}
	if r.ConfiguredMode != RouteModeRoundRobin || r.EffectiveMode != RouteModeRoundRobin {
		t.Fatalf("modes = %s/%s", r.ConfiguredMode, r.EffectiveMode)
	}
	if r.Generation != 7 || r.EffectiveGeneration != 6 {
		t.Fatalf("generations = %d/%d", r.Generation, r.EffectiveGeneration)
	}
	if r.State != RouteApplyStateApplied {
		t.Fatalf("state = %s", r.State)
	}
	if r.PinnedID != "n-pin" || len(r.Members) != 2 || r.Members[1] != "n-b" {
		t.Fatalf("pin/members = %q %v", r.PinnedID, r.Members)
	}
	if !r.Balanced() || !r.LiveControl() {
		t.Fatalf("balanced/live = %v/%v", r.Balanced(), r.LiveControl())
	}
	if !r.LiveMembership || !r.Supported || r.CapabilityReason != "live" {
		t.Fatalf("support = %v/%v/%q", r.LiveMembership, r.Supported, r.CapabilityReason)
	}
}

func TestProjectRoutingAbsentIsLegacyStickyWithoutCapability(t *testing.T) {
	snap := Project(&kurclv1.GetSnapshotResponse{Status: &kurclv1.DaemonStatus{}}, time.Unix(0, 0))
	r := snap.Status.Routing
	if r.Present || !r.Legacy {
		t.Fatalf("present/legacy = %v/%v, want absent legacy", r.Present, r.Legacy)
	}
	if r.ConfiguredMode != RouteModeSticky || r.EffectiveMode != RouteModeSticky {
		t.Fatalf("legacy modes = %s/%s, want sticky", r.ConfiguredMode, r.EffectiveMode)
	}
	if r.Supported || r.LiveControl() || r.Balanced() {
		t.Fatalf("legacy must not claim support/balance")
	}
}

func TestProjectRoutingZeroModeIsLegacySticky(t *testing.T) {
	resp := &kurclv1.GetSnapshotResponse{Status: &kurclv1.DaemonStatus{
		Routing: &kurclv1.RoutingStatus{Supported: true},
	}}
	r := Project(resp, time.Unix(0, 0)).Status.Routing
	if !r.Present || !r.Legacy {
		t.Fatalf("present/legacy = %v/%v", r.Present, r.Legacy)
	}
	if r.ConfiguredMode != RouteModeSticky || r.EffectiveMode != RouteModeSticky {
		t.Fatalf("modes = %s/%s, want sticky", r.ConfiguredMode, r.EffectiveMode)
	}
}

func TestProjectNodeRoutingRolesIndependentOfActive(t *testing.T) {
	resp := &kurclv1.GetSnapshotResponse{
		Status: &kurclv1.DaemonStatus{Selection: &kurclv1.Selection{NodeId: "n-a"}},
		Nodes: []*kurclv1.NodeSummary{
			{Id: "n-a", Name: "A", BalancedMember: true, Pinned: true},
			{Id: "n-b", Name: "B", BalancedMember: false, Pinned: true},
		},
	}
	snap := Project(resp, time.Unix(0, 0))
	a, _ := snap.Node("n-a")
	if !a.BalancedMember || !a.Pinned || !a.Active {
		t.Fatalf("n-a roles = balanced:%v pinned:%v active:%v", a.BalancedMember, a.Pinned, a.Active)
	}
	b, _ := snap.Node("n-b")
	if b.BalancedMember || !b.Pinned || b.Active {
		t.Fatalf("n-b roles = balanced:%v pinned:%v active:%v", b.BalancedMember, b.Pinned, b.Active)
	}
}

func TestProjectBalancedSnapshotHasNoFakeActiveSelection(t *testing.T) {
	resp := &kurclv1.GetSnapshotResponse{
		Status: &kurclv1.DaemonStatus{
			Selection: &kurclv1.Selection{NodeId: ""},
			Routing: &kurclv1.RoutingStatus{
				ConfiguredMode:    kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
				EffectiveMode:     kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN,
				BalancedMemberIds: []string{"n-a", "n-b"},
				Supported:         true,
			},
		},
		Nodes: []*kurclv1.NodeSummary{{Id: "n-a", Name: "A", Active: true}},
	}
	snap := Project(resp, time.Unix(0, 0))
	if snap.ActiveNodeID() != "" {
		t.Fatalf("balanced snapshot fabricated active id %q", snap.ActiveNodeID())
	}
	n, _ := snap.Node("n-a")
	if n.Active {
		t.Fatal("balanced node projected as active")
	}
}
