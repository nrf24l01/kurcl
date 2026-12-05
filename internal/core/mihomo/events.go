package mihomo

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/supervisor"
)

var urlPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// newRedactor removes credentials, URLs and controller secrets from core
// output before it reaches logs, events or RPC responses.
func newRedactor(nodes []node.Node, secrets ...string) func(string) string {
	values := make([]string, 0, len(nodes)*4+len(secrets))
	for _, n := range nodes {
		for _, value := range []string{
			n.Credential.UUID, n.Credential.Username, n.Credential.Password,
			n.ProtocolOptions.Extra["obfs-password"],
		} {
			if len(value) >= 4 {
				values = append(values, value)
			}
		}
	}
	for _, secret := range secrets {
		if len(secret) >= 4 {
			values = append(values, secret)
		}
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	pairs := make([]string, 0, len(values)*2)
	for _, value := range values {
		pairs = append(pairs, value, "[redacted]")
	}
	replacer := strings.NewReplacer(pairs...)
	return func(line string) string {
		line = urlPattern.ReplaceAllString(line, "[redacted-url]")
		if len(pairs) == 0 {
			return line
		}
		return replacer.Replace(line)
	}
}

func (c *Core) emit(event core.LifecycleEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for watcher := range c.watchers {
		select {
		case watcher <- event:
		default:
		}
	}
}

func (c *Core) takeWatchersLocked() map[chan core.LifecycleEvent]struct{} {
	watchers := c.watchers
	c.watchers = make(map[chan core.LifecycleEvent]struct{})
	return watchers
}

// WatchLifecycle implements core.Core. Channels are bounded; slow observers
// lose events and must resnapshot.
func (c *Core) WatchLifecycle(ctx context.Context) (<-chan core.LifecycleEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, core.NewError(core.ErrorKindCanceled, "mihomo.WatchLifecycle", err, "")
	}
	channel := make(chan core.LifecycleEvent, 32)
	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
		return nil, core.NewError(core.ErrorKindNotReady, "mihomo.WatchLifecycle", nil, "core is not running")
	}
	c.watchers[channel] = struct{}{}
	c.mu.Unlock()
	go func() {
		<-ctx.Done()
		c.mu.Lock()
		if _, ok := c.watchers[channel]; ok {
			delete(c.watchers, channel)
			close(channel)
		}
		c.mu.Unlock()
	}()
	return channel, nil
}

func (c *Core) consumeSupervisor(ctx context.Context, events <-chan supervisor.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			c.handleSupervisorEvent(event)
		}
	}
}

func (c *Core) handleSupervisorEvent(event supervisor.Event) {
	c.mu.Lock()
	watchFrom := c.watchFrom
	c.mu.Unlock()
	if !watchFrom.IsZero() && event.At.Before(watchFrom) {
		return
	}
	switch event.Type {
	case supervisor.EventExited:
		c.mu.Lock()
		c.state = core.StateError
		c.selected = ""
		c.lastError = c.redactLocked("core process exited unexpectedly")
		generation := c.generation
		c.mu.Unlock()
		c.emit(core.LifecycleEvent{At: event.At, Type: core.LifecycleExited, Generation: generation,
			Message: "core process exited"})
	case supervisor.EventRestarting:
		c.mu.Lock()
		c.state = core.StateStarting
		c.selected = ""
		c.lastError = c.redactLocked("core restarting after failure")
		c.mu.Unlock()
		c.emit(core.LifecycleEvent{At: event.At, Type: core.LifecycleDegraded, Message: "restarting"})
	case supervisor.EventError:
		c.mu.Lock()
		c.lastError = c.redactLocked(event.Message)
		c.mu.Unlock()
	case supervisor.EventReady:
		c.handleRestartReady(event)
	case supervisor.EventStopped:
		c.mu.Lock()
		started := c.started
		if started {
			c.state = core.StateError
			c.lastError = c.redactLocked("core supervisor stopped")
		}
		c.mu.Unlock()
	}
}

// handleRestartReady fails production closed after an unexpected restart. A
// cached Mihomo selection must not be trusted without a new verified selection.
func (c *Core) handleRestartReady(event supervisor.Event) {
	c.mu.Lock()
	active := c.started
	c.mu.Unlock()
	if !active {
		return
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	rejectCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err := c.rejectLocked(rejectCtx)
	cancel()
	now := time.Now()
	c.mu.Lock()
	if err != nil {
		c.state = core.StateError
		c.lastError = c.redactLocked("core restarted but fail-closed rejection failed")
	} else {
		c.state = core.StateReady
		c.selected = ""
		c.lastError = c.redactLocked("core restarted; production rejected until reselection")
	}
	generation := c.generation
	c.mu.Unlock()
	kind := core.LifecycleDegraded
	if err != nil {
		kind = core.LifecycleError
	}
	c.emit(core.LifecycleEvent{At: now, Type: kind, Generation: generation,
		Message: "core restarted; production fail-closed"})
}
