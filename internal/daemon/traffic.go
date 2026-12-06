package daemon

import (
	"context"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

// WatchTraffic returns a stream fed by one daemon-owned traffic pump. Every
// subscriber observes the same daemon-coherent session counters and the same
// actual sample interval. A slow subscriber drops samples instead of blocking
// the pump; other subscribers are unaffected. Session counters persist across
// subscriber churn and reset only when the daemon restarts.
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
	s.trafficHasPrev = false
	s.trafficMu.Unlock()

	go s.runTrafficPump(ctx, raw)
	return nil
}

func (s *Service) runTrafficPump(ctx context.Context, raw <-chan core.TrafficSample) {
	defer s.markTrafficStopped()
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

func (s *Service) deliverTraffic(sample core.TrafficSample) {
	s.trafficMu.Lock()
	defer s.trafficMu.Unlock()
	if s.trafficHasPrev && sample.At.After(s.trafficPrev) {
		sample.Interval = sample.At.Sub(s.trafficPrev)
	}
	s.trafficPrev = sample.At
	s.trafficHasPrev = true
	s.trafficSessionUp += sample.UpBytes
	s.trafficSessionDown += sample.DownBytes
	sample.SessionUpBytes = s.trafficSessionUp
	sample.SessionDownBytes = s.trafficSessionDown
	for _, sub := range s.trafficSubs {
		select {
		case sub <- sample:
		default:
		}
	}
}

func (s *Service) removeTrafficSubscriber(id uint64) {
	s.trafficMu.Lock()
	if sub, ok := s.trafficSubs[id]; ok {
		delete(s.trafficSubs, id)
		close(sub)
	}
	s.trafficMu.Unlock()
}

func (s *Service) markTrafficStopped() {
	s.trafficMu.Lock()
	s.trafficRunning = false
	if s.trafficCancel != nil {
		s.trafficCancel()
		s.trafficCancel = nil
	}
	s.trafficMu.Unlock()
}
