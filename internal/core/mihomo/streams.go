package mihomo

import (
	"bufio"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

const maxStreamLineBytes = 256 * 1024

func (c *Core) acquireStream() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.streams >= maxStreams {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.stream", nil, "too many concurrent streams")
	}
	c.streams++
	return nil
}

func (c *Core) releaseStream() {
	c.mu.Lock()
	if c.streams > 0 {
		c.streams--
	}
	c.mu.Unlock()
}

// WatchLogs implements core.Core using Mihomo's /logs stream. Lines are
// redacted before delivery. Stream setup is asynchronous: the channel closes on
// context cancellation, core stop, endpoint failure or stream failure. Callers
// must resnapshot after closure.
func (c *Core) WatchLogs(ctx context.Context) (<-chan core.LogEntry, error) {
	c.mu.Lock()
	ready := c.started && c.state.Ready()
	api := c.api
	watchCtx := c.watchCtx
	c.mu.Unlock()
	if !ready || api == nil || watchCtx == nil {
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.WatchLogs", nil, "core is not ready")
	}
	if err := c.acquireStream(); err != nil {
		return nil, err
	}

	channel := make(chan core.LogEntry, 64)
	go func() {
		defer close(channel)
		defer c.releaseStream()
		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(watchCtx, cancel)
		defer stop()
		body, err := api.stream(streamCtx, "/logs", url.Values{"level": []string{"info"}})
		if err != nil {
			c.log.Debug("mihomo log stream unavailable", "error", err)
			return
		}
		defer body.Close()
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 4096), maxStreamLineBytes)
		for scanner.Scan() {
			entry, ok := parseLogLine(scanner.Text(), c.redact)
			if !ok {
				continue
			}
			select {
			case channel <- entry:
			default:
			}
		}
	}()
	return channel, nil
}

func parseLogLine(line string, redactor func(string) string) (core.LogEntry, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return core.LogEntry{}, false
	}
	var raw struct {
		Type    string `json:"type"`
		Payload string `json:"payload"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		message := line
		if redactor != nil {
			message = redactor(message)
		}
		return core.LogEntry{At: time.Now(), Level: core.LogInfo, Source: "mihomo", Message: message}, true
	}
	message := raw.Payload
	if redactor != nil {
		message = redactor(message)
	}
	level := core.LogInfo
	switch strings.ToLower(raw.Type) {
	case "debug":
		level = core.LogDebug
	case "warning", "warn":
		level = core.LogWarn
	case "error":
		level = core.LogError
	}
	return core.LogEntry{At: time.Now(), Level: level, Source: "mihomo", Message: message}, true
}

// trafficLine is the pinned Mihomo v1.19.34 /traffic JSON shape
// (hub/route/server.go `Traffic`). `up`/`down` are 1-second statistic blips from
// an independent ticker and are NOT deltas between emissions; `upTotal`/
// `downTotal` are the cumulative counters (tunnel/statistic manager Total()).
// Pointer totals distinguish "key absent" (older/unsupported) from a real 0.
type trafficLine struct {
	Up        int64  `json:"up"`
	Down      int64  `json:"down"`
	UpTotal   *int64 `json:"upTotal"`
	DownTotal *int64 `json:"downTotal"`
}

// trafficDiffer converts cumulative native totals into true per-interval
// deltas per docs/redesign/TRAFFIC-CONTRACT.md. It primes on the first sample
// (emitting a metadata-only sample with zero deltas and Interval 0, never the
// process lifetime total), derives the interval from the real sample
// timestamps, treats a counter decrease as a reset with a fresh baseline and a
// new CounterEpoch (no unsigned underflow), and skips samples whose totals are
// absent or negative instead of guessing zero.
type trafficDiffer struct {
	primed   bool
	prevUp   uint64
	prevDown uint64
	prevAt   time.Time
	epoch    uint64
}

// sample returns a traffic sample and whether it should be emitted.
func (d *trafficDiffer) sample(line trafficLine, at time.Time) (core.TrafficSample, bool) {
	if line.UpTotal == nil || line.DownTotal == nil || *line.UpTotal < 0 || *line.DownTotal < 0 {
		return core.TrafficSample{}, false
	}
	up, down := uint64(*line.UpTotal), uint64(*line.DownTotal)
	if !d.primed {
		d.primed = true
		d.prevUp, d.prevDown, d.prevAt = up, down, at
		return core.TrafficSample{
			At:           at,
			HasTotals:    true,
			UpTotal:      up,
			DownTotal:    down,
			CounterEpoch: d.epoch,
		}, true
	}
	interval := at.Sub(d.prevAt)
	if interval < 0 {
		interval = 0
	}
	reset := false
	var deltaUp, deltaDown uint64
	if up >= d.prevUp {
		deltaUp = up - d.prevUp
	} else {
		// Native counter reset (core restart or ResetStatistic): the new value
		// is bytes accumulated since the reset, within this interval.
		deltaUp = up
		reset = true
	}
	if down >= d.prevDown {
		deltaDown = down - d.prevDown
	} else {
		deltaDown = down
		reset = true
	}
	if reset {
		d.epoch++
	}
	sample := core.TrafficSample{
		At:           at,
		UpBytes:      deltaUp,
		DownBytes:    deltaDown,
		Interval:     interval,
		HasTotals:    true,
		UpTotal:      up,
		DownTotal:    down,
		CounterReset: reset,
		CounterEpoch: d.epoch,
	}
	d.prevUp, d.prevDown, d.prevAt = up, down, at
	return sample, true
}

// WatchTraffic implements core.Core using Mihomo's /traffic stream. Stream
// setup is asynchronous; the channel closes on context cancellation, core stop
// or stream failure.
func (c *Core) WatchTraffic(ctx context.Context) (<-chan core.TrafficSample, error) {
	c.mu.Lock()
	ready := c.started && c.state.Ready()
	api := c.api
	watchCtx := c.watchCtx
	c.mu.Unlock()
	if !ready || api == nil || watchCtx == nil {
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.WatchTraffic", nil, "core is not ready")
	}
	if err := c.acquireStream(); err != nil {
		return nil, err
	}

	channel := make(chan core.TrafficSample, 64)
	go func() {
		defer close(channel)
		defer c.releaseStream()
		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(watchCtx, cancel)
		defer stop()
		body, err := api.stream(streamCtx, "/traffic", nil)
		if err != nil {
			c.log.Debug("mihomo traffic stream unavailable", "error", err)
			return
		}
		defer body.Close()
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 4096), maxStreamLineBytes)
		differ := &trafficDiffer{}
		for scanner.Scan() {
			var line trafficLine
			if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
				continue
			}
			sample, ok := differ.sample(line, time.Now())
			if !ok {
				continue
			}
			select {
			case channel <- sample:
			default:
			}
		}
	}()
	return channel, nil
}
