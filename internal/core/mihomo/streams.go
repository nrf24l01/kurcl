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
		for scanner.Scan() {
			var raw struct {
				Up   int64 `json:"up"`
				Down int64 `json:"down"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &raw); err != nil {
				continue
			}
			sample := core.TrafficSample{At: time.Now()}
			if raw.Up > 0 {
				sample.UpBytes = uint64(raw.Up)
			}
			if raw.Down > 0 {
				sample.DownBytes = uint64(raw.Down)
			}
			select {
			case channel <- sample:
			default:
			}
		}
	}()
	return channel, nil
}
