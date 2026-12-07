package tui

import (
	"errors"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

var errStreamEndedEarly = errors.New("operation stream ended before completion")

// detailInflightTTL bounds how long an in-flight detail request blocks a
// duplicate; a lost/abandoned request is retried after this.
const detailInflightTTL = 5 * time.Second

const (
	maxLogEntries      = 2000
	trafficHistorySize = 60
	maxActivity        = 8
)

func (m *Model) handleSnapshot(msg snapshotMsg) (tea.Model, tea.Cmd) {
	// Ignore a response from an older connection epoch, or one that does not
	// match the request currently in flight (a late/duplicate reply). The
	// pending slot belongs to the current request and is untouched.
	if msg.epoch != m.snapshotEpoch || msg.req != m.snapshotPending {
		return m, nil
	}
	m.snapshotPending = 0
	if msg.err != nil {
		m.snap.Stale = true
		m.snap.RPCOffline = true
		m.pushPages()
		// A queued reload still deserves a fresh attempt.
		if m.snapshotQueued {
			m.snapshotQueued = false
			return m, m.reloadSnapshotCmd()
		}
		if m.eventStream == nil {
			return m, m.scheduleReconnect()
		}
		return m, nil
	}
	resp := msg.resp
	if resp == nil {
		m.snap.Stale = true
		m.snap.RPCOffline = true
		m.pushPages()
		return m, nil
	}

	apply := true
	if cursor := resp.GetCursor(); cursor != nil {
		if id := cursor.GetSnapshotId(); id != "" {
			if m.snapshotID != "" && id != m.snapshotID {
				// Daemon restarted or rewound its sequence: drop stream-derived
				// state that belongs to the previous generation.
				m.logSeen = map[uint64]struct{}{}
				m.logSeenQueue = nil
				m.logRing = nil
				m.lastLogSeq = 0
				m.trafficSamples = nil
				m.trafficPrev = nil
				m.sessionUp, m.sessionDown = 0, 0
				m.trafficReset = true
				m.logResets = 0
				// A daemon restart invalidates cached detail/activity; stable
				// node IDs must not carry old check results into the new
				// generation.
				m.details = map[string]viewmodel.NodeDetailView{}
				m.detailRev = map[string]uint64{}
				m.detailFetchedAt = map[string]time.Time{}
				m.detailsQueued = map[string]uint64{}
				m.detailQueuedAt = map[string]time.Time{}
				m.activity = nil
				m.trafficRateValid = false
				m.trafficEpoch = 0
			}
			m.snapshotID = id
		}
		if cursor.GetSequence() < m.lastEventSeq {
			// A newer event has already been applied; do not roll the projection
			// back to this older snapshot.
			apply = false
		} else {
			m.lastEventSeq = cursor.GetSequence()
		}
	}

	if apply {
		m.snap = viewmodel.Project(resp, m.now)
	}
	m.ready = true
	m.snap.Stale = false
	m.snap.RPCOffline = false
	m.snap.CapturedAt = m.now
	m.eventAttempt = 0
	m.mergeRootState()
	follow := m.pushPages()

	var cmds []tea.Cmd
	cmds = append(cmds, follow)
	cmds = append(cmds, m.startAutoInput())
	cmds = append(cmds, m.ensureStreams(resp.GetCursor())...)
	cmds = append(cmds, m.maybeRefreshActiveDetail())
	if m.snapshotQueued {
		m.snapshotQueued = false
		cmds = append(cmds, m.reloadSnapshotCmd())
	}
	return m, tea.Batch(cmds...)
}

// mergeRootState applies root-owned stream state (logs, traffic, details,
// activity) onto the freshly projected snapshot.
func (m *Model) mergeRootState() {
	m.snap.Details = m.details
	m.applyRoutingRolesToDetails()
	m.snap.Logs.Entries = m.logRing
	m.snap.Logs.Stale = m.logStale
	m.snap.Operations = m.mergedOperations()
	if len(m.logRing) > 0 {
		last := m.logRing[len(m.logRing)-1].At
		m.snap.Logs.LastAt = &last
	}
	m.snap.Traffic.Samples = m.trafficSamples
	m.snap.Traffic.UpRate = m.upRate
	m.snap.Traffic.DownRate = m.downRate
	m.snap.Traffic.SessionUp = m.sessionUp
	m.snap.Traffic.SessionDown = m.sessionDown
	m.snap.Traffic.Stale = m.trafficStale
	m.snap.Traffic.Reset = m.trafficReset
	m.snap.Traffic.RateValid = m.trafficRateValid
	if len(m.trafficSamples) > 0 {
		last := m.trafficSamples[len(m.trafficSamples)-1].At
		m.snap.Traffic.LastSampleAt = &last
		m.snap.Traffic.ActiveConns = m.trafficSamples[len(m.trafficSamples)-1].ActiveConns
	}
	m.snap.Activity = m.activity
	if id := m.snap.ActiveNodeID(); id != "" {
		if d, ok := m.details[id]; ok {
			m.snap.Checks = viewmodel.ChecksFor(d)
		}
	}
}

// mergedOperations overlays root-tracked pending operations (accepted/running)
// onto the daemon projection so the UI can show a request the moment it is
// accepted, before the next snapshot includes it. It is keyed by ID and never
// duplicates.
func (m *Model) mergedOperations() []viewmodel.OperationView {
	out := make([]viewmodel.OperationView, 0, len(m.snap.Operations)+len(m.pending))
	seen := make(map[string]int, len(m.snap.Operations))
	for _, op := range m.snap.Operations {
		seen[op.ID] = len(out)
		out = append(out, op)
	}
	for id, p := range m.pending {
		state := viewmodel.OperationAccepted
		if p.started {
			state = viewmodel.OperationRunning
		}
		ov := viewmodel.OperationView{
			ID: id, Kind: viewmodel.OperationKind(p.kind), State: state,
			EntityIDs: p.entityIDs, Completed: p.completed, Total: p.total,
		}
		if i, ok := seen[id]; ok {
			out[i] = ov
			continue
		}
		out = append(out, ov)
	}
	return out
}

func (m *Model) ensureStreams(cursor *kurclv1.EventCursor) []tea.Cmd {
	if m.opts.DisableLiveTicks {
		return nil
	}
	var cmds []tea.Cmd
	if m.eventStream == nil && !m.eventConnecting {
		m.eventGen++
		m.eventConnecting = true
		cmds = append(cmds, watchEventsCmd(m.ctx, m.client, m.eventGen, cursor))
	}
	if m.logStream == nil && !m.logConnecting && !m.snap.Logs.Stale {
		m.logGen++
		m.logConnecting = true
		cmds = append(cmds, watchLogsCmd(m.ctx, m.client, m.logGen, m.lastLogSeq))
	}
	if m.trafficStream == nil && !m.trafficConnecting {
		s := m.snap.Traffic
		if s.Support != viewmodel.SupportUnsupported && s.Availability != viewmodel.AvailabilityStopped {
			m.trafficGen++
			m.trafficConnecting = true
			cmds = append(cmds, watchTrafficCmd(m.ctx, m.client, m.trafficGen))
		}
	}
	return cmds
}

func (m *Model) scheduleReconnect() tea.Cmd {
	if m.opts.DisableLiveTicks || m.ctx.Err() != nil || m.eventConnecting {
		return nil
	}
	m.eventConnecting = true
	m.eventAttempt++
	return reconnectTickCmd(m.eventAttempt)
}

func (m *Model) handleReconnectTick(msg reconnectTickMsg) (tea.Model, tea.Cmd) {
	m.eventConnecting = false
	// A reconnect starts a new connection generation: abandon any in-flight
	// request from the previous epoch and issue a fresh snapshot.
	m.bumpSnapshotEpoch()
	return m, m.reloadSnapshotCmd()
}

func (m *Model) handleStreamRetry(msg streamRetryMsg) (tea.Model, tea.Cmd) {
	switch msg.which {
	case "logs":
		m.logConnecting = false
		m.logAttempt = msg.attempt
		m.logGen++
		m.logConnecting = true
		return m, watchLogsCmd(m.ctx, m.client, m.logGen, m.lastLogSeq)
	case "traffic":
		m.trafficConnecting = false
		m.trafficAttempt = msg.attempt
		m.trafficGen++
		m.trafficConnecting = true
		return m, watchTrafficCmd(m.ctx, m.client, m.trafficGen)
	}
	return m, nil
}

func (m *Model) handleEventStreamReady(msg eventStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.eventGen {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	m.eventConnecting = false
	if msg.err != nil {
		return m, m.scheduleReconnect()
	}
	m.eventStream = msg.stream
	m.eventAttempt = 0
	return m, recvEventCmd(m.eventGen, m.eventStream)
}

func (m *Model) handleEvent(msg eventMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.eventGen {
		return m, nil
	}
	if msg.err != nil {
		m.eventStream = nil
		m.eventConnecting = false
		if errors.Is(msg.err, io.EOF) || m.ctx.Err() != nil {
			return m, m.scheduleReconnect()
		}
		m.snap.Stale = true
		m.snap.RPCOffline = true
		m.pushPages()
		return m, m.scheduleReconnect()
	}
	ev := msg.event
	if ev == nil {
		m.eventStream = nil
		return m, m.scheduleReconnect()
	}
	var cmds []tea.Cmd
	cmds = append(cmds, recvEventCmd(m.eventGen, m.eventStream))

	if id := ev.GetSnapshotId(); id != "" && m.snapshotID != "" && id != m.snapshotID {
		cmds = append(cmds, m.reloadSnapshotCmd())
		return m, tea.Batch(cmds...)
	}
	if ev.GetSequence() > 0 {
		if m.lastEventSeq > 0 && ev.GetSequence() > m.lastEventSeq+1 {
			// Gap: request a fresh snapshot rather than silently losing state.
			cmds = append(cmds, m.reloadSnapshotCmd())
		}
		if ev.GetSequence() > m.lastEventSeq {
			m.lastEventSeq = ev.GetSequence()
		}
	}
	if at := ev.GetAt(); at != nil {
		m.snap.LastEventAt = timePtr(at.AsTime())
	}

	switch payload := ev.GetPayload().(type) {
	case *kurclv1.Event_StatusChanged:
		m.recordStateActivity(payload.StatusChanged)
		cmds = append(cmds, m.reloadSnapshotCmd())
	case *kurclv1.Event_SelectionChanged:
		sel := payload.SelectionChanged
		msgText := "Selection changed"
		if sel.GetNodeId() != "" {
			if n, ok := m.snap.Node(sel.GetNodeId()); ok {
				msgText = "Selected " + n.Name
			}
		}
		m.appendActivity(viewmodel.LogLevelInfo, "selector", msgText)
		cmds = append(cmds, m.reloadSnapshotCmd())
	case *kurclv1.Event_NodesChanged:
		cmds = append(cmds, m.reloadSnapshotCmd())
	case *kurclv1.Event_SubscriptionsChanged:
		cmds = append(cmds, m.reloadSnapshotCmd())
	case *kurclv1.Event_CoreLifecycle:
		if p := payload.CoreLifecycle; p != nil && p.GetMessage() != "" {
			m.appendActivity(viewmodel.LogLevelInfo, "core", p.GetMessage())
		}
	case *kurclv1.Event_ResyncRequired:
		cmds = append(cmds, m.reloadSnapshotCmd())
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) recordStateActivity(status *kurclv1.DaemonStatus) {
	if status == nil {
		return
	}
	if status.GetState() != 0 {
		m.appendActivity(viewmodel.LogLevelInfo, "daemon", "State: "+stateText(status.GetState().String()))
	}
}

func stateText(s string) string {
	const prefix = "DAEMON_STATE_"
	if len(s) > len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):]
	}
	return s
}

func (m *Model) handleLogStreamReady(msg logStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.logGen {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	m.logConnecting = false
	if msg.err != nil {
		m.logStale = true
		m.snap.Logs.Stale = true
		m.pushPages()
		return m, m.retryStream("logs")
	}
	m.logStream = msg.stream
	m.logAttempt = 0
	return m, recvLogCmd(m.logGen, m.logStream)
}

func (m *Model) handleLogEntry(msg logEntryMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.logGen {
		return m, nil
	}
	if msg.err != nil {
		m.logStream = nil
		m.logConnecting = false
		if m.ctx.Err() != nil {
			return m, nil
		}
		if isResyncError(msg.err) && m.logResets < 1 {
			m.logResets++
			m.lastLogSeq = 0
			m.logGen++
			m.logConnecting = true
			return m, watchLogsCmd(m.ctx, m.client, m.logGen, 0)
		}
		m.logStale = true
		m.snap.Logs.Stale = true
		m.pushPages()
		return m, m.retryStream("logs")
	}
	entry := msg.entry
	if entry == nil {
		m.logStream = nil
		return m, m.retryStream("logs")
	}
	if entry.GetSequence() > 0 {
		if _, seen := m.logSeen[entry.GetSequence()]; seen {
			return m, recvLogCmd(m.logGen, m.logStream)
		}
		m.logSeen[entry.GetSequence()] = struct{}{}
		m.logSeenQueue = append(m.logSeenQueue, entry.GetSequence())
		if entry.GetSequence() > m.lastLogSeq {
			m.lastLogSeq = entry.GetSequence()
		}
		if len(m.logSeenQueue) > maxLogEntries+64 {
			drop := len(m.logSeenQueue) - maxLogEntries
			for _, seq := range m.logSeenQueue[:drop] {
				delete(m.logSeen, seq)
			}
			m.logSeenQueue = m.logSeenQueue[drop:]
		}
	}
	m.logRing = append(m.logRing, viewmodel.ProjectLogEntry(entry))
	if len(m.logRing) > maxLogEntries {
		m.logRing = m.logRing[len(m.logRing)-maxLogEntries:]
	}
	m.logStale = false
	m.snap.Logs.Entries = m.logRing
	m.snap.Logs.Stale = false
	at := entry.GetAt().AsTime()
	m.snap.Logs.LastAt = &at
	// Coalesce log repaints: pushing the full snapshot to every page on each
	// log byte is O(n^2) over a busy stream. Mark dirty and push on the next
	// clock tick (~1 Hz), matching DESIGN §14 "coalesce per frame".
	m.logsDirty = true
	return m, recvLogCmd(m.logGen, m.logStream)
}

func (m *Model) handleTrafficStreamReady(msg trafficStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.trafficGen {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	m.trafficConnecting = false
	if msg.err != nil {
		m.trafficStale = true
		m.pushPages()
		return m, m.retryStream("traffic")
	}
	m.trafficStream = msg.stream
	m.trafficAttempt = 0
	return m, recvTrafficCmd(m.trafficGen, m.trafficStream)
}

func (m *Model) handleTrafficSample(msg trafficSampleMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.trafficGen {
		return m, nil
	}
	if msg.err != nil {
		m.trafficStream = nil
		if m.ctx.Err() != nil {
			return m, nil
		}
		m.trafficStale = true
		m.pushPages()
		return m, m.retryStream("traffic")
	}
	sample := msg.sample
	if sample == nil {
		m.trafficStream = nil
		return m, m.retryStream("traffic")
	}
	m.appendTraffic(viewmodel.ProjectTrafficSample(sample))
	m.pushPages()
	return m, recvTrafficCmd(m.trafficGen, m.trafficStream)
}

func (m *Model) retryStream(which string) tea.Cmd {
	if m.opts.DisableLiveTicks || m.ctx.Err() != nil {
		return nil
	}
	attempt := 1
	if which == "logs" {
		m.logAttempt++
		attempt = m.logAttempt
	} else {
		m.trafficAttempt++
		attempt = m.trafficAttempt
	}
	return streamRetryCmd(which, attempt)
}

func (m *Model) handleTestStreamReady(msg testStreamReadyMsg) (tea.Model, tea.Cmd) {
	op, ok := m.pending[msg.op]
	if !ok {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		return m, m.finishOp(msg.op, msg.err)
	}
	op.started = true
	op.testStream = msg.stream
	m.pending[msg.op] = op
	return m, recvTestEventCmd(msg.op, msg.stream)
}

func (m *Model) handleTestEvent(msg testEventMsg) (tea.Model, tea.Cmd) {
	op, ok := m.pending[msg.op]
	if !ok {
		return m, nil
	}
	if msg.err != nil {
		// EOF without a terminal Done event is an incomplete operation, not a
		// success: report it truthfully.
		if errors.Is(msg.err, io.EOF) {
			return m, m.finishOp(msg.op, errStreamEndedEarly)
		}
		return m, m.finishOp(msg.op, msg.err)
	}
	ev := msg.event
	if ev == nil {
		return m, m.finishOp(msg.op, errStreamEndedEarly)
	}
	if p := ev.GetProgress(); p != nil && (p.GetTotal() > 0 || p.GetCompleted() > 0) {
		// Skipped/unsupported nodes are reported outside the eligible probe
		// totals; a zero progress message must never reset a real counter.
		op.completed = p.GetCompleted()
		op.total = p.GetTotal()
		m.pending[msg.op] = op
	}
	if ev.GetDone() {
		var err error
		if ev.GetError() != "" {
			err = errors.New(ev.GetError())
		}
		return m, m.finishOp(msg.op, err)
	}
	return m, recvTestEventCmd(msg.op, op.testStream)
}

func (m *Model) handleRefreshStreamReady(msg refreshStreamReadyMsg) (tea.Model, tea.Cmd) {
	op, ok := m.pending[msg.op]
	if !ok {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		return m, m.finishOp(msg.op, msg.err)
	}
	op.started = true
	op.refreshStream = msg.stream
	m.pending[msg.op] = op
	return m, recvRefreshEventCmd(msg.op, msg.stream)
}

func (m *Model) handleRefreshEvent(msg refreshEventMsg) (tea.Model, tea.Cmd) {
	op, ok := m.pending[msg.op]
	if !ok {
		return m, nil
	}
	if msg.err != nil {
		if errors.Is(msg.err, io.EOF) {
			return m, m.finishOp(msg.op, errStreamEndedEarly)
		}
		return m, m.finishOp(msg.op, msg.err)
	}
	ev := msg.event
	if ev == nil {
		return m, m.finishOp(msg.op, errStreamEndedEarly)
	}
	if p := ev.GetProgress(); p != nil && (p.GetTotal() > 0 || p.GetCompleted() > 0) {
		op.completed = p.GetCompleted()
		op.total = p.GetTotal()
		m.pending[msg.op] = op
	}
	if ev.GetDone() {
		var err error
		if ev.GetError() != "" {
			err = errors.New(ev.GetError())
		}
		return m, m.finishOp(msg.op, err)
	}
	return m, recvRefreshEventCmd(msg.op, op.refreshStream)
}

func (m *Model) handleDetail(msg detailMsg) (tea.Model, tea.Cmd) {
	// Ignore a response from an older connection epoch or one superseded by a
	// newer detail already applied for this node.
	if msg.epoch != m.snapshotEpoch {
		return m, nil
	}
	if queued, ok := m.detailsQueued[msg.id]; ok && queued == msg.rev {
		delete(m.detailsQueued, msg.id)
		delete(m.detailQueuedAt, msg.id)
	}
	if cached, ok := m.detailRev[msg.id]; ok && msg.rev < cached {
		return m, nil
	}
	if msg.err != nil {
		if m.ctx.Err() != nil {
			return m, nil
		}
		return m, m.notify("Node detail unavailable", rpcErrorText(msg.err), theme.StatusWarning)
	}
	if msg.detail == nil {
		return m, nil
	}
	m.details[msg.id] = viewmodel.ProjectNodeDetail(msg.detail, m.snap.ActiveNodeID(), m.now)
	if msg.rev > m.detailRev[msg.id] {
		m.detailRev[msg.id] = msg.rev
	}
	m.detailFetchedAt[msg.id] = m.now
	m.mergeRootState()
	m.pushPages()
	return m, nil
}

func (m *Model) handleConfig(msg configMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m, m.notify("Config unavailable", rpcErrorText(msg.err), theme.StatusWarning)
	}
	if msg.resp != nil {
		m.snap.Config = viewmodel.ProjectConfig(msg.resp)
		m.pushPages()
	}
	return m, nil
}

func (m *Model) handleMutation(msg mutationMsg) (tea.Model, tea.Cmd) {
	status := theme.StatusSuccess
	title := "Saved"
	if msg.Err != nil {
		status = theme.StatusDanger
		title = "Request failed"
	}
	if msg.Message != "" && msg.Err == nil {
		title = msg.Message
	}

	var cmds []tea.Cmd
	// Root owns modal delivery: forward the mutation result to the top modal
	// first so a successful form closes immediately without waiting for another
	// keypress. Forms ignore unrelated or duplicate results, so the page-level
	// forwarding below cannot double-complete or double-RPC.
	if len(m.modals) > 0 {
		top := m.modals[len(m.modals)-1]
		next, cmd := top.Update(msg.MutationResult)
		m.modals[len(m.modals)-1] = next
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
		if next.Closed() {
			if c := m.closeTopModal(); c != nil {
				cmds = append(cmds, c)
			}
		}
	}

	for page, p := range m.pages {
		next, cmd := p.Update(msg.MutationResult)
		m.pages[page] = next
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	cmds = append(cmds, m.notify(title, errorDetail(msg.Err), status), m.reloadSnapshotCmd())
	return m, tea.Batch(cmds...)
}

func (m *Model) handleOpEnd(msg opEndMsg) (tea.Model, tea.Cmd) {
	return m, m.finishOp(msg.id, msg.err)
}

func (m *Model) appendActivity(level viewmodel.LogLevel, source, message string) {
	if message == "" {
		return
	}
	if n := len(m.activity); n > 0 {
		last := m.activity[n-1]
		if last.Message == message && m.now.Sub(last.At) < time.Second {
			return
		}
	}
	m.activity = append(m.activity, viewmodel.ActivityView{At: m.now, Level: level, Source: source, Message: message})
	if len(m.activity) > maxActivity {
		m.activity = m.activity[len(m.activity)-maxActivity:]
	}
	m.snap.Activity = m.activity
}

func (m *Model) resetStreams() {
	if m.eventStream != nil {
		_ = m.eventStream.Close()
	}
	if m.logStream != nil {
		_ = m.logStream.Close()
	}
	if m.trafficStream != nil {
		_ = m.trafficStream.Close()
	}
	m.eventStream, m.logStream, m.trafficStream = nil, nil, nil
	m.eventConnecting, m.logConnecting, m.trafficConnecting = false, false, false
}

func errorDetail(err error) string {
	if err == nil {
		return ""
	}
	return rpcErrorText(err)
}

func timePtr(t time.Time) *time.Time { return &t }
