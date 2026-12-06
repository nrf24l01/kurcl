package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Update handles all messages on Bubble Tea's single update goroutine. RPC and
// stream work only happens inside tea.Cmd functions, never here.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.layoutComponents()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(1, msg.Width)
		m.height = max(1, msg.Height)
		m.layoutComponents()
		m.rebuildNodeRows()
		m.rebuildSubRows()
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.KeyReleaseMsg:
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if !m.busy {
			return m, nil
		}
		return m, cmd
	case progress.FrameMsg:
		var cmd tea.Cmd
		m.progress, cmd = m.progress.Update(msg)
		if !m.busy {
			return m, nil
		}
		return m, cmd

	case snapshotMsg:
		return m.handleSnapshot(msg)
	case connectResultMsg:
		return m.handleConnectResult(msg)
	case disconnectResultMsg:
		return m.handleDisconnectResult(msg)
	case reconnectResultMsg:
		return m.handleReconnectResult(msg)
	case restartCoreResultMsg:
		return m.handleRestartCoreResult(msg)
	case selectNodeResultMsg:
		return m.handleSelectNodeResult(msg)
	case nodeUpdatedMsg:
		return m.handleNodeUpdated(msg)
	case nodeDetailMsg:
		return m.handleNodeDetail(msg)
	case addNodeResultMsg:
		return m.handleAddNodeResult(msg)
	case addSubscriptionResultMsg:
		return m.handleAddSubscriptionResult(msg)
	case removeSubscriptionResultMsg:
		return m.handleRemoveSubscriptionResult(msg)
	case subscriptionUpdatedMsg:
		return m.handleSubscriptionUpdated(msg)
	case configMsg:
		return m.handleConfig(msg)
	case reloadConfigResultMsg:
		return m.handleReloadConfigResult(msg)
	case coreStatusMsg:
		return m.handleCoreStatus(msg)
	case testStreamReadyMsg:
		return m.handleTestStreamReady(msg)
	case testEventMsg:
		return m.handleTestEvent(msg)
	case refreshStreamReadyMsg:
		return m.handleRefreshStreamReady(msg)
	case refreshEventMsg:
		return m.handleRefreshEvent(msg)
	case eventStreamReadyMsg:
		return m.handleEventStreamReady(msg)
	case eventMsg:
		return m.handleEventMsg(msg)
	case logStreamReadyMsg:
		return m.handleLogStreamReady(msg)
	case logEntryMsg:
		return m.handleLogEntry(msg)
	case trafficStreamReadyMsg:
		return m.handleTrafficStreamReady(msg)
	case trafficSampleMsg:
		return m.handleTrafficSample(msg)
	case reconnectTickMsg:
		return m.handleReconnectTick(msg)
	case logReconnectTickMsg:
		return m.handleLogReconnectTick(msg)
	case trafficReconnectTickMsg:
		return m.handleTrafficReconnectTick(msg)
	case refreshTickMsg:
		return m.handleRefreshTick()
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keymap.ForceQuit) {
		m.cancel()
		return m, tea.Quit
	}
	if m.confirm != nil {
		return m.handleConfirmKey(msg)
	}
	if m.input != inputNone {
		return m.handleInputKey(msg)
	}

	switch {
	case key.Matches(msg, m.keymap.Quit):
		// Quitting the TUI must never disconnect the daemon or stop streams
		// owned by other clients. It only cancels this process's RPC context.
		m.cancel()
		return m, tea.Quit
	case key.Matches(msg, m.keymap.Help):
		m.help.ShowAll = !m.help.ShowAll
		m.layoutComponents()
		return m, nil
	case key.Matches(msg, m.keymap.NextView):
		cmd := m.switchView(viewID((int(m.view) + 1) % len(viewNames)))
		return m, cmd
	case key.Matches(msg, m.keymap.PrevView):
		next := (int(m.view) - 1 + len(viewNames)) % len(viewNames)
		cmd := m.switchView(viewID(next))
		return m, cmd
	case key.Matches(msg, m.keymap.Back):
		if m.showDetail {
			m.showDetail = false
			m.layoutComponents()
			return m, nil
		}
		if m.busy {
			m.cancelOperation()
			return m, nil
		}
	}

	switch m.view {
	case viewDashboard:
		return m.handleDashboardKey(msg)
	case viewNodes:
		return m.handleNodesKey(msg)
	case viewSubscriptions:
		return m.handleSubscriptionsKey(msg)
	case viewLogs:
		return m.handleLogsKey(msg)
	case viewSettings:
		return m.handleSettingsKey(msg)
	}
	return m, nil
}

func (m *Model) switchView(v viewID) tea.Cmd {
	m.view = v
	m.showDetail = false
	m.nodeTable.Blur()
	m.subTable.Blur()
	var cmds []tea.Cmd
	switch v {
	case viewNodes:
		m.nodeTable.Focus()
	case viewSubscriptions:
		m.subTable.Focus()
	case viewLogs:
		// Render everything buffered while another view was active.
		m.rebuildLogs()
		m.logsDirty = false
		if m.logsFollow && !m.logsPaused {
			m.logsViewport.GotoBottom()
		}
	case viewSettings:
		if !m.configLoaded {
			m.configLoaded = true
			cmds = append(cmds, getConfigCmd(m.ctx, m.client), getCoreStatusCmd(m.ctx, m.client))
		}
	}
	m.layoutComponents()
	return tea.Batch(cmds...)
}

func (m Model) handleDashboardKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keymap.Connect):
		cmd := m.startConnect()
		return m, cmd
	case key.Matches(msg, m.keymap.Disconnect):
		m.confirm = &confirmState{kind: confirmDisconnect, title: "Disconnect", message: "Stop routing application traffic? The daemon stays running."}
		return m, nil
	case key.Matches(msg, m.keymap.Reconnect):
		cmd := m.startReconnect("")
		return m, cmd
	case key.Matches(msg, m.keymap.RestartCore):
		m.confirm = &confirmState{kind: confirmRestartCore, title: "Restart core", message: "Restart the managed core and restore connectivity?"}
		return m, nil
	case key.Matches(msg, m.keymap.Refresh):
		cmd := m.requestSnapshot()
		return m, cmd
	}
	return m, nil
}

func (m Model) handleNodesKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.showDetail {
		if key.Matches(msg, m.keymap.Details, m.keymap.Back) {
			m.showDetail = false
			m.layoutComponents()
			return m, nil
		}
		var cmd tea.Cmd
		m.detailViewport, cmd = m.detailViewport.Update(msg)
		return m, cmd
	}
	switch {
	case key.Matches(msg, m.keymap.Filter):
		m.filterInput.SetValue(m.nodeFilter)
		cmd := m.focusInput(inputNodeFilter)
		return m, cmd
	case key.Matches(msg, m.keymap.Details):
		id := m.selectedNodeID()
		if id == "" {
			return m, nil
		}
		m.showDetail = true
		m.detailNodeID = id
		if d := m.nodeDetails[id]; d != nil {
			m.setDetailContent(d)
			m.layoutComponents()
			return m, nil
		}
		m.detailViewport.SetContent("Loading node detail…")
		m.layoutComponents()
		return m, getNodeDetailCmd(m.ctx, m.client, id)
	case key.Matches(msg, m.keymap.SelectNode):
		id := m.selectedNodeID()
		if id == "" {
			return m, nil
		}
		cmd := m.startSelectNode(id)
		return m, cmd
	case key.Matches(msg, m.keymap.ToggleEnable):
		n := m.selectedNode()
		if n == nil {
			return m, nil
		}
		if n.GetEnabled() {
			cmd := m.startDisableNode(n.GetId())
			return m, cmd
		}
		cmd := m.startEnableNode(n.GetId())
		return m, cmd
	case key.Matches(msg, m.keymap.Test):
		id := m.selectedNodeID()
		if id == "" {
			return m, nil
		}
		cmd := m.startTest(id, false)
		return m, cmd
	case key.Matches(msg, m.keymap.TestAll):
		cmd := m.startTest("", true)
		return m, cmd
	case key.Matches(msg, m.keymap.Sort):
		m.nodeSort = (m.nodeSort + 1) % 5
		m.rebuildNodeRows()
		m.statusMsg = "sort: " + m.nodeSort.String()
		return m, nil
	case key.Matches(msg, m.keymap.Add):
		m.uriInput.SetValue("")
		cmd := m.focusInput(inputNodeURI)
		return m, cmd
	case key.Matches(msg, m.keymap.Refresh):
		cmd := m.requestSnapshot()
		return m, cmd
	}
	var cmd tea.Cmd
	m.nodeTable, cmd = m.nodeTable.Update(msg)
	return m, cmd
}

func (m Model) handleSubscriptionsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keymap.Add):
		m.urlInput.SetValue("")
		m.nameInput.SetValue("")
		cmd := m.focusInput(inputSubURL)
		return m, cmd
	case key.Matches(msg, m.keymap.Refresh, m.keymap.Submit):
		id := m.selectedSubID()
		if id == "" {
			return m, nil
		}
		cmd := m.startRefresh(id, false)
		return m, cmd
	case key.Matches(msg, m.keymap.RefreshAll):
		cmd := m.startRefresh("", true)
		return m, cmd
	case key.Matches(msg, m.keymap.Remove):
		sub := m.selectedSubscription()
		if sub == nil {
			return m, nil
		}
		m.confirm = &confirmState{
			kind:    confirmRemoveSubscription,
			title:   "Remove subscription",
			message: "Remove " + sanitizeLine(sub.GetName()) + "? Nodes still referenced by another source or imported manually are kept.",
			id:      sub.GetId(),
		}
		return m, nil
	case key.Matches(msg, m.keymap.ToggleEnable):
		sub := m.selectedSubscription()
		if sub == nil {
			return m, nil
		}
		if sub.GetEnabled() {
			cmd := m.startDisableSubscription(sub.GetId())
			return m, cmd
		}
		cmd := m.startEnableSubscription(sub.GetId())
		return m, cmd
	}
	var cmd tea.Cmd
	m.subTable, cmd = m.subTable.Update(msg)
	return m, cmd
}

func (m Model) handleLogsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keymap.Pause):
		m.logsPaused = !m.logsPaused
		if !m.logsPaused {
			m.logsFollow = true
			m.rebuildLogs()
			m.logsViewport.GotoBottom()
		}
		return m, nil
	case key.Matches(msg, m.keymap.Follow):
		m.logsPaused = false
		m.logsFollow = true
		m.rebuildLogs()
		m.logsViewport.GotoBottom()
		return m, nil
	case key.Matches(msg, m.keymap.Filter):
		m.logSearchInput.SetValue(m.logSearch)
		cmd := m.focusInput(inputLogSearch)
		return m, cmd
	case key.Matches(msg, m.keymap.Level):
		m.cycleLogLevel()
		m.rebuildLogs()
		m.logsDirty = false
		return m, nil
	case key.Matches(msg, m.keymap.Source):
		m.cycleLogSource()
		m.rebuildLogs()
		m.logsDirty = false
		return m, nil
	}
	var cmd tea.Cmd
	m.logsViewport, cmd = m.logsViewport.Update(msg)
	return m, cmd
}

func (m Model) handleSettingsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keymap.Connect):
		cmd := m.startConnect()
		return m, cmd
	case key.Matches(msg, m.keymap.Disconnect):
		m.confirm = &confirmState{kind: confirmDisconnect, title: "Disconnect", message: "Stop routing application traffic? The daemon stays running."}
		return m, nil
	case key.Matches(msg, m.keymap.Reconnect):
		cmd := m.startReconnect("")
		return m, cmd
	case key.Matches(msg, m.keymap.RestartCore):
		m.confirm = &confirmState{kind: confirmRestartCore, title: "Restart core", message: "Restart the managed core and restore connectivity?"}
		return m, nil
	case key.Matches(msg, m.keymap.ReloadConfig):
		m.confirm = &confirmState{kind: confirmReloadConfig, title: "Reload config", message: "Validate and reload the on-disk config? Invalid config keeps the current runtime."}
		return m, nil
	case key.Matches(msg, m.keymap.Refresh):
		m.configLoaded = true
		return m, tea.Batch(getConfigCmd(m.ctx, m.client), getCoreStatusCmd(m.ctx, m.client))
	}
	var cmd tea.Cmd
	m.configViewport, cmd = m.configViewport.Update(msg)
	return m, cmd
}

func (m Model) handleInputKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch m.input {
	case inputSubURL, inputSubName:
		if key.Matches(msg, m.keymap.Back) {
			m.blurInputs()
			m.subField = 0
			return m, nil
		}
		if key.Matches(msg, m.keymap.Submit) {
			if m.input == inputSubURL {
				cmd := m.focusSubField(1)
				return m, cmd
			}
			url := strings.TrimSpace(m.urlInput.Value())
			name := strings.TrimSpace(m.nameInput.Value())
			if url == "" {
				m.errorMsg = "subscription URL is required"
				return m, nil
			}
			m.blurInputs()
			cmd := m.startAddSubscription(url, name)
			return m, cmd
		}
		if msg.String() == "shift+tab" {
			cmd := m.focusSubField(0)
			return m, cmd
		}
		if msg.String() == "tab" {
			if m.input == inputSubURL {
				cmd := m.focusSubField(1)
				return m, cmd
			}
			cmd := m.focusSubField(0)
			return m, cmd
		}
	default:
		if msg.String() == "tab" || msg.String() == "shift+tab" {
			switch m.input {
			case inputNodeFilter:
				m.nodeFilter = strings.TrimSpace(m.filterInput.Value())
				m.blurInputs()
				m.rebuildNodeRows()
			case inputLogSearch:
				m.logSearch = strings.TrimSpace(m.logSearchInput.Value())
				m.blurInputs()
				m.rebuildLogs()
				m.logsDirty = false
			}
			return m, nil
		}
		if key.Matches(msg, m.keymap.Back) {
			switch m.input {
			case inputNodeFilter:
				m.filterInput.SetValue(m.nodeFilter)
			case inputLogSearch:
				m.logSearchInput.SetValue(m.logSearch)
			}
			m.blurInputs()
			return m, nil
		}
		if key.Matches(msg, m.keymap.Submit) {
			switch m.input {
			case inputNodeFilter:
				m.nodeFilter = strings.TrimSpace(m.filterInput.Value())
				m.blurInputs()
				m.rebuildNodeRows()
			case inputNodeURI:
				uri := strings.TrimSpace(m.uriInput.Value())
				if uri == "" {
					m.errorMsg = "node URI is required"
					return m, nil
				}
				m.blurInputs()
				cmd := m.startAddNode(uri)
				return m, cmd
			case inputLogSearch:
				m.logSearch = strings.TrimSpace(m.logSearchInput.Value())
				m.blurInputs()
				m.rebuildLogs()
				m.logsDirty = false
			}
			return m, nil
		}
	}
	in := m.activeInput()
	if in == nil {
		return m, nil
	}
	updated, cmd := in.Update(msg)
	m.setActiveInput(updated)
	return m, cmd
}

func (m Model) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keymap.ConfirmYes) {
		confirm := m.confirm
		m.confirm = nil
		switch confirm.kind {
		case confirmRemoveSubscription:
			cmd := m.startRemoveSubscription(confirm.id)
			return m, cmd
		case confirmRestartCore:
			cmd := m.startRestartCore()
			return m, cmd
		case confirmReloadConfig:
			cmd := m.startReloadConfig()
			return m, cmd
		case confirmDisconnect:
			cmd := m.startDisconnect()
			return m, cmd
		}
		return m, nil
	}
	if key.Matches(msg, m.keymap.ConfirmNo) {
		m.confirm = nil
	}
	return m, nil
}

func (m *Model) startConfirm(kind confirmKind, title, message, id string) {
	m.confirm = &confirmState{kind: kind, title: title, message: message, id: id}
}

func (m *Model) startConnect() tea.Cmd {
	ctx, op, tick := m.beginOperation("connecting")
	if ctx == nil {
		return nil
	}
	return tea.Batch(connectCmd(ctx, m.client, op), tick)
}

func (m *Model) startDisconnect() tea.Cmd {
	ctx, op, tick := m.beginOperation("disconnecting")
	if ctx == nil {
		return nil
	}
	return tea.Batch(disconnectCmd(ctx, m.client, op), tick)
}

func (m *Model) startReconnect(nodeID string) tea.Cmd {
	ctx, op, tick := m.beginOperation("reconnecting")
	if ctx == nil {
		return nil
	}
	return tea.Batch(reconnectCmd(ctx, m.client, op, nodeID), tick)
}

func (m *Model) startRestartCore() tea.Cmd {
	ctx, op, tick := m.beginOperation("restarting core")
	if ctx == nil {
		return nil
	}
	return tea.Batch(restartCoreCmd(ctx, m.client, op), tick)
}

func (m *Model) startReloadConfig() tea.Cmd {
	ctx, op, tick := m.beginOperation("reloading config")
	if ctx == nil {
		return nil
	}
	return tea.Batch(reloadConfigCmd(ctx, m.client, op), tick)
}

func (m *Model) startSelectNode(id string) tea.Cmd {
	ctx, op, tick := m.beginOperation("selecting node")
	if ctx == nil {
		return nil
	}
	return tea.Batch(selectNodeCmd(ctx, m.client, op, id), tick)
}

func (m *Model) startEnableNode(id string) tea.Cmd {
	ctx, op, tick := m.beginOperation("enabling node")
	if ctx == nil {
		return nil
	}
	return tea.Batch(enableNodeCmd(ctx, m.client, op, id), tick)
}

func (m *Model) startDisableNode(id string) tea.Cmd {
	ctx, op, tick := m.beginOperation("disabling node")
	if ctx == nil {
		return nil
	}
	return tea.Batch(disableNodeCmd(ctx, m.client, op, id), tick)
}

func (m *Model) startAddNode(uri string) tea.Cmd {
	ctx, op, tick := m.beginOperation("adding node")
	if ctx == nil {
		return nil
	}
	return tea.Batch(addNodeCmd(ctx, m.client, op, uri), tick)
}

func (m *Model) startAddSubscription(url, name string) tea.Cmd {
	ctx, op, tick := m.beginOperation("adding subscription")
	if ctx == nil {
		return nil
	}
	return tea.Batch(addSubscriptionCmd(ctx, m.client, op, url, name), tick)
}

func (m *Model) startRemoveSubscription(id string) tea.Cmd {
	ctx, op, tick := m.beginOperation("removing subscription")
	if ctx == nil {
		return nil
	}
	return tea.Batch(removeSubscriptionCmd(ctx, m.client, op, id), tick)
}

func (m *Model) startEnableSubscription(id string) tea.Cmd {
	ctx, op, tick := m.beginOperation("enabling subscription")
	if ctx == nil {
		return nil
	}
	return tea.Batch(enableSubscriptionCmd(ctx, m.client, op, id), tick)
}

func (m *Model) startDisableSubscription(id string) tea.Cmd {
	ctx, op, tick := m.beginOperation("disabling subscription")
	if ctx == nil {
		return nil
	}
	return tea.Batch(disableSubscriptionCmd(ctx, m.client, op, id), tick)
}

func (m *Model) startTest(nodeID string, all bool) tea.Cmd {
	if m.capabilities != nil {
		if p := m.capabilities.GetProbe(); p != nil && !p.GetSupported() {
			m.errorMsg = "probe unsupported by core: " + valueOr(sanitizeLine(p.GetReason()), "reason unavailable")
			return nil
		}
	}
	label := "testing node"
	if all {
		label = "testing all nodes"
	}
	ctx, op, tick := m.beginOperation(label)
	if ctx == nil {
		return nil
	}
	req := &kurclv1.TestNodesRequest{}
	if all {
		req.Target = &kurclv1.TestNodesRequest_All{All: true}
	} else {
		req.Target = &kurclv1.TestNodesRequest_NodeId{NodeId: nodeID}
	}
	return tea.Batch(startTestCmd(ctx, m.client, op, req), tick)
}

func (m *Model) startRefresh(subID string, all bool) tea.Cmd {
	label := "refreshing subscription"
	if all {
		label = "refreshing all subscriptions"
	}
	ctx, op, tick := m.beginOperation(label)
	if ctx == nil {
		return nil
	}
	req := &kurclv1.RefreshSubscriptionsRequest{}
	if all {
		req.Target = &kurclv1.RefreshSubscriptionsRequest_All{All: true}
	} else {
		req.Target = &kurclv1.RefreshSubscriptionsRequest_SubscriptionId{SubscriptionId: subID}
	}
	return tea.Batch(startRefreshCmd(ctx, m.client, op, req), tick)
}

func (m Model) handleSnapshot(msg snapshotMsg) (tea.Model, tea.Cmd) {
	if msg.gen != 0 && msg.gen != m.snapshotGen {
		// A newer snapshot superseded this response.
		return m, nil
	}
	m.snapshotInFlight = false
	if msg.err != nil {
		if m.eventStream != nil {
			// The live event stream is still delivering state; a manual
			// refresh failure should not pretend the daemon is gone.
			m.connection = connConnected
			m.errorMsg = "snapshot: " + rpcErrorText(msg.err)
			return m, nil
		}
		m.connection = connReconnecting
		if !m.ready {
			m.connection = connOffline
		}
		m.eventErr = "snapshot: " + rpcErrorText(msg.err)
		m.errorMsg = m.eventErr
		if m.reconnectScheduled || m.ctx.Err() != nil {
			return m, nil
		}
		m.reconnectAttempt++
		m.reconnectScheduled = true
		return m, reconnectTickCmd(m.reconnectAttempt)
	}
	resp := msg.resp
	if resp == nil {
		m.eventErr = "snapshot: empty response"
		m.errorMsg = m.eventErr
		return m, nil
	}
	cursor := resp.GetCursor()
	restarted := false
	stale := false
	if cursor != nil {
		id := cursor.GetSnapshotId()
		restarted = id != "" && m.snapshotID != "" && id != m.snapshotID
		// Same generation, but the live event stream has already applied newer
		// state. Applying this older response would silently roll the UI back;
		// the cursor must not regress either. A changed snapshot id is a new
		// generation (daemon restart) and is always applied.
		stale = !restarted && m.lastEventSeq > 0 && cursor.GetSequence() < m.lastEventSeq
	}

	m.ready = true
	m.connection = connConnected
	m.reconnectAttempt = 0
	m.reconnectScheduled = false
	m.logResyncResets = 0
	m.eventErr = ""
	m.clearError()
	if !stale {
		m.status = resp.GetStatus()
		m.capabilities = resp.GetCoreCapabilities()
		m.nodes = resp.GetNodes()
		m.subs = resp.GetSubscriptions()
		// The snapshot is authoritative for current health; discard test
		// results that predate it so a later ping cannot resurrect old
		// connectivity state.
		m.nodeConnectivity = make(map[string]*nodeConnectivityState)
		m.pruneNodeDetails()
		m.reconcileStreamCapabilities()
	}
	if cursor != nil {
		switch {
		case restarted:
			// A different snapshot generation means the daemon restarted or
			// rewound its sequence. Trust the new cursor even when lower.
			m.lastEventSeq = cursor.GetSequence()
		case cursor.GetSequence() > m.lastEventSeq:
			// Keep the cursor monotonic. Events may arrive while the snapshot
			// call is in flight; moving the cursor backwards would make the
			// next live event look like a gap and loop through resyncs.
			m.lastEventSeq = cursor.GetSequence()
		}
		if restarted {
			m.resetStreamCursors()
			m.nodeConnectivity = make(map[string]*nodeConnectivityState)
		}
		m.snapshotID = cursor.GetSnapshotId()
	}
	if !stale {
		m.syncActiveFlags()
		m.rebuildNodeRows()
		m.rebuildSubRows()
	}

	var cmds []tea.Cmd
	if m.eventStream == nil && !m.eventConnecting {
		m.eventGen++
		m.eventConnecting = true
		cmds = append(cmds, watchEventsCmd(m.ctx, m.client, m.eventGen, resp.GetCursor()))
	}
	if m.logStream == nil && !m.logConnecting && m.capabilities.GetStreams().GetLogs() {
		m.logGen++
		m.logConnecting = true
		cmds = append(cmds, watchLogsCmd(m.ctx, m.client, m.logGen, m.lastLogSeq))
	}
	if m.trafficStream == nil && !m.trafficConnecting && m.capabilities.GetStreams().GetTraffic() {
		m.trafficGen++
		m.trafficConnecting = true
		cmds = append(cmds, watchTrafficCmd(m.ctx, m.client, m.trafficGen))
	}
	if id := m.activeNodeID(); id != "" {
		cmds = append(cmds, getNodeDetailCmd(m.ctx, m.client, id))
	}
	if m.snapshotQueued {
		m.snapshotQueued = false
		cmds = append(cmds, m.requestSnapshot())
	}
	m.layoutComponents()
	return m, tea.Batch(cmds...)
}

// resetStreamCursors discards stream cursors and connections that belong to a
// previous daemon snapshot generation. The snapshot start logic then opens new
// streams from the new cursor.
func (m *Model) resetStreamCursors() {
	if m.eventStream != nil {
		_ = m.eventStream.Close()
		m.eventStream = nil
	}
	m.eventConnecting = false
	m.eventGen++
	m.reconnectScheduled = false

	if m.logStream != nil {
		_ = m.logStream.Close()
		m.logStream = nil
	}
	m.logConnecting = false
	m.logReconnectScheduled = false
	m.logReconnectAttempt = 0
	m.lastLogSeq = 0
	// A new snapshot generation may reuse sequence numbers; dedupe is scoped
	// to the generation, so clear it here.
	m.logSeen = make(map[uint64]struct{})
	m.logSeenQueue = nil

	if m.trafficStream != nil {
		_ = m.trafficStream.Close()
		m.trafficStream = nil
	}
	m.trafficConnecting = false
	m.trafficReconnectScheduled = false
	m.trafficReconnectAttempt = 0
	m.prevTraffic = nil
	m.traffic = nil
	m.trafficUpTotal = 0
	m.trafficDownTotal = 0
	m.trafficValid = false
	m.upRate = 0
	m.downRate = 0
}

func (m Model) handleConnectResult(msg connectResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "connect: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.resp != nil && msg.resp.GetStatus() != nil {
		m.status = msg.resp.GetStatus()
		m.syncActiveFlags()
		m.rebuildNodeRows()
	}
	m.setStatus("connect requested")
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleDisconnectResult(msg disconnectResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "disconnect: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.resp != nil && msg.resp.GetStatus() != nil {
		m.status = msg.resp.GetStatus()
		m.syncActiveFlags()
		m.rebuildNodeRows()
	}
	m.setStatus("disconnect requested")
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleReconnectResult(msg reconnectResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "reconnect: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.resp != nil && msg.resp.GetStatus() != nil {
		m.status = msg.resp.GetStatus()
		m.syncActiveFlags()
		m.rebuildNodeRows()
	}
	m.setStatus("reconnect requested")
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleRestartCoreResult(msg restartCoreResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "restart core: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.resp != nil && msg.resp.GetDaemon() != nil {
		m.status = msg.resp.GetDaemon()
		m.syncActiveFlags()
		m.rebuildNodeRows()
	}
	m.setStatus("core restart requested")
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleSelectNodeResult(msg selectNodeResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "select node: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.resp != nil && msg.resp.GetStatus() != nil {
		m.status = msg.resp.GetStatus()
		m.syncActiveFlags()
		m.rebuildNodeRows()
	}
	m.setStatus("node selection requested")
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleNodeUpdated(msg nodeUpdatedMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "update node: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.node != nil {
		if i := m.nodeIndex(msg.node.GetId()); i >= 0 {
			m.nodes[i] = msg.node
		}
		m.rebuildNodeRows()
		m.statusMsg = "node updated"
	}
	return m, nil
}

func (m Model) handleNodeDetail(msg nodeDetailMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.nodeDetailErr[msg.id] = "unavailable: " + rpcErrorText(msg.err)
		if m.showDetail && msg.id == m.detailNodeID {
			m.detailViewport.SetContent(sanitizeMultiline(m.nodeDetailErr[msg.id]))
		}
		return m, nil
	}
	if msg.detail == nil {
		m.nodeDetailErr[msg.id] = "unavailable: empty node detail"
		if m.showDetail && msg.id == m.detailNodeID {
			m.detailViewport.SetContent(sanitizeMultiline(m.nodeDetailErr[msg.id]))
		}
		return m, nil
	}
	delete(m.nodeDetailErr, msg.id)
	m.nodeDetails[msg.id] = msg.detail
	if m.showDetail && msg.id == m.detailNodeID {
		m.setDetailContent(msg.detail)
	}
	return m, nil
}

func (m Model) handleAddNodeResult(msg addNodeResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "add node: " + rpcErrorText(msg.err)
		cmd := m.focusInput(inputNodeURI)
		return m, cmd
	}
	m.setStatus("node added")
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleAddSubscriptionResult(msg addSubscriptionResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "add subscription: " + rpcErrorText(msg.err)
		cmd := m.focusInput(inputSubURL)
		return m, cmd
	}
	imported := uint32(0)
	if msg.resp != nil {
		imported = msg.resp.GetImportedNodes()
	}
	m.statusMsg = fmt.Sprintf("subscription added (%d nodes)", imported)
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleRemoveSubscriptionResult(msg removeSubscriptionResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "remove subscription: " + rpcErrorText(msg.err)
		return m, nil
	}
	removed := uint32(0)
	if msg.resp != nil {
		removed = msg.resp.GetRemovedNodes()
	}
	m.statusMsg = fmt.Sprintf("subscription removed (%d nodes no longer referenced)", removed)
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleSubscriptionUpdated(msg subscriptionUpdatedMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "update subscription: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.sub != nil {
		for i, s := range m.subs {
			if s != nil && s.GetId() == msg.sub.GetId() {
				m.subs[i] = msg.sub
			}
		}
		m.rebuildSubRows()
		m.statusMsg = "subscription updated"
	}
	return m, nil
}

func (m Model) handleConfig(msg configMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.configLoaded = false
		m.errorMsg = "config: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.resp == nil {
		return m, nil
	}
	m.configYAML = sanitizeMultiline(msg.resp.GetYaml())
	m.configPath = sanitizeLine(msg.resp.GetPath())
	m.configWarnings = sanitizeLines(msg.resp.GetWarnings())
	m.configSummary = summarizeConfig(m.configYAML)
	m.configViewport.SetContent(m.configYAML)
	m.configViewport.GotoTop()
	m.configLoaded = true
	return m, nil
}

func (m Model) handleReloadConfigResult(msg reloadConfigResultMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		return m, nil
	}
	m.finishOperation(msg.op)
	if msg.err != nil {
		m.errorMsg = "reload config: " + rpcErrorText(msg.err)
		return m, nil
	}
	applied := false
	warnings := ""
	if msg.resp != nil {
		applied = msg.resp.GetApplied()
		warnings = msg.resp.GetWarnings()
		if msg.resp.GetStatus() != nil {
			m.status = msg.resp.GetStatus()
		}
	}
	if applied {
		m.statusMsg = "config reloaded"
	} else {
		m.statusMsg = "config reload not applied"
	}
	if warnings != "" {
		m.configWarnings = append(m.configWarnings, sanitizeLine(warnings))
	}
	snapshotCmd := m.requestSnapshot()
	return m, tea.Batch(getConfigCmd(m.ctx, m.client), snapshotCmd)
}

func (m Model) handleCoreStatus(msg coreStatusMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.errorMsg = "core status: " + rpcErrorText(msg.err)
		return m, nil
	}
	if msg.resp == nil {
		return m, nil
	}
	m.capabilities = msg.resp.GetCapabilities()
	if m.status != nil && msg.resp.GetStatus() != nil {
		m.status.Core = msg.resp.GetStatus()
	}
	m.configSummary = summarizeConfig(m.configYAML)
	return m, nil
}

func (m Model) handleTestStreamReady(msg testStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil && msg.stream == nil {
		msg.err = errors.New("empty test stream")
	}
	if msg.op != m.opID {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		m.finishOperation(msg.op)
		if isUnimplemented(msg.err) {
			m.markProbeUnsupported(msg.err)
			return m, nil
		}
		m.errorMsg = "test: " + rpcErrorText(msg.err)
		return m, nil
	}
	m.testStream = msg.stream
	return m, recvTestEventCmd(msg.op, msg.stream)
}

func (m Model) handleTestEvent(msg testEventMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		if errors.Is(msg.err, io.EOF) {
			m.finishOperation(msg.op)
			m.testStream = nil
			m.statusMsg = "test complete"
			return m, nil
		}
		m.finishOperation(msg.op)
		m.testStream = nil
		if isUnimplemented(msg.err) {
			m.markProbeUnsupported(msg.err)
			return m, nil
		}
		if !errors.Is(msg.err, context.Canceled) {
			m.errorMsg = "test stream: " + rpcErrorText(msg.err)
		}
		return m, nil
	}
	ev := msg.event
	if ev == nil {
		return m, recvTestEventCmd(msg.op, msg.stream)
	}
	var cmds []tea.Cmd
	if p := ev.GetProgress(); p != nil {
		cmds = append(cmds, m.updateProgress(p.GetCompleted(), p.GetTotal()))
	}
	if ev.GetError() != "" {
		m.errorMsg = "test: " + sanitizeLine(ev.GetError())
	}
	if r := ev.GetResult(); r != nil {
		m.applyHealthResult(r)
	}
	if ev.GetDone() {
		m.finishOperation(msg.op)
		m.testStream = nil
		if m.errorMsg == "" {
			m.statusMsg = "test complete"
		}
		return m, tea.Batch(cmds...)
	}
	cmds = append(cmds, recvTestEventCmd(msg.op, msg.stream))
	return m, tea.Batch(cmds...)
}

func (m Model) handleRefreshStreamReady(msg refreshStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil && msg.stream == nil {
		msg.err = errors.New("empty refresh stream")
	}
	if msg.op != m.opID {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		m.finishOperation(msg.op)
		m.errorMsg = "refresh: " + rpcErrorText(msg.err)
		return m, nil
	}
	m.refreshStream = msg.stream
	return m, recvRefreshEventCmd(msg.op, msg.stream)
}

func (m Model) handleRefreshEvent(msg refreshEventMsg) (tea.Model, tea.Cmd) {
	if msg.op != m.opID {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		if errors.Is(msg.err, io.EOF) {
			m.finishOperation(msg.op)
			m.refreshStream = nil
			m.statusMsg = "refresh complete"
			return m, nil
		}
		m.finishOperation(msg.op)
		m.refreshStream = nil
		if !errors.Is(msg.err, context.Canceled) {
			m.errorMsg = "refresh stream: " + rpcErrorText(msg.err)
		}
		return m, nil
	}
	ev := msg.event
	if ev == nil {
		return m, recvRefreshEventCmd(msg.op, msg.stream)
	}
	var cmds []tea.Cmd
	if p := ev.GetProgress(); p != nil {
		cmds = append(cmds, m.updateProgress(p.GetCompleted(), p.GetTotal()))
	}
	if ev.GetError() != "" {
		m.errorMsg = "refresh: " + sanitizeLine(ev.GetError())
	}
	if sub := ev.GetSubscription(); sub != nil {
		for i, existing := range m.subs {
			if existing != nil && existing.GetId() == sub.GetId() {
				m.subs[i] = sub
			}
		}
		m.rebuildSubRows()
	}
	if ev.GetDone() {
		m.finishOperation(msg.op)
		m.refreshStream = nil
		if m.errorMsg == "" {
			m.statusMsg = "refresh complete"
		}
		return m, tea.Batch(cmds...)
	}
	cmds = append(cmds, recvRefreshEventCmd(msg.op, msg.stream))
	return m, tea.Batch(cmds...)
}

func (m Model) handleEventStreamReady(msg eventStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.eventGen {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	m.eventConnecting = false
	if msg.err == nil && msg.stream == nil {
		msg.err = errors.New("empty event stream")
	}
	if msg.err != nil {
		m.connection = connReconnecting
		m.eventErr = "event stream: " + rpcErrorText(msg.err)
		m.errorMsg = m.eventErr
		if m.reconnectScheduled || m.ctx.Err() != nil {
			return m, nil
		}
		m.reconnectAttempt++
		m.reconnectScheduled = true
		return m, reconnectTickCmd(m.reconnectAttempt)
	}
	m.eventStream = msg.stream
	m.connection = connConnected
	m.eventErr = ""
	m.reconnectAttempt = 0
	m.reconnectScheduled = false
	m.clearError()
	return m, recvEventCmd(msg.gen, msg.stream)
}

func (m Model) handleEventMsg(msg eventMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.eventGen || msg.stream != m.eventStream {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		_ = msg.stream.Close()
		m.eventStream = nil
		m.connection = connReconnecting
		m.eventErr = "event stream: " + rpcErrorText(msg.err)
		m.errorMsg = m.eventErr
		if m.reconnectScheduled || m.ctx.Err() != nil {
			return m, nil
		}
		m.reconnectAttempt++
		m.reconnectScheduled = true
		return m, reconnectTickCmd(m.reconnectAttempt)
	}
	cmd, keep := m.handleEvent(msg.event)
	if !keep {
		return m, cmd
	}
	return m, tea.Batch(recvEventCmd(msg.gen, msg.stream), cmd)
}

func (m *Model) handleEvent(ev *kurclv1.Event) (tea.Cmd, bool) {
	if ev == nil {
		return nil, true
	}
	// Generation changes and explicit resync requests take precedence over
	// sequence dedupe: a restarted daemon may reuse lower sequence numbers.
	if id := ev.GetSnapshotId(); id != "" && m.snapshotID != "" && id != m.snapshotID {
		return m.beginResync("snapshot changed"), false
	}
	if ev.GetResyncRequired() != nil {
		return m.beginResync(ev.GetResyncRequired().GetReason()), false
	}
	if ev.GetSequence() > 0 {
		if m.lastEventSeq > 0 && ev.GetSequence() > m.lastEventSeq+1 {
			return m.beginResync("event sequence gap"), false
		}
		if ev.GetSequence() <= m.lastEventSeq {
			return nil, true
		}
		m.lastEventSeq = ev.GetSequence()
	}
	var cmds []tea.Cmd
	switch payload := ev.GetPayload().(type) {
	case *kurclv1.Event_StatusChanged:
		m.status = payload.StatusChanged
		m.syncActiveFlags()
		m.rebuildNodeRows()
		if id := m.activeNodeID(); id != "" {
			cmds = append(cmds, getNodeDetailCmd(m.ctx, m.client, id))
		}
	case *kurclv1.Event_SelectionChanged:
		if m.status == nil {
			m.status = &kurclv1.DaemonStatus{}
		}
		m.status.Selection = payload.SelectionChanged
		m.syncActiveFlags()
		m.rebuildNodeRows()
		if id := m.activeNodeID(); id != "" {
			cmds = append(cmds, getNodeDetailCmd(m.ctx, m.client, id))
		}
	case *kurclv1.Event_NodesChanged:
		if payload.NodesChanged.GetFullResync() {
			return m.beginResync("nodes full resync"), false
		}
		cmds = append(cmds, m.requestSnapshot())
	case *kurclv1.Event_SubscriptionsChanged:
		if payload.SubscriptionsChanged.GetFullResync() {
			return m.beginResync("subscriptions full resync"), false
		}
		cmds = append(cmds, m.requestSnapshot())
	case *kurclv1.Event_CoreLifecycle:
		cmds = append(cmds, m.requestSnapshot())
	case *kurclv1.Event_Log:
		// Prefer the dedicated log stream. Use event-carried logs only when the
		// core reports no log stream, to avoid duplicate entries on reconnect.
		if m.capabilities == nil || !m.capabilities.GetStreams().GetLogs() {
			m.appendLog(payload.Log)
		}
	case *kurclv1.Event_Traffic:
		if m.capabilities == nil || !m.capabilities.GetStreams().GetTraffic() {
			m.applyTraffic(payload.Traffic)
		}
	}
	return tea.Batch(cmds...), true
}

func (m *Model) beginResync(reason string) tea.Cmd {
	reason = sanitizeLine(reason)
	if reason == "" {
		reason = "event stream gap"
	}
	m.connection = connReconnecting
	m.eventErr = "resync: " + reason
	m.errorMsg = m.eventErr
	if m.eventStream != nil {
		_ = m.eventStream.Close()
		m.eventStream = nil
	}
	m.eventConnecting = false
	m.eventGen++
	m.reconnectScheduled = false
	m.snapshotInFlight = false
	m.snapshotQueued = false
	return m.requestSnapshot()
}

func (m Model) handleLogStreamReady(msg logStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.logGen {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	m.logConnecting = false
	if msg.err == nil && msg.stream == nil {
		msg.err = errors.New("empty log stream")
	}
	if msg.err != nil {
		if isUnimplemented(msg.err) {
			m.markLogsUnsupported(msg.err)
			return m, nil
		}
		if !m.handleLogStreamFailure(msg.err) {
			return m, nil
		}
		if m.logReconnectScheduled || m.ctx.Err() != nil {
			return m, nil
		}
		m.logReconnectAttempt++
		m.logReconnectScheduled = true
		return m, logReconnectTickCmd(m.logReconnectAttempt)
	}
	m.logStream = msg.stream
	m.logErr = ""
	m.logReconnectAttempt = 0
	m.logReconnectScheduled = false
	m.logResyncResets = 0
	return m, recvLogCmd(msg.gen, msg.stream)
}

func (m Model) handleLogEntry(msg logEntryMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.logGen || msg.stream != m.logStream {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		_ = msg.stream.Close()
		m.logStream = nil
		if isUnimplemented(msg.err) {
			m.markLogsUnsupported(msg.err)
			return m, nil
		}
		if !m.handleLogStreamFailure(msg.err) {
			return m, nil
		}
		if m.logReconnectScheduled || m.ctx.Err() != nil {
			return m, nil
		}
		m.logReconnectAttempt++
		m.logReconnectScheduled = true
		return m, logReconnectTickCmd(m.logReconnectAttempt)
	}
	m.appendLog(msg.entry)
	return m, recvLogCmd(msg.gen, msg.stream)
}

func (m Model) handleTrafficStreamReady(msg trafficStreamReadyMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.trafficGen {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	m.trafficConnecting = false
	if msg.err == nil && msg.stream == nil {
		msg.err = errors.New("empty traffic stream")
	}
	if msg.err != nil {
		if isUnimplemented(msg.err) {
			m.markTrafficUnsupported(msg.err)
			return m, nil
		}
		m.trafficErr = "traffic stream: " + rpcErrorText(msg.err)
		if m.trafficReconnectScheduled || m.ctx.Err() != nil {
			return m, nil
		}
		m.trafficReconnectAttempt++
		m.trafficReconnectScheduled = true
		return m, trafficReconnectTickCmd(m.trafficReconnectAttempt)
	}
	m.trafficStream = msg.stream
	m.trafficErr = ""
	m.trafficReconnectAttempt = 0
	m.trafficReconnectScheduled = false
	return m, recvTrafficCmd(msg.gen, msg.stream)
}

func (m Model) handleTrafficSample(msg trafficSampleMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.trafficGen || msg.stream != m.trafficStream {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	if msg.err != nil {
		_ = msg.stream.Close()
		m.trafficStream = nil
		if isUnimplemented(msg.err) {
			m.markTrafficUnsupported(msg.err)
			return m, nil
		}
		m.trafficErr = "traffic stream: " + rpcErrorText(msg.err)
		if m.trafficReconnectScheduled || m.ctx.Err() != nil {
			return m, nil
		}
		m.trafficReconnectAttempt++
		m.trafficReconnectScheduled = true
		return m, trafficReconnectTickCmd(m.trafficReconnectAttempt)
	}
	m.applyTraffic(msg.sample)
	return m, recvTrafficCmd(msg.gen, msg.stream)
}

func (m Model) handleReconnectTick(msg reconnectTickMsg) (tea.Model, tea.Cmd) {
	m.reconnectScheduled = false
	if m.ctx.Err() != nil {
		return m, nil
	}
	if m.eventStream != nil || m.eventConnecting {
		return m, nil
	}
	// A lost event stream means the client may have missed state. Always take a
	// fresh snapshot before resuming from its cursor.
	cmd := m.requestSnapshot()
	return m, cmd
}

func (m Model) handleLogReconnectTick(msg logReconnectTickMsg) (tea.Model, tea.Cmd) {
	m.logReconnectScheduled = false
	if m.ctx.Err() != nil || m.logStream != nil || m.logConnecting {
		return m, nil
	}
	if !m.capabilities.GetStreams().GetLogs() {
		return m, nil
	}
	m.logGen++
	m.logConnecting = true
	return m, watchLogsCmd(m.ctx, m.client, m.logGen, m.lastLogSeq)
}

func (m Model) handleTrafficReconnectTick(msg trafficReconnectTickMsg) (tea.Model, tea.Cmd) {
	m.trafficReconnectScheduled = false
	if m.ctx.Err() != nil || m.trafficStream != nil || m.trafficConnecting {
		return m, nil
	}
	if !m.capabilities.GetStreams().GetTraffic() {
		return m, nil
	}
	m.trafficGen++
	m.trafficConnecting = true
	return m, watchTrafficCmd(m.ctx, m.client, m.trafficGen)
}

// handleRefreshTick performs a bounded periodic snapshot/detail refresh so
// background health does not remain stale when the daemon emits no health
// event. It never blocks: work is returned as tea.Cmd and coalesced with any
// in-flight snapshot.
func (m Model) handleRefreshTick() (tea.Model, tea.Cmd) {
	if m.ctx.Err() != nil {
		return m, nil
	}
	cmds := []tea.Cmd{refreshTickCmd()}
	if m.ready && m.connection != connOffline {
		if cmd := m.requestSnapshot(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if id := m.activeNodeID(); id != "" {
			cmds = append(cmds, getNodeDetailCmd(m.ctx, m.client, id))
		}
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) applyHealthResult(r *kurclv1.HealthCheckResult) {
	if r == nil || r.GetInProgress() {
		// In-progress probes must not overwrite the last completed health state.
		return
	}
	n := m.nodeByID(r.GetNodeId())
	if n == nil {
		return
	}
	if at := r.GetAt(); at != nil {
		if n.GetLastChecked() == nil || at.AsTime().After(n.GetLastChecked().AsTime()) {
			n.LastChecked = at
		}
	}
	switch r.GetCheck() {
	case kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT:
		st := m.connectivityFor(r.GetNodeId())
		st.vpn = r.GetState()
		st.vpnReason = sanitizeLine(r.GetFailureReason())
		m.recomputeAggregateHealth(n, st)
	case kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT:
		st := m.connectivityFor(r.GetNodeId())
		st.fallback = r.GetState()
		m.recomputeAggregateHealth(n, st)
	case kurclv1.CheckType_CHECK_TYPE_PING:
		// Ping is a latency signal only. It never decides aggregate health.
		n.LatencyMs = r.LatencyMs
	default:
		// Unknown check types are kept in detail only.
	}
	if r.GetCheck() != kurclv1.CheckType_CHECK_TYPE_PING && r.LatencyMs != nil {
		// Connectivity checks may carry their own measured latency; prefer the
		// latest value without letting it influence aggregate health.
		n.LatencyMs = r.LatencyMs
	}
	m.updateCachedDetailCheck(r)
	m.rebuildNodeRows()
}

func (m *Model) connectivityFor(id string) *nodeConnectivityState {
	if m.nodeConnectivity == nil {
		m.nodeConnectivity = make(map[string]*nodeConnectivityState)
	}
	st := m.nodeConnectivity[id]
	if st == nil {
		st = &nodeConnectivityState{}
		m.nodeConnectivity[id] = st
	}
	return st
}

// recomputeAggregateHealth accepts both event shapes the RPC layer may expose:
// the current daemon emits the aggregate outcome on both connectivity checks
// (so a fallback-only node arrives as vpn=DEGRADED, fallback=DEGRADED), while a
// future per-check stream may emit vpn=UNHEALTHY, fallback=HEALTHY. The
// precedence below is compatible with both:
//
//	primary HEALTHY                         -> HEALTHY
//	any DEGRADED, or fallback HEALTHY       -> DEGRADED
//	primary UNHEALTHY                       -> UNHEALTHY
//	both UNKNOWN                            -> keep snapshot value
//
// DEGRADED deliberately outranks UNHEALTHY so a fallback event that arrives
// before a primary failure cannot be erased. Ping is never consulted.
func (m *Model) recomputeAggregateHealth(n *kurclv1.NodeSummary, st *nodeConnectivityState) {
	if st == nil {
		return
	}
	switch {
	case st.vpn == kurclv1.HealthState_HEALTH_STATE_HEALTHY:
		n.Health = kurclv1.HealthState_HEALTH_STATE_HEALTHY
		n.HealthReason = ""
	case st.vpn == kurclv1.HealthState_HEALTH_STATE_DEGRADED ||
		st.fallback == kurclv1.HealthState_HEALTH_STATE_DEGRADED ||
		st.fallback == kurclv1.HealthState_HEALTH_STATE_HEALTHY:
		n.Health = kurclv1.HealthState_HEALTH_STATE_DEGRADED
		n.HealthReason = st.vpnReason
	case st.vpn == kurclv1.HealthState_HEALTH_STATE_UNHEALTHY:
		n.Health = kurclv1.HealthState_HEALTH_STATE_UNHEALTHY
		n.HealthReason = st.vpnReason
	case st.vpn == kurclv1.HealthState_HEALTH_STATE_UNKNOWN && st.fallback == kurclv1.HealthState_HEALTH_STATE_UNKNOWN:
		// No completed connectivity result yet; keep the snapshot value.
	default:
		n.Health = kurclv1.HealthState_HEALTH_STATE_UNKNOWN
		n.HealthReason = st.vpnReason
	}
}

func (m *Model) updateCachedDetailCheck(r *kurclv1.HealthCheckResult) {
	detail := m.nodeDetails[r.GetNodeId()]
	if detail == nil {
		return
	}
	replaced := false
	for i, existing := range detail.GetChecks() {
		if existing != nil && existing.GetCheck() == r.GetCheck() {
			detail.Checks[i] = r
			replaced = true
			break
		}
	}
	if !replaced {
		detail.Checks = append(detail.Checks, r)
	}
	if m.showDetail && m.detailNodeID == r.GetNodeId() {
		// Keep the scroll position; only refresh the content.
		m.detailViewport.SetContent(clipDetail(sanitizeMultiline(renderNodeDetail(detail, m.subs))))
	}
}

func (m *Model) applyTraffic(sample *kurclv1.TrafficSample) {
	if sample == nil {
		return
	}
	// TrafficSample.UpBytes/DownBytes are deltas since the previous sample
	// (internal/core.TrafficSample), not cumulative counters. Keep monotonic
	// totals for display and derive the rate from the real sample interval.
	deltaUp := sample.GetUpBytes()
	deltaDown := sample.GetDownBytes()
	m.trafficUpTotal += deltaUp
	m.trafficDownTotal += deltaDown
	if prev := m.prevTraffic; prev != nil && prev.GetAt() != nil && sample.GetAt() != nil {
		dt := sample.GetAt().AsTime().Sub(prev.GetAt().AsTime()).Seconds()
		if dt > 0 {
			m.upRate = float64(deltaUp) / dt
			m.downRate = float64(deltaDown) / dt
			m.trafficValid = true
		} else {
			m.upRate = 0
			m.downRate = 0
			m.trafficValid = false
		}
	} else {
		m.upRate = 0
		m.downRate = 0
		m.trafficValid = false
	}
	m.prevTraffic = sample
	m.traffic = sample
}

// markLogSeen records a sequence in the bounded per-generation seen set and
// reports whether it was already present. Sequence 0 (locally generated gap
// markers) is never tracked.
func (m *Model) markLogSeen(seq uint64) bool {
	if seq == 0 {
		return false
	}
	if m.logSeen == nil {
		m.logSeen = make(map[uint64]struct{})
	}
	if _, ok := m.logSeen[seq]; ok {
		return true
	}
	m.logSeen[seq] = struct{}{}
	m.logSeenQueue = append(m.logSeenQueue, seq)
	limit := maxLogEntries + maxLogSeenSlack
	for len(m.logSeenQueue) > limit {
		oldest := m.logSeenQueue[0]
		m.logSeenQueue = m.logSeenQueue[1:]
		delete(m.logSeen, oldest)
	}
	return false
}

func (m *Model) appendLog(entry *kurclv1.LogEntry) {
	if entry == nil {
		return
	}
	if seq := entry.GetSequence(); seq > 0 {
		if m.markLogSeen(seq) {
			// Replay after a resync reset may resend entries already buffered.
			// Consume the backlog so the cursor catches up, but do not append
			// a duplicate.
			if seq > m.lastLogSeq {
				m.lastLogSeq = seq
			}
			return
		}
		if m.lastLogSeq > 0 && seq > m.lastLogSeq+1 {
			m.statusMsg = "log stream gap; older entries may be missing"
		}
		if seq > m.lastLogSeq {
			m.lastLogSeq = seq
		}
	}
	m.logs = append(m.logs, entry)
	if len(m.logs) > maxLogEntries {
		copy(m.logs, m.logs[len(m.logs)-maxLogEntries:])
		m.logs = m.logs[:maxLogEntries]
	}
	if m.logsPaused {
		return
	}
	if m.view != viewLogs {
		m.logsDirty = true
		return
	}
	m.rebuildLogs()
	m.logsDirty = false
	if m.logsFollow {
		m.logsViewport.GotoBottom()
	}
}

// handleLogStreamFailure records a visible log-stream error. If the daemon
// rejected the cursor as outside its replay window, the cursor is reset to 0
// so the next bounded reconnect is a one-shot real stream from the retained
// window instead of an endless retry of the same stale cursor. Event cursors,
// follow/pause state and the bounded log buffer are untouched.
func (m *Model) handleLogStreamFailure(err error) bool {
	if isLogResyncError(err) {
		if m.lastLogSeq > 0 {
			m.lastLogSeq = 0
			m.logResyncResets++
			m.logErr = "log stream resync: replay cursor reset; some entries may be missing"
			m.appendLogNotice(m.logErr)
			return true
		}
		m.logResyncResets++
		if m.logResyncResets >= 3 {
			// A resync failure at cursor 0 is not a stale-cursor problem; stop
			// the bounded retry loop and keep the reason visible.
			m.logErr = "log stream resync persists; logs unavailable until the next snapshot refresh"
			m.appendLogNotice(m.logErr)
			return false
		}
		m.logErr = "log stream resync: replay window unavailable; retrying"
		return true
	}
	m.logErr = "log stream: " + rpcErrorText(err)
	return true
}

func (m *Model) appendLogNotice(message string) {
	m.appendLog(&kurclv1.LogEntry{
		At:      timestamppb.Now(),
		Level:   kurclv1.LogLevel_LOG_LEVEL_WARN,
		Source:  "tui",
		Message: message,
	})
}

func (m *Model) cycleLogLevel() {
	switch m.logLevel {
	case kurclv1.LogLevel_LOG_LEVEL_UNSPECIFIED:
		m.logLevel = kurclv1.LogLevel_LOG_LEVEL_DEBUG
	case kurclv1.LogLevel_LOG_LEVEL_DEBUG:
		m.logLevel = kurclv1.LogLevel_LOG_LEVEL_INFO
	case kurclv1.LogLevel_LOG_LEVEL_INFO:
		m.logLevel = kurclv1.LogLevel_LOG_LEVEL_WARN
	case kurclv1.LogLevel_LOG_LEVEL_WARN:
		m.logLevel = kurclv1.LogLevel_LOG_LEVEL_ERROR
	default:
		m.logLevel = kurclv1.LogLevel_LOG_LEVEL_UNSPECIFIED
	}
}

func (m *Model) cycleLogSource() {
	sources := m.logSources()
	if len(sources) == 0 {
		m.logSource = ""
		return
	}
	if m.logSource == "" {
		m.logSource = sources[0]
		return
	}
	for i, s := range sources {
		if s == m.logSource {
			if i+1 < len(sources) {
				m.logSource = sources[i+1]
			} else {
				m.logSource = ""
			}
			return
		}
	}
	m.logSource = ""
}

func (m Model) logSources() []string {
	seen := make(map[string]bool)
	var out []string
	for _, entry := range m.logs {
		if entry == nil || entry.GetSource() == "" || seen[entry.GetSource()] {
			continue
		}
		seen[entry.GetSource()] = true
		out = append(out, entry.GetSource())
	}
	sortStrings(out)
	return out
}

func (m *Model) setDetailContent(d *kurclv1.NodeDetail) {
	if d == nil {
		m.detailViewport.SetContent("No detail available.")
		return
	}
	m.detailViewport.SetContent(clipDetail(sanitizeMultiline(renderNodeDetail(d, m.subs))))
	m.detailViewport.GotoTop()
}
