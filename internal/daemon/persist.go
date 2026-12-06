package daemon

import (
	"context"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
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
	if result.PrimaryOK {
		primaryState = selector.HealthHealthy
	}
	primaryTarget := s.cfg.Health.VPNConnect.URL
	_ = s.store.RecordHealth(ctx, storage.HealthRecord{
		NodeID:        result.NodeID,
		CheckType:     string(core.ProbeVPNConnect),
		State:         string(primaryState),
		At:            at,
		Target:        primaryTarget,
		FailureReason: result.Failure,
	})

	fallbackState := selector.HealthUnknown
	fallbackReason := "not_run: primary connectivity succeeded"
	if !result.PrimaryOK {
		fallbackState = selector.HealthUnhealthy
		fallbackReason = result.Failure
		if result.FallbackOK {
			fallbackState = selector.HealthHealthy
			fallbackReason = ""
		}
	}
	_ = s.store.RecordHealth(ctx, storage.HealthRecord{
		NodeID:        result.NodeID,
		CheckType:     string(core.ProbeFallbackConnect),
		State:         string(fallbackState),
		At:            at,
		Target:        s.cfg.Health.FallbackConnect.URL,
		FailureReason: fallbackReason,
	})

	pingAt := result.Ping.At
	if pingAt.IsZero() {
		pingAt = at
	}
	pingState := selector.HealthUnknown
	var latency time.Duration
	hasLatency := result.Ping.Valid && result.Ping.Latency > 0
	if hasLatency {
		pingState = selector.HealthHealthy
		latency = result.Ping.Latency
	}
	_ = s.store.RecordHealth(ctx, storage.HealthRecord{
		NodeID:        result.NodeID,
		CheckType:     string(core.ProbePing),
		State:         string(pingState),
		At:            pingAt,
		Latency:       latency,
		HasLatency:    hasLatency,
		Target:        result.Ping.Target,
		FailureReason: result.Ping.Failure,
		SamplesTotal:  result.Ping.SamplesTotal,
		SamplesFailed: result.Ping.SamplesFailed,
	})

	checks := []HealthResult{
		{NodeID: result.NodeID, Check: core.ProbeVPNConnect, State: primaryState, At: at, Target: primaryTarget, FailureReason: result.Failure},
		{NodeID: result.NodeID, Check: core.ProbeFallbackConnect, State: fallbackState, At: at, Target: s.cfg.Health.FallbackConnect.URL, FailureReason: fallbackReason},
		{NodeID: result.NodeID, Check: core.ProbePing, State: pingState, At: pingAt, Target: result.Ping.Target, FailureReason: result.Ping.Failure,
			SamplesTotal: uint32(result.Ping.SamplesTotal), SamplesFailed: uint32(result.Ping.SamplesFailed)},
	}
	if hasLatency {
		lat := latency
		checks[2].Latency = &lat
	}
	s.mu.Lock()
	s.lastChecks[result.NodeID] = checks
	s.mu.Unlock()
}
