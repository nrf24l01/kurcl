package healthcheck

import "testing"

// Test-only scheduler synchronization helpers. These live in a _test.go file so
// production code carries no unused quiescence API; the scheduler still
// broadcasts idle in finishJob.

// waitIdle blocks until no check is running. It lets deterministic tests observe
// completion without polling or sleeping.
func (s *Scheduler) waitIdle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.runningCount > 0 {
		s.idle.Wait()
	}
}

func waitSchedulerIdle(t *testing.T, s *Scheduler) {
	t.Helper()
	s.waitIdle()
}
