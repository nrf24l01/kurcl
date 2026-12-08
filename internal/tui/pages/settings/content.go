package settings

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/format"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

type detailBuilder struct {
	m     *Model
	width int
	lines []string
	used  map[string]bool
}

func newDetailBuilder(m *Model, width int) *detailBuilder {
	return &detailBuilder{m: m, width: max(8, width), used: map[string]bool{}}
}

func (b *detailBuilder) section(title string) {
	if len(b.lines) > 0 {
		b.lines = append(b.lines, "")
	}
	b.lines = append(b.lines, components.Pad(b.m.theme.Styles.Section.Render(components.SanitizeLine(title)), b.width))
}

func (b *detailBuilder) note(text string, status theme.Status) {
	text = components.SanitizeMultiline(text)
	if strings.TrimSpace(text) == "" {
		return
	}
	if len(b.lines) > 0 {
		b.lines = append(b.lines, "")
	}
	for _, line := range strings.Split(components.Wrap(text, b.width), "\n") {
		b.lines = append(b.lines, components.Pad(b.m.theme.StatusStyle(status).Render(line), b.width))
	}
}

func (b *detailBuilder) field(label, value string, status theme.Status) {
	label = components.SanitizeLine(label)
	if strings.TrimSpace(value) == "" {
		value = "—"
	}
	if b.width < 48 {
		// DetailField caps the label column at a third of the width, which
		// would clip labels such as "Last validation". Stack the full label
		// above its value instead so the meaning is never cut.
		b.lines = append(b.lines, components.Pad(b.m.theme.Styles.Label.Render(label), b.width))
		wrapped := components.Wrap(components.SanitizeMultiline(value), max(1, b.width))
		for _, line := range strings.Split(wrapped, "\n") {
			b.lines = append(b.lines, components.Pad(b.m.theme.StatusStyle(status).Render(line), b.width))
		}
		return
	}
	labelW := min(26, max(15, b.width/3))
	if components.CellWidth(label) > labelW {
		// The label is longer than the column: stack it above the value so
		// the full meaning is never truncated.
		b.lines = append(b.lines, components.Pad(b.m.theme.Styles.Label.Render(label), b.width))
		wrapped := components.Wrap(components.SanitizeMultiline(value), max(1, b.width))
		for _, line := range strings.Split(wrapped, "\n") {
			b.lines = append(b.lines, components.Pad(b.m.theme.StatusStyle(status).Render(line), b.width))
		}
		return
	}
	block := components.DetailField(b.m.theme, components.DetailFieldSpec{
		Label:      label,
		Value:      value,
		Width:      b.width,
		LabelWidth: labelW,
		Status:     status,
		Wrap:       true,
	})
	b.lines = append(b.lines, strings.Split(block, "\n")...)
}

func (b *detailBuilder) fieldFrom(label string, cats []string, aliases ...string) {
	f, ok := b.m.findField(cats, aliases...)
	if ok {
		b.used[normalize(f.Key)] = true
	}
	v, status := fieldValue(f, ok)
	if !ok {
		status = theme.StatusMuted
	}
	b.field(label, v, status)
}

// applyState renders config apply state without ever claiming APPLIED when the
// daemon reports restart_required. Both General and Diagnostics use it.
func (b *detailBuilder) applyState(cfg viewmodel.ConfigView) {
	state := string(cfg.Status)
	status := applyStatus(cfg.Status)
	if len(cfg.RestartRequired) > 0 {
		if cfg.Status == viewmodel.ConfigApplyApplied {
			state = "NOT APPLIED — restart required"
		} else {
			state += " — restart required"
		}
		status = theme.StatusWarning
	}
	b.field("Apply state", state, status)
	restart := "None"
	if len(cfg.RestartRequired) > 0 {
		restart = strings.Join(cfg.RestartRequired, ", ")
	}
	b.field("Restart required", restart, restartStatus(cfg))
}

// fieldText returns a configured value and marks it as consumed so a later
// remainingCategory section does not duplicate it.
func (b *detailBuilder) fieldText(cats []string, aliases ...string) string {
	f, ok := b.m.findField(cats, aliases...)
	if !ok {
		return ""
	}
	b.used[normalize(f.Key)] = true
	v, _ := fieldValue(f, true)
	return strings.TrimSpace(v)
}

func (b *detailBuilder) remainingCategory(cat, title string) {
	var fields []viewmodel.ConfigFieldView
	for _, c := range b.m.snap.config.Categories {
		if normalize(c.Name) != normalize(cat) && normalize(c.Label) != normalize(cat) {
			continue
		}
		for _, f := range c.Fields {
			if !b.used[normalize(f.Key)] {
				fields = append(fields, f)
			}
		}
	}
	if len(fields) == 0 {
		return
	}
	b.section(title)
	for _, f := range fields {
		b.used[normalize(f.Key)] = true
		v, status := fieldValue(f, true)
		b.field(fieldLabel(f, humanizeKey(f.Key)), v, status)
	}
}

func (b *detailBuilder) table(header []string, rows [][]string, widths []int) {
	if b.width < 60 || len(header) != len(widths) {
		return
	}
	var headerLine strings.Builder
	for i, h := range header {
		headerLine.WriteString(components.Pad(b.m.theme.Styles.TableHeader.Render(components.SanitizeLine(h)), widths[i]))
		if i < len(widths)-1 {
			headerLine.WriteString(" ")
		}
	}
	b.lines = append(b.lines, components.Pad(headerLine.String(), b.width))
	for _, row := range rows {
		var line strings.Builder
		for i := range widths {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			line.WriteString(components.Pad(components.SanitizeLine(cell), widths[i]))
			if i < len(widths)-1 {
				line.WriteString(" ")
			}
		}
		b.lines = append(b.lines, components.Pad(line.String(), b.width))
	}
}

func (b *detailBuilder) String() string { return strings.Join(b.lines, "\n") }

func (m *Model) configPath() string {
	if p := strings.TrimSpace(m.snap.config.Path); p != "" {
		return p
	}
	if p := strings.TrimSpace(m.snap.configPath); p != "" {
		return p
	}
	return "the configuration file"
}

// readOnlyHint is deliberately short: the architecture explanation belongs at
// the bottom of General/Raw config, not above the runtime facts of a category.
func (m *Model) readOnlyHint() string {
	return "Press e to edit settings; saved values apply when kurcld restarts."
}

func (m *Model) readOnlyReason() string {
	return "Press e to edit. Values are written to " + m.configPath() +
		" and applied when kurcld restarts; external edits can be made with an editor followed by \"kurctctl config reload\"."
}

func (m *Model) rebuildDetail(resetScroll bool) {
	if m.detailRect.Empty() {
		return
	}
	width := max(8, m.detailRect.W-4)
	m.viewport.SoftWrap = m.selectedCategory().name == CategoryRaw
	content := m.buildDetail(m.selected, width)
	if content == m.detailContent && width == m.detailWidth && m.selected == m.detailCat && !resetScroll {
		return
	}
	m.detailContent = content
	m.detailWidth = width
	m.detailCat = m.selected
	m.viewport.SetContent(content)
	if resetScroll {
		m.viewport.GotoTop()
	} else if m.viewport.YOffset() > 0 {
		m.viewport.SetYOffset(m.viewport.YOffset())
	}
}

func (m *Model) buildDetail(index, width int) string {
	return m.detailContentFor(index, width)
}

func (m *Model) buildCategory(c category, b *detailBuilder) {
	switch c.name {
	case CategoryGeneral:
		m.buildGeneral(b)
	case CategorySOCKS5:
		m.buildSOCKS5(b)
	case CategoryCore:
		m.buildCore(b)
	case CategorySelection:
		m.buildSelection(b)
	case CategoryHealth:
		m.buildHealth(b)
	case CategorySubscriptions:
		m.buildSubscriptions(b)
	case CategoryLogging:
		m.buildLogging(b)
	case CategoryDiagnostics:
		m.buildDiagnostics(b)
	case CategoryRaw:
		m.buildRaw(b)
	}
}

// detailContentFor is the single builder for both the inline detail pane and
// the full scrollable report behind Enter. General/Raw get a concise read-only
// hint at the bottom; Diagnostics leads with Runtime.
func (m *Model) detailContentFor(index, width int) string {
	if index < 0 || index >= len(m.categories) {
		index = 0
	}
	c := m.categories[index]
	b := newDetailBuilder(m, width)
	if !m.snap.loaded {
		b.note("No snapshot received yet. The daemon may be offline; reconnect is automatic.", theme.StatusWarning)
	}
	m.buildCategory(c, b)
	if c.name == CategoryGeneral || c.name == CategoryRaw {
		b.note(m.readOnlyHint(), theme.StatusMuted)
	}
	return b.String()
}

func (m *Model) buildGeneral(b *detailBuilder) {
	b.section("Daemon")
	b.field("State", string(m.snap.daemonState), theme.StatusNeutral)
	b.field("Desired connectivity", string(m.snap.desired), theme.StatusNeutral)
	rpc := "Online"
	rpcStatus := theme.StatusSuccess
	if m.snap.rpcOffline {
		rpc = "Offline (reconnecting)"
		rpcStatus = theme.StatusDanger
	} else if m.snap.stale {
		rpc = "Online (snapshot stale)"
		rpcStatus = theme.StatusWarning
	}
	b.field("RPC", rpc, rpcStatus)
	b.field("Uptime", formatUptime(m.snap.uptime), theme.StatusNeutral)
	b.field("App version", valueOr(m.snap.appVersion, "Not reported"), theme.StatusNeutral)
	b.field("Config path", valueOr(m.configPath(), "Not reported"), theme.StatusNeutral)
	if m.snap.lastError != "" {
		b.field("Last error", m.snap.lastError, theme.StatusDanger)
	}

	b.section("Configuration")
	cfg := m.snap.config
	if !cfg.Loaded {
		b.field("Config projection", "Not loaded yet", theme.StatusWarning)
	} else {
		b.field("Revision", fmt.Sprintf("%d", cfg.Revision), theme.StatusNeutral)
		b.field("Read-only", yesNo(cfg.ReadOnly), theme.StatusMuted)
		b.applyState(cfg)
		if len(cfg.Warnings) > 0 {
			b.field("Warnings", strings.Join(cfg.Warnings, "\n"), theme.StatusWarning)
		}
	}
	if f, ok := m.findField([]string{"general", "daemon"}, "auto_connect", "autoconnect", "auto connect"); ok {
		b.used[normalize(f.Key)] = true
		v, st := fieldValue(f, true)
		b.field("Auto connect (configured)", v, st)
	} else {
		b.field("Auto connect (configured)", "Not reported by daemon", theme.StatusMuted)
	}
	b.remainingCategory("general", "Other general fields")
	b.remainingCategory("daemon", "Other daemon fields")
	if m.lastReload != "" {
		status := theme.StatusInfo
		if m.lastReloadErr != "" {
			status = theme.StatusDanger
		}
		b.field("Last reload", m.lastReload, status)
	}
	if m.lastReloadErr != "" {
		b.field("Last reload error", m.lastReloadErr, theme.StatusDanger)
	}

	b.section("Pool")
	b.field("Imported", fmt.Sprintf("%d", m.snap.pool.Imported), theme.StatusNeutral)
	b.field("Eligible", fmt.Sprintf("%d", m.snap.pool.Eligible), theme.StatusNeutral)
	b.field("Loaded", fmt.Sprintf("%d", m.snap.pool.Loaded), theme.StatusNeutral)
	b.field("Tested", fmt.Sprintf("%d", m.snap.pool.Tested), theme.StatusNeutral)
}

func (m *Model) buildSOCKS5(b *detailBuilder) {
	b.section("Listener")
	addr := strings.TrimSpace(m.snap.socks.ConfiguredAddress)
	if addr == "" {
		addr = strings.TrimSpace(m.snap.socksAddr)
	}
	if addr == "" {
		listen, lok := m.anyField("listen", "listen_address", "socks5.listen")
		port, pok := m.anyField("port", "listen_port", "socks5.port")
		if lok || pok {
			lv, _ := fieldValue(listen, lok)
			pv, _ := fieldValue(port, pok)
			addr = strings.TrimSpace(lv + ":" + pv)
			addr = strings.TrimSuffix(addr, ":")
		}
	}
	b.field("Configured address", valueOr(addr, "Not reported"), theme.StatusNeutral)
	b.field("Protocols", "SOCKS5 and HTTP proxy on one port", theme.StatusSuccess)
	stateLabel, state := listenerLabel(m.snap.socks.State)
	b.field("Listener state", stateLabel, state)
	b.field("Verified at", formatTimePtr(m.snap.socks.VerifiedAt), theme.StatusNeutral)
	b.field("Last verification", outcomeLabel(m.snap.socks.LastResult), outcomeStatus(m.snap.socks.LastResult))
	if r := reasonText(m.snap.socks.Reason); r != "" {
		b.field("Listener reason", r, theme.StatusWarning)
	}
	if addr != "" && !loopbackAddress(addr) {
		b.note("Warning: the configured SOCKS5/HTTP bind is not loopback. Kurcl rejects non-loopback binds unless explicitly opted in with authentication.", theme.StatusDanger)
	}

	b.section("Capabilities")
	if f, ok := m.anyField("direct_fallback", "direct", "directfallback"); ok {
		v, st := fieldValue(f, true)
		b.field("Direct fallback", v+" (read-only)", st)
	} else {
		b.field("Direct fallback", "Disabled (required invariant)", theme.StatusSuccess)
	}
	if c, ok := capability(m.snap.diagnostics, "udp_associate", "udp", "udp associate"); ok {
		b.field("UDP associate", capabilityAxis(c), availabilityStatus(c.Availability))
		if r := reasonText(c.Reason); r != "" {
			b.field("UDP reason", r, theme.StatusMuted)
		}
	} else if f, ok := m.anyField("udp_associate", "udp", "udp_associate_supported"); ok {
		v, st := fieldValue(f, true)
		b.field("UDP associate", v+" (config; capability not reported)", st)
	} else {
		b.field("UDP associate", "Unknown (adapter did not report)", theme.StatusMuted)
	}
	if f, ok := m.anyField("fail_closed", "failclosed"); ok {
		v, st := fieldValue(f, true)
		b.field("Fail closed", v+" (read-only)", st)
	} else {
		b.field("Fail closed", "Enabled (required invariant)", theme.StatusSuccess)
	}
}

func (m *Model) buildCore(b *detailBuilder) {
	d := m.snap.diagnostics
	b.section("Runtime")
	b.field("Adapter", valueOr(firstNonEmpty(d.CoreID, m.snap.coreID), "Not reported"), theme.StatusNeutral)
	b.field("Executable", valueOr(d.BinaryPath, "Not reported"), theme.StatusNeutral)
	installed := strings.TrimSpace(d.InstalledVersion)
	installedStatus := theme.StatusNeutral
	switch {
	case installed != "":
	case d.VersionDetectionError != "":
		installed = "Unknown"
		installedStatus = theme.StatusDanger
	default:
		installed = "Unknown (not reported)"
		installedStatus = theme.StatusMuted
	}
	b.field("Installed version", installed, installedStatus)
	// The detection error is shown once: as Gate reason when the version check
	// already carries the same text, otherwise as a distinct field.
	gateText := reasonText(d.VersionCheck.Reason)
	if d.VersionDetectionError != "" && !strings.Contains(gateText, strings.TrimSpace(d.VersionDetectionError)) {
		b.field("Detection error", d.VersionDetectionError, theme.StatusDanger)
	}
	b.field("Required version", valueOr(d.RequiredVersion, "Not reported by adapter"), theme.StatusNeutral)
	proc := d.ProcessState
	if proc == "" || proc == viewmodel.CoreStateUnspecified {
		proc = m.snap.coreState
	}
	b.field("Process", coreStateLabel(proc), stateForCore(proc))
	if hasCapability(d.VersionCheck) {
		b.field("Version check", capabilityAxis(d.VersionCheck), availabilityStatus(d.VersionCheck.Availability))
		if r := reasonText(d.VersionCheck.Reason); r != "" {
			b.field("Gate reason", r, gateReasonStatus(d.VersionCheck))
		}
	} else {
		b.field("Version check", "Not reported by adapter", theme.StatusMuted)
	}

	b.section("Failures")
	if !d.Loaded {
		b.field("Diagnostics", "Not reported by the adapter (DIAGNOSTICS_UNAVAILABLE). Runtime fields above come from daemon status.", theme.StatusMuted)
	}
	b.field("Last validation", valueOr(d.LastValidationError, "None reported"), statusForError(d.LastValidationError))
	b.field("Last start error", valueOr(d.LastStartError, "None reported"), statusForError(d.LastStartError))
	b.field("Core last error", valueOr(m.snap.coreLastError, "None reported"), statusForError(m.snap.coreLastError))

	b.section("Capabilities")
	b.field("Reported", fmt.Sprintf("%d", len(d.Capabilities)), theme.StatusNeutral)
	b.field("Unsupported", fmt.Sprintf("%d", countSupport(d.Capabilities, viewmodel.SupportUnsupported)), theme.StatusWarning)
	b.field("Unknown", fmt.Sprintf("%d", countSupport(d.Capabilities, viewmodel.SupportUnknown)), theme.StatusMuted)
}

func (m *Model) buildSelection(b *detailBuilder) {
	r := m.snap.routing
	b.section("Live routing policy")
	if !r.Present {
		b.field("Live routing", "Not reported by daemon — legacy sticky default", theme.StatusWarning)
		b.field("Live control", "Unavailable until the daemon reports routing capability", theme.StatusWarning)
	} else {
		b.field("Configured mode", formatRouteMode(r.ConfiguredMode), routeModeStatus(r, r.ConfiguredMode))
		b.field("Effective mode", formatRouteMode(r.EffectiveMode), routeModeStatus(r, r.EffectiveMode))
		b.field("Apply state", formatRouteApplyState(r.State), routeApplyStatus(r.State))
		b.field("Generation", fmt.Sprintf("%d", r.Generation), theme.StatusNeutral)
		if r.PinnedID != "" {
			b.field("Pinned node", m.routingNodeRef(r.PinnedID), theme.StatusSuccess)
		}
		if r.Balanced() {
			b.field("Balanced members", fmt.Sprintf("%d", len(r.Members)), theme.StatusNeutral)
			b.field("Active node", "None — round-robin has no single active node", theme.StatusMuted)
		} else if r.ActiveID != "" {
			b.field("Active node", m.routingNodeRef(r.ActiveID), theme.StatusSuccess)
		} else {
			b.field("Active node", "None", theme.StatusMuted)
		}
		if r.LiveMembership {
			b.field("Live membership", "Yes — health changes apply without reload/restart", theme.StatusSuccess)
		}
		if r.Supported {
			b.field("Backend support", "Supported", theme.StatusSuccess)
		} else {
			reason := valueOr(strings.TrimSpace(r.CapabilityReason), "daemon did not report live routing capability")
			b.field("Backend support", "Unsupported — "+reason, theme.StatusDanger)
		}
		if r.State == viewmodel.RouteApplyStateRejected || r.State == viewmodel.RouteApplyStateUnavailable {
			if reason := reasonText(r.Reason); reason != "" {
				b.field("Apply reason", reason, theme.StatusDanger)
			}
		}
	}
	b.note("Live routing is editable with m through the typed routing API. Press e to edit settings; saved values are written to disk and applied when kurcld restarts. L validates/reloads config and C restarts the core; neither is automatic or triggered by a mode change.", theme.StatusInfo)

	b.section("Policy invariants")
	b.field("No automatic failback", "Yes (policy)", theme.StatusSuccess)
	b.field("No automatic reload/restart", "Yes — live apply only", theme.StatusSuccess)
	if r.Present && r.Balanced() {
		b.field("Balanced failures", "Failed members are removed; zero members reject traffic", theme.StatusNeutral)
	}
	if r.Present && r.ConfiguredMode == viewmodel.RouteModeSingle {
		b.field("Single pin failure", "Reject traffic; no automatic fallback", theme.StatusWarning)
	}

	b.section("Bootstrap config (applied on restart)")
	b.fieldFrom("Bootstrap strategy (YAML)", []string{"selector", "selection"}, "strategy", "policy")
	b.fieldFrom("Selection timeout", []string{"selector", "selection"}, "selection_timeout", "timeout")
	b.fieldFrom("Cooldown initial", []string{"selector", "selection"}, "cooldown.initial", "cooldown_initial", "initial")
	b.fieldFrom("Cooldown maximum", []string{"selector", "selection"}, "cooldown.maximum", "cooldown_maximum", "maximum")
	b.fieldFrom("Failback", []string{"selector", "selection"}, "failback", "fail_back")
	if len(m.snap.config.Categories) > 0 {
		b.note("YAML strategy is bootstrap/restart-only; it does not change the live routing mode above.", theme.StatusMuted)
	}

	b.section("Production selection")
	if m.snap.activeID == "" {
		if r.Balanced() {
			b.field("Active node", "None — balanced mode", theme.StatusMuted)
		} else {
			b.field("Active node", "None", theme.StatusMuted)
		}
	} else {
		b.field("Name", valueOr(m.snap.activeName, "(unnamed)"), theme.StatusSuccess)
		b.field("Stable ID", m.snap.activeID, theme.StatusNeutral)
		b.field("Protocol", string(m.snap.activeProtocol)+"/"+string(m.snap.activeTransport), theme.StatusNeutral)
	}
	b.field("Selected at", formatTimePtr(m.snap.selection.SelectedAt), theme.StatusNeutral)
	b.field("Selection generation", fmt.Sprintf("%d", m.snap.selection.Generation), theme.StatusNeutral)
}

func (m *Model) routingNodeRef(id string) string {
	for _, n := range m.snap.nodes {
		if n.ID != id {
			continue
		}
		name := components.SanitizeLine(n.Name)
		if strings.TrimSpace(name) == "" {
			name = components.SanitizeLine(n.ID)
		}
		return name + " (" + components.SanitizeLine(n.ID) + ")"
	}
	return components.SanitizeLine(id) + " (not in pool)"
}

func formatRouteMode(mode viewmodel.RouteMode) string { return format.RouteModeLabel(mode) }

func formatRouteApplyState(state viewmodel.RouteApplyState) string {
	return format.RouteApplyStateLabel(state)
}

func routeModeStatus(r viewmodel.RoutingView, mode viewmodel.RouteMode) theme.Status {
	if !r.Present || !r.Supported {
		return theme.StatusMuted
	}
	if mode == r.EffectiveMode {
		return theme.StatusSuccess
	}
	if mode == r.ConfiguredMode {
		return theme.StatusInfo
	}
	return theme.StatusNeutral
}

func routeApplyStatus(state viewmodel.RouteApplyState) theme.Status {
	switch state {
	case viewmodel.RouteApplyStateApplied:
		return theme.StatusSuccess
	case viewmodel.RouteApplyStateInactive, viewmodel.RouteApplyStatePending:
		return theme.StatusWarning
	case viewmodel.RouteApplyStateRejected, viewmodel.RouteApplyStateUnavailable:
		return theme.StatusDanger
	default:
		return theme.StatusMuted
	}
}

func (m *Model) buildHealth(b *detailBuilder) {
	cats := []string{"healthcheck", "healthchecks", "health"}
	b.section("Scheduling")
	b.fieldFrom("Active interval", cats, "active_interval", "activeinterval")
	b.fieldFrom("Standby interval", cats, "standby_interval", "standbyinterval")
	b.fieldFrom("Concurrency", cats, "concurrency")
	b.fieldFrom("Failure threshold", cats, "failure_threshold", "failurethreshold")
	b.fieldFrom("Max result age", cats, "max_result_age", "maxresultage")

	chk := m.snap.checks
	present := chk.Present
	b.section("VPN connect")
	b.field("Target", valueOr(firstNonEmpty(chk.Primary.Target, b.fieldText(cats, "vpn_connect.url", "vpn.url", "vpnconnecturl")), missingCheckTarget(present)), theme.StatusNeutral)
	b.field("Expected status", checkExpected(chk.Primary.ExpectedStatus, b.fieldText(cats, "vpn_connect.expected_status", "vpn.expected_status", "vpnconnectexpectedstatus")), theme.StatusNeutral)
	b.fieldFrom("Timeout", cats, "vpn_connect.timeout", "vpn.timeout", "vpnconnecttimeout")
	addCheckResult(b, chk.Primary, present)

	b.section("Fallback connect")
	b.field("Target", valueOr(firstNonEmpty(chk.Fallback.Target, b.fieldText(cats, "fallback_connect.url", "fallback.url", "fallbackconnecturl")), missingCheckTarget(present)), theme.StatusNeutral)
	b.field("Expected status", checkExpected(chk.Fallback.ExpectedStatus, b.fieldText(cats, "fallback_connect.expected_status", "fallback.expected_status")), theme.StatusNeutral)
	b.fieldFrom("Timeout", cats, "fallback_connect.timeout", "fallback.timeout", "fallbackconnecttimeout")
	addCheckResult(b, chk.Fallback, present)

	b.section("Ping")
	b.field("Target", valueOr(firstNonEmpty(chk.Ping.Target, b.fieldText(cats, "ping.url", "pingurl")), missingCheckTarget(present)), theme.StatusNeutral)
	b.field("Expected status", checkExpected(chk.Ping.ExpectedStatus, b.fieldText(cats, "ping.expected_status")), theme.StatusNeutral)
	b.fieldFrom("Samples", cats, "ping.samples", "samples")
	b.fieldFrom("Timeout", cats, "ping.timeout", "pingtimeout")
	b.fieldFrom("Aggregation", cats, "ping.aggregation", "aggregation")
	pingMS := "—"
	if chk.Ping.LatencyMS != nil {
		pingMS = formatLatency(*chk.Ping.LatencyMS)
	}
	b.field("Median latency", pingMS, theme.StatusNeutral)
	if present {
		b.field("Samples total", fmt.Sprintf("%d", chk.Ping.SamplesTotal), theme.StatusNeutral)
		b.field("Samples failed", fmt.Sprintf("%d", chk.Ping.SamplesFailed), failedStatus(chk.Ping.SamplesFailed))
	}
	addCheckResult(b, chk.Ping, present)

	b.section("Applied check parameters")
	b.remainingCategory("healthcheck", "Other health-check fields")
	b.remainingCategory("healthchecks", "Other health-check fields")
	b.remainingCategory("health", "Other health-check fields")
}

func addCheckResult(b *detailBuilder, c viewmodel.CheckView, present bool) {
	if !present {
		b.field("Outcome", "NOT TESTED (node detail not loaded)", theme.StatusMuted)
		return
	}
	b.field("Outcome", outcomeLabel(c.Outcome), outcomeStatus(c.Outcome))
	if c.LatencyMS != nil {
		b.field("Latency", formatLatency(*c.LatencyMS), theme.StatusNeutral)
	}
	if c.At != nil {
		b.field("Checked at", formatTimePtr(c.At), theme.StatusNeutral)
	}
	if c.Duration > 0 {
		b.field("Duration", formatDuration(c.Duration), theme.StatusNeutral)
	}
	if c.StatusCode != 0 || c.ExpectedStatus != 0 {
		b.field("HTTP status", fmt.Sprintf("%d (expected %d)", c.StatusCode, c.ExpectedStatus), theme.StatusNeutral)
	}
	if c.SamplesTotal > 0 {
		b.field("Samples", fmt.Sprintf("%d total / %d failed", c.SamplesTotal, c.SamplesFailed), failedStatus(c.SamplesFailed))
	}
	if c.Stale {
		b.field("Stale", "Yes", theme.StatusWarning)
	}
	if r := reasonText(c.Failure); r != "" {
		b.field("Failure reason", r, theme.StatusDanger)
	}
	if c.ErrorCategory != "" {
		b.field("Error category", c.ErrorCategory, theme.StatusWarning)
	}
}

func (m *Model) buildSubscriptions(b *detailBuilder) {
	cats := []string{"subscriptions", "subscription"}
	b.section("Defaults")
	b.fieldFrom("Refresh interval", cats, "refresh_interval", "refreshinterval")
	b.fieldFrom("Fetch mode", cats, "fetch_mode", "fetchmode")
	b.section("Registered sources")
	b.field("Sources", fmt.Sprintf("%d", len(m.snap.subs)), theme.StatusNeutral)
	enabled := 0
	for _, s := range m.snap.subs {
		if s.Enabled {
			enabled++
		}
	}
	b.field("Enabled", fmt.Sprintf("%d", enabled), theme.StatusNeutral)
	b.section("Resource limits")
	b.remainingCategory("subscriptions", "Other subscription fields")
	b.remainingCategory("subscription", "Other subscription fields")
}

func (m *Model) buildLogging(b *detailBuilder) {
	cats := []string{"logging", "log"}
	b.section("Daemon logging")
	b.fieldFrom("Level", cats, "level", "log_level", "loglevel")
	b.fieldFrom("Format", cats, "format", "log_format", "logformat")
	b.fieldFrom("Retention", cats, "retention", "retention_days", "max_size", "max_backups")
	b.remainingCategory("logging", "Other logging fields")
	b.remainingCategory("log", "Other logging fields")

	b.section("Streams")
	b.field("Daemon log stream", capabilityAxis(m.snap.logStream), availabilityStatus(m.snap.logStream.Availability))
	if r := reasonText(m.snap.logStream.Reason); r != "" {
		b.field("Daemon stream reason", r, theme.StatusMuted)
	}
	core := m.sourceStatus("core")
	if hasCapability(core) {
		b.field("Core log source", capabilityAxis(core), availabilityStatus(core.Availability))
		if r := reasonText(core.Reason); r != "" {
			b.field("Core source reason", r, theme.StatusWarning)
		}
	} else {
		b.field("Core log source", "Not reported", theme.StatusMuted)
	}
}

func (m *Model) buildDiagnostics(b *detailBuilder) {
	d := m.snap.diagnostics
	b.section("Runtime")
	b.field("Adapter", valueOr(firstNonEmpty(d.CoreID, m.snap.coreID), "Not reported"), theme.StatusNeutral)
	b.field("Executable", valueOr(d.BinaryPath, "Not reported"), theme.StatusNeutral)
	installed := strings.TrimSpace(d.InstalledVersion)
	status := theme.StatusNeutral
	if installed == "" {
		if d.VersionDetectionError != "" {
			installed = "Unknown"
			status = theme.StatusDanger
		} else {
			installed = "Unknown (not reported)"
			status = theme.StatusMuted
		}
	}
	b.field("Installed version", installed, status)
	b.field("Required version", valueOr(d.RequiredVersion, "Not reported by adapter"), theme.StatusNeutral)
	proc := d.ProcessState
	if proc == "" || proc == viewmodel.CoreStateUnspecified {
		proc = m.snap.coreState
	}
	b.field("Process", coreStateLabel(proc), stateForCore(proc))
	if hasCapability(d.VersionCheck) {
		b.field("Version check", capabilityAxis(d.VersionCheck), availabilityStatus(d.VersionCheck.Availability))
		gateText := reasonText(d.VersionCheck.Reason)
		b.field("Gate reason", valueOr(gateText, "—"), gateReasonStatus(d.VersionCheck))
		// Show the detection error only when the gate reason does not already
		// carry the same text, so one message never prints twice.
		if d.VersionDetectionError != "" && !strings.Contains(gateText, strings.TrimSpace(d.VersionDetectionError)) {
			b.field("Detection error", d.VersionDetectionError, theme.StatusDanger)
		}
	} else {
		b.field("Version check", "Not reported by adapter", theme.StatusMuted)
		if d.VersionDetectionError != "" {
			b.field("Detection error", d.VersionDetectionError, theme.StatusDanger)
		}
	}
	b.field("Last validation", valueOr(d.LastValidationError, "None reported"), statusForError(d.LastValidationError))
	b.field("Last start error", valueOr(d.LastStartError, "None reported"), statusForError(d.LastStartError))

	b.section("Pool")
	b.field("Imported", fmt.Sprintf("%d", m.snap.pool.Imported), theme.StatusNeutral)
	b.field("Eligible", fmt.Sprintf("%d", m.snap.pool.Eligible), theme.StatusNeutral)
	b.field("Loaded", fmt.Sprintf("%d", m.snap.pool.Loaded), theme.StatusNeutral)
	b.field("Tested", fmt.Sprintf("%d", m.snap.pool.Tested), theme.StatusNeutral)
	b.field("Health counts",
		fmt.Sprintf("healthy %d · degraded %d · failed %d", m.snap.pool.Healthy, m.snap.pool.Degraded, m.snap.pool.Failed),
		healthCountsStatus(m.snap.pool))
	b.field("Rejected / incompatible", fmt.Sprintf("%d", m.snap.pool.Incompatible), rejectedStatus(m.snap.pool.Incompatible))

	caps := m.capabilityRows()
	b.section("Capabilities")
	if len(caps) == 0 {
		b.note("The adapter did not report any capability status. Nothing is inferred as supported or unsupported.", theme.StatusMuted)
	} else if b.width >= 66 {
		widths := []int{22, 11, 12, max(10, b.width-22-11-12-3)}
		rows := make([][]string, 0, len(caps))
		clipped := false
		for _, c := range caps {
			reason := reasonText(c.Reason)
			if components.CellWidth(reason) > widths[3] {
				// Never present a silently cut-off reason: mark it and make
				// the complete text reachable via Enter on the detail pane.
				reason = components.ClipTail(reason, max(1, widths[3]-1), b.m.theme.Symbols.Ellipsis)
				clipped = true
			}
			rows = append(rows, []string{
				valueOr(c.Name, "Unnamed capability"),
				supportLabel(c.Support),
				availabilityLabel(c.Availability),
				reason,
			})
		}
		b.table([]string{"FEATURE", "SUPPORT", "AVAILABILITY", "REASON"}, rows, widths)
		if clipped {
			b.note("Reasons marked "+b.m.theme.Symbols.Ellipsis+" are shortened here; press Enter for the full redacted report.", theme.StatusMuted)
		}
	} else {
		for _, c := range caps {
			name := valueOr(c.Name, "Unnamed capability")
			b.field(name, capabilityAxis(c)+" · "+string(c.Availability), availabilityStatus(c.Availability))
			if r := reasonText(c.Reason); r != "" {
				b.field(name+" reason", r, theme.StatusMuted)
			}
		}
	}
	var reasons []viewmodel.CapabilityStatusView
	for _, c := range caps {
		if strings.TrimSpace(c.Reason.Message) != "" || (c.Reason.Code != "" && c.Reason.Code != viewmodel.ReasonNone) {
			reasons = append(reasons, c)
		}
	}
	if len(reasons) > 0 {
		b.section("Capability reasons")
		for _, c := range reasons {
			b.field(valueOr(c.Name, "Unnamed capability"), reasonText(c.Reason), theme.StatusMuted)
		}
	}

	b.section("Last reload")
	if m.snap.config.Loaded {
		b.applyState(m.snap.config)
	} else {
		b.field("Config", "Not loaded", theme.StatusMuted)
	}
	if m.lastReload != "" {
		b.field("Last reload", m.lastReload, theme.StatusInfo)
	}
	if m.lastReloadErr != "" {
		b.field("Last reload error", m.lastReloadErr, theme.StatusDanger)
	}
}

func (m *Model) buildRaw(b *detailBuilder) {
	cfg := m.snap.config
	b.section("Raw config")
	b.field("Path", valueOr(m.configPath(), "Not reported"), theme.StatusNeutral)
	b.field("Read-only", "Yes — viewport only", theme.StatusMuted)
	if !cfg.Loaded {
		b.note("The daemon did not return a config projection yet. Reload the config with L or wait for the next snapshot.", theme.StatusWarning)
		return
	}
	if len(cfg.Warnings) > 0 {
		b.note("Warnings:\n"+strings.Join(cfg.Warnings, "\n"), theme.StatusWarning)
	}
	yaml := components.SanitizeMultiline(cfg.YAML)
	if strings.TrimSpace(yaml) == "" {
		b.note("The redacted YAML is empty. The daemon reported no configuration text.", theme.StatusMuted)
		return
	}
	b.section("Redacted YAML")
	// Raw YAML is deliberately not styled per token and never parsed.
	for _, line := range strings.Split(yaml, "\n") {
		b.lines = append(b.lines, components.SanitizeLine(line))
	}
}

func (m *Model) capabilityRows() []viewmodel.CapabilityStatusView {
	seen := map[string]bool{}
	var out []viewmodel.CapabilityStatusView
	add := func(c viewmodel.CapabilityStatusView, fallback string) {
		name := valueOr(c.Name, fallback)
		key := normalize(name)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		c.Name = name
		out = append(out, c)
	}
	// The version check is rendered once in Runtime as "Gate reason"; it is
	// deliberately not repeated as a capability row/reason here.
	for _, c := range m.snap.diagnostics.Capabilities {
		add(c, "")
	}
	if hasCapability(m.snap.trafficStream) {
		add(m.snap.trafficStream, "Traffic stream")
	}
	if hasCapability(m.snap.logStream) {
		add(m.snap.logStream, "Daemon log stream")
	}
	if core := m.sourceStatus("core"); hasCapability(core) {
		core.Name = "Core logs"
		add(core, "Core logs")
	}
	return out
}

func (m *Model) sourceStatus(name string) viewmodel.CapabilityStatusView {
	for _, s := range m.snap.logSources {
		if normalize(s.Source) == normalize(name) {
			return s.Status
		}
	}
	return viewmodel.CapabilityStatusView{}
}

func hasCapability(c viewmodel.CapabilityStatusView) bool {
	return c.Support != "" && c.Support != viewmodel.SupportUnspecified ||
		c.Availability != "" && c.Availability != viewmodel.AvailabilityUnspecified ||
		c.Reason.Code != "" && c.Reason.Code != viewmodel.ReasonNone ||
		c.Name != ""
}

func capabilityAxis(c viewmodel.CapabilityStatusView) string {
	return supportLabel(c.Support) + " / " + availabilityLabel(c.Availability)
}

func supportLabel(s viewmodel.CapabilitySupport) string {
	if s == "" || s == viewmodel.SupportUnspecified {
		return "UNKNOWN"
	}
	return string(s)
}

func availabilityLabel(a viewmodel.Availability) string {
	if a == "" || a == viewmodel.AvailabilityUnspecified {
		return "UNKNOWN"
	}
	return string(a)
}

func countSupport(caps []viewmodel.CapabilityStatusView, s viewmodel.CapabilitySupport) int {
	n := 0
	for _, c := range caps {
		if c.Support == s {
			n++
		}
	}
	return n
}

func stateForCore(s viewmodel.CoreState) theme.Status {
	switch s {
	case viewmodel.CoreStateReady:
		return theme.StatusSuccess
	case viewmodel.CoreStateDegraded, viewmodel.CoreStateStarting:
		return theme.StatusWarning
	case viewmodel.CoreStateError:
		return theme.StatusDanger
	default:
		return theme.StatusMuted
	}
}

func statusForError(s string) theme.Status {
	if strings.TrimSpace(s) == "" {
		return theme.StatusMuted
	}
	return theme.StatusDanger
}

func failedStatus(n uint32) theme.Status {
	if n > 0 {
		return theme.StatusWarning
	}
	return theme.StatusSuccess
}

func restartStatus(c viewmodel.ConfigView) theme.Status {
	if len(c.RestartRequired) > 0 || c.Status == viewmodel.ConfigApplyRestart {
		return theme.StatusWarning
	}
	return applyStatus(c.Status)
}

func missingCheckTarget(present bool) string {
	if !present {
		return "Not tested (node detail not loaded)"
	}
	return "Not reported"
}

func checkExpected(expected int32, configured string) string {
	if expected > 0 {
		return fmt.Sprintf("%d", expected)
	}
	return valueOr(configured, "Not reported")
}

func formatLatency(ms float64) string {
	if ms <= 0 {
		return "—"
	}
	if ms < 10 {
		return fmt.Sprintf("%.1f ms", ms)
	}
	return fmt.Sprintf("%.0f ms", ms)
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	default:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
}

func formatUptime(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %02dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

func formatTimePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "—"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func valueOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func yesNo(v bool) string {
	if v {
		return "Yes"
	}
	return "No"
}

func loopbackAddress(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		// ":1080" / "" binds every interface, so it is not loopback.
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// gateReasonStatus gives the version gate a semantic severity instead of one
// flat gray line, keyed off the typed reason code (never display text).
func gateReasonStatus(c viewmodel.CapabilityStatusView) theme.Status {
	switch c.Reason.Code {
	case viewmodel.ReasonBinaryNotFound, viewmodel.ReasonBinaryNotExecutable,
		viewmodel.ReasonVersionDetectionFailed, viewmodel.ReasonVersionMismatch,
		viewmodel.ReasonStartFailed, viewmodel.ReasonValidationFailed:
		return theme.StatusDanger
	case viewmodel.ReasonVersionUnverified, viewmodel.ReasonCapabilityUnknown,
		viewmodel.ReasonDiagnosticsUnavailable:
		return theme.StatusWarning
	case viewmodel.ReasonNone:
		if c.Support == viewmodel.SupportSupported && c.Availability == viewmodel.AvailabilityReady {
			return theme.StatusSuccess
		}
		return availabilityStatus(c.Availability)
	default:
		return availabilityStatus(c.Availability)
	}
}

func healthCountsStatus(p viewmodel.PoolView) theme.Status {
	switch {
	case p.Failed > 0:
		return theme.StatusWarning
	case p.Healthy > 0:
		return theme.StatusSuccess
	default:
		return theme.StatusMuted
	}
}

func rejectedStatus(n uint32) theme.Status {
	if n > 0 {
		return theme.StatusWarning
	}
	return theme.StatusSuccess
}
