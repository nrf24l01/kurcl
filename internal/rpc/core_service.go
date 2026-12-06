package rpc

import (
	"context"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

type coreServer struct {
	kurclv1.UnimplementedCoreServiceServer
	deps contract.Dependencies
}

func (s *coreServer) Status(ctx context.Context, _ *kurclv1.GetCoreStatusRequest) (*kurclv1.GetCoreStatusResponse, error) {
	status, capabilities, err := s.deps.Core.GetCoreStatus(ctx)
	if err != nil {
		return nil, statusError(ctx, "CoreService.Status", err)
	}
	diagnostics, _ := s.deps.Core.GetCoreDiagnostics(ctx)
	return &kurclv1.GetCoreStatusResponse{
		Status:       coreStatusToProto(coreStatusFromDomain(status)),
		Capabilities: capabilitiesToProtoWithDiagnostics(capabilities, diagnostics),
	}, nil
}

func (s *coreServer) Version(ctx context.Context, _ *kurclv1.GetCoreVersionRequest) (*kurclv1.GetCoreVersionResponse, error) {
	coreID, version, err := s.deps.Core.GetCoreVersion(ctx)
	if err != nil {
		return nil, statusError(ctx, "CoreService.Version", err)
	}
	return &kurclv1.GetCoreVersionResponse{CoreId: coreID, Version: version}, nil
}

func (s *coreServer) Capabilities(ctx context.Context, _ *kurclv1.GetCoreCapabilitiesRequest) (*kurclv1.GetCoreCapabilitiesResponse, error) {
	coreID, version, capabilities, err := s.deps.Core.GetCoreCapabilities(ctx)
	if err != nil {
		return nil, statusError(ctx, "CoreService.Capabilities", err)
	}
	diagnostics, _ := s.deps.Core.GetCoreDiagnostics(ctx)
	return &kurclv1.GetCoreCapabilitiesResponse{
		CoreId:       coreID,
		Version:      version,
		Capabilities: capabilitiesToProtoWithDiagnostics(capabilities, diagnostics),
	}, nil
}

func (s *coreServer) GetDiagnostics(ctx context.Context, _ *kurclv1.GetCoreDiagnosticsRequest) (*kurclv1.GetCoreDiagnosticsResponse, error) {
	diagnostics, err := s.deps.Core.GetCoreDiagnostics(ctx)
	if err != nil {
		return nil, statusError(ctx, "CoreService.GetDiagnostics", err)
	}
	return &kurclv1.GetCoreDiagnosticsResponse{Diagnostics: diagnosticsToProto(diagnostics)}, nil
}

func (s *coreServer) Restart(ctx context.Context, req *kurclv1.RestartCoreRequest) (*kurclv1.RestartCoreResponse, error) {
	status, daemonStatus, err := s.deps.Core.RestartCore(ctx, req.GetRestoreConnectivity())
	if err != nil {
		return nil, statusError(ctx, "CoreService.Restart", err)
	}
	return &kurclv1.RestartCoreResponse{
		Status: coreStatusToProto(coreStatusFromDomain(status)),
		Daemon: statusToProto(daemonStatus),
	}, nil
}

func coreStatusFromDomain(status core.Status) contract.CoreStatus {
	return contract.CoreStatus{
		ID:        status.CoreID,
		Version:   status.Version,
		State:     status.State,
		Listeners: append([]core.ListenerStatus(nil), status.Listeners...),
		Since:     status.Since,
		LastError: status.LastError,
	}
}
