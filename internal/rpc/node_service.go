package rpc

import (
	"context"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

type nodeServer struct {
	kurclv1.UnimplementedNodeServiceServer
	deps contract.Dependencies
}

func (s *nodeServer) List(ctx context.Context, req *kurclv1.ListNodesRequest) (*kurclv1.ListNodesResponse, error) {
	nodes, err := s.deps.Nodes.ListNodes(ctx, contract.ListNodesOptions{
		IncludeDisabled: req.GetIncludeDisabled(),
		Search:          req.GetSearch(),
		SubscriptionID:  req.GetSubscriptionId(),
	})
	if err != nil {
		return nil, statusError(ctx, "NodeService.List", err)
	}
	response := &kurclv1.ListNodesResponse{Nodes: make([]*kurclv1.NodeSummary, 0, len(nodes))}
	for _, n := range nodes {
		response.Nodes = append(response.Nodes, nodeSummaryToProto(n))
	}
	return response, nil
}

func (s *nodeServer) Get(ctx context.Context, req *kurclv1.GetNodeRequest) (*kurclv1.GetNodeResponse, error) {
	if req.GetNodeId() == "" {
		return nil, invalidArgument(ctx, "NodeService.Get", "node_id is required")
	}
	n, err := s.deps.Nodes.GetNode(ctx, req.GetNodeId())
	if err != nil {
		return nil, statusError(ctx, "NodeService.Get", err)
	}
	return &kurclv1.GetNodeResponse{Node: nodeDetailToProto(n)}, nil
}

func (s *nodeServer) Add(ctx context.Context, req *kurclv1.AddNodeRequest) (*kurclv1.AddNodeResponse, error) {
	if req.GetUri() == "" {
		return nil, invalidArgument(ctx, "NodeService.Add", "uri is required")
	}
	n, _, err := s.deps.Nodes.AddNode(ctx, req.GetUri())
	if err != nil {
		return nil, statusError(ctx, "NodeService.Add", err)
	}
	return &kurclv1.AddNodeResponse{Node: nodeSummaryToProto(n)}, nil
}

func (s *nodeServer) Select(ctx context.Context, req *kurclv1.SelectNodeRequest) (*kurclv1.SelectNodeResponse, error) {
	if req.GetNodeId() == "" {
		return nil, invalidArgument(ctx, "NodeService.Select", "node_id is required")
	}
	status, err := s.deps.Nodes.SelectNode(ctx, req.GetNodeId())
	if err != nil {
		return nil, statusError(ctx, "NodeService.Select", err)
	}
	return &kurclv1.SelectNodeResponse{Status: statusToProto(status)}, nil
}

func (s *nodeServer) Enable(ctx context.Context, req *kurclv1.EnableNodeRequest) (*kurclv1.EnableNodeResponse, error) {
	if req.GetNodeId() == "" {
		return nil, invalidArgument(ctx, "NodeService.Enable", "node_id is required")
	}
	n, err := s.deps.Nodes.EnableNode(ctx, req.GetNodeId())
	if err != nil {
		return nil, statusError(ctx, "NodeService.Enable", err)
	}
	return &kurclv1.EnableNodeResponse{Node: nodeSummaryToProto(n)}, nil
}

func (s *nodeServer) Disable(ctx context.Context, req *kurclv1.DisableNodeRequest) (*kurclv1.DisableNodeResponse, error) {
	if req.GetNodeId() == "" {
		return nil, invalidArgument(ctx, "NodeService.Disable", "node_id is required")
	}
	n, err := s.deps.Nodes.DisableNode(ctx, req.GetNodeId())
	if err != nil {
		return nil, statusError(ctx, "NodeService.Disable", err)
	}
	return &kurclv1.DisableNodeResponse{Node: nodeSummaryToProto(n)}, nil
}

func (s *nodeServer) Test(req *kurclv1.TestNodesRequest, stream kurclv1.NodeService_TestServer) error {
	ctx := stream.Context()
	if req.GetNodeId() == "" && !req.GetAll() {
		return invalidArgument(ctx, "NodeService.Test", "one of node_id or all is required")
	}
	checks := make([]core.ProbeKind, 0, len(req.GetChecks()))
	for _, check := range req.GetChecks() {
		kind, err := checkFromProto(check)
		if err != nil {
			return invalidArgument(ctx, "NodeService.Test", err.Error())
		}
		if kind == "" {
			return invalidArgument(ctx, "NodeService.Test", "check type must not be unspecified")
		}
		checks = append(checks, kind)
	}

	request := contract.TestRequest{NodeID: req.GetNodeId(), All: req.GetAll(), Checks: checks, OperationID: req.GetOperationId()}
	var lastProgress contract.Progress
	done := false
	emit := func(event contract.TestEvent) error {
		if event.Progress.Completed > lastProgress.Completed || event.Progress.Total > lastProgress.Total {
			lastProgress = event.Progress
		}
		if event.Done {
			done = true
		}
		return stream.Send(testEventToProto(event))
	}
	if err := s.deps.Nodes.TestNodes(ctx, request, emit); err != nil {
		return statusError(ctx, "NodeService.Test", err)
	}
	if !done {
		return emit(contract.TestEvent{Progress: lastProgress, Done: true})
	}
	return nil
}

// Diagnose streams a direct endpoint/SNI diagnostic for one stored node. The
// request carries only a node ID; URL, address, port, executable, CA and flags
// can never be supplied by a client. A daemon without the optional capability
// returns a typed Unimplemented error instead of a fabricated success.
func (s *nodeServer) Diagnose(req *kurclv1.DiagnoseEndpointRequest, stream kurclv1.NodeService_DiagnoseServer) error {
	ctx := stream.Context()
	if req.GetNodeId() == "" {
		return invalidArgument(ctx, "NodeService.Diagnose", "node_id is required")
	}
	if s.deps.EndpointDiagnostics == nil {
		return unsupportedError(ctx, "NodeService.Diagnose", "endpoint diagnostics")
	}
	emit := func(event contract.EndpointDiagnosticEvent) error {
		return stream.Send(endpointDiagnosticEventToProto(event))
	}
	if err := s.deps.EndpointDiagnostics.DiagnoseEndpoint(ctx, req.GetNodeId(), emit); err != nil {
		return statusError(ctx, "NodeService.Diagnose", err)
	}
	return nil
}
