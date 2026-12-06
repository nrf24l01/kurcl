package daemon

import (
	"context"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

// WatchTraffic returns a stream fed by one daemon-owned traffic pump. Every
// subscriber observes the same daemon-coherent session counters and the same
// actual sample interval. A slow subscriber drops samples instead of blocking
// the pump; other subscribers are unaffected.
//
// When the core traffic stream ends (or the pump exits), every subscriber
// channel is closed under the pump lock so RPC handlers return EOF and clients
// resubscribe with bounded backoff instead of freezing on a dead stream. A
// later subscriber starts a new pump. Session counters persist across subscriber
// churn and pump restarts and reset only when the daemon restarts.
func (s *Service) WatchTraffic(ctx context.Context, interval time.Duration) (<-chan core.TrafficSample, error) {
	caps, err := s.core.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	if !caps.Streams.Traffic {
		return nil, core.NewError(core.ErrorKindUnsupported, "daemon.WatchTraffic", nil, "core does not support traffic streams")
	}
	_ = interval

	sub := make(chan core.TrafficSample, 16)
	s.trafficMu.Lock()
	if s.trafficSubs == nil {
		s.trafficSubs = make(map[uint64]chan core.TrafficSample)
	}
	id := s.trafficNext
	s.trafficNext++
	s.trafficSubs[id] = sub
	s.trafficMu.Unlock()

	if err := s.ensureTrafficPump(); err != nil {
		s.removeTrafficSubscriber(id)
		return nil, err
	}

	out := make(chan core.TrafficSample, 16)
	go func() {
		defer close(out)
		defer s.removeTrafficSubscriber(id)
		for {
			select {
			case <-ctx.Done():
				return
			case sample, ok := <-sub:
				if !ok {
					return
				}
				select {
				case out <- sample:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// ensureTrafficPump starts the single pump if it is not already running. It is
// safe for concurrent callers: a losing race cancels its own extra core stream.
func (s *Service) ensureTrafficPump() error {
	s.trafficMu.Lock()
	if s.trafficRunning {
		s.trafficMu.Unlock()
		return nil
	}
	s.trafficMu.Unlock()

	ctx, cancel := context.WithCancel(s.backgroundCtx())
	raw, err := s.core.WatchTraffic(ctx)
	if err != nil {
		cancel()
		return err
	}

	s.trafficMu.Lock()
	if s.trafficRunning {
		s.trafficMu.Unlock()
		cancel()
		return nil
	}
	s.trafficRunning = true
	s.trafficCancel = cancel
	// A new stream may restart its own interval measurement; keep totals so a
	// continuing source gap is counted once, but do not synthesize an interval
	// from the gap between streams.
	s.trafficHasPrev = false
	s.trafficMu.Unlock()

	go s.runTrafficPump(ctx, raw)
	return nil
}

func (s *Service) runTrafficPump(ctx context.Context, raw <-chan core.TrafficSample) {
	defer s.stopTrafficPump()
	for {
		select {
		case <-ctx.Done():
			return
		case sample, ok := <-raw:
			if !ok {
				return
			}
			s.deliverTraffic(sample)
		}
	}
}

// deliverTraffic enriches one sample with coherent session counters and an
// actual interval, then fans it out. Totals are authoritative when present:
// repeated or skipped source blips can never inflate the session counters.
func (s *Service) deliverTraffic(sample core.TrafficSample) {
	s.trafficMu.Lock()
	defer s.trafficMu.Unlock()

	if sample.Interval <= 0 && s.trafficHasPrev && sample.At.After(s.trafficPrev) {
		sample.Interval = sample.At.Sub(s.trafficPrev)
	}
	s.trafficPrev = sample.At
	s.trafficHasPrev = true

	if sample.HasTotals {
		// CounterReset is authoritative. A genuine process counter reset also
		// shows as a decrease. CounterEpoch is stream-local ordering aid only:
		// a new pump stream primes with a fresh epoch (often 0), which must NOT
		// be treated as a reset.
		reset := sample.CounterReset ||
			(s.trafficHaveTotals && (sample.UpTotal < s.trafficLastUpTotal || sample.DownTotal < s.trafficLastDownTotal))
		switch {
		case !s.trafficHaveTotals:
			// First totals ever observed in this daemon: prime only. The source
			// total covers the core's whole lifetime, not this daemon session.
			s.trafficHaveTotals = true
			s.trafficLastUpTotal = sample.UpTotal
			s.trafficLastDownTotal = sample.DownTotal
		case reset:
			// True process counter reset: the new native total is bytes since the
			// reset and is added exactly once.
			s.trafficSessionUp += sample.UpTotal
			s.trafficSessionDown += sample.DownTotal
			s.trafficLastUpTotal = sample.UpTotal
			s.trafficLastDownTotal = sample.DownTotal
		default:
			// Monotonic totals, including the first sample of a new pump stream
			// after an EOF/reconnect: account only the native diff from the last
			// saved counter, never the whole current total.
			s.trafficSessionUp += sample.UpTotal - s.trafficLastUpTotal
			s.trafficSessionDown += sample.DownTotal - s.trafficLastDownTotal
			s.trafficLastUpTotal = sample.UpTotal
			s.trafficLastDownTotal = sample.DownTotal
		}
	} else {
		// Legacy/fake source without totals: the delta is the only accounting.
		s.trafficSessionUp += sample.UpBytes
		s.trafficSessionDown += sample.DownBytes
	}
	sample.SessionUpBytes = s.trafficSessionUp
	sample.SessionDownBytes = s.trafficSessionDown

	for _, sub := range s.trafficSubs {
		select {
		case sub <- sample:
		default:
		}
	}
}

// removeTrafficSubscriber closes and removes one subscriber. It is idempotent
// and safe to call after the pump has already closed every subscriber.
func (s *Service) removeTrafficSubscriber(id uint64) {
	s.trafficMu.Lock()
	if sub, ok := s.trafficSubs[id]; ok {
		delete(s.trafficSubs, id)
		close(sub)
	}
	s.trafficMu.Unlock()
}

// stopTrafficPump ends the current pump: it marks it stopped, cancels its
// context and closes every subscriber channel exactly once. Closing under the
// pump lock makes this race-free with deliver/remove and guarantees clients see
// EOF instead of a frozen live-looking stream.
//
// Session counters and the last saved native totals are intentionally preserved
// across pumps: a reconnect with monotonic totals accounts only the diff from
// the saved counter, so a stream-local CounterEpoch reset to 0 on the new pump
// is not mistaken for a process counter reset.
func (s *Service) stopTrafficPump() {
	s.trafficMu.Lock()
	if !s.trafficRunning {
		s.trafficMu.Unlock()
		return
	}
	s.trafficRunning = false
	if s.trafficCancel != nil {
		s.trafficCancel()
		s.trafficCancel = nil
	}
	for id, sub := range s.trafficSubs {
		delete(s.trafficSubs, id)
		close(sub)
	}
	s.trafficSubs = make(map[uint64]chan core.TrafficSample)
	s.trafficMu.Unlock()
}

// trafficSubscriberCount is a test/diagnostic helper.
func (s *Service) trafficSubscriberCount() int {
	s.trafficMu.Lock()
	defer s.trafficMu.Unlock()
	return len(s.trafficSubs)
}
