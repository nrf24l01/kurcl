package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

// View renders the terminal frame. All layout is recomputed from the current
// terminal size; no component is rendered from cached demo data.
func (m Model) View() tea.View {
	m.layoutComponents()

	header := m.renderHeader()
	tabs := m.renderTabs()
	input := m.renderInput()
	body := m.renderBody()
	busy := m.renderBusy()
	status := m.renderStatus()
	helpText := m.renderHelp()

	parts := make([]string, 0, 7)
	for _, part := range []string{header, tabs, input, body, busy, status, helpText} {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, part)
		}
	}
	content := strings.Join(parts, "\n")
	content = fitLines(content, max(1, m.width), max(1, m.height))

	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "Kurcl"
	return v
}

func (m Model) renderHeader() string {
	left := m.theme.Title.Render("Kurcl")
	state := m.connection.String()
	style := m.theme.Muted
	switch m.connection {
	case connConnected:
		style = m.theme.OK
	case connReconnecting:
		style = m.theme.Warn
	case connOffline:
		style = m.theme.Error
	}
	right := style.Render("RPC " + state)
	if m.status != nil {
		right += "  " + m.theme.daemonStyle(m.status.GetState()).Render(daemonStateLabel(m.status.GetState()))
	}
	gap := max(1, m.width-lipgloss.Width(left)-lipgloss.Width(right)-1)
	return left + strings.Repeat(" ", gap) + right
}

func (m Model) renderTabs() string {
	var tabs []string
	for i, name := range viewNames {
		v := viewID(i)
		label := name
		if v == m.view {
			label = "[" + name + "]"
			tabs = append(tabs, m.theme.TabActive.Render(label))
		} else {
			tabs = append(tabs, m.theme.TabInactive.Render(label))
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, tabs...)
}

func (m Model) renderInput() string {
	if m.input == inputNone {
		return ""
	}
	switch m.input {
	case inputSubURL, inputSubName:
		urlLabel := "URL:  "
		nameLabel := "Name: "
		if m.subField == 0 {
			urlLabel = m.theme.Accent.Render("URL:  ")
			nameLabel = m.theme.Muted.Render("Name: ")
		} else {
			urlLabel = m.theme.Muted.Render("URL:  ")
			nameLabel = m.theme.Accent.Render("Name: ")
		}
		return urlLabel + m.urlInput.View() + "\n" + nameLabel + m.nameInput.View()
	case inputNodeFilter:
		return m.theme.Accent.Render("Filter nodes: ") + m.filterInput.View()
	case inputNodeURI:
		return m.theme.Accent.Render("Add node URI: ") + m.uriInput.View()
	case inputLogSearch:
		return m.theme.Accent.Render("Search logs: ") + m.logInputView()
	}
	return ""
}

func (m Model) logInputView() string {
	return m.logSearchInput.View()
}

func (m Model) renderBody() string {
	if m.confirm != nil {
		return m.renderConfirm()
	}
	switch m.view {
	case viewNodes:
		return m.renderNodes()
	case viewSubscriptions:
		return m.renderSubscriptions()
	case viewLogs:
		return m.renderLogs()
	case viewSettings:
		return m.renderSettings()
	default:
		return m.renderDashboard()
	}
}

func (m Model) renderNodes() string {
	if len(m.nodeRows) == 0 {
		return m.theme.Muted.Render("No nodes match the current filter. Press a to import a URI, or add a subscription.")
	}
	table := m.nodeTable.View()
	if !m.showDetail {
		return table
	}
	title := m.theme.Title.Render("Node detail") + m.theme.Muted.Render("  [Esc/i close]")
	detail := title + "\n" + m.detailViewport.View()
	if m.width >= 110 {
		return lipgloss.JoinHorizontal(lipgloss.Top, table, "  ", detail)
	}
	return detail
}

func (m Model) renderSubscriptions() string {
	if len(m.subRows) == 0 {
		return m.theme.Muted.Render("No subscriptions. Press a to add a subscription URL.")
	}
	table := m.subTable.View()
	if sub := m.selectedSubscription(); sub != nil && sub.GetLastError() != "" {
		table += "\n" + m.theme.Error.Render("selected error: "+sanitizeLine(sub.GetLastError()))
	}
	return table
}

func (m Model) renderLogs() string {
	streamState := "stream connected"
	streamStyle := m.theme.OK
	if m.capabilities == nil {
		streamState = "capability unknown until snapshot"
		streamStyle = m.theme.Muted
	} else if !m.capabilities.GetStreams().GetLogs() {
		streamState = "stream unsupported by core"
		streamStyle = m.theme.Warn
	} else if m.logStream == nil {
		streamState = "stream reconnecting"
		streamStyle = m.theme.Warn
	}
	if m.logErr != "" {
		streamState += " — " + sanitizeLine(m.logErr)
		streamStyle = m.theme.Error
	}
	mode := "follow"
	if m.logsPaused {
		mode = "paused"
	}
	level := "ALL"
	if m.logLevel != kurclv1.LogLevel_LOG_LEVEL_UNSPECIFIED {
		level = logLevelLabel(m.logLevel) + "+"
	}
	source := sanitizeLine(m.logSource)
	if source == "" {
		source = "ALL"
	}
	search := sanitizeLine(m.logSearch)
	if search == "" {
		search = "—"
	}
	header := fmt.Sprintf("logs  %s  level:%s  source:%s  search:%s  ",
		mode, level, source, search) + streamStyle.Render("["+streamState+"]")
	return header + "\n" + m.logsViewport.View()
}

func (m Model) renderSettings() string {
	summary := m.settingsSummary()
	left := strings.Join(summary, "\n")
	configTitle := "Config (redacted)"
	if m.configPath != "" {
		configTitle += "  " + sanitizeLine(m.configPath)
	}
	config := m.theme.Title.Render(configTitle) + "\n" + m.configViewport.View()
	if m.width >= 110 {
		leftWidth := max(20, m.width-m.configViewport.Width()-4)
		left = fitLines(left, leftWidth, m.bodyHeight)
		return lipgloss.JoinHorizontal(lipgloss.Top, left, "  ", config)
	}
	return left + "\n" + config
}

func (m Model) settingsSummary() []string {
	var lines []string
	lines = append(lines, m.theme.Title.Render("Status & settings"))
	if m.status != nil {
		lines = append(lines,
			fmt.Sprintf("daemon: %s   desired: %s   uptime: %s", daemonStateLabel(m.status.GetState()), desiredLabel(m.status.GetDesiredConnectivity()), formatUptime(m.status.GetUptimeSeconds())),
			"app version: "+valueOr(sanitizeLine(m.status.GetAppVersion()), "—"),
			"config path: "+valueOr(sanitizeLine(m.status.GetConfigPath()), valueOr(sanitizeLine(m.configPath), "—")),
			"core: "+valueOr(sanitizeLine(m.status.GetCore().GetId()), "—")+" "+valueOr(sanitizeLine(m.status.GetCore().GetVersion()), "—")+" ("+coreStateLabel(m.status.GetCore().GetState())+")",
			"socks5: "+valueOr(sanitizeLine(m.status.GetSocks5Address()), "—"),
		)
		if m.status.GetLastError() != "" {
			lines = append(lines, m.theme.Error.Render("daemon error: "+sanitizeLine(m.status.GetLastError())))
		}
	} else {
		lines = append(lines, m.theme.Muted.Render("daemon status not loaded"))
	}
	if len(m.configSummary) > 0 {
		lines = append(lines, m.configSummary...)
	}
	if m.status == nil && m.configPath != "" {
		lines = append(lines, "config path: "+sanitizeLine(m.configPath))
	}
	for _, w := range m.configWarnings {
		lines = append(lines, m.theme.Warn.Render("config warning: "+sanitizeLine(w)))
	}
	lines = append(lines, "")
	lines = append(lines, m.theme.Title.Render("Core capabilities"))
	lines = append(lines, m.capabilityLines()...)
	lines = append(lines, "")
	lines = append(lines, m.theme.Title.Render("Connection controls"))
	lines = append(lines, "c connect   x disconnect   R reconnect")
	lines = append(lines, "C restart core   L reload config   r reload status")
	return lines
}

func (m Model) capabilityLines() []string {
	if m.capabilities == nil {
		return []string{"capabilities unavailable"}
	}
	caps := m.capabilities
	var lines []string
	lines = append(lines, fmt.Sprintf("select: %s   reject: %s   probe: %s   UDP associate: %s   max nodes: %d",
		boolLabel(caps.GetSelect()),
		boolLabel(caps.GetReject().GetSupported()),
		boolLabel(caps.GetProbe().GetSupported()),
		boolLabel(caps.GetUdpAssociate()),
		caps.GetMaxNodes(),
	))
	if p := caps.GetProbe(); p != nil && !p.GetSupported() && p.GetReason() != "" {
		lines = append(lines, "probe unsupported: "+sanitizeLine(p.GetReason()))
	}
	if r := caps.GetReload(); r != nil {
		lines = append(lines, fmt.Sprintf("reload: supported=%s atomic=%s disrupts-sessions=%s %s",
			boolLabel(r.GetSupported()), boolLabel(r.GetAtomic()), boolLabel(r.GetDisruptsSessions()), sanitizeLine(r.GetReason())))
	}
	if s := caps.GetStreams(); s != nil {
		lines = append(lines, fmt.Sprintf("streams: traffic=%s logs=%s lifecycle=%s",
			boolLabel(s.GetTraffic()), boolLabel(s.GetLogs()), boolLabel(s.GetLifecycle())))
	}
	for _, p := range caps.GetProtocols() {
		if p == nil {
			continue
		}
		if p.GetSupported() {
			lines = append(lines, "protocol "+protocolLabel(p.GetProtocol())+": supported")
			continue
		}
		reason := sanitizeLine(p.GetReason())
		if reason == "" && len(p.GetMissing()) > 0 {
			reason = "missing " + sanitizeLine(strings.Join(p.GetMissing(), ", "))
		}
		lines = append(lines, "protocol "+protocolLabel(p.GetProtocol())+": unsupported — "+valueOr(reason, "reason unavailable"))
	}
	return lines
}

func (m Model) renderDashboard() string {
	var lines []string
	lines = append(lines, m.theme.Title.Render("Daemon"))
	if m.status != nil {
		lines = append(lines,
			fmt.Sprintf("state: %s   desired: %s   uptime: %s", daemonStateLabel(m.status.GetState()), desiredLabel(m.status.GetDesiredConnectivity()), formatUptime(m.status.GetUptimeSeconds())),
			"core: "+valueOr(sanitizeLine(m.status.GetCore().GetId()), "—")+" "+valueOr(sanitizeLine(m.status.GetCore().GetVersion()), "—")+" ("+coreStateLabel(m.status.GetCore().GetState())+")",
			"socks5: "+valueOr(sanitizeLine(m.status.GetSocks5Address()), "—"),
			"app version: "+valueOr(sanitizeLine(m.status.GetAppVersion()), "—"),
		)
		if m.status.GetLastError() != "" {
			lines = append(lines, m.theme.Error.Render("daemon error: "+sanitizeLine(m.status.GetLastError())))
		}
	} else if m.connection == connOffline {
		lines = append(lines, m.theme.Error.Render("daemon unavailable; retrying in the background"))
	} else if m.ready {
		lines = append(lines, m.theme.Muted.Render("daemon status unavailable"))
	} else {
		lines = append(lines, m.theme.Muted.Render("loading snapshot from daemon…"))
	}

	activeID := m.activeNodeID()
	n := m.nodeByID(activeID)
	lines = append(lines, "", m.theme.Title.Render("Active node"))
	switch {
	case n == nil && activeID == "":
		lines = append(lines, "selected: none")
	case n == nil:
		lines = append(lines, "selected: "+shortID(activeID)+" (not in node list)")
	default:
		lines = append(lines,
			fmt.Sprintf("name: %s", valueOr(sanitizeLine(n.GetName()), shortID(n.GetId()))),
			"id: "+sanitizeLine(n.GetId()),
			fmt.Sprintf("protocol/transport: %s   security: %s", protocolTransport(n), securityLabel(n.GetSecurity())),
			fmt.Sprintf("health: %s   latency: %s   last check: %s", healthLabel(n.GetHealth()), formatLatency(n.GetLatencyMs(), n.LatencyMs != nil), formatTimestamp(n.GetLastChecked())),
			fmt.Sprintf("server: %s:%d", sanitizeLine(n.GetServer()), n.GetPort()),
		)
		lines = append(lines, m.checkLines(activeID)...)
	}

	lines = append(lines, "", m.theme.Title.Render("Traffic"))
	if m.capabilities == nil {
		lines = append(lines, m.theme.Muted.Render("traffic capability unavailable until snapshot"))
	} else if !m.capabilities.GetStreams().GetTraffic() {
		lines = append(lines, m.theme.Warn.Render("live throughput unsupported by core"))
	} else if m.traffic == nil {
		lines = append(lines, "waiting for traffic samples…")
	} else {
		lines = append(lines, fmt.Sprintf("total up: %s   down: %s   active connections: %d   (since this TUI started watching)",
			formatBytes(m.trafficUpTotal), formatBytes(m.trafficDownTotal), m.traffic.GetActiveConnections()))
		if m.trafficValid {
			lines = append(lines, fmt.Sprintf("throughput: up %s   down %s", formatRate(m.upRate), formatRate(m.downRate)))
		}
	}

	lines = append(lines, "", m.theme.Title.Render("Streams / diagnostics"))
	lines = append(lines, fmt.Sprintf("events: %s%s", m.connection.String(), prefixedErr(sanitizeLine(m.eventErr))))
	lines = append(lines, "logs: "+streamStatusFor(m.capabilities, m.logStream != nil, func(c *kurclv1.CoreCapabilities) bool { return c.GetStreams().GetLogs() })+prefixedErr(sanitizeLine(m.logErr)))
	lines = append(lines, "traffic: "+streamStatusFor(m.capabilities, m.trafficStream != nil, func(c *kurclv1.CoreCapabilities) bool { return c.GetStreams().GetTraffic() })+prefixedErr(sanitizeLine(m.trafficErr)))
	if m.status != nil {
		lines = append(lines, "config: "+valueOr(sanitizeLine(m.status.GetConfigPath()), "—"))
	}
	return strings.Join(lines, "\n")
}

func (m Model) checkLines(nodeID string) []string {
	if errText := m.nodeDetailErr[nodeID]; errText != "" {
		return []string{"primary/fallback: " + sanitizeLine(errText)}
	}
	detail := m.nodeDetails[nodeID]
	if detail == nil {
		return []string{"primary/fallback: loading node detail…"}
	}
	var lines []string
	for _, ct := range []kurclv1.CheckType{
		kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT,
		kurclv1.CheckType_CHECK_TYPE_PING,
	} {
		var found *kurclv1.HealthCheckResult
		for _, r := range detail.GetChecks() {
			if r != nil && r.GetCheck() == ct {
				found = r
				break
			}
		}
		name := checkLabel(ct)
		if found == nil {
			lines = append(lines, fmt.Sprintf("%s: no result yet", name))
			continue
		}
		progress := ""
		if found.GetInProgress() {
			progress = " (in progress)"
		}
		lines = append(lines, fmt.Sprintf("%s: %s%s  latency %s  status %d  at %s",
			name, healthLabel(found.GetState()), progress, formatLatency(found.GetLatencyMs(), found.LatencyMs != nil),
			found.GetStatusCode(), formatTimestamp(found.GetAt())))
		if found.GetFailureReason() != "" || found.GetErrorCategory() != "" {
			lines = append(lines, "  error: "+sanitizeLine(strings.TrimSpace(found.GetErrorCategory()+" "+found.GetFailureReason())))
		}
	}
	return lines
}

func (m Model) renderConfirm() string {
	c := m.confirm
	title := m.theme.Title.Render(c.title)
	message := sanitizeMultiline(c.message)
	hint := m.theme.Warn.Render("[y/enter] confirm   [n/esc] cancel")
	return title + "\n\n" + message + "\n\n" + hint
}

func (m Model) renderBusy() string {
	if !m.busy {
		return ""
	}
	out := m.spinner.View() + " " + m.opLabel
	if m.opTotal > 0 {
		percent := float64(m.opCompleted) / float64(m.opTotal)
		out += "  " + m.progress.ViewAs(percent) + "  " + formatPercent(m.opCompleted, m.opTotal)
	}
	return " " + out
}

func (m Model) renderStatus() string {
	if m.errorMsg != "" {
		return m.theme.Error.Render(fitLine(sanitizeLine(m.errorMsg), max(1, m.width-1)))
	}
	if m.statusMsg != "" {
		return m.theme.Status.Render(fitLine(sanitizeLine(m.statusMsg), max(1, m.width-1)))
	}
	if !m.ready {
		return m.theme.Muted.Render("loading daemon snapshot")
	}
	msg := "rpc " + strings.ToLower(m.connection.String())
	if m.errorMsg == "" && m.status != nil {
		msg += "  •  " + daemonStateLabel(m.status.GetState())
	}
	return m.theme.Muted.Render(fitLine(msg, max(1, m.width-1)))
}

func (m Model) renderHelp() string {
	if m.help.ShowAll {
		return m.help.FullHelpView(m.FullHelp())
	}
	return m.help.View(m)
}

func streamStatusFor(caps *kurclv1.CoreCapabilities, active bool, supported func(*kurclv1.CoreCapabilities) bool) string {
	if caps == nil {
		return "capability unknown"
	}
	if !supported(caps) {
		return "unsupported"
	}
	if active {
		return "connected"
	}
	return "reconnecting"
}

func prefixedErr(s string) string {
	if s == "" {
		return ""
	}
	return "  — " + s
}

func fitLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(s)
}

func fitLines(s string, width, height int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		lines[i] = fitLine(line, width)
	}
	return strings.Join(lines, "\n")
}
