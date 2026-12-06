// Package overview implements the default landing dashboard: verified
// connection hero, pool counts, three typed checks, real traffic and recent
// activity. It renders only viewmodel data; it never calls the daemon directly.
package overview

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/format"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/pages/confirmdialog"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// Model is the Overview page. Root owns the snapshot and modal stack.
type Model struct {
	deps   pages.Deps
	snap   viewmodel.Snapshot
	th     theme.Theme
	focus  keymap.Focus
	rect   layout.Rect
	scroll int

	spinner   spinner.Model
	spinnerOn bool
	confirm   pages.Modal
}

// New builds the Overview page.
func New(deps pages.Deps) pages.Page {
	sp := spinner.New()
	sp.Spinner = spinner.Line
	return &Model{deps: deps, th: deps.Theme, focus: keymap.FocusPrimary, spinner: sp}
}

func (m *Model) Init() tea.Cmd {
	if m.th.ReducedMotion {
		return nil
	}
	m.spinnerOn = true
	return m.spinner.Tick
}

func (m *Model) SetSnapshot(s viewmodel.Snapshot) { m.snap = s }
func (m *Model) SetTheme(t theme.Theme)           { m.th = t }
func (m *Model) SetFocus(f keymap.Focus)          { m.focus = f }
func (m *Model) Focus() keymap.Focus              { return m.focus }
func (m *Model) Resize(r layout.Rect)             { m.rect = r }

// SetLayout is the optional LayoutAware capability; Overview uses the body rect
// directly and does not need the shell split.
func (m *Model) SetLayout(layout.Layout) {}

func (m *Model) Hints() []keymap.Action {
	out := []keymap.Action{
		keymap.ActionConnect, keymap.ActionDisconnect, keymap.ActionReconnect,
		keymap.ActionAdd, keymap.ActionCopy, keymap.ActionRefresh,
		keymap.ActionTestAll, keymap.ActionRestartCore,
	}
	if m.snap.ActiveNodeID() != "" {
		out = append(out, keymap.ActionInspect)
	}
	return out
}

func (m *Model) Update(msg tea.Msg) (pages.Page, tea.Cmd) {
	if m.confirm != nil && m.confirm.Closed() {
		m.confirm = nil
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case spinner.TickMsg:
		if !m.spinnerOn {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.pending() && !m.th.ReducedMotion {
			return m, cmd
		}
		m.spinnerOn = false
		return m, nil
	case pages.Tick:
		if m.pending() && !m.spinnerOn && !m.th.ReducedMotion {
			m.spinnerOn = true
			return m, m.spinner.Tick
		}
		return m, nil
	}
	if m.confirm != nil {
		next, cmd := m.confirm.Update(msg)
		m.confirm = next
		if next.Closed() {
			m.confirm = nil
			m.focus = next.ReturnFocus()
		}
		return m, cmd
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (pages.Page, tea.Cmd) {
	if m.confirm != nil {
		next, cmd := m.confirm.Update(msg)
		m.confirm = next
		if next.Closed() {
			m.confirm = nil
			m.focus = next.ReturnFocus()
		}
		return m, cmd
	}
	action, ok := m.deps.Keys.MatchPage(msg, keymap.PageOverview)
	if !ok {
		return m, nil
	}
	switch action {
	case keymap.ActionFocusNext, keymap.ActionFocusPrev:
		if m.focus == keymap.FocusPrimary {
			m.focus = keymap.FocusDetail
		} else {
			m.focus = keymap.FocusPrimary
		}
		return m, nil
	case keymap.ActionConnect:
		return m, func() tea.Msg { return pages.Connect{} }
	case keymap.ActionDisconnect:
		m.confirm = confirmdialog.New(m.th, "Disconnect proxy?", "The proxy stops routing application traffic until you connect again.", "Disconnect", true, pages.Disconnect{})
		return m, nil
	case keymap.ActionReconnect:
		m.confirm = confirmdialog.New(m.th, "Reconnect now?", "Kurcl runs a fresh selection round. Existing connections may be interrupted.", "Reconnect", false, pages.Reconnect{})
		return m, nil
	case keymap.ActionAdd:
		return m, func() tea.Msg { return pages.OpenAddSubscription{} }
	case keymap.ActionCopy:
		addr := m.snap.Status.SOCKS5.ConfiguredAddress
		if addr == "" {
			addr = m.snap.Status.SOCKS5Address
		}
		return m, func() tea.Msg {
			return pages.Notify{Message: "SOCKS5 " + addr, Detail: "clipboard integration is not available; copy manually"}
		}
	case keymap.ActionInspect:
		if id := m.snap.ActiveNodeID(); id != "" {
			return m, func() tea.Msg { return pages.OpenNodeDetail{NodeID: id} }
		}
		return m, func() tea.Msg {
			return pages.Notify{Message: "No active node", Detail: "inspect the Nodes page for the full pool"}
		}
	case keymap.ActionRefresh:
		return m, func() tea.Msg { return pages.ReloadSnapshot{} }
	case keymap.ActionTestAll:
		return m, func() tea.Msg { return pages.TestNodes{All: true} }
	case keymap.ActionRestartCore:
		m.confirm = confirmdialog.New(m.th, "Restart core?", "The proxy core stops and restarts. Routing is fail-closed until it is ready again.", "Restart", true, pages.RestartCore{})
		return m, nil
	case keymap.ActionNavDown, keymap.ActionPageDn:
		m.scroll++
		return m, nil
	case keymap.ActionNavUp, keymap.ActionPageUp:
		m.scroll = max(0, m.scroll-1)
		return m, nil
	}
	return m, nil
}

func (m *Model) pending() bool {
	for _, op := range m.snap.Operations {
		if op.Running() {
			return true
		}
	}
	return m.snap.Status.State == viewmodel.StateConnecting || m.snap.Status.State == viewmodel.StateFailover
}

// View composes the dashboard inside rect.
func (m *Model) View(r layout.Rect) string {
	if r.Empty() {
		return ""
	}
	if r.W >= 100 && r.H >= 20 {
		return m.viewWide(r)
	}
	return m.viewStacked(r)
}

func (m *Model) viewWide(r layout.Rect) string {
	gap := 1
	leftW := (r.W - gap) * 2 / 3
	if leftW > r.W-gap-30 {
		leftW = r.W - gap - 30
	}
	rightW := r.W - gap - leftW
	heroH := clamp(r.H*24/100, 6, 8)
	row2H := clamp(r.H*24/100, 6, 8)
	activityH := r.H - heroH - row2H - 2*gap
	left := layout.Rect{X: r.X, Y: r.Y, W: leftW, H: heroH}
	right := layout.Rect{X: r.X + leftW + gap, Y: r.Y, W: rightW, H: heroH}
	traffic := layout.Rect{X: r.X, Y: r.Y + heroH + gap, W: leftW, H: row2H}
	checks := layout.Rect{X: r.X + leftW + gap, Y: r.Y + heroH + gap, W: rightW, H: row2H}
	var b strings.Builder
	b.WriteString(components.SplitPane(components.SplitPaneSpec{
		Rect:     layout.Rect{X: r.X, Y: r.Y, W: r.W, H: heroH},
		MainRect: left, DetailRect: right, Gap: gap,
		Main: m.heroPanel(left), Detail: m.poolPanel(right),
	}))
	b.WriteString("\n")
	b.WriteString(components.SplitPane(components.SplitPaneSpec{
		Rect:     layout.Rect{X: r.X, Y: r.Y + heroH + gap, W: r.W, H: row2H},
		MainRect: traffic, DetailRect: checks, Gap: gap,
		Main: m.trafficPanel(traffic), Detail: m.checksPanel(checks),
	}))
	if activityH >= 4 {
		b.WriteString("\n")
		act := layout.Rect{X: r.X, Y: r.Y + heroH + row2H + 2*gap, W: r.W, H: activityH}
		b.WriteString(m.activityPanel(act))
	}
	return components.FitBlock(b.String(), r.W, r.H)
}

func (m *Model) viewStacked(r layout.Rect) string {
	if r.W < 60 || r.H < 15 {
		return m.viewPlain(r)
	}
	heroH := min(7, max(5, r.H/3))
	poolH := min(5, max(3, r.H/4))
	lines := []string{
		m.heroPanel(layout.Rect{W: r.W, H: heroH}),
		"",
		m.poolPanel(layout.Rect{W: r.W, H: poolH}),
	}
	body := strings.Join(lines, "\n")
	if r.W >= 72 {
		body += "\n" + m.checksPanel(layout.Rect{W: r.W, H: min(6, max(4, r.H/3))})
		body += "\n" + m.trafficPanel(layout.Rect{W: r.W, H: min(6, max(4, r.H/3))})
	}
	if len(m.snap.Activity) > 0 && r.H >= 16 {
		body += "\n" + m.activityPanel(layout.Rect{W: r.W, H: min(5, max(3, r.H/4))})
	}
	linesAll := strings.Split(body, "\n")
	m.scroll = layout.ClampScroll(m.scroll, len(linesAll), r.H)
	return components.ScrollBlock(body, r.W, r.H, m.scroll)
}

// viewPlain is the safe compact body: essential status and a resize notice,
// with no bordered panels that could collapse to a title-only shell.
func (m *Model) viewPlain(r layout.Rect) string {
	lines := []string{}
	switch {
	case m.snap.RPCOffline:
		lines = append(lines, m.th.Styles.Danger.Render("DAEMON UNREACHABLE"))
	case m.snap.Status.Desired == viewmodel.DesiredDisconnected:
		lines = append(lines, m.th.Styles.Muted.Render("DISCONNECTED (manual)"))
	default:
		lines = append(lines, m.th.StatusStyle(heroStatus(m.snap.Status.State)).Render(format.StateLabel(m.snap.Status.State)))
	}
	if n, ok := m.snap.ActiveNode(); ok {
		lines = append(lines, components.SanitizeLine(n.Name)+"  "+format.Latency(n.LatencyMS))
		lines = append(lines, m.th.Styles.Muted.Render(format.ProtocolTransport(n.Protocol, n.Transport)))
	}
	if addr := m.snap.Status.SOCKS5.ConfiguredAddress; addr != "" {
		lines = append(lines, m.th.Styles.Muted.Render("SOCKS5 "+addr))
	}
	if op := m.progressLine(); op != "" && m.pending() {
		lines = append(lines, op)
	}
	lines = append(lines, "", m.th.Styles.Muted.Render("Resize for full dashboard."))
	return components.FitBlock(strings.Join(lines, "\n"), r.W, r.H)
}

func heroStatus(s viewmodel.State) theme.Status {
	switch s {
	case viewmodel.StateConnected:
		return theme.StatusSuccess
	case viewmodel.StateNoAvailable, viewmodel.StateCoreError:
		return theme.StatusDanger
	case viewmodel.StateFailover, viewmodel.StateConnecting:
		return theme.StatusWarning
	}
	return theme.StatusMuted
}

func (m *Model) heroPanel(r layout.Rect) string {
	h := m.hero()
	body := make([]string, 0, len(h.lines))
	body = append(body, h.lines...)
	footer := strings.Join(h.footer, "   ")
	status := h.status
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect:     r,
		Title:    h.title,
		Body:     strings.Join(body, "\n"),
		Footer:   footer,
		Focused:  m.focus == keymap.FocusPrimary,
		Status:   status,
		PaddingH: 1,
	})
}

func (m *Model) poolPanel(r layout.Rect) string {
	p := m.snap.Pool
	innerW := max(1, components.PanelInner(r, 1, 0, false).W)
	lines := []string{
		poolRow(m.th, innerW, "Imported", fmtCount(p.Imported), "Eligible", fmtCount(p.Eligible)),
		poolRow(m.th, innerW, "Loaded", fmtCount(p.Loaded), "Tested", fmtCount(p.Tested)),
		poolRow(m.th, innerW, "Healthy", fmtCount(p.Healthy), "Degraded", fmtCount(p.Degraded)),
		poolRow(m.th, innerW, "Failed", fmtCount(p.Failed), "Untested", fmtCount(p.Untested)),
		poolRow(m.th, innerW, "Incompat", fmtCount(p.Incompatible), "Disabled", fmtCount(p.Disabled)),
		components.DetailField(m.th, components.DetailFieldSpec{Label: "Sources", Value: fmtCount(uint32(len(m.snap.Subs))) + " subscriptions · sticky", Width: innerW, LabelWidth: 9}),
	}
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect: r, Title: "Proxy pool", Body: strings.Join(lines, "\n"), PaddingH: 1,
	})
}

func (m *Model) checksPanel(r layout.Rect) string {
	c := m.snap.Checks
	if !c.Present {
		lines := []string{
			m.th.Styles.Muted.Render("No check results for the active node yet."),
			m.th.Styles.Muted.Render("Press 2 to inspect the pool and run a test."),
		}
		return components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: "Active node checks", Body: strings.Join(lines, "\n"), PaddingH: 1})
	}
	innerW := max(1, components.PanelInner(r, 1, 0, false).W)
	rows := []string{
		m.checkRow("VPN connect", c.Primary, innerW),
		m.checkRow("Fallback", c.Fallback, innerW),
		m.checkRow("Ping (median)", c.Ping, innerW),
	}
	age := "—"
	if c.CheckedAt != nil {
		age = format.Age(c.CheckedAt, m.now())
	}
	rows = append(rows, m.th.Styles.Muted.Render("Checked "+age))
	return components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: "Active node checks", Body: strings.Join(rows, "\n"), PaddingH: 1, Focused: m.focus == keymap.FocusDetail})
}

func (m *Model) checkRow(label string, c viewmodel.CheckView, width int) string {
	status := checkStatus(c.Outcome)
	value := format.CheckOutcomeLabel(c.Outcome)
	if c.Outcome != viewmodel.CheckOutcomePass && c.Outcome != viewmodel.CheckOutcomeNotNeeded {
		// Keep the typed word; append latency only on PASS.
	} else if c.LatencyMS != nil {
		value += "  " + format.Latency(c.LatencyMS)
	}
	return components.Metric(m.th, components.MetricSpec{Label: label, Value: value, Status: status, Width: width})
}

func (m *Model) trafficPanel(r layout.Rect) string {
	t := m.snap.Traffic
	var lines []string
	switch {
	case m.snap.RPCOffline:
		lines = append(lines, m.th.Styles.Warning.Render("Traffic paused — daemon unreachable"))
	case t.Support == viewmodel.SupportUnsupported:
		lines = append(lines, m.th.Styles.Muted.Render("Traffic metrics not supported by this core"))
	case t.Availability == viewmodel.AvailabilityStopped:
		lines = append(lines, m.th.Styles.Muted.Render("Traffic unavailable — core not running"))
	case t.Availability == viewmodel.AvailabilityBlocked:
		lines = append(lines, m.th.Styles.Warning.Render("Traffic blocked — "+format.ReasonText(t.Reason)))
	default:
		lines = append(lines, m.th.Styles.Value.Render(
			m.th.Symbols.Down+" "+format.Rate(t.DownRate)+"    "+
				m.th.Symbols.Up+" "+format.Rate(t.UpRate)))
		lines = append(lines, m.sparkline(max(1, r.W-4)))
		session := "Session " + m.th.Symbols.Down + " " + format.Bytes(t.SessionDown) + "   " + m.th.Symbols.Up + " " + format.Bytes(t.SessionUp)
		if t.Reset {
			session += "  (counter reset)"
		}
		lines = append(lines, m.th.Styles.Muted.Render(session))
		if t.Stale {
			lines = append(lines, m.th.Styles.Warning.Render("Readings stale — stream reconnecting"))
		}
	}
	return components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: "Live traffic", Body: strings.Join(lines, "\n"), PaddingH: 1})
}

func (m *Model) sparkline(width int) string {
	t := m.snap.Traffic
	samples := make([]float64, 0, len(t.Samples))
	missing := make([]bool, 0, len(t.Samples))
	for _, s := range t.Samples {
		rate := float64(s.Down+s.Up) / maxFloat(s.Interval.Seconds(), 0.001)
		samples = append(samples, rate)
		missing = append(missing, s.Missing)
	}
	return components.Sparkline(m.th, components.SparklineSpec{Width: width, Height: 1, Samples: samples, Missing: missing})
}

func (m *Model) activityPanel(r layout.Rect) string {
	lines := make([]string, 0, len(m.snap.Activity))
	if len(m.snap.Activity) == 0 {
		lines = append(lines, m.th.Styles.Muted.Render("No recent state changes."))
	}
	for _, a := range m.snap.Activity {
		level := a.Level
		if format.LogLevelRank(level) == 0 {
			level = viewmodel.LogLevelInfo
		}
		line := m.th.Styles.Muted.Render(format.Clock(&a.At)) + " " +
			m.th.StatusStyle(levelStatus(level)).Render(format.LogLevelLabel(level)) + " " +
			components.SanitizeLine(a.Message)
		lines = append(lines, line)
	}
	return components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: "Recent activity", Body: strings.Join(lines, "\n"), PaddingH: 1})
}

// hero is the state-specific connection anchor.
type heroView struct {
	title  string
	status theme.Status
	lines  []string
	footer []string
}

func (m *Model) hero() heroView {
	s := m.snap
	d := s.Diagnostics
	active, hasActive := s.ActiveNode()
	status := s.Status

	switch {
	case s.RPCOffline:
		return heroView{title: "DAEMON UNREACHABLE", status: theme.StatusDanger,
			lines: []string{
				"RPC is disconnected. Last known state is marked stale; live actions are disabled.",
				"Start or check the daemon:",
				m.th.Styles.Value.Render("systemctl --user status kurcld"),
			},
			footer: []string{"R Retry"}}
	case len(s.Nodes) == 0 && len(s.Subs) == 0:
		return heroView{title: "FIRST RUN", status: theme.StatusInfo,
			lines: []string{
				"No subscriptions yet. Add a provider URL to import nodes.",
				"Adding the first subscription starts auto-connect automatically.",
			},
			footer: []string{"a Add subscription"}}
	case len(s.Nodes) == 0 && len(s.Subs) > 0:
		return heroView{title: "NO NODES YET", status: theme.StatusWarning,
			lines: []string{
				"Subscriptions exist but no nodes are imported yet.",
				"Refresh a source or inspect its last error.",
			},
			footer: []string{"r Refresh", "3 Subscriptions"}}
	case status.Desired == viewmodel.DesiredDisconnected:
		return heroView{title: "DISCONNECTED (manual)", status: theme.StatusMuted,
			lines: []string{
				"Desired connectivity is manual-off. The proxy is not routing traffic.",
				"Auto-connect will not run until you connect explicitly.",
			},
			footer: []string{"c Connect"}}
	case d.VersionCheck.Reason.Code == viewmodel.ReasonVersionMismatch ||
		d.VersionCheck.Reason.Code == viewmodel.ReasonVersionUnverified ||
		d.VersionCheck.Reason.Code == viewmodel.ReasonVersionDetectionFailed ||
		d.VersionCheck.Reason.Code == viewmodel.ReasonBinaryNotFound ||
		d.VersionCheck.Reason.Code == viewmodel.ReasonBinaryNotExecutable:
		title := "CORE VERSION BLOCKED"
		if d.VersionCheck.Reason.Code == viewmodel.ReasonBinaryNotFound {
			title = "CORE NOT FOUND"
		}
		lines := []string{
			"Proxy core is not usable; no node can be loaded.",
			m.th.Styles.Muted.Render(fmtPool(m.snap.Pool.Imported, m.snap.Pool.Eligible, m.snap.Pool.Loaded, m.snap.Pool.Tested)),
			m.field("Installed", dash(d.InstalledVersion), "required "+dash(d.RequiredVersion)),
			m.th.Styles.Warning.Render(components.SanitizeLine(format.ReasonText(d.VersionCheck.Reason))),
		}
		return heroView{title: title, status: theme.StatusDanger,
			lines:  lines,
			footer: []string{"5 Core diagnostics", "R Retry"}}
	case d.ProcessState == viewmodel.CoreStateStopped:
		return heroView{title: "CORE STOPPED", status: theme.StatusWarning,
			lines: []string{
				"The daemon is alive, but the proxy core is not running.",
				"Daemon logs remain available. Proxy routing is fail-closed.",
			},
			footer: []string{"C Restart core", "4 Logs"}}
	case s.Pool.Imported > 0 && s.Pool.Eligible == 0:
		return heroView{title: "NO USABLE NODES", status: theme.StatusDanger,
			lines: []string{
				fmtPool(s.Pool.Imported, s.Pool.Eligible, s.Pool.Loaded, s.Pool.Tested),
				m.field("Excluded", fmtCount(s.Pool.Incompatible)+" incompatible", fmtCount(s.Pool.Disabled)+" disabled"),
				m.th.Styles.Warning.Render(components.SanitizeLine(m.blockerReason())),
				"The proxy is fail-closed; application traffic is not routed.",
			},
			footer: []string{"2 Inspect nodes", "5 Core diagnostics", "R Retry"}}
	}

	switch status.State {
	case viewmodel.StateConnected:
		lines := []string{m.th.Styles.Success.Render(m.th.Symbols.Active + " CONNECTED")}
		if hasActive {
			lines = append(lines, m.th.Styles.Value.Render(components.SanitizeLine(active.Name))+"   "+format.Latency(active.LatencyMS))
			lines = append(lines, m.th.Styles.Muted.Render(format.ProtocolTransport(active.Protocol, active.Transport)+" · "+format.SecurityLabel(active.Security)))
		} else {
			lines = append(lines, m.th.Styles.Muted.Render("Selection details pending"))
		}
		addr := status.SOCKS5.ConfiguredAddress
		if addr == "" {
			addr = status.SOCKS5Address
		}
		socks := "SOCKS5 " + dash(addr)
		if !m.proxyVerified() {
			socks = "Configured SOCKS5 " + dash(addr) + " (not verified)"
		}
		lines = append(lines, m.th.Styles.Value.Render(socks))
		core := status.Core.ID
		if core == "" {
			core = d.CoreID
		}
		version := status.Core.Version
		if version == "" {
			version = d.InstalledVersion
		}
		lines = append(lines, m.th.Styles.Muted.Render("Connected "+format.Uptime(status.Uptime)+" · "+dash(core)+" "+dash(version)))
		return heroView{title: "Connection", status: theme.StatusSuccess, lines: lines,
			footer: []string{"x Disconnect", "R Reconnect", "y Copy SOCKS"}}
	case viewmodel.StateFailover:
		return heroView{title: "FAILOVER", status: theme.StatusWarning,
			lines: append([]string{
				"Active node failed both connectivity targets. Selecting the next candidate.",
				m.progressLine(),
			}, m.retryLine()...),
			footer: []string{"t Test all", "4 Logs", "R Retry"}}
	case viewmodel.StateConnecting:
		return heroView{title: "CONNECTING", status: theme.StatusInfo,
			lines: append([]string{
				"Testing candidates and verifying the production SOCKS path.",
				m.progressLine(),
			}, m.retryLine()...),
			footer: []string{"4 Logs"}}
	case viewmodel.StateNoAvailable:
		return heroView{title: "NO USABLE NODES", status: theme.StatusDanger,
			lines: append([]string{
				fmtPool(s.Pool.Imported, s.Pool.Eligible, s.Pool.Loaded, s.Pool.Tested),
				m.th.Styles.Warning.Render(components.SanitizeLine(m.blockerReason())),
				"The proxy is fail-closed; application traffic is not routed.",
			}, m.retryLine()...),
			footer: []string{"2 Inspect nodes", "t Test all", "R Retry"}}
	case viewmodel.StateCoreError:
		return heroView{title: "CORE ERROR", status: theme.StatusDanger,
			lines: []string{
				"The proxy core reported an error. Routing is fail-closed.",
				m.th.Styles.Warning.Render(components.SanitizeLine(dash(status.Core.LastError))),
			},
			footer: []string{"5 Core diagnostics", "C Restart core", "4 Logs"}}
	case viewmodel.StateStarting, viewmodel.StateStopping:
		return heroView{title: format.StateLabel(status.State), status: theme.StatusInfo,
			lines:  []string{"Daemon is " + strings.ToLower(format.StateLabel(status.State)) + "."},
			footer: []string{"4 Logs"}}
	}
	return heroView{title: "IDLE", status: theme.StatusMuted,
		lines: []string{
			"Daemon is idle; no proxy is active.",
			"Connect to start a selection round.",
		},
		footer: []string{"c Connect", "3 Subscriptions"}}
}

func (m *Model) progressLine() string {
	for _, op := range m.snap.Operations {
		if !op.Running() {
			continue
		}
		if op.Total > 0 {
			return m.th.Styles.Value.Render("Testing " + format.Progress(op.Completed, op.Total) + " eligible nodes")
		}
		return m.th.Styles.Value.Render("Testing candidates — progress not yet reported")
	}
	return m.th.Styles.Muted.Render("Preparing candidates…")
}

func (m *Model) retryLine() []string {
	r := m.snap.Status
	if r.RetryAt == nil {
		return nil
	}
	line := "Retry " + format.Until(r.RetryAt, m.now())
	if r.RetryAttempt > 0 {
		line += " (attempt " + format.Progress(uint32(r.RetryAttempt), 0) + ")"
	}
	return []string{m.th.Styles.Muted.Render(line)}
}

func (m *Model) blockerReason() string {
	d := m.snap.Diagnostics
	if d.VersionCheck.Reason.Code != "" && d.VersionCheck.Reason.Code != viewmodel.ReasonNone {
		return format.ReasonText(d.VersionCheck.Reason)
	}
	for _, n := range m.snap.Nodes {
		if r := format.ReasonText(n.CompatibilityReason); r != "" {
			return r
		}
		if r := format.ReasonText(n.EligibilityReason); r != "" {
			return r
		}
	}
	if m.snap.Status.LastError != "" {
		return m.snap.Status.LastError
	}
	return "No eligible node: check compatibility and subscription contents."
}

func (m *Model) proxyVerified() bool {
	return m.snap.Status.SOCKS5.State == viewmodel.ListenerVerified
}

func (m *Model) now() time.Time {
	if !m.snap.CapturedAt.IsZero() {
		return m.snap.CapturedAt
	}
	return m.deps.Clock.Now()
}

func (m *Model) field(label, value, detail string) string {
	return components.DetailField(m.th, components.DetailFieldSpec{Label: label, Value: strings.TrimSpace(value + "  " + detail), Width: 46, LabelWidth: 10, Wrap: false})
}

// poolRow renders two label/value pairs on one line. Values align right within
// the pane, so counts never wrap or clip.
func poolRow(th theme.Theme, width int, l1, v1, l2, v2 string) string {
	half := max(1, (width-1)/2)
	left := components.Metric(th, components.MetricSpec{Label: l1, Value: v1, Width: half})
	right := components.Metric(th, components.MetricSpec{Label: l2, Value: v2, Width: max(1, width-half-1)})
	return left + " " + right
}

func fmtCount(v uint32) string { return strings.TrimSpace(format.Progress(v, 0)) }

func fmtPool(imported, eligible, loaded, tested uint32) string {
	return format.Progress(imported, 0) + " imported · " + format.Progress(eligible, 0) + " eligible · " +
		format.Progress(loaded, 0) + " loaded · " + format.Progress(tested, 0) + " tested"
}

// poolLine returns the count breakdown line when nodes exist, so blocked heroes
// still explain imported/eligible/loaded/tested.
func (m *Model) poolLine() []string {
	p := m.snap.Pool
	if p.Imported == 0 {
		return nil
	}
	return []string{m.th.Styles.Muted.Render(fmtPool(p.Imported, p.Eligible, p.Loaded, p.Tested))}
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return format.Dash
	}
	return s
}

func checkStatus(o viewmodel.CheckOutcome) theme.Status {
	switch o {
	case viewmodel.CheckOutcomePass:
		return theme.StatusSuccess
	case viewmodel.CheckOutcomeFail:
		return theme.StatusDanger
	case viewmodel.CheckOutcomeNotNeeded, viewmodel.CheckOutcomeSkipped, viewmodel.CheckOutcomeNotRun:
		return theme.StatusMuted
	case viewmodel.CheckOutcomeChecking, viewmodel.CheckOutcomeStale:
		return theme.StatusWarning
	case viewmodel.CheckOutcomeUnsupported, viewmodel.CheckOutcomeUnavailable:
		return theme.StatusWarning
	}
	return theme.StatusMuted
}

func levelStatus(l viewmodel.LogLevel) theme.Status {
	switch l {
	case viewmodel.LogLevelError:
		return theme.StatusDanger
	case viewmodel.LogLevelWarn:
		return theme.StatusWarning
	case viewmodel.LogLevelDebug:
		return theme.StatusMuted
	}
	return theme.StatusInfo
}

func rWidth(r layout.Rect) int { return max(1, r.W) }

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
