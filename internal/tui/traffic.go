package tui

import (
	"time"

	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// appendTraffic merges one real sample into the bounded ring and updates rates
// strictly from the sample's own interval. It never invents a rate for a
// priming sample, never fills missing time with zero samples, and marks a
// counter-reset discontinuity instead of rendering a huge spike or underflow.
func (m *Model) appendTraffic(s viewmodel.TrafficSampleView) {
	if s.At.IsZero() {
		// Keep arrival order stable; a missing source timestamp is treated as
		// "now" for ordering only. Rates still require s.Interval > 0.
		s.At = m.now
	}
	// Reject duplicate/out-of-order samples: a sample whose source timestamp is
	// not newer than the last accepted one (and that is not a counter reset)
	// must not rewind session counters or re-append history. Monotonic Source At
	// is enforced per epoch.
	if m.trafficPrev != nil && !s.CounterReset && !m.trafficPrev.At.IsZero() && !s.At.After(m.trafficPrev.At) {
		return
	}

	// Rates are available only from a real positive interval carried by the
	// daemon/adapter. Do not fall back to client receipt time: that would show
	// a fabricated first-point rate during priming.
	if s.Interval > 0 {
		m.upRate = float64(s.Up) / s.Interval.Seconds()
		m.downRate = float64(s.Down) / s.Interval.Seconds()
		m.trafficRateValid = true
	}

	// Counter-reset / epoch discontinuity: break history so the chart shows a
	// gap rather than a downward or enormous jump.
	if s.CounterReset || (m.trafficEpoch != 0 && s.CounterEpoch != 0 && s.CounterEpoch != m.trafficEpoch) {
		m.trafficReset = true
		m.snap.Traffic.Reset = true
		m.trafficSamples = append(m.trafficSamples, viewmodel.TrafficSampleView{
			At: s.At.Add(-time.Millisecond), Missing: true, CounterEpoch: s.CounterEpoch,
		})
	}
	if s.CounterEpoch != 0 {
		m.trafficEpoch = s.CounterEpoch
	}

	// Session counters come from the daemon; never sum deltas client-side. A
	// decrease means the daemon restarted its session accounting.
	if s.SessionUp < m.sessionUp || s.SessionDown < m.sessionDown {
		m.trafficReset = true
		m.snap.Traffic.Reset = true
	}
	if s.SessionUp > 0 || s.SessionDown > 0 {
		m.sessionUp = s.SessionUp
		m.sessionDown = s.SessionDown
	}

	// Real elapsed gaps become explicit Missing samples (spaces in the chart),
	// never fabricated zeros. The gap is derived from the actual sample
	// timestamps and only when both endpoints are known.
	if m.trafficPrev != nil && !m.trafficPrev.At.IsZero() {
		gap := s.At.Sub(m.trafficPrev.At)
		for missing := 2 * time.Second; gap >= missing && len(m.trafficSamples) < trafficHistorySize; gap -= time.Second {
			m.trafficSamples = append(m.trafficSamples, viewmodel.TrafficSampleView{
				At: m.trafficPrev.At.Add(time.Second), Missing: true, CounterEpoch: m.trafficEpoch,
			})
		}
	}

	m.trafficSamples = append(m.trafficSamples, s)
	if len(m.trafficSamples) > trafficHistorySize {
		m.trafficSamples = m.trafficSamples[len(m.trafficSamples)-trafficHistorySize:]
	}
	sCopy := s
	m.trafficPrev = &sCopy
	m.trafficStale = false

	m.snap.Traffic.Samples = m.trafficSamples
	m.snap.Traffic.UpRate = m.upRate
	m.snap.Traffic.DownRate = m.downRate
	m.snap.Traffic.SessionUp = m.sessionUp
	m.snap.Traffic.SessionDown = m.sessionDown
	m.snap.Traffic.ActiveConns = s.ActiveConns
	m.snap.Traffic.RateEpoch = m.trafficEpoch
	m.snap.Traffic.RateValid = m.trafficRateValid
	last := s.At
	m.snap.Traffic.LastSampleAt = &last
	m.snap.Traffic.Stale = false
}
