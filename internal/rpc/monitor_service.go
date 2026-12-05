package rpc

import (
	"log/slog"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

type monitorServer struct {
	kurclv1.UnimplementedMonitorServiceServer
	deps   contract.Dependencies
	logger *slog.Logger
}

func (s *monitorServer) WatchEvents(req *kurclv1.WatchEventsRequest, stream kurclv1.MonitorService_WatchEventsServer) error {
	ctx := stream.Context()
	after := contract.EventCursor{}
	if req.GetAfter() != nil {
		after = contract.EventCursor{
			Sequence:   req.GetAfter().GetSequence(),
			SnapshotID: req.GetAfter().GetSnapshotId(),
		}
	}
	events, err := s.deps.Monitor.WatchEvents(ctx, after, req.GetMaxReplay())
	if err != nil {
		return statusError(ctx, "MonitorService.WatchEvents", err)
	}

	expected := after.Sequence + 1
	lastForwarded := after.Sequence
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-events:
			if !ok {
				return nil
			}
			if event.Kind == contract.EventResyncRequired {
				if event.Sequence != 0 && event.Sequence <= lastForwarded {
					continue
				}
				message, convErr := eventToProto(event)
				if convErr != nil {
					return statusError(ctx, "MonitorService.WatchEvents", convErr)
				}
				if sendErr := stream.Send(message); sendErr != nil {
					return sendErr
				}
				if event.Sequence > lastForwarded {
					lastForwarded = event.Sequence
				}
				expected = lastForwarded + 1
				continue
			}
			if event.Sequence == 0 || event.Sequence <= lastForwarded {
				continue
			}
			if event.Sequence > expected {
				// The backend could not replay every event. Tell the client to
				// resnapshot instead of silently skipping state changes.
				resync := contract.Event{
					Sequence:   event.Sequence,
					At:         event.At,
					SnapshotID: event.SnapshotID,
					Kind:       contract.EventResyncRequired,
					Resync: &contract.ResyncRequired{
						Reason: "event sequence gap",
						Latest: contract.EventCursor{
							Sequence:   event.Sequence,
							SnapshotID: event.SnapshotID,
						},
					},
				}
				message, convErr := eventToProto(resync)
				if convErr != nil {
					return statusError(ctx, "MonitorService.WatchEvents", convErr)
				}
				if sendErr := stream.Send(message); sendErr != nil {
					return sendErr
				}
				lastForwarded = event.Sequence
				expected = event.Sequence + 1
				continue
			}
			message, convErr := eventToProto(event)
			if convErr != nil {
				return statusError(ctx, "MonitorService.WatchEvents", convErr)
			}
			if sendErr := stream.Send(message); sendErr != nil {
				return sendErr
			}
			lastForwarded = event.Sequence
			expected = event.Sequence + 1
		}
	}
}

func (s *monitorServer) WatchTraffic(req *kurclv1.WatchTrafficRequest, stream kurclv1.MonitorService_WatchTrafficServer) error {
	ctx := stream.Context()
	capabilities, err := s.deps.Monitor.MonitorCapabilities(ctx)
	if err != nil {
		return statusError(ctx, "MonitorService.WatchTraffic", err)
	}
	if !capabilities.Traffic {
		return unsupportedError(ctx, "MonitorService.WatchTraffic", "traffic stream")
	}
	interval := time.Second
	if req.GetInterval() != nil && req.GetInterval().AsDuration() > 0 {
		interval = req.GetInterval().AsDuration()
	}
	samples, err := s.deps.Monitor.WatchTraffic(ctx, interval)
	if err != nil {
		return statusError(ctx, "MonitorService.WatchTraffic", err)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case sample, ok := <-samples:
			if !ok {
				return nil
			}
			if sendErr := stream.Send(trafficToProto(sample)); sendErr != nil {
				return sendErr
			}
		}
	}
}

func (s *monitorServer) WatchLogs(req *kurclv1.WatchLogsRequest, stream kurclv1.MonitorService_WatchLogsServer) error {
	ctx := stream.Context()
	capabilities, err := s.deps.Monitor.MonitorCapabilities(ctx)
	if err != nil {
		return statusError(ctx, "MonitorService.WatchLogs", err)
	}
	if !capabilities.Logs {
		return unsupportedError(ctx, "MonitorService.WatchLogs", "log stream")
	}
	after := contract.EventCursor{}
	if req.GetAfter() != nil {
		after = contract.EventCursor{
			Sequence:   req.GetAfter().GetSequence(),
			SnapshotID: req.GetAfter().GetSnapshotId(),
		}
	}
	minLevel := logLevelFromProto(req.GetMinLevel())
	logs, err := s.deps.Monitor.WatchLogs(ctx, after, minLevel, req.GetSource(), req.GetFollow(), req.GetBufferLines())
	if err != nil {
		return statusError(ctx, "MonitorService.WatchLogs", err)
	}
	minRank := logLevelRank(minLevel)
	for {
		select {
		case <-ctx.Done():
			return nil
		case record, ok := <-logs:
			if !ok {
				return nil
			}
			if minRank > 0 && logLevelRank(record.Level) < minRank {
				continue
			}
			if req.GetSource() != "" && record.Source != req.GetSource() {
				continue
			}
			if sendErr := stream.Send(logRecordToProto(record)); sendErr != nil {
				return sendErr
			}
		}
	}
}
