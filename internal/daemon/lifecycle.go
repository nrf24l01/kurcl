package daemon

import (
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
)

// coreLifecycleLoop re-subscribes to core lifecycle events and forwards them to
// the control loop reliably. A closed stream is retried after a short delay. It
// exits promptly on service shutdown.
func (s *Service) coreLifecycleLoop() {
	defer s.wg.Done()
	for {
		if s.runCtx.Err() != nil {
			return
		}
		eventsCh, err := s.core.WatchLifecycle(s.runCtx)
		if err != nil {
			if !s.sleep(s.config().RetryInitial) {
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
				s.signalLifecycle(event)
			}
		}
		if !s.sleep(s.config().RetryInitial) {
			return
		}
	}
}

// coreLogLoop pumps the core's log stream into the dedicated log hub. The
// adapter is responsible for redaction; the daemon additionally bounds volume via
// the hub's replay window and per-subscriber queues. An unsupported or failed
// stream is retried with backoff and never blocks the control loop.
func (s *Service) coreLogLoop() {
	defer s.wg.Done()
	for {
		if s.runCtx.Err() != nil {
			return
		}
		logs, err := s.core.WatchLogs(s.runCtx)
		if err != nil {
			if core.IsKind(err, core.ErrorKindUnsupported) {
				s.appendLog(core.LogWarn, "daemon", "core log stream unsupported", nil)
				return
			}
			if !s.sleep(s.config().RetryInitial) {
				return
			}
			continue
		}
	watch:
		for {
			select {
			case <-s.runCtx.Done():
				return
			case entry, ok := <-logs:
				if !ok {
					break watch
				}
				s.appendLog(entry.Level, entry.Source, entry.Message, entry.Fields)
			}
		}
		if !s.sleep(s.config().RetryInitial) {
			return
		}
	}
}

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
