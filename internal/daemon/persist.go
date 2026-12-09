package daemon

import (
	"context"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/healthcheck"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
)

// persistHealth stores the latest completed result for each logical check type
// and caches it for status reads. Failures keep latency absent rather than zero.
// It runs on the control loop so storage I/O is serialized with other
// reconciliation work.
//
// The neutral CycleResult does not carry per-check status codes or probe
// durations; those remain the adapter's detail. The daemon persists the fields it
// owns: state, completion time, target, latency and failure reason.
func (s *Service) persistHealth(ctx context.Context, result healthcheck.CycleResult) {
	at := result.At
	if at.IsZero() {
		at = s.clock.Now()
	}

	primaryState := selector.HealthUnhealthy
	primaryOutcome := core.CheckFail
	if result.PrimaryOK {
		primaryState = selector.HealthHealthy
		primaryOutcome = core.CheckPass
	}
	primaryTarget := result.Primary.Target
	if primaryTarget == "" {
		primaryTarget = s.config().Health.VPNConnect.URL
	}
	primary := HealthResult{
		NodeID:         result.NodeID,
		Check:          core.ProbeVPNConnect,
		State:          primaryState,
		Outcome:        primaryOutcome,
		At:             probeTime(result.Primary, at),
		Duration:       probeDuration(result.Primary),
		Latency:        probeLatency(result.Primary),
		StatusCode:     result.Primary.StatusCode,
		ExpectedStatus: s.config().Health.VPNConnect.ExpectedStatus,
		ErrorCategory:  string(result.Primary.Failure),
		Target:         primaryTarget,
		SamplesTotal:   probeSamplesTotal(result.Primary),
		SamplesFailed:  probeSamplesFailed(result.Primary),
		FailureReason:  result.Failure,
		FailureCode:    checkFailureCode(result.Primary, result.Failure),
	}
	_ = s.store.RecordHealth(ctx, storage.HealthRecord{
		NodeID:         result.NodeID,
		CheckType:      string(core.ProbeVPNConnect),
		State:          string(primaryState),
		Outcome:        string(primaryOutcome),
		At:             primary.At,
		Duration:       primary.Duration,
		StatusCode:     primary.StatusCode,
		ExpectedStatus: primary.ExpectedStatus,
		Target:         primaryTarget,
		SamplesTotal:   int(primary.SamplesTotal),
		SamplesFailed:  int(primary.SamplesFailed),
		FailureReason:  result.Failure,
		FailureCode:    string(primary.FailureCode.Code),
	})

	fallbackState := selector.HealthUnknown
	fallbackOutcome := core.CheckNotNeeded
	fallbackReason := "not needed: primary connectivity succeeded"
	fallbackTarget := result.Fallback.Target
	if fallbackTarget == "" {
		fallbackTarget = s.config().Health.FallbackConnect.URL
	}
	fallback := HealthResult{
		NodeID:         result.NodeID,
		Check:          core.ProbeFallbackConnect,
		State:          fallbackState,
		Outcome:        fallbackOutcome,
		At:             probeTime(result.Fallback, at),
		Duration:       probeDuration(result.Fallback),
		Latency:        probeLatency(result.Fallback),
		StatusCode:     result.Fallback.StatusCode,
		ExpectedStatus: s.config().Health.FallbackConnect.ExpectedStatus,
		ErrorCategory:  string(result.Fallback.Failure),
		Target:         fallbackTarget,
		SamplesTotal:   probeSamplesTotal(result.Fallback),
		SamplesFailed:  probeSamplesFailed(result.Fallback),
		FailureReason:  fallbackReason,
		FailureCode:    core.Reason{Code: core.ReasonPrimarySucceeded},
	}
	if result.FallbackRan || !result.PrimaryOK {
		fallbackState = selector.HealthUnhealthy
		fallbackOutcome = core.CheckFail
		fallbackReason = result.Failure
		fallback.FailureReason = fallbackReason
		fallback.FailureCode = checkFailureCode(result.Fallback, result.Failure)
		if result.FallbackOK {
			fallbackState = selector.HealthHealthy
			fallbackOutcome = core.CheckPass
			fallbackReason = ""
			fallback.FailureReason = ""
			fallback.FailureCode = core.Reason{Code: core.ReasonNone}
		}
	}
	fallback.State = fallbackState
	fallback.Outcome = fallbackOutcome
	_ = s.store.RecordHealth(ctx, storage.HealthRecord{
		NodeID:         result.NodeID,
		CheckType:      string(core.ProbeFallbackConnect),
		State:          string(fallbackState),
		Outcome:        string(fallbackOutcome),
		At:             fallback.At,
		Duration:       fallback.Duration,
		StatusCode:     fallback.StatusCode,
		ExpectedStatus: fallback.ExpectedStatus,
		Target:         fallbackTarget,
		SamplesTotal:   int(fallback.SamplesTotal),
		SamplesFailed:  int(fallback.SamplesFailed),
		FailureReason:  fallbackReason,
		FailureCode:    string(fallback.FailureCode.Code),
	})

	pingAt := result.Ping.At
	if pingAt.IsZero() {
		pingAt = at
	}
	pingState := selector.HealthUnknown
	pingOutcome := core.CheckFail
	var latency time.Duration
	hasLatency := result.Ping.Valid && result.Ping.Latency > 0
	if hasLatency {
		pingState = selector.HealthHealthy
		pingOutcome = core.CheckPass
		latency = result.Ping.Latency
	} else if result.Ping.SamplesTotal == 0 && result.Ping.At.IsZero() {
		pingOutcome = core.CheckNotRun
	}
	pingTarget := result.Ping.Target
	if pingTarget == "" {
		pingTarget = s.config().Health.Ping.URL
	}
	ping := HealthResult{
		NodeID:         result.NodeID,
		Check:          core.ProbePing,
		State:          pingState,
		Outcome:        pingOutcome,
		At:             pingAt,
		Target:         pingTarget,
		Latency:        nil,
		SamplesTotal:   uint32(result.Ping.SamplesTotal),
		SamplesFailed:  uint32(result.Ping.SamplesFailed),
		FailureReason:  result.Ping.Failure,
		ExpectedStatus: s.config().Health.Ping.ExpectedStatus,
		FailureCode:    core.Reason{Code: core.ReasonNone},
	}
	if hasLatency {
		lat := latency
		ping.Latency = &lat
	}
	if ping.FailureReason != "" {
		ping.FailureCode = core.Reason{Code: core.ReasonProbeUnavailable, Message: ping.FailureReason}
	}
	_ = s.store.RecordHealth(ctx, storage.HealthRecord{
		NodeID:         result.NodeID,
		CheckType:      string(core.ProbePing),
		State:          string(pingState),
		Outcome:        string(pingOutcome),
		At:             pingAt,
		Latency:        latency,
		HasLatency:     hasLatency,
		ExpectedStatus: ping.ExpectedStatus,
		Target:         pingTarget,
		FailureReason:  result.Ping.Failure,
		FailureCode:    string(ping.FailureCode.Code),
		SamplesTotal:   result.Ping.SamplesTotal,
		SamplesFailed:  result.Ping.SamplesFailed,
	})

	checks := []HealthResult{primary, fallback, ping}
	s.mu.Lock()
	// A probe that was in flight when the node left the pool must not resurrect
	// per-node state after pruneNodeState removed it.
	if !s.poolResolved || s.eligibleContainsLocked(result.NodeID) {
		if s.lastChecks == nil {
			s.lastChecks = make(map[node.ID][]HealthResult)
		}
		s.lastChecks[result.NodeID] = checks
	}
	s.mu.Unlock()
}

func probeTime(probe core.ProbeResult, fallback time.Time) time.Time {
	if !probe.FinishedAt.IsZero() {
		return probe.FinishedAt
	}
	if !probe.StartedAt.IsZero() {
		return probe.StartedAt
	}
	return fallback
}

func probeDuration(probe core.ProbeResult) time.Duration {
	if probe.StartedAt.IsZero() || probe.FinishedAt.IsZero() || probe.FinishedAt.Before(probe.StartedAt) {
		return 0
	}
	return probe.FinishedAt.Sub(probe.StartedAt)
}

func probeLatency(probe core.ProbeResult) *time.Duration {
	if !probe.HasLatency || probe.Latency <= 0 {
		return nil
	}
	value := probe.Latency
	return &value
}

func probeSamplesTotal(probe core.ProbeResult) uint32 {
	if len(probe.Samples) > 0 {
		return uint32(len(probe.Samples))
	}
	if !probe.FinishedAt.IsZero() {
		return 1
	}
	return 0
}

func probeSamplesFailed(probe core.ProbeResult) uint32 {
	var failed uint32
	for _, sample := range probe.Samples {
		if !sample.OK {
			failed++
		}
	}
	return failed
}

func checkFailureCode(probe core.ProbeResult, reason string) core.Reason {
	if probe.Failure == core.ProbeFailureNone {
		return core.Reason{Code: core.ReasonNone, Message: reason}
	}
	code := core.ReasonCheckNotRun
	switch probe.Failure {
	case core.ProbeFailureTimeout:
		code = core.ReasonProbeUnavailable
	case core.ProbeFailureCore:
		code = core.ReasonProbeUnavailable
	case core.ProbeFailureCanceled:
		code = core.ReasonCheckNotRun
	case core.ProbeFailureRejected:
		code = core.ReasonProbeUnsupported
	}
	return core.Reason{Code: code, Message: reason}
}
