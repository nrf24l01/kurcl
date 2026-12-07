package rpc_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/rpc"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/rpc/rpctest"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/pkg/client"
)

func TestSetRoutingPolicyForwardsTypedModePinAndCAS(t *testing.T) {
	fake := rpctest.New()
	var got contract.SetRoutingPolicyRequest
	fake.RoutingFunc = func(_ context.Context, req contract.SetRoutingPolicyRequest) (contract.Status, error) {
		got = req
		status := fake.StatusValue
		status.State = contract.DaemonConnected
		status.Routing = contract.RoutingStatus{
			ConfiguredMode:      req.Mode,
			EffectiveMode:       req.Mode,
			Generation:          9,
			EffectiveGeneration: 9,
			State:               contract.RouteApplyApplied,
			PinnedID:            *req.PinnedID,
			ActiveID:            *req.PinnedID,
			SupportedModes:      []core.RouteMode{core.RouteModeSticky, core.RouteModeSingle, core.RouteModeRoundRobin},
			LiveMembership:      true,
			Supported:           true,
		}
		return status, nil
	}
	cl, _ := setup(t, fake)

	mode := kurclv1.RouteMode_ROUTE_MODE_SINGLE
	pin := "node-a"
	expected := uint64(7)
	response, err := cl.SetRoutingPolicy(context.Background(), &kurclv1.SetRoutingPolicyRequest{
		Mode:               mode,
		PinnedNodeId:       &pin,
		ExpectedGeneration: &expected,
	})
	if err != nil {
		t.Fatalf("SetRoutingPolicy: %v", err)
	}
	if got.Mode != core.RouteModeSingle || got.PinnedID == nil || *got.PinnedID != pin {
		t.Fatalf("forwarded request = %+v", got)
	}
	if got.ExpectedGeneration == nil || *got.ExpectedGeneration != expected {
		t.Fatalf("forwarded expected generation = %+v", got.ExpectedGeneration)
	}
	routing := response.GetRouting()
	if routing.GetConfiguredMode() != mode || routing.GetPinnedNodeId() != pin || routing.GetActiveNodeId() != pin {
		t.Fatalf("response routing = %+v", routing)
	}
	if routing.GetGeneration() != 9 || routing.GetState() != kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED {
		t.Fatalf("response generation/state = %d/%v", routing.GetGeneration(), routing.GetState())
	}
	if len(routing.GetSupportedModes()) != 3 || !routing.GetLiveMembership() {
		t.Fatalf("response capability = %+v", routing)
	}
}

func TestSetRoutingPolicyRejectsUnspecifiedMode(t *testing.T) {
	fake := rpctest.New()
	cl, _ := setup(t, fake)
	_, err := cl.SetRoutingPolicy(context.Background(), &kurclv1.SetRoutingPolicyRequest{})
	requireDiagnosticRPCError(t, err, codes.InvalidArgument)
	if fake.CallCount("SetRoutingPolicy") != 0 {
		t.Fatal("unspecified mode reached the routing dependency")
	}
}

func TestSetRoutingPolicyStaleCASMapsConflict(t *testing.T) {
	fake := rpctest.New()
	fake.RoutingFunc = func(context.Context, contract.SetRoutingPolicyRequest) (contract.Status, error) {
		return contract.Status{}, storage.ErrRevisionConflict
	}
	cl, _ := setup(t, fake)
	pin := "node-a"
	_, err := cl.SetRoutingPolicy(context.Background(), &kurclv1.SetRoutingPolicyRequest{
		Mode:         kurclv1.RouteMode_ROUTE_MODE_SINGLE,
		PinnedNodeId: &pin,
	})
	requireDiagnosticRPCError(t, err, codes.Aborted)
}

func TestLegacyZeroRoutingProjectsSticky(t *testing.T) {
	fake := rpctest.New()
	cl, _ := setup(t, fake)
	status, err := cl.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	routing := status.GetRouting()
	if routing.GetConfiguredMode() != kurclv1.RouteMode_ROUTE_MODE_STICKY ||
		routing.GetEffectiveMode() != kurclv1.RouteMode_ROUTE_MODE_STICKY {
		t.Fatalf("legacy routing projection = %+v, want sticky", routing)
	}
}

func TestNodeSummaryExposesBalancedAndPinSeparately(t *testing.T) {
	fake := rpctest.New()
	n := testNode(t)
	fake.NodesValue = []contract.Node{{
		Node:           n,
		BalancedMember: true,
		Pinned:         true,
		Active:         false,
	}}
	cl, _ := setup(t, fake)
	response, err := cl.GetNode(context.Background(), string(n.ID))
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	summary := response.GetNode().GetSummary()
	if !summary.GetBalancedMember() || !summary.GetPinned() || summary.GetActive() {
		t.Fatalf("node routing projection = balanced:%v pinned:%v active:%v",
			summary.GetBalancedMember(), summary.GetPinned(), summary.GetActive())
	}
}

func TestSetRoutingPolicyNilDependencyIsUnimplemented(t *testing.T) {
	fake := rpctest.New()
	deps := fake.Dependencies()
	deps.Routing = nil
	dir := t.TempDir()
	socketPath := dir + "/daemon.sock"
	server, err := rpc.New(rpc.Config{SocketPath: socketPath, Dependencies: deps})
	if err != nil {
		t.Fatalf("rpc.New: %v", err)
	}
	if err := server.Start(); err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Stop(ctx)
	})
	cl := startClient(t, socketPath)
	_, err = cl.SetRoutingPolicy(context.Background(), &kurclv1.SetRoutingPolicyRequest{
		Mode: kurclv1.RouteMode_ROUTE_MODE_STICKY,
	})
	var rpcErr *client.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.GRPCCode != codes.Unimplemented {
		t.Fatalf("error = %v, want Unimplemented", err)
	}
}
