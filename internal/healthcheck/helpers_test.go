package healthcheck

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
)

func testTime() time.Time { return time.Unix(1_700_000_000, 0) }

type fakeTimer struct {
	clock    *fakeClock
	ch       chan time.Time
	deadline time.Time
	stopped  bool
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	if t.stopped {
		return false
	}
	t.stopped = true
	t.clock.signalChanged()
	return true
}

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	changed chan struct{}
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: testTime(), changed: make(chan struct{}, 1)}
}

// signalChanged wakes advanceWhenTimerArmed without blocking. The buffer means
// a state change is never lost when the waiter is between its check and its
// receive; the waiter always re-reads the timer set, so coalesced signals are
// harmless.
func (c *fakeClock) signalChanged() {
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) NewTimer(d time.Duration) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{clock: c, ch: make(chan time.Time, 1), deadline: c.now.Add(d)}
	if d <= 0 {
		t.ch <- c.now
		return t
	}
	c.timers = append(c.timers, t)
	c.signalChanged()
	return t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advanceLocked(d)
}

func (c *fakeClock) advanceLocked(d time.Duration) {
	c.now = c.now.Add(d)
	remaining := c.timers[:0]
	for _, timer := range c.timers {
		if timer.stopped {
			continue
		}
		if !timer.deadline.After(c.now) {
			timer.ch <- c.now
			timer.stopped = true
			continue
		}
		remaining = append(remaining, timer)
	}
	c.timers = remaining
	c.signalChanged()
}

// advanceWhenTimerArmed waits until the scheduler has armed a live (non-stopped)
// timer for deadline, then advances the fake clock by d while still holding the
// clock lock. Holding the lock makes the liveness check and the jump atomic with
// respect to a concurrent timer.Stop: the scheduler stops its timer before it
// rebases expectedWake on an early wake, so the jump can never land in the
// window between that rebase and the next armed deadline. That window exists
// only for an instantly jumping fake clock; a real clock never jumps without
// the scheduler observing the overshoot as suspend.
func (c *fakeClock) advanceWhenTimerArmed(t *testing.T, deadline time.Time, d time.Duration) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		c.mu.Lock()
		armed := false
		for _, timer := range c.timers {
			if !timer.stopped && timer.deadline.Equal(deadline) {
				armed = true
				break
			}
		}
		if armed {
			c.advanceLocked(d)
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()

		select {
		case <-c.changed:
		case <-timeout:
			t.Fatalf("timed out waiting for scheduler timer at %s", deadline)
		}
	}
}

type probeScript struct {
	mu      sync.Mutex
	calls   []core.ProbeRequest
	fn      func(core.ProbeRequest) core.ProbeResult
	errFn   func(core.ProbeRequest) error
	started chan core.ProbeRequest
	release <-chan struct{}
}

func (p *probeScript) Probe(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
	p.mu.Lock()
	p.calls = append(p.calls, req)
	fn := p.fn
	errFn := p.errFn
	started := p.started
	release := p.release
	p.mu.Unlock()

	if started != nil {
		select {
		case started <- req:
		case <-ctx.Done():
			return core.ProbeResult{}, ctx.Err()
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return core.ProbeResult{}, ctx.Err()
		}
	}
	if errFn != nil {
		if err := errFn(req); err != nil {
			return core.ProbeResult{}, err
		}
	}
	if fn == nil {
		return core.ProbeResult{}, errors.New("probe script not configured")
	}
	return fn(req), nil
}

func (p *probeScript) set(fn func(core.ProbeRequest) core.ProbeResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fn = fn
}

func (p *probeScript) setError(fn func(core.ProbeRequest) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.errFn = fn
}

func (p *probeScript) callsCopy() []core.ProbeRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]core.ProbeRequest(nil), p.calls...)
}

func (p *probeScript) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func probeSuccess(req core.ProbeRequest, latency time.Duration) core.ProbeResult {
	samples := req.Samples
	if samples <= 0 {
		samples = 1
	}
	result := core.ProbeResult{
		NodeID:     req.NodeID,
		Kind:       req.Kind,
		Target:     req.URL,
		StartedAt:  testTime(),
		FinishedAt: testTime().Add(latency),
		StatusCode: req.ExpectedStatus,
		Latency:    latency,
		HasLatency: true,
	}
	for i := 0; i < samples; i++ {
		result.Samples = append(result.Samples, core.ProbeSample{
			Latency: latency, StatusCode: req.ExpectedStatus, OK: true,
		})
	}
	return result
}

func probeFailure(req core.ProbeRequest, category core.ProbeFailureCategory) core.ProbeResult {
	samples := req.Samples
	if samples <= 0 {
		samples = 1
	}
	result := core.ProbeResult{
		NodeID:     req.NodeID,
		Kind:       req.Kind,
		Target:     req.URL,
		StartedAt:  testTime(),
		FinishedAt: testTime().Add(time.Millisecond),
		Failure:    category,
	}
	for i := 0; i < samples; i++ {
		result.Samples = append(result.Samples, core.ProbeSample{Failure: category})
	}
	return result
}

func newTestNode(t *testing.T, name string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:  node.ProtocolVLESS,
		Server:    name + ".example.net",
		Port:      443,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New(%q) error = %v", name, err)
	}
	return n
}

func newFakeCore(t *testing.T, nodes []node.Node, script *probeScript) *fake.Core {
	t.Helper()
	fakeCore := fake.New(fake.Config{ID: "fake", Probe: script.Probe})
	if err := fakeCore.Start(context.Background(), core.RuntimeConfig{
		Generation: 1,
		Nodes:      nodes,
		Listener:   core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}); err != nil {
		t.Fatalf("fake Start() error = %v", err)
	}
	return fakeCore
}

func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for value")
	}
	var zero T
	return zero
}

func assertNoSignal[T any](t *testing.T, ch <-chan T) {
	t.Helper()
	select {
	case value := <-ch:
		t.Fatalf("unexpected signal: %+v", value)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestFakeClockAdvanceWhenTimerArmedAdvancesArmedTimer(t *testing.T) {
	clock := newFakeClock()
	start := clock.Now()
	timer := clock.NewTimer(30 * time.Second)

	clock.advanceWhenTimerArmed(t, start.Add(30*time.Second), 30*time.Second)

	if got := clock.Now(); !got.Equal(start.Add(30 * time.Second)) {
		t.Fatalf("Now() = %s, want %s", got, start.Add(30*time.Second))
	}
	select {
	case fired := <-timer.C():
		if !fired.Equal(start.Add(30 * time.Second)) {
			t.Fatalf("timer fired at %s, want %s", fired, start.Add(30*time.Second))
		}
	default:
		t.Fatal("armed timer did not fire when the clock advanced")
	}
}
