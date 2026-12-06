package daemon

// noteManagedStop registers one expected core stop. The matching LifecycleStopped
// event consumes the credit in consumeManagedStop. Call this immediately before a
// deliberate core.Stop() so the daemon does not mistake its own stop for a crash.
func (s *Service) noteManagedStop() {
	s.mu.Lock()
	s.managedStops++
	s.mu.Unlock()
}

// consumeManagedStop reports whether a pending expected stop exists and consumes
// one credit. A false result means the LifecycleStopped event was not requested by
// the daemon and must be treated as an unexpected stop.
func (s *Service) consumeManagedStop() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.managedStops > 0 {
		s.managedStops--
		return true
	}
	return false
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
