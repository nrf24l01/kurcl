package daemon

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
)

// scriptedTrafficCore lets a test control traffic stream lifetime explicitly:
// it can end the current stream (like a core restart) and later open a new one.
type scriptedTrafficCore struct {
	*fake.Core

	mu      sync.Mutex
	streams []chan core.TrafficSample
}

func newScriptedTrafficCore() *scriptedTrafficCore {
	return &scriptedTrafficCore{Core: fake.New(fake.Config{ID: "fake", Version: "fake-1"})}
}

func (c *scriptedTrafficCore) WatchTraffic(context.Context) (<-chan core.TrafficSample, error) {
	ch := make(chan core.TrafficSample, 64)
	c.mu.Lock()
	c.streams = append(c.streams, ch)
	c.mu.Unlock()
	return ch, nil
}

func (c *scriptedTrafficCore) emit(sample core.TrafficSample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.streams) == 0 {
		return
	}
	select {
	case c.streams[len(c.streams)-1] <- sample:
	default:
	}
}

func (c *scriptedTrafficCore) endCurrentStream() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.streams) == 0 {
		return
	}
	close(c.streams[len(c.streams)-1])
	c.streams = c.streams[:len(c.streams)-1]
}

func (c *scriptedTrafficCore) streamCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.streams)
}

func waitTrafficClosed(t *testing.T, stream <-chan core.TrafficSample) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-stream:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("traffic subscriber did not close after the core stream ended")
		}
	}
}

func waitSubscriberCount(t *testing.T, svc *Service, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if svc.trafficSubscriberCount() == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("traffic subscribers = %d, want %d", svc.trafficSubscriberCount(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// P2-A: when the core traffic stream ends, every subscriber sees EOF (RPC
// returns), not a frozen live-looking stream.
func TestTrafficSubscribersCloseWhenCoreStreamEnds(t *testing.T) {
	coreImpl := newScriptedTrafficCore()
	svc, _ := newDisconnectedService(t, nil, coreImpl)

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	first, err := svc.WatchTraffic(ctx1, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(1) error = %v", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	second, err := svc.WatchTraffic(ctx2, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(2) error = %v", err)
	}

	coreImpl.emit(core.TrafficSample{At: time.Unix(1_700_000_000, 0), UpBytes: 1, DownBytes: 2})
	receiveSample(t, first)
	receiveSample(t, second)

	coreImpl.endCurrentStream()
	waitTrafficClosed(t, first)
	waitTrafficClosed(t, second)
	waitSubscriberCount(t, svc, 0)
}

// P2-A: concurrent client cancellation and stream end must not panic or leave
// stuck subscribers.
func TestTrafficConcurrentCancelAndStreamEnd(t *testing.T) {
	coreImpl := newScriptedTrafficCore()
	svc, _ := newDisconnectedService(t, nil, coreImpl)

	cancels := make([]context.CancelFunc, 3)
	streams := make([]<-chan core.TrafficSample, 3)
	for i := range streams {
		ctx, cancel := context.WithCancel(context.Background())
		cancels[i] = cancel
		stream, err := svc.WatchTraffic(ctx, time.Second)
		if err != nil {
			t.Fatalf("WatchTraffic(%d) error = %v", i, err)
		}
		streams[i] = stream
	}
	coreImpl.emit(core.TrafficSample{At: time.Unix(1_700_000_000, 0), UpBytes: 1, DownBytes: 2})
	for _, stream := range streams {
		receiveSample(t, stream)
	}

	// Cancel one while the pump is live; the rest must keep receiving.
	cancels[0]()
	coreImpl.emit(core.TrafficSample{At: time.Unix(1_700_000_001, 0), UpBytes: 3, DownBytes: 4})
	receiveSample(t, streams[1])
	receiveSample(t, streams[2])

	// End the stream while the remaining clients are still attached.
	var wg sync.WaitGroup
	for _, stream := range streams[1:] {
		wg.Add(1)
		go func(stream <-chan core.TrafficSample) {
			defer wg.Done()
			waitTrafficClosed(t, stream)
		}(stream)
	}
	coreImpl.endCurrentStream()
	wg.Wait()
	cancels[1]()
	cancels[2]()
	waitSubscriberCount(t, svc, 0)
}

// P2-A: a later subscriber starts a new pump and resumes real data; session
// counters continue across the stream restart.
func TestTrafficPumpRestartsAndResumesRealData(t *testing.T) {
	coreImpl := newScriptedTrafficCore()
	svc, _ := newDisconnectedService(t, nil, coreImpl)

	ctx1, cancel1 := context.WithCancel(context.Background())
	first, err := svc.WatchTraffic(ctx1, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(first) error = %v", err)
	}
	coreImpl.emit(core.TrafficSample{
		At: time.Unix(1_700_000_000, 0), HasTotals: true, UpTotal: 100, DownTotal: 200,
	})
	receiveSample(t, first)
	coreImpl.emit(core.TrafficSample{
		At: time.Unix(1_700_000_001, 0), HasTotals: true, UpTotal: 110, DownTotal: 220,
		UpBytes: 10, DownBytes: 20, Interval: time.Second,
	})
	sample := receiveSample(t, first)
	if sample.SessionUpBytes != 10 || sample.SessionDownBytes != 20 {
		t.Fatalf("session before restart = %d/%d, want 10/20", sample.SessionUpBytes, sample.SessionDownBytes)
	}

	coreImpl.endCurrentStream()
	waitTrafficClosed(t, first)
	cancel1()
	waitSubscriberCount(t, svc, 0)

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	second, err := svc.WatchTraffic(ctx2, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(second) error = %v", err)
	}
	if coreImpl.streamCount() != 1 {
		t.Fatalf("core streams after resubscribe = %d, want 1", coreImpl.streamCount())
	}
	// Totals continued; the gap is counted once and the session continues.
	coreImpl.emit(core.TrafficSample{
		At: time.Unix(1_700_000_010, 0), HasTotals: true, UpTotal: 120, DownTotal: 240,
		UpBytes: 10, DownBytes: 20,
	})
	resumed := receiveSample(t, second)
	if resumed.SessionUpBytes != 20 || resumed.SessionDownBytes != 40 {
		t.Fatalf("session after restart = %d/%d, want 20/40", resumed.SessionUpBytes, resumed.SessionDownBytes)
	}
	if resumed.UpBytes != 10 || resumed.DownBytes != 20 {
		t.Fatalf("adapter deltas replaced: %d/%d", resumed.UpBytes, resumed.DownBytes)
	}
	if resumed.Interval != 0 {
		t.Fatalf("first sample after restart interval = %s, want 0 (unknown)", resumed.Interval)
	}

	coreImpl.emit(core.TrafficSample{
		At: time.Unix(1_700_000_011, 0), HasTotals: true, UpTotal: 130, DownTotal: 260,
		UpBytes: 10, DownBytes: 20,
	})
	next := receiveSample(t, second)
	if next.Interval != time.Second {
		t.Fatalf("next interval = %s, want 1s", next.Interval)
	}
	if next.SessionUpBytes != 30 || next.SessionDownBytes != 60 {
		t.Fatalf("session after resume = %d/%d, want 30/60", next.SessionUpBytes, next.SessionDownBytes)
	}
}

// P2-B: totals are authoritative. Duplicate blips add nothing, skipped ticks
// keep the real elapsed interval, resets re-base without a spike, and the first
// sample primes without inventing a rate or counting the core lifetime total.
func TestTrafficTotalsAccountingHandlesDuplicateSkipAndReset(t *testing.T) {
	coreImpl := newScriptedTrafficCore()
	svc, _ := newDisconnectedService(t, nil, coreImpl)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := svc.WatchTraffic(ctx, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic() error = %v", err)
	}

	base := time.Unix(1_700_000_000, 0)
	coreImpl.emit(core.TrafficSample{
		At: base, HasTotals: true, UpTotal: 100, DownTotal: 200,
		UpBytes: 0, DownBytes: 0,
	})
	prime := receiveSample(t, stream)
	if prime.SessionUpBytes != 0 || prime.SessionDownBytes != 0 {
		t.Fatalf("priming sample counted lifetime totals: %d/%d", prime.SessionUpBytes, prime.SessionDownBytes)
	}
	if prime.Interval != 0 {
		t.Fatalf("priming interval = %s, want 0 (unknown)", prime.Interval)
	}

	coreImpl.emit(core.TrafficSample{
		At: base.Add(time.Second), HasTotals: true, UpTotal: 110, DownTotal: 220,
		UpBytes: 10, DownBytes: 20, Interval: time.Second,
	})
	first := receiveSample(t, stream)
	if first.SessionUpBytes != 10 || first.SessionDownBytes != 20 {
		t.Fatalf("session after first delta = %d/%d, want 10/20", first.SessionUpBytes, first.SessionDownBytes)
	}

	// Duplicate emission of the same totals (source ticker duplication).
	coreImpl.emit(core.TrafficSample{
		At: base.Add(2 * time.Second), HasTotals: true, UpTotal: 110, DownTotal: 220,
		UpBytes: 10, DownBytes: 20, Interval: time.Second,
	})
	duplicate := receiveSample(t, stream)
	if duplicate.SessionUpBytes != 10 || duplicate.SessionDownBytes != 20 {
		t.Fatalf("duplicate blip inflated session: %d/%d", duplicate.SessionUpBytes, duplicate.SessionDownBytes)
	}

	// Skipped tick: totals advanced by two windows, real elapsed is 2s.
	coreImpl.emit(core.TrafficSample{
		At: base.Add(4 * time.Second), HasTotals: true, UpTotal: 130, DownTotal: 260,
		UpBytes: 20, DownBytes: 40, Interval: 2 * time.Second,
	})
	skipped := receiveSample(t, stream)
	if skipped.SessionUpBytes != 30 || skipped.SessionDownBytes != 60 {
		t.Fatalf("skipped-tick session = %d/%d, want 30/60", skipped.SessionUpBytes, skipped.SessionDownBytes)
	}
	if skipped.Interval != 2*time.Second {
		t.Fatalf("skipped-tick interval = %s, want 2s", skipped.Interval)
	}
	if skipped.UpBytes != 20 || skipped.DownBytes != 40 {
		t.Fatalf("adapter true delta replaced: %d/%d", skipped.UpBytes, skipped.DownBytes)
	}

	// Counter reset (core restart): new total is bytes since reset, no spike.
	coreImpl.emit(core.TrafficSample{
		At: base.Add(5 * time.Second), HasTotals: true, UpTotal: 5, DownTotal: 5,
		UpBytes: 5, DownBytes: 5, Interval: time.Second, CounterReset: true, CounterEpoch: 1,
	})
	reset := receiveSample(t, stream)
	if reset.SessionUpBytes != 35 || reset.SessionDownBytes != 65 {
		t.Fatalf("reset session = %d/%d, want 35/65", reset.SessionUpBytes, reset.SessionDownBytes)
	}

	// Repeated reset totals add nothing.
	coreImpl.emit(core.TrafficSample{
		At: base.Add(6 * time.Second), HasTotals: true, UpTotal: 5, DownTotal: 5,
		UpBytes: 0, DownBytes: 0, Interval: time.Second, CounterEpoch: 1,
	})
	repeated := receiveSample(t, stream)
	if repeated.SessionUpBytes != 35 || repeated.SessionDownBytes != 65 {
		t.Fatalf("repeated reset totals inflated session: %d/%d", repeated.SessionUpBytes, repeated.SessionDownBytes)
	}
}

// Reviewer repro: an in-stream reset (epoch 1) followed by an adapter stream
// reconnect that primes with stream-local epoch 0 must NOT re-add totals.
// Session counters stay stable across the reconnect (no 15/25 -> 20/30 drift).
func TestTrafficResetThenReconnectEpoch0DoesNotReAddTotals(t *testing.T) {
	coreImpl := newScriptedTrafficCore()
	svc, _ := newDisconnectedService(t, nil, coreImpl)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := svc.WatchTraffic(ctx, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic() error = %v", err)
	}
	base := time.Unix(1_700_000_000, 0)

	// Prime (epoch 0), then two in-stream increments, then an in-stream reset
	// that the adapter flags with CounterReset + epoch 1.
	coreImpl.emit(core.TrafficSample{At: base, HasTotals: true, UpTotal: 100, DownTotal: 200, CounterEpoch: 0})
	receiveSample(t, stream)
	coreImpl.emit(core.TrafficSample{At: base.Add(time.Second), HasTotals: true, UpTotal: 105, DownTotal: 215,
		UpBytes: 5, DownBytes: 15, Interval: time.Second, CounterEpoch: 0})
	receiveSample(t, stream)
	coreImpl.emit(core.TrafficSample{At: base.Add(2 * time.Second), HasTotals: true, UpTotal: 5, DownTotal: 5,
		UpBytes: 5, DownBytes: 5, Interval: time.Second, CounterReset: true, CounterEpoch: 1})
	reset := receiveSample(t, stream)
	if reset.SessionUpBytes != 10 || reset.SessionDownBytes != 20 {
		t.Fatalf("session after reset = %d/%d, want 10/20", reset.SessionUpBytes, reset.SessionDownBytes)
	}

	// Core stream ends; a new pump reconnects and primes with stream-local epoch 0
	// and monotonic totals equal to the saved counter.
	coreImpl.endCurrentStream()
	waitTrafficClosed(t, stream)
	cancel()
	waitSubscriberCount(t, svc, 0)

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	stream2, err := svc.WatchTraffic(ctx2, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(reconnect) error = %v", err)
	}
	coreImpl.emit(core.TrafficSample{At: base.Add(10 * time.Second), HasTotals: true, UpTotal: 5, DownTotal: 5,
		UpBytes: 0, DownBytes: 0, Interval: 0, CounterEpoch: 0})
	primed := receiveSample(t, stream2)
	if primed.SessionUpBytes != 10 || primed.SessionDownBytes != 20 {
		t.Fatalf("epoch-0 reconnect re-added totals: session = %d/%d, want 10/20",
			primed.SessionUpBytes, primed.SessionDownBytes)
	}
	if primed.Interval != 0 {
		t.Fatalf("reconnect priming interval = %s, want 0 (rate unknown)", primed.Interval)
	}

	// Duplicate priming at a different At must add nothing.
	coreImpl.emit(core.TrafficSample{At: base.Add(11 * time.Second), HasTotals: true, UpTotal: 5, DownTotal: 5,
		UpBytes: 0, DownBytes: 0, Interval: 0, CounterEpoch: 0})
	duplicate := receiveSample(t, stream2)
	if duplicate.SessionUpBytes != 10 || duplicate.SessionDownBytes != 20 {
		t.Fatalf("duplicate priming incremented session: %d/%d", duplicate.SessionUpBytes, duplicate.SessionDownBytes)
	}

	// A real in-stream increment continues from the saved counter.
	coreImpl.emit(core.TrafficSample{At: base.Add(12 * time.Second), HasTotals: true, UpTotal: 8, DownTotal: 9,
		UpBytes: 3, DownBytes: 4, Interval: time.Second, CounterEpoch: 0})
	next := receiveSample(t, stream2)
	if next.SessionUpBytes != 13 || next.SessionDownBytes != 24 {
		t.Fatalf("session after resume = %d/%d, want 13/24", next.SessionUpBytes, next.SessionDownBytes)
	}
	if next.Interval != time.Second {
		t.Fatalf("resume interval = %s, want 1s", next.Interval)
	}
}

// A genuine process reset across a pump restart (totals decreased) adds the new
// native total exactly once, and repeated priming does not add again.
func TestTrafficProcessResetAcrossPumpAddsNewTotalOnce(t *testing.T) {
	coreImpl := newScriptedTrafficCore()
	svc, _ := newDisconnectedService(t, nil, coreImpl)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := svc.WatchTraffic(ctx, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic() error = %v", err)
	}
	base := time.Unix(1_700_000_000, 0)
	coreImpl.emit(core.TrafficSample{At: base, HasTotals: true, UpTotal: 100, DownTotal: 200})
	receiveSample(t, stream)
	coreImpl.emit(core.TrafficSample{At: base.Add(time.Second), HasTotals: true, UpTotal: 110, DownTotal: 220,
		UpBytes: 10, DownBytes: 20, Interval: time.Second})
	receiveSample(t, stream) // session 10/20

	// Core process restarts: stream ends, new pump primes with smaller totals.
	coreImpl.endCurrentStream()
	waitTrafficClosed(t, stream)
	cancel()
	waitSubscriberCount(t, svc, 0)

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	stream2, err := svc.WatchTraffic(ctx2, time.Second)
	if err != nil {
		t.Fatalf("WatchTraffic(reset) error = %v", err)
	}
	coreImpl.emit(core.TrafficSample{At: base.Add(20 * time.Second), HasTotals: true, UpTotal: 2, DownTotal: 3,
		UpBytes: 2, DownBytes: 3, Interval: 0})
	rebased := receiveSample(t, stream2)
	if rebased.SessionUpBytes != 12 || rebased.SessionDownBytes != 23 {
		t.Fatalf("process reset session = %d/%d, want 12/23 (add new total once)",
			rebased.SessionUpBytes, rebased.SessionDownBytes)
	}
	if rebased.Interval != 0 {
		t.Fatalf("reset priming interval = %s, want 0", rebased.Interval)
	}

	coreImpl.emit(core.TrafficSample{At: base.Add(21 * time.Second), HasTotals: true, UpTotal: 2, DownTotal: 3,
		UpBytes: 0, DownBytes: 0, Interval: 0})
	repeated := receiveSample(t, stream2)
	if repeated.SessionUpBytes != 12 || repeated.SessionDownBytes != 23 {
		t.Fatalf("repeated reset priming added again: %d/%d", repeated.SessionUpBytes, repeated.SessionDownBytes)
	}
}
