package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/events"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
)

// TestNodes runs explicit per-check probes and reports real progress and
// results. It never changes production selection, so a test of a standby node
// can never preempt a healthy active node. Checks default to all three logical
// checks. The callback runs on the caller's goroutine and a callback error stops
// work promptly.
//
// Only enabled, in-pool, statically compatible nodes are probed. Disabled,
// orphaned, incompatible or version-unknown nodes are reported as typed skips
// (SKIPPED/UNSUPPORTED with a reason code) and are not counted in the probe
// total; they are never fabricated as FAIL. Recovery cooldown does not block a
// manual test because a test does not touch production selection.
//
// A request must name nodes or set All; an empty request is rejected instead of
// silently probing every node.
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
	probe, skips, err := s.planNodeTests(ctx, records, req)
	if err != nil {
		return err
	}
	entityIDs := make([]string, 0, len(req.NodeIDs))
	for _, id := range req.NodeIDs {
		entityIDs = append(entityIDs, string(id))
	}
	if req.All {
		entityIDs = []string{"all"}
	}
	operation := s.beginOperation(OperationTest, entityIDs, req.OperationID)

	checks := req.Checks
	if len(checks) == 0 {
		checks = []core.ProbeKind{core.ProbeVPNConnect, core.ProbeFallbackConnect, core.ProbePing}
	}
	total := uint32(len(probe) * len(checks))
	completed := uint32(0)
	operation = s.updateOperation(operation.ID, OperationAccepted, Progress{Total: total}, core.Reason{})
	accepted := operation
	if emitErr := emit(TestEvent{Progress: Progress{Total: total}, Operation: &accepted}); emitErr != nil {
		s.completeOperation(operation.ID, OperationFailed, Progress{Total: total}, core.Reason{Code: core.ReasonCapabilityUnknown, Message: emitErr.Error()})
		return emitErr
	}
	operation = s.updateOperation(operation.ID, OperationRunning, Progress{Total: total}, core.Reason{})

	// Typed skips are reported once per node, outside the probe totals.
	for _, skip := range skips {
		event := TestEvent{NodeID: skip.node.ID, Result: skip.result(), Operation: operationCopy(operation)}
		if emitErr := emit(event); emitErr != nil {
			s.completeOperation(operation.ID, OperationFailed, Progress{Completed: completed, Total: total}, core.Reason{Message: emitErr.Error()})
			return emitErr
		}
	}

	for _, n := range probe {
		if err := ctx.Err(); err != nil {
			canceled := s.completeOperation(operation.ID, OperationCanceled, Progress{Completed: completed, Total: total}, core.Reason{Message: err.Error()})
			_ = emit(TestEvent{Progress: Progress{Completed: completed, Total: total}, Done: true, Operation: &canceled})
			return err
		}
		for _, check := range checks {
			if err := ctx.Err(); err != nil {
				canceled := s.completeOperation(operation.ID, OperationCanceled, Progress{Completed: completed, Total: total}, core.Reason{Message: err.Error()})
				_ = emit(TestEvent{Progress: Progress{Completed: completed, Total: total}, Done: true, Operation: &canceled})
				return err
			}
			event := s.runOneTest(ctx, n, check)
			completed++
			event.Progress = Progress{Completed: completed, Total: total}
			operation = s.updateOperation(operation.ID, OperationRunning, event.Progress, core.Reason{})
			event.Operation = operationCopy(operation)
			if emitErr := emit(event); emitErr != nil {
				s.completeOperation(operation.ID, OperationFailed, event.Progress, core.Reason{Message: emitErr.Error()})
				return emitErr
			}
		}
	}
	// A final done event lets clients release progress UI even when the last
	// per-check event already reported Done=false.
	done := s.completeOperation(operation.ID, OperationSucceeded, Progress{Completed: completed, Total: total}, core.Reason{Code: core.ReasonNone})
	return emit(TestEvent{Progress: Progress{Completed: completed, Total: total}, Done: true, Operation: &done})
}

type nodeTestSkip struct {
	node    node.Node
	reason  core.Reason
	outcome core.CheckOutcome
}

func (skip nodeTestSkip) result() *TestResult {
	status := selector.HealthIncompatible
	if skip.outcome == core.CheckSkipped {
		status = selector.HealthDisabled
	}
	return &TestResult{
		NodeID:      skip.node.ID,
		Status:      status,
		Outcome:     skip.outcome,
		Failure:     skip.reason.Message,
		FailureCode: skip.reason,
	}
}

func operationCopy(op Operation) *Operation {
	copied := op
	copied.EntityIDs = append([]string(nil), op.EntityIDs...)
	return &copied
}

// planNodeTests decides which records are actually probed and which are reported
// as typed skips. It never calls a probe for an ineligible node.
func (s *Service) planNodeTests(ctx context.Context, records []storage.NodeRecord, req TestRequest) ([]node.Node, []nodeTestSkip, error) {
	wanted := make(map[node.ID]struct{}, len(req.NodeIDs))
	if !req.All {
		for _, id := range req.NodeIDs {
			wanted[id] = struct{}{}
		}
		found := make(map[node.ID]struct{}, len(req.NodeIDs))
		for _, record := range records {
			if _, ok := wanted[record.Node.ID]; ok {
				found[record.Node.ID] = struct{}{}
			}
		}
		for _, id := range req.NodeIDs {
			if _, ok := found[id]; !ok {
				return nil, nil, fmt.Errorf("%w: node %s", storage.ErrNotFound, id)
			}
		}
	}

	projection, projErr := s.eligibilityForRecords(ctx, records)
	projOK := projErr == nil
	fallbackSupport := make(map[node.ID]core.SupportResult, len(records))
	uncertain := false
	if !projOK {
		if diagnostics, err := s.CoreDiagnostics(ctx); err == nil {
			uncertain = versionUncertain(diagnostics)
		}
		for _, record := range records {
			fallbackSupport[record.Node.ID] = s.core.Supports(record.Node)
		}
	}

	probe := make([]node.Node, 0, len(records))
	skips := make([]nodeTestSkip, 0)
	for _, record := range records {
		if !req.All {
			if _, ok := wanted[record.Node.ID]; !ok {
				continue
			}
		}
		reason, outcome, skip := nodeTestDecision(record, projection, projOK, fallbackSupport, uncertain)
		if skip {
			skips = append(skips, nodeTestSkip{node: record.Node, reason: reason, outcome: outcome})
			continue
		}
		probe = append(probe, record.Node)
	}
	return probe, skips, nil
}

func nodeTestDecision(record storage.NodeRecord, projection eligibilityProjection, projOK bool, fallback map[node.ID]core.SupportResult, uncertain bool) (core.Reason, core.CheckOutcome, bool) {
	if !record.Node.Enabled {
		return core.Reason{Code: core.ReasonNodeDisabled, Message: "node is administratively disabled"}, core.CheckSkipped, true
	}
	if !record.InPool {
		return core.Reason{Code: core.ReasonNodeNotInPool, Message: "node is not referenced by an enabled source"}, core.CheckSkipped, true
	}
	if projOK {
		if _, ok := projection.eligible[record.Node.ID]; ok {
			return core.Reason{}, "", false
		}
		if reason, ok := projection.excludedReason[record.Node.ID]; ok {
			if reason.Code == "" {
				reason = core.Reason{Code: core.ReasonNodeIncompatible, Message: "node is not loadable by the configured core"}
			}
			return reason, core.CheckUnsupported, true
		}
		return core.Reason{Code: core.ReasonCapabilityUnknown, Message: "eligibility has not been evaluated"}, core.CheckUnsupported, true
	}
	result, ok := fallback[record.Node.ID]
	if !ok || result.Supported {
		return core.Reason{}, "", false
	}
	if uncertain {
		return core.Reason{Code: core.ReasonCapabilityUnknown, Message: result.Reason}, core.CheckUnsupported, true
	}
	message := result.Reason
	if message == "" {
		message = "incompatible with the configured core"
	}
	return core.Reason{Code: core.ReasonNodeIncompatible, Message: message}, core.CheckUnsupported, true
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
				NodeID:         n.ID,
				Kind:           core.ProbePing,
				Status:         selector.HealthUnknown,
				Outcome:        core.CheckFail,
				At:             ping.At,
				Failure:        ping.Failure,
				ExpectedStatus: s.config().Health.Ping.ExpectedStatus,
				SamplesTotal:   ping.SamplesTotal,
				SamplesFailed:  ping.SamplesFailed,
			}
			if ping.Valid && ping.Latency > 0 {
				latency := ping.Latency
				result.Status = selector.HealthHealthy
				result.Outcome = core.CheckPass
				result.Latency = &latency
				result.Target = ping.Target
				result.Failure = ""
			} else if ping.SamplesTotal == 0 && ping.At.IsZero() {
				result.Outcome = core.CheckNotRun
			}
			if result.Failure != "" {
				result.FailureCode = core.Reason{Code: core.ReasonProbeUnavailable, Message: result.Failure}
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
	// The shared connectivity cycle runs fallback only after a failed primary.
	// When the primary succeeded, an explicit fallback test was not needed; that
	// is not a failure.
	if kind == core.ProbeFallbackConnect && !outcome.FallbackRan {
		return TestResult{
			NodeID:         n.ID,
			Kind:           kind,
			Status:         selector.HealthUnknown,
			Outcome:        core.CheckNotNeeded,
			At:             outcome.At,
			ExpectedStatus: s.config().Health.FallbackConnect.ExpectedStatus,
			Target:         s.config().Health.FallbackConnect.URL,
			FailureCode:    core.Reason{Code: core.ReasonPrimarySucceeded},
		}, nil
	}
	probe := outcome.Primary
	expected := s.config().Health.VPNConnect.ExpectedStatus
	if kind == core.ProbeFallbackConnect {
		probe = outcome.Fallback
		expected = s.config().Health.FallbackConnect.ExpectedStatus
	}
	result := TestResult{
		NodeID:         n.ID,
		Kind:           kind,
		Status:         outcome.Status,
		Outcome:        core.CheckFail,
		At:             outcome.At,
		StatusCode:     probe.StatusCode,
		ExpectedStatus: expected,
		Target:         probe.Target,
		Failure:        outcome.Failure,
		SamplesTotal:   len(probe.Samples),
		SamplesFailed:  int(probeSamplesFailed(probe)),
	}
	if kind == core.ProbeVPNConnect && outcome.PrimaryOK {
		result.Outcome = core.CheckPass
		result.Failure = ""
	}
	if kind == core.ProbeFallbackConnect && outcome.FallbackOK {
		result.Outcome = core.CheckPass
		result.Failure = ""
	}
	if result.Failure != "" {
		result.FailureCode = core.Reason{Code: core.ReasonProbeUnavailable, Message: result.Failure}
	}
	if probe.HasLatency && probe.Latency > 0 {
		latency := probe.Latency
		result.Latency = &latency
	}
	if outcome.Fault != nil {
		result.Failure = outcome.Fault.Error()
		result.Outcome = core.CheckUnavailable
		result.FailureCode = core.Reason{Code: core.ReasonProbeUnavailable, Message: result.Failure}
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

// MonitorCapabilities reports which optional streams are available. Daemon logs
// are always available; core log support is reported separately.
func (s *Service) MonitorCapabilities(ctx context.Context) (MonitorCapabilities, error) {
	diagnostics, _ := s.CoreDiagnostics(ctx)
	caps, err := s.core.Capabilities(ctx)
	if err != nil {
		return s.monitorCapabilitiesWith(ctx, core.Capabilities{}, diagnostics)
	}
	return s.monitorCapabilitiesWith(ctx, caps, diagnostics)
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

// WatchTraffic is implemented in traffic.go using one daemon-owned pump.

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
