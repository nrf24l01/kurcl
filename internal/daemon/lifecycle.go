package daemon

import (
	"time"
)

// coreLifecycleLoop re-subscribes to core lifecycle events and forwards them to
// the control loop. A closed stream is retried after a short delay. It exits
// promptly on service shutdown.
func (s *Service) coreLifecycleLoop() {
	defer s.wg.Done()
	for {
		if s.runCtx.Err() != nil {
			return
		}
		eventsCh, err := s.core.WatchLifecycle(s.runCtx)
		if err != nil {
			if !s.sleep(s.cfg.RetryInitial) {
				return
			}
			continue
		}
	watch:
		for {
			select {
			case <-s.runCtx.Done():
				return
			case event, ok := <-eventsCh:
				if !ok {
					break watch
				}
				s.signal(signal{kind: signalCoreLifecycle, event: event})
			}
		}
		if !s.sleep(s.cfg.RetryInitial) {
			return
		}
	}
}

// subscriptionLoop is not used; subscription scheduling is driven by the
// control-loop ticker so all I/O stays serialized.

func (s *Service) sleep(d time.Duration) bool {
	timer := s.clock.NewTimer(d)
	defer timer.Stop()
	select {
	case <-s.runCtx.Done():
		return false
	case <-timer.C():
		return true
	}
}
