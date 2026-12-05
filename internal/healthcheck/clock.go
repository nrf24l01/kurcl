package healthcheck

import "time"

// Timer is the minimal timer surface needed by the scheduler.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

// Clock supplies wall time and timers. Tests inject a fake clock to make
// scheduling deterministic.
type Clock interface {
	Now() time.Time
	NewTimer(d time.Duration) Timer
}

// RealClock uses the system clock.
type RealClock struct{}

// Now implements Clock.
func (RealClock) Now() time.Time { return time.Now() }

// NewTimer implements Clock.
func (RealClock) NewTimer(d time.Duration) Timer { return realTimer{timer: time.NewTimer(d)} }

type realTimer struct{ timer *time.Timer }

func (t realTimer) C() <-chan time.Time { return t.timer.C }
func (t realTimer) Stop() bool          { return t.timer.Stop() }
