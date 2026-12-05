package daemon

import (
	"context"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
)

// persistHealth stores the latest completed result for each logical check type.
// Failures keep latency absent rather than zero. It runs on the control loop so
// storage I/O is serialized with other reconciliation work.
func (s *Service) persistHealth(ctx context.Context, result healthcheck.CycleResult) {
	at := result.At
	if at.IsZero() {
		at = s.clock.Now()
	}
	primaryState := selector.HealthUnhealthy
	if result.PrimaryOK {
		primaryState = selector.HealthHealthy
	}
	_ = s.store.RecordHealth(ctx, storage.HealthRecord{
		NodeID:        result.NodeID,
		CheckType:     string(core.ProbeVPNConnect),
		State:         string(primaryState),
		At:            at,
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
		FailureReason: fallbackReason,
	})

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
		At:            at,
		Latency:       latency,
		HasLatency:    hasLatency,
		Target:        result.Ping.Target,
		FailureReason: result.Ping.Failure,
		SamplesTotal:  result.Ping.SamplesTotal,
		SamplesFailed: result.Ping.SamplesFailed,
	})
}
