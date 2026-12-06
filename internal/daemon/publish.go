package daemon

import (
	"context"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// setState updates the daemon state and publishes a status event when the state
// or the recorded error changes. A non-empty lastError is recorded; reaching
// CONNECTED clears it. Publishing on lastError changes keeps event consumers from
// seeing a stale error under an unchanged state.
func (s *Service) setState(state State, lastError string) {
	s.mu.Lock()
	changed := s.state != state
	previousError := s.lastError
	s.state = state
	if lastError != "" {
		s.lastError = lastError
	}
	if state == StateConnected {
		s.lastError = ""
	}
	errorChanged := s.lastError != previousError
	s.mu.Unlock()
	if changed || errorChanged {
		s.appendLog(core.LogInfo, "daemon", "daemon state changed", map[string]string{
			"state": string(state),
			"error": lastError,
		})
		s.publishStatus()
	}
}

// setError records a state and a sanitized error message.
func (s *Service) setError(state State, lastError string) {
	s.setState(state, lastError)
}

// setDesired records the in-memory desired connectivity. It is only called from
// the serialized control loop, after the persisted value has been written.
func (s *Service) setDesired(desired storage.DesiredConnectivity) {
	s.mu.Lock()
	s.desired = desired
	s.mu.Unlock()
}

// publishStatus publishes the current redacted status.
func (s *Service) publishStatus() {
	status, err := s.Status(s.backgroundCtx())
	if err != nil {
		return
	}
	s.hub.Publish(s.clock.Now(), Event{Kind: EventStatusChanged, Status: &status})
}

func (s *Service) publishSelection(nodeID string, generation uint64) {
	if nodeID == "" {
		s.hub.Publish(s.clock.Now(), Event{Kind: EventSelectionChanged})
		return
	}
	selection := &Selection{NodeID: node.ID(nodeID), Generation: generation, SelectedAt: s.clock.Now()}
	s.hub.Publish(s.clock.Now(), Event{Kind: EventSelectionChanged, Selection: selection})
}

func (s *Service) publishNodesChanged(changed []node.ID, full bool) {
	s.mu.Lock()
	s.nodeRevision++
	revision := s.nodeRevision
	s.mu.Unlock()
	s.hub.Publish(s.clock.Now(), Event{
		Kind:         EventNodesChanged,
		NodesChanged: &NodesChanged{Revision: revision, ChangedNodeIDs: append([]node.ID(nil), changed...), FullResync: full},
	})
}

func (s *Service) publishSubscriptionsChanged(changed []string, full bool) {
	s.mu.Lock()
	s.subRevision++
	revision := s.subRevision
	s.mu.Unlock()
	s.hub.Publish(s.clock.Now(), Event{
		Kind:                 EventSubscriptionsChanged,
		SubscriptionsChanged: &SubscriptionsChanged{Revision: revision, ChangedSubscriptionIDs: append([]string(nil), changed...), FullResync: full},
	})
}

func (s *Service) publishCoreLifecycle(event core.LifecycleEvent) {
	coreID := ""
	if status, err := s.core.Status(s.backgroundCtx()); err == nil {
		coreID = status.CoreID
	}
	if coreID == "" {
		coreID = s.core.ID()
	}
	s.hub.Publish(s.clock.Now(), Event{
		Kind: EventCoreLifecycle,
		CoreLifecycle: &CoreLifecycleEvent{
			At:         event.At,
			CoreID:     coreID,
			Event:      string(event.Type),
			Generation: event.Generation,
			Message:    event.Message,
		},
	})
}

// appendLog publishes a sanitized log record to the dedicated log hub, which has
// its own monotonic sequence and replay window so log volume cannot evict state
// events from the event hub.
func (s *Service) appendLog(level core.LogLevel, source, message string, fields map[string]string) {
	truncated := false
	const maxMessageBytes = 8 << 10
	if len(message) > maxMessageBytes {
		message = message[:maxMessageBytes] + "…[truncated]"
		truncated = true
	}
	record := LogRecord{
		At:        s.clock.Now(),
		Level:     level,
		Source:    source,
		Message:   message,
		Fields:    fields,
		Truncated: truncated,
	}
	s.logHub.Publish(record.At, record)
}

func (s *Service) backgroundCtx() context.Context {
	s.mu.Lock()
	ctx := s.runCtx
	s.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
