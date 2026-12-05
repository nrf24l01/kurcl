package daemon

import (
	"time"

	"github.com/Technik12345/kurcl/internal/healthcheck"
)

// Timer is a one-shot timer compatible with healthcheck.Timer. It exists so the
// daemon can be driven by a deterministic fake clock in tests.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

// Clock supplies wall time and timers. It satisfies selector.Clock (Now) and
// healthcheck.Clock (Now + NewTimer), so a single injected clock drives the
// selector, the health scheduler and daemon retry backoff.
type Clock interface {
	Now() time.Time
	NewTimer(d time.Duration) healthcheck.Timer
}

// RealClock is the production clock.
type RealClock struct{}

// Now implements Clock.
func (RealClock) Now() time.Time { return time.Now() }

// NewTimer implements Clock.
func (RealClock) NewTimer(d time.Duration) healthcheck.Timer {
	return realTimer{timer: time.NewTimer(d)}
}

type realTimer struct{ timer *time.Timer }

func (t realTimer) C() <-chan time.Time { return t.timer.C }
func (t realTimer) Stop() bool          { return t.timer.Stop() }
