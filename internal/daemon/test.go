package daemon

import (
	"context"
	"errors"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/events"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

// TestNodes runs explicit per-check probes for the requested nodes and reports
// real progress and results. It never changes production selection, so a test of
// a standby node can never preempt a healthy active node. Checks default to all
// three logical checks. The callback runs on the caller's goroutine and a
// callback error stops work promptly.
//
// A request must name nodes or set All; an empty request is rejected instead of
// silently probing every node (including disabled ones).
func (s *Service) TestNodes(ctx context.Context, req TestRequest, emit func(TestEvent) error) error {
	if emit == nil {
		emit = func(TestEvent) error { return nil }
	}
	if !req.All && len(req.NodeIDs) == 0 {
		return errors.New("daemon: test request requires node ids or All")
	}
	records, err := s.store.ListNodes(ctx, true)
	if err != nil {
		return err
	}
	selected := make([]node.Node, 0, len(records))
	if req.All {
		for _, record := range records {
			selected = append(selected, record.Node)
		}
	} else {
		wanted := make(map[node.ID]struct{}, len(req.NodeIDs))
		for _, id := range req.NodeIDs {
			wanted[id] = struct{}{}
		}
		for _, record := range records {
			if _, ok := wanted[record.Node.ID]; ok {
				selected = append(selected, record.Node)
			}
		}
	}
	if len(selected) == 0 {
		return nil
	}

	checks := req.Checks
	if len(checks) == 0 {
		checks = []core.ProbeKind{core.ProbeVPNConnect, core.ProbeFallbackConnect, core.ProbePing}
	}
	total := uint32(len(selected) * len(checks))
	completed := uint32(0)

	for _, n := range selected {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, check := range checks {
			if err := ctx.Err(); err != nil {
				return err
			}
			event := s.runOneTest(ctx, n, check)
			completed++
			event.Progress = Progress{Completed: completed, Total: total}
			if emitErr := emit(event); emitErr != nil {
				return emitErr
			}
		}
	}
	// A final done event lets clients release progress UI even when the last
	// per-check event already reported Done=false.
	return emit(TestEvent{Progress: Progress{Completed: completed, Total: total}, Done: true})
}

func (s *Service) runOneTest(ctx context.Context, n node.Node, check core.ProbeKind) TestEvent {
	event := TestEvent{NodeID: n.ID, Check: check}
	started := s.clock.Now()
	var (
		result TestResult
		errStr string
	)
	switch check {
	case core.ProbeVPNConnect, core.ProbeFallbackConnect:
		probe, err := s.probeConnectivity(ctx, n, check)
		if err != nil {
			errStr = err.Error()
		} else {
			result = probe
		}
	case core.ProbePing:
		ping, err := s.checker.CheckPing(ctx, n, 0)
		if err != nil {
			errStr = err.Error()
		} else {
			result = TestResult{
				NodeID:        n.ID,
				Kind:          core.ProbePing,
				Status:        selector.HealthUnknown,
				At:            ping.At,
				Failure:       ping.Failure,
				SamplesTotal:  ping.SamplesTotal,
				SamplesFailed: ping.SamplesFailed,
			}
			if ping.Valid && ping.Latency > 0 {
				latency := ping.Latency
				result.Status = selector.HealthHealthy
				result.Latency = &latency
				result.Target = ping.Target
			}
		}
	default:
		errStr = "unsupported check type"
	}
	result.Duration = s.clock.Now().Sub(started)
	event.Error = errStr
	if errStr == "" {
		copy := result
		event.Result = &copy
	}
	event.Done = false
	return event
}

func (s *Service) probeConnectivity(ctx context.Context, n node.Node, kind core.ProbeKind) (TestResult, error) {
	outcome, err := s.checker.CheckConnectivity(ctx, n, 0)
	if err != nil {
		return TestResult{}, err
	}
	probe := outcome.Primary
	if kind == core.ProbeFallbackConnect {
		probe = outcome.Fallback
	}
	result := TestResult{
		NodeID:     n.ID,
		Kind:       kind,
		Status:     outcome.Status,
		At:         outcome.At,
		StatusCode: probe.StatusCode,
		Target:     probe.Target,
		Failure:    outcome.Failure,
	}
	if outcome.Fault != nil {
		result.Failure = outcome.Fault.Error()
	}
	return result, nil
}

// GetCoreStatus returns the neutral core status and truthful capabilities.
func (s *Service) GetCoreStatus(ctx context.Context) (core.Status, core.Capabilities, error) {
	status, err := s.core.Status(ctx)
	if err != nil {
		return core.Status{}, core.Capabilities{}, err
	}
	capabilities, err := s.core.Capabilities(ctx)
	if err != nil {
		return core.Status{}, core.Capabilities{}, err
	}
	return status, capabilities, nil
}

// GetCoreVersion returns the backend ID and version.
func (s *Service) GetCoreVersion(ctx context.Context) (string, string, error) {
	version, err := s.core.Version(ctx)
	if err != nil {
		return s.core.ID(), "", err
	}
	return s.core.ID(), version, nil
}

// GetCoreCapabilities returns the backend identity, version and capabilities.
func (s *Service) GetCoreCapabilities(ctx context.Context) (string, string, core.Capabilities, error) {
	capabilities, err := s.core.Capabilities(ctx)
	if err != nil {
		return s.core.ID(), "", core.Capabilities{}, err
	}
	version, err := s.core.Version(ctx)
	if err != nil {
		return s.core.ID(), "", core.Capabilities{}, err
	}
	return s.core.ID(), version, capabilities, nil
}

// MonitorCapabilities reports which optional streams are available. Logs are
// advertised only because the daemon runs a real core-log pump.
func (s *Service) MonitorCapabilities(ctx context.Context) (MonitorCapabilities, error) {
	caps, err := s.core.Capabilities(ctx)
	if err != nil {
		return MonitorCapabilities{}, err
	}
	return MonitorCapabilities{
		Traffic:   caps.Streams.Traffic,
		Logs:      caps.Streams.Logs,
		Lifecycle: caps.Streams.Lifecycle,
	}, nil
}

// WatchEvents subscribes to the sequenced event stream, replaying after the
// given cursor when possible. A cursor from a different snapshot (for example
// before a daemon restart) requires resync even if sequence numbers overlap.
func (s *Service) WatchEvents(ctx context.Context, after EventCursor, maxReplay uint32) (<-chan Event, error) {
	if after.SnapshotID != "" && after.SnapshotID != s.hub.SnapshotID() {
		return nil, events.ErrResyncRequired
	}
	sub, err := s.hub.SubscribeLimit(after.Sequence, maxReplay)
	if err != nil {
		return nil, err
	}
	out := make(chan Event, cap(sub.C))
	go func() {
		defer close(out)
		defer sub.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case record, ok := <-sub.C:
				if !ok {
					return
				}
				value := record.Value
				value.Sequence = record.Sequence
				value.SnapshotID = record.Snapshot
				value.At = record.At
				select {
				case out <- value:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// WatchLogs streams sanitized log records with a monotonic per-log sequence,
// optionally filtered by level and source.
//
//   - follow=true streams live records after replaying the backlog after the
//     cursor; buffer bounds the delivery channel (0 uses a default).
//   - follow=false performs a finite replay of at most buffer records after the
//     cursor and then closes the stream. A buffer of 0 replays the retained
//     window.
//
// It returns core.ErrUnsupported when the backend does not support logs.
func (s *Service) WatchLogs(ctx context.Context, after EventCursor, min core.LogLevel, source string, follow bool, buffer uint32) (<-chan LogRecord, error) {
	caps, err := s.core.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	if !caps.Streams.Logs {
		return nil, core.NewError(core.ErrorKindUnsupported, "daemon.WatchLogs", nil, "core does not support logs")
	}
	if after.SnapshotID != "" && after.SnapshotID != s.logHub.SnapshotID() {
		return nil, events.ErrResyncRequired
	}

	if !follow {
		records, err := s.logHub.RecordsAfter(after.Sequence, int(buffer))
		if err != nil {
			return nil, err
		}
		out := make(chan LogRecord, len(records))
		for _, record := range records {
			value := record.Value
			value.Sequence = record.Sequence
			if !logMatches(value, min, source) {
				continue
			}
			out <- value
		}
		close(out)
		return out, nil
	}

	sub, err := s.logHub.SubscribeLimit(after.Sequence, 0)
	if err != nil {
		return nil, err
	}
	out := make(chan LogRecord, bufferOrDefault(buffer))
	go func() {
		defer close(out)
		defer sub.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case record, ok := <-sub.C:
				if !ok {
					return
				}
				value := record.Value
				value.Sequence = record.Sequence
				if !logMatches(value, min, source) {
					continue
				}
				select {
				case out <- value:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// WatchTraffic forwards core traffic samples. The adapter controls the sample
// cadence; interval is advisory and not enforced by the daemon. It returns
// core.ErrUnsupported when the backend does not support traffic streams, never
// fabricated data.
func (s *Service) WatchTraffic(ctx context.Context, interval time.Duration) (<-chan core.TrafficSample, error) {
	_ = interval
	return s.core.WatchTraffic(ctx)
}

func bufferOrDefault(buffer uint32) int {
	if buffer == 0 {
		return 256
	}
	return int(buffer)
}

func logMatches(record LogRecord, min core.LogLevel, source string) bool {
	if !logAtLeast(record.Level, min) {
		return false
	}
	if source != "" && record.Source != source {
		return false
	}
	return true
}

func logAtLeast(level, min core.LogLevel) bool {
	rank := func(l core.LogLevel) int {
		switch l {
		case core.LogDebug:
			return 0
		case core.LogInfo:
			return 1
		case core.LogWarn:
			return 2
		case core.LogError:
			return 3
		}
		return 1
	}
	if min == "" {
		return true
	}
	return rank(level) >= rank(min)
}
