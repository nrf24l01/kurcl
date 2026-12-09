package daemon

import (
	"context"

	"github.com/nrf24l01/kurcl/internal/core"
)

// managed-stop credits distinguish a deliberate core.Stop() from an unexpected
// stop. A credit is recorded before a deliberate stop and consumed by the
// matching LifecycleStopped event. Credits are generation-tagged and cleared on
// a successful (re)start, so a stale credit from a no-op or failed stop can never
// absorb a later unexpected stop.

// noteManagedStop records an expected stop for the core's current generation.
// A core that is already definitively stopped (core.StateStopped) emits no
// LifecycleStopped, so no credit is recorded for it.
func (s *Service) noteManagedStop() {
	statusCtx, cancel := context.WithTimeout(context.Background(), s.config().CoreOpTimeout)
	status, err := s.core.Status(statusCtx)
	cancel()
	if err == nil && status.State == core.StateStopped {
		return
	}
	s.mu.Lock()
	s.expectedStopGen = s.appliedGen
	s.expectedStopSet = true
	s.mu.Unlock()
}

// consumeManagedStop reports whether a LifecycleStopped with the given generation
// matches a recorded expected stop, consuming it. A false result means the event
// was not requested by the daemon and must be treated as an unexpected stop.
func (s *Service) consumeManagedStop(gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.expectedStopSet {
		return false
	}
	// A stop from a different generation belongs to a previous core instance; do
	// not consume the current credit for it.
	if gen != 0 && s.expectedStopGen != 0 && gen != s.expectedStopGen {
		return false
	}
	s.expectedStopSet = false
	return true
}

// clearManagedStops drops any outstanding expected-stop credit. It is called on a
// successful (re)start so a credit from a no-op or failed stop cannot mask a
// later unexpected stop of the new core instance.
func (s *Service) clearManagedStops() {
	s.mu.Lock()
	s.expectedStopSet = false
	s.expectedStopGen = 0
	s.mu.Unlock()
}

// discardManagedStop clears a credit that was just recorded but whose Stop failed
// or could not be confirmed.
func (s *Service) discardManagedStop() {
	s.clearManagedStops()
}

// managedStop performs a deliberate core stop: it records the expected-stop
// credit, calls Stop, and discards the credit if Stop fails (an unconfirmed stop
// must not mask a later unexpected one).
func (s *Service) managedStop(ctx context.Context) error {
	s.noteManagedStop()
	err := s.core.Stop(ctx)
	if err != nil {
		s.discardManagedStop()
	}
	return err
}

// setAppliedGen records the generation of the last successfully applied runtime
// config so an expected stop can be tagged with it.
func (s *Service) setAppliedGen(gen uint64) {
	s.mu.Lock()
	s.appliedGen = gen
	s.mu.Unlock()
}

// isStaleLifecycleGeneration reports whether a lifecycle event generation belongs
// to a previous core instance (older than the applied generation). Such a delayed
// stop must not be treated as the current core stopping.
func (s *Service) isStaleLifecycleGeneration(gen uint64) bool {
	if gen == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appliedGen != 0 && gen < s.appliedGen
}

// setRestartSuppressed enables or disables implicit reselection after an explicit
// RestartCore(restore=false). Only explicit Connect/Reconnect clear it.
func (s *Service) setRestartSuppressed(suppressed bool) {
	s.mu.Lock()
	s.restartSuppressed = suppressed
	s.mu.Unlock()
}

// isRestartSuppressed reports whether implicit reselection is held.
func (s *Service) isRestartSuppressed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restartSuppressed
}
