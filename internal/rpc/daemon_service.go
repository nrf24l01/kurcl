package rpc

import (
	"context"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

type daemonServer struct {
	kurclv1.UnimplementedDaemonServiceServer
	deps contract.Dependencies
}

func (s *daemonServer) GetStatus(ctx context.Context, _ *kurclv1.GetStatusRequest) (*kurclv1.GetStatusResponse, error) {
	status, err := s.deps.Daemon.Status(ctx)
	if err != nil {
		return nil, statusError(ctx, "DaemonService.GetStatus", err)
	}
	return &kurclv1.GetStatusResponse{Status: statusToProto(status)}, nil
}

func (s *daemonServer) GetSnapshot(ctx context.Context, _ *kurclv1.GetSnapshotRequest) (*kurclv1.GetSnapshotResponse, error) {
	snapshot, err := s.deps.Daemon.Snapshot(ctx)
	if err != nil {
		return nil, statusError(ctx, "DaemonService.GetSnapshot", err)
	}
	return snapshotToProto(snapshot), nil
}

func (s *daemonServer) Connect(ctx context.Context, _ *kurclv1.ConnectRequest) (*kurclv1.ConnectResponse, error) {
	status, err := s.deps.Daemon.Connect(ctx)
	if err != nil {
		return nil, statusError(ctx, "DaemonService.Connect", err)
	}
	return &kurclv1.ConnectResponse{
		DesiredConnectivity: desiredToProto(status.Desired),
		Status:              statusToProto(status),
	}, nil
}

func (s *daemonServer) Disconnect(ctx context.Context, _ *kurclv1.DisconnectRequest) (*kurclv1.DisconnectResponse, error) {
	status, err := s.deps.Daemon.Disconnect(ctx)
	if err != nil {
		return nil, statusError(ctx, "DaemonService.Disconnect", err)
	}
	return &kurclv1.DisconnectResponse{
		DesiredConnectivity: desiredToProto(status.Desired),
		Status:              statusToProto(status),
	}, nil
}

func (s *daemonServer) Reconnect(ctx context.Context, req *kurclv1.ReconnectRequest) (*kurclv1.ReconnectResponse, error) {
	status, err := s.deps.Daemon.Reconnect(ctx, req.GetNodeId())
	if err != nil {
		return nil, statusError(ctx, "DaemonService.Reconnect", err)
	}
	return &kurclv1.ReconnectResponse{Status: statusToProto(status)}, nil
}
