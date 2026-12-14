// Package overview implements the default landing dashboard: verified
// connection hero, pool counts, three typed checks, real traffic and recent
// activity. It renders only viewmodel data; it never calls the daemon directly.
package overview

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/format"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/pages/confirmdialog"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

// Model is the Overview page. Root owns the snapshot and modal stack.
type Model struct {
	deps   pages.Deps
	snap   viewmodel.Snapshot
	th     theme.Theme
	focus  keymap.Focus
	rect   layout.Rect
	lay    layout.Layout
	scroll int

	spinner   spinner.Model
	spinnerOn bool
	heroW     int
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

// SetLayout is the LayoutAware capability. Overview uses it to distinguish the
// design's Narrow mode (60-71 columns) from safe Minimal mode (<60 or <18 rows)
// and to size the stacked dashboard from the real shell body.
func (m *Model) SetLayout(l layout.Layout) { m.lay = l }

func (m *Model) Hints() []keymap.Action {
	st := m.snap.Status
	seen := map[keymap.Action]bool{}
	out := make([]keymap.Action, 0, 8)
	add := func(a keymap.Action) {
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	connected := st.State == viewmodel.StateConnected || st.State == viewmodel.StateFailover || st.State == viewmodel.StateConnecting
	coreBroken := m.snap.Diagnostics.ProcessState == viewmodel.CoreStateStopped ||
		m.snap.Diagnostics.ProcessState == viewmodel.CoreStateError ||
		st.State == viewmodel.StateCoreError
	if connected {
		add(keymap.ActionDisconnect)
		add(keymap.ActionReconnect)
	} else {
		add(keymap.ActionConnect)
	}
	if coreBroken {
		// A stopped/errored core is restarted, not reconnected.
		add(keymap.ActionRestartCore)
	}
	if len(m.snap.Subs) == 0 || m.snap.Pool.Eligible == 0 {
		add(keymap.ActionAdd)
	}
	if st.SOCKS5.ConfiguredAddress != "" || st.SOCKS5Address != "" {
		add(keymap.ActionCopy)
	}
	if m.snap.ActiveNodeID() != "" {
		add(keymap.ActionInspect)
	}
	add(keymap.ActionRouteMode)
	// Advertise exactly what the hero shows: install only while the version
	// gate blocks the core, test-all only while failover/no-usable screens
	// print `t`.
	if !m.coreUsable() {
		add(keymap.ActionInstallCore)
	}
	if st.State == viewmodel.StateFailover || st.State == viewmodel.StateNoAvailable ||
		(m.snap.Pool.Imported > 0 && m.snap.Pool.Eligible == 0) {
		add(keymap.ActionTestAll)
	}
	return out
}

// coreUsable mirrors the hero's CORE NOT FOUND / CORE VERSION BLOCKED gate.
func (m *Model) coreUsable() bool {
	switch m.snap.Diagnostics.VersionCheck.Reason.Code {
	case viewmodel.ReasonVersionMismatch, viewmodel.ReasonVersionUnverified,
		viewmodel.ReasonVersionDetectionFailed, viewmodel.ReasonBinaryNotFound,
		viewmodel.ReasonBinaryNotExecutable:
		return false
	}
	return true
}
func (m *Model) Update(msg tea.Msg) (pages.Page, tea.Cmd) {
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
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (pages.Page, tea.Cmd) {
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
		return m, func() tea.Msg {
			return pages.OpenModal{Modal: confirmdialog.New(m.th,
				"Disconnect proxy?",
				"The proxy stops routing application traffic until you connect again.",
				"Disconnect", true, pages.Disconnect{})}
		}
	case keymap.ActionReconnect:
		return m, func() tea.Msg {
			return pages.OpenModal{Modal: confirmdialog.New(m.th,
				"Reconnect now?",
				"Kurcl runs a fresh selection round. Existing connections may be interrupted.",
				"Reconnect", false, pages.Reconnect{})}
		}
	case keymap.ActionAdd:
		return m, func() tea.Msg { return pages.OpenAddSubscription{} }
	case keymap.ActionCopy:
		addr := m.snap.Status.SOCKS5.ConfiguredAddress
		if addr == "" {
			addr = m.snap.Status.SOCKS5Address
		}
		return m, func() tea.Msg {
			return pages.Notify{Message: "SOCKS5/HTTP " + addr, Detail: "clipboard integration is not available; copy manually"}
		}
	case keymap.ActionInspect:
		if id := m.snap.ActiveNodeID(); id != "" {
			return m, func() tea.Msg { return pages.OpenNodeDetail{NodeID: id} }
		}
		return m, func() tea.Msg {
			return pages.Notify{Message: "No active node", Detail: "inspect the Nodes page for the full pool"}
		}
	case keymap.ActionRouteMode:
		return m, func() tea.Msg { return pages.OpenRoutingMode{} }
	case keymap.ActionRefresh:
		return m, func() tea.Msg { return pages.ReloadSnapshot{} }
	case keymap.ActionTestAll:
		return m, func() tea.Msg { return pages.TestNodes{All: true} }
	case keymap.ActionInstallCore:
		if m.snap.RPCOffline {
			return m, func() tea.Msg {
				return pages.Notify{Message: "Daemon unreachable", Detail: "the installer runs locally in the TUI and does not need the daemon; press I again when online to refresh afterwards", Status: theme.StatusWarning}
			}
		}
		return m, func() tea.Msg { return pages.OpenInstallCore{} }
	case keymap.ActionRestartCore:
		return m, func() tea.Msg {
			return pages.OpenModal{Modal: confirmdialog.New(m.th,
				"Restart core?",
				"The proxy core stops and restarts. Traffic is not proxied until it is ready again.",
				"Restart", true, pages.RestartCore{})}
		}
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
	header := ""
	content := r
	if r.H >= 4 {
		header = m.header(r.W) + "\n"
		content = layout.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: r.H - 1}
	}
	var body string
	switch {
	case content.W >= 96 && content.H >= 18:
		body = m.viewWide(content)
	case m.isMinimal(content):
		body = m.viewPlain(content)
	default:
		body = m.viewStacked(content)
	}
	return components.FitBlock(header+body, r.W, r.H)
}

// isMinimal reports safe mode. When the shell supplied a layout, its Mode is
// authoritative (so 60x18 is Narrow, not Minimal); direct page tests fall back
// to the rect.
func (m *Model) isMinimal(content layout.Rect) bool {
	if m.lay.Size.W > 0 {
		return m.lay.Mode == layout.ModeMinimal
	}
	return content.W < 56 || content.H < 8
}

// header is the page title strip with state-aware actions, matching the shell
// wireframe. Actions are display hints; the central keymap remains the source
// of truth.
func (m *Model) header(width int) string {
	right := ""
	switch {
	case m.snap.RPCOffline:
		right = "R Retry"
	case len(m.snap.Nodes) == 0 && len(m.snap.Subs) == 0:
		right = "a Add subscription"
	case m.snap.Status.Desired == viewmodel.DesiredDisconnected:
		right = "c Connect   m Routing"
	case m.snap.Status.State == viewmodel.StateConnected:
		right = "x Disconnect   R Reconnect   y Copy SOCKS   m Routing"
	case m.snap.Pool.Eligible == 0:
		right = "2 Inspect nodes   5 Diagnostics   m Routing"
	default:
		right = "c Connect   R Reconnect   m Routing"
	}
	return components.SectionHeader(m.th, components.SectionHeaderSpec{
		Width: width, Title: "Overview", Right: right, Focused: m.focus == keymap.FocusPrimary,
	})
}

func (m *Model) viewWide(r layout.Rect) string {
	gap := 1
	leftW := (r.W - gap) * 64 / 100
	if leftW < 48 {
		leftW = 48
	}
	if leftW > r.W-gap-30 {
		leftW = r.W - gap - 30
	}
	rightW := r.W - gap - leftW
	if rightW < 1 || leftW < 1 {
		return m.viewStacked(r)
	}
	// Size the hero to its content (bounded) so a blocked-core hero with
	// installed/required/binary/detection/reason is not merged and clipped.
	heroNeed := len(m.hero().lines) + 3
	heroH := clamp(max(r.H*30/100, heroNeed), 8, 13)
	row2H := clamp(r.H*26/100, 7, 12)
	if heroH+row2H+2 > r.H {
		row2H = max(6, r.H-heroH-2)
	}
	remaining := r.H - heroH - row2H - 2*gap
	activityH := min(activityPanelHeight(m.snap.Activity), max(0, remaining))
	used := heroH + row2H + 2*gap
	if activityH > 0 {
		used += activityH
	}
	left := layout.Rect{X: r.X, Y: r.Y, W: leftW, H: heroH}
	right := layout.Rect{X: r.X + leftW + gap, Y: r.Y, W: rightW, H: heroH}
	traffic := layout.Rect{X: r.X, Y: r.Y + heroH + gap, W: leftW, H: row2H}
	checks := layout.Rect{X: r.X + leftW + gap, Y: r.Y + heroH + gap, W: rightW, H: row2H}
	lines := []string{
		components.SplitPane(components.SplitPaneSpec{
			Rect:     layout.Rect{X: r.X, Y: r.Y, W: r.W, H: heroH},
			MainRect: left, DetailRect: right, Gap: gap,
			Main: m.heroPanel(left), Detail: m.poolPanel(right),
		}),
		components.SplitPane(components.SplitPaneSpec{
			Rect:     layout.Rect{X: r.X, Y: r.Y + heroH + gap, W: r.W, H: row2H},
			MainRect: traffic, DetailRect: checks, Gap: gap,
			Main: m.trafficPanel(traffic), Detail: m.checksPanel(checks),
		}),
	}
	if activityH > 0 {
		act := layout.Rect{X: r.X, Y: r.Y + heroH + row2H + 2*gap, W: r.W, H: activityH}
		lines = append(lines, m.activityPanel(act))
	}
	// Never stretch a card to fill the terminal: intentional blank space below
	// bounded sections, then exact height for the shell.
	for len(lines) < used {
		lines = append(lines, "")
	}
	return components.FitBlock(strings.Join(lines, "\n"), r.W, r.H)
}

// activityPanelHeight is the stable outer height of the activity card. A fixed
// height is deliberate: if the card grew/shrunk as events arrived, the terminal
// renderer's line diff could leave the moved bottom border stale (observed as a
// missing ╰ on live PTY captures). The card shows up to activitySlots events and
// keeps blank breathing room inside; the area below stays blank, not stretched.
const activitySlots = 6
const activityPanelRows = activitySlots + 3 // top border + title + slots + bottom

func activityPanelHeight([]viewmodel.ActivityView) int { return activityPanelRows }

func (m *Model) viewStacked(r layout.Rect) string {
	if r.W < 40 || r.H < 6 {
		return m.viewPlain(r)
	}
	budget := r.H
	var blocks []string
	put := func(h int, render func(layout.Rect) string) bool {
		need := h
		if len(blocks) > 0 {
			need++ // one blank gap row
		}
		if budget < need {
			return false
		}
		if len(blocks) > 0 {
			blocks = append(blocks, "")
			budget--
		}
		blocks = append(blocks, render(layout.Rect{W: r.W, H: h}))
		budget -= h
		return true
	}

	// Taller terminals get fuller panels and extra sections; compact sizes get
	// exact 2-body-row cards so nothing is clipped.
	heroH, poolH, checksH := 5, 5, 5
	if r.H >= 30 {
		heroH, poolH, checksH = 7, 7, 6
	}
	put(heroH, m.compactHeroPanel)
	put(poolH, m.compactPoolPanel)
	put(checksH, m.compactChecksPanel)
	// Traffic rates are a real one-line summary only when there is room.
	if budget >= 2 {
		put(1, m.ratesLine)
	}
	if budget >= activityPanelRows+1 {
		put(activityPanelRows, m.activityPanel)
	}
	for budget > 0 {
		blocks = append(blocks, "")
		budget--
	}
	return components.FitBlock(strings.Join(blocks, "\n"), r.W, r.H)
}

// compactHeroPanel renders the connection hero in the stacked layout. It keeps
// the essential facts (state, selected node + latency, endpoint, uptime/version)
// in at most the available body rows.
func (m *Model) compactHeroPanel(r layout.Rect) string {
	inner := components.PanelInner(r, 1, 0, false)
	m.heroW = inner.W
	bodyRows := max(1, inner.H-1)
	h := m.hero()
	lines := m.compactHeroLines(h, bodyRows, inner.W)
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect: r, Title: h.title, Body: strings.Join(lines, "\n"),
		Focused: m.focus == keymap.FocusPrimary, Status: h.status, PaddingH: 1,
	})
}

// compactHeroLines builds a prioritized hero body. For a connected-like state
// with two rows it merges the selected node onto the state line so the endpoint
// and uptime/version still fit; failure/empty heroes fall back to fitHeroLines.
func (m *Model) compactHeroLines(h heroView, rows, width int) []string {
	if rows <= 0 {
		return nil
	}
	st := m.snap.Status
	connectedLike := (st.State == viewmodel.StateConnected || st.State == viewmodel.StateFailover || st.State == viewmodel.StateConnecting) && !m.snap.RPCOffline
	if connectedLike && rows >= 2 {
		active, hasActive := m.snap.ActiveNode()
		line1 := ""
		switch st.State {
		case viewmodel.StateConnected:
			line1 = m.th.Styles.Success.Render(m.th.Symbols.Active + " CONNECTED")
		case viewmodel.StateFailover:
			line1 = m.th.Styles.Warning.Render("FAILOVER")
		case viewmodel.StateConnecting:
			line1 = m.th.Styles.Info.Render("CONNECTING")
		}
		if st.Routing.Balanced() {
			line1 += "  " + m.th.Styles.Info.Render("ROUND-ROBIN") + "  " +
				m.th.Styles.Value.Render(format.Progress(uint32(len(st.Routing.Members)), 0)+" members")
		} else if hasActive {
			line1 += "  " + m.th.Styles.Value.Render(components.SanitizeLine(active.Name))
			if active.LatencyMS != nil {
				line1 += "  " + format.Latency(active.LatencyMS)
			}
			if active.Health == viewmodel.HealthDegraded {
				line1 += "  " + m.th.Styles.Warning.Render("DEGRADED")
			}
		}
		addr := st.SOCKS5.ConfiguredAddress
		if addr == "" {
			addr = st.SOCKS5Address
		}
		core := st.Core.ID
		if core == "" {
			core = m.snap.Diagnostics.CoreID
		}
		ver := st.Core.Version
		if ver == "" {
			ver = m.snap.Diagnostics.InstalledVersion
		}
		line2 := m.routingCompactLine() + m.th.Styles.Muted.Render(" · SOCKS5/HTTP "+dash(addr))
		out := []string{components.FitLine(line1, width), components.FitLine(line2, width)}
		if rows >= 3 {
			out = append(out, m.th.Styles.Muted.Render(components.FitLine("up "+format.Uptime(st.Uptime)+" · "+dash(core)+" "+dash(ver), width)))
		}
		return out[:min(rows, len(out))]
	}
	return m.fitHeroLines(h, rows)
}

// compactPoolPanel renders every relevant pool count in the available body rows
// (normally two). Tokens are packed to the real pane width; a shorter label set
// is used only if the full words would not fit.
func (m *Model) compactPoolPanel(r layout.Rect) string {
	inner := components.PanelInner(r, 1, 0, false)
	bodyRows := max(1, inner.H-1)
	p := m.snap.Pool
	full := []string{
		fmtCount(p.Imported) + " imported",
		fmtCount(p.Eligible) + " eligible",
		fmtCount(p.Loaded) + " loaded",
		fmtCount(p.Tested) + " tested",
		fmtCount(p.Healthy) + " healthy",
		fmtCount(p.Degraded) + " degraded",
		fmtCount(p.Failed) + " failed",
		fmtCount(p.Untested) + " untested",
		fmtCount(p.Incompatible) + " incompat",
		fmtCount(p.Disabled) + " disabled",
	}
	short := []string{
		fmtCount(p.Imported) + " imp",
		fmtCount(p.Eligible) + " elig",
		fmtCount(p.Loaded) + " ld",
		fmtCount(p.Tested) + " tst",
		fmtCount(p.Healthy) + " ok",
		fmtCount(p.Degraded) + " deg",
		fmtCount(p.Failed) + " fail",
		fmtCount(p.Untested) + " unt",
		fmtCount(p.Incompatible) + " inc",
		fmtCount(p.Disabled) + " dis",
	}
	packed := packTokens(full, inner.W, bodyRows)
	if packed == nil {
		packed = packTokens(short, inner.W, bodyRows)
	}
	if packed == nil {
		packed = packTokens(short, inner.W, bodyRows+1)
		if len(packed) > bodyRows {
			packed = packed[:bodyRows]
		}
	}
	lines := make([]string, 0, len(packed))
	for _, line := range packed {
		lines = append(lines, m.th.Styles.Muted.Render(components.FitLine(line, inner.W)))
	}
	return components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: "Proxy pool", Body: strings.Join(lines, "\n"), PaddingH: 1})
}

// compactChecksPanel renders the three typed checks (plus age) in the available
// body rows, packed to width.
func (m *Model) compactChecksPanel(r layout.Rect) string {
	inner := components.PanelInner(r, 1, 0, false)
	bodyRows := max(1, inner.H-1)
	c := m.snap.Checks
	var toks []string
	if m.snap.Status.Routing.Balanced() {
		toks = []string{
			"Round-robin — no single active node",
			"Per-member checks are on the Nodes page (2 Nodes)",
		}
	} else if !c.Present {
		toks = []string{"Not tested yet", "2 Nodes · t test"}
	} else {
		toks = append(toks,
			"VPN "+format.CheckOutcomeLabel(c.Primary.Outcome)+checkLatency(c.Primary),
			"Fallback "+format.CheckOutcomeLabel(c.Fallback.Outcome),
			"Ping "+format.CheckOutcomeLabel(c.Ping.Outcome)+checkLatency(c.Ping),
		)
		if c.CheckedAt != nil {
			toks = append(toks, "Checked "+format.Age(c.CheckedAt, m.now()))
		}
	}
	packed := packTokens(toks, inner.W, bodyRows)
	if packed == nil {
		packed = packTokens(toks, inner.W, bodyRows+1)
		if len(packed) > bodyRows {
			packed = packed[:bodyRows]
		}
	}
	lines := make([]string, 0, len(packed))
	for _, line := range packed {
		lines = append(lines, components.FitLine(m.th.Styles.Value.Render(line), inner.W))
	}
	title := "Active node checks"
	if m.snap.Status.Routing.Balanced() {
		title = "Member checks"
	}
	return components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: title, Body: strings.Join(lines, "\n"), PaddingH: 1, Focused: m.focus == keymap.FocusDetail})
}

func checkLatency(c viewmodel.CheckView) string {
	if c.Outcome == viewmodel.CheckOutcomePass && c.LatencyMS != nil {
		return " " + format.Latency(c.LatencyMS)
	}
	return ""
}

// ratesLine is a one-line real traffic summary used in the stacked layout when
// there is room. It never invents a rate for a priming sample.
func (m *Model) ratesLine(r layout.Rect) string {
	t := m.snap.Traffic
	switch {
	case m.snap.RPCOffline:
		return components.FitLine(m.th.Styles.Warning.Render("Traffic paused — daemon unreachable"), r.W)
	case t.Support == viewmodel.SupportUnsupported:
		return components.FitLine(m.th.Styles.Muted.Render("Traffic metrics not supported by this core"), r.W)
	case t.Availability == viewmodel.AvailabilityStopped:
		if m.snap.Status.Desired == viewmodel.DesiredDisconnected {
			return components.FitLine(m.th.Styles.Muted.Render("Traffic idle — proxy disconnected (manual)"), r.W)
		}
		return components.FitLine(m.th.Styles.Muted.Render("Traffic unavailable — core not running"), r.W)
	case t.Availability == viewmodel.AvailabilityBlocked:
		return components.FitLine(m.th.Styles.Warning.Render("Traffic blocked — "+trafficReasonText(t)), r.W)
	case t.Availability == viewmodel.AvailabilityError:
		return components.FitLine(m.th.Styles.Warning.Render("Traffic error — "+trafficReasonText(t)), r.W)
	case t.Availability == viewmodel.AvailabilityUnknown:
		return components.FitLine(m.th.Styles.Muted.Render("Traffic unavailable — "+trafficReasonText(t)), r.W)
	case !t.RateValid:
		return components.FitLine(m.th.Styles.Muted.Render("Traffic: measuring… (first sample)"), r.W)
	}
	line := m.th.Symbols.Down + " " + format.Rate(t.DownRate) + "   " + m.th.Symbols.Up + " " + format.Rate(t.UpRate) +
		"   ·  Session " + format.Bytes(t.SessionDown) + " / " + format.Bytes(t.SessionUp)
	if t.Stale {
		line += "  (stale)"
	}
	return components.FitLine(m.th.Styles.Value.Render(line), r.W)
}

// trafficReasonText renders the adapter's actionable reason, or a neutral
// fallback when only availability was reported.
func trafficReasonText(t viewmodel.TrafficView) string {
	if text := format.ReasonText(t.Reason); text != "" {
		return text
	}
	return "availability unknown"
}

// packTokens joins tokens with " · " and wraps them into at most maxLines lines
// at the given display width. It returns nil if the tokens do not fit, letting
// the caller try a shorter label set.
func packTokens(tokens []string, width, maxLines int) []string {
	if width <= 0 || maxLines <= 0 {
		return nil
	}
	var lines []string
	cur := ""
	for _, tok := range tokens {
		cand := tok
		if cur != "" {
			cand = cur + " · " + tok
		}
		if components.CellWidth(cand) <= width {
			cur = cand
			continue
		}
		if cur != "" {
			lines = append(lines, cur)
			if len(lines) > maxLines {
				return nil
			}
		}
		cur = tok
		if components.CellWidth(cur) > width {
			// A single token wider than the pane cannot be shown intact.
			return nil
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) > maxLines {
		return nil
	}
	return lines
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
	lines = append(lines, m.routingHeroLine())
	if m.snap.Status.Routing.Balanced() {
		lines = append(lines, m.th.Styles.Info.Render("ROUND-ROBIN")+"  "+
			m.th.Styles.Value.Render(format.Progress(uint32(len(m.snap.Status.Routing.Members)), 0)+" members"))
	} else if n, ok := m.snap.ActiveNode(); ok {
		lines = append(lines, components.SanitizeLine(n.Name)+"  "+format.Latency(n.LatencyMS))
		lines = append(lines, m.th.Styles.Muted.Render(format.ProtocolTransport(n.Protocol, n.Transport)))
	}
	if addr := m.snap.Status.SOCKS5.ConfiguredAddress; addr != "" {
		lines = append(lines, m.th.Styles.Muted.Render("SOCKS5/HTTP "+addr))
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
	inner := components.PanelInner(r, 1, 0, false)
	m.heroW = inner.W
	h := m.hero()
	cap := max(0, inner.H-1) // panel title
	lines := m.fitHeroLines(h, cap)
	panel := components.BoundedPanel(m.th, components.PanelSpec{
		Rect:     r,
		Title:    h.title,
		Body:     strings.Join(lines, "\n"),
		Focused:  m.focus == keymap.FocusPrimary,
		Status:   h.status,
		PaddingH: 1,
	})
	return fitPanelRows(panel, r.W, r.H)
}

// fitHeroLines prioritizes facts when the hero is short. The SOCKS endpoint and
// connection duration/version are essential; the protocol line is dropped first.
func (m *Model) fitHeroLines(h heroView, cap int) []string {
	if cap <= 0 {
		return nil
	}
	// h.lines already starts with the state line; facts follow.
	out := append([]string(nil), h.lines...)
	if len(out) <= cap {
		return out
	}
	// Merge the tail facts into one line rather than dropping the endpoint.
	head := out[:cap-1]
	tail := strings.Join(stripStylesPlain(out[cap-1:]), " · ")
	return append(head, m.th.Styles.Muted.Render(tail))
}

func stripStylesPlain(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, components.SanitizeLine(l))
	}
	return out
}

func (m *Model) poolPanel(r layout.Rect) string {
	p := m.snap.Pool
	inner := components.PanelInner(r, 1, 0, false)
	innerW := max(1, inner.W)
	var lines []string
	bodyCap := max(0, inner.H-1)
	if innerW < 38 {
		// Narrow pane: one category pair per line with readable short labels.
		// Every relevant category is present; lines beyond bodyCap are dropped
		// only if the pane is genuinely too short (the wide policy is used when
		// there is room for it).
		compact := []string{
			fmtCount(p.Imported) + " imported · " + fmtCount(p.Eligible) + " eligible",
			fmtCount(p.Loaded) + " loaded · " + fmtCount(p.Tested) + " tested",
			fmtCount(p.Healthy) + " healthy · " + fmtCount(p.Degraded) + " degraded",
			fmtCount(p.Untested) + " untested · " + fmtCount(p.Failed) + " failed",
			fmtCount(p.Incompatible) + " incompat · " + fmtCount(p.Disabled) + " disabled",
		}
		for _, line := range compact {
			if len(lines) >= bodyCap {
				break
			}
			style := m.th.Styles.Muted
			if strings.Contains(line, "healthy") {
				style = m.th.Styles.Value
			}
			lines = append(lines, components.FitLine(style.Render(line), innerW))
		}
	} else {
		lines = []string{
			poolRow(m.th, innerW, "Imported", fmtCount(p.Imported), "Eligible", fmtCount(p.Eligible)),
			poolRow(m.th, innerW, "Loaded", fmtCount(p.Loaded), "Tested", fmtCount(p.Tested)),
			poolRow(m.th, innerW, "Healthy", fmtCount(p.Healthy), "Degraded", fmtCount(p.Degraded)),
			poolRow(m.th, innerW, "Failed", fmtCount(p.Failed), "Untested", fmtCount(p.Untested)),
			poolRow(m.th, innerW, "Incompat", fmtCount(p.Incompatible), "Disabled", fmtCount(p.Disabled)),
			components.DetailField(m.th, components.DetailFieldSpec{Label: "Sources", Value: fmtCount(uint32(len(m.snap.Subs))) + " subscriptions", Width: innerW, LabelWidth: 9}),
		}
	}
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect: r, Title: "Proxy pool", Body: strings.Join(lines, "\n"), PaddingH: 1,
	})
}

func (m *Model) checksPanel(r layout.Rect) string {
	if m.snap.Status.Routing.Balanced() {
		lines := []string{
			m.th.Styles.Value.Render("Round-robin has no single globally active node."),
			m.th.Styles.Muted.Render("Per-member checks are on the Nodes page (2)."),
		}
		return components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: "Member checks", Body: strings.Join(lines, "\n"), PaddingH: 1})
	}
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
	if c.Outcome == viewmodel.CheckOutcomePass && c.LatencyMS != nil {
		value += "  " + format.Latency(c.LatencyMS)
	}
	if c.Outcome == viewmodel.CheckOutcomeFail && c.Failure.Code != "" && c.Failure.Code != viewmodel.ReasonNone {
		// Keep the row compact; the full redacted reason is in Node details.
		status = theme.StatusDanger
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
		if m.snap.Status.Desired == viewmodel.DesiredDisconnected {
			lines = append(lines, m.th.Styles.Muted.Render("Traffic idle — proxy disconnected (manual)"))
		} else {
			lines = append(lines, m.th.Styles.Muted.Render("Traffic unavailable — core not running"))
		}
	case t.Availability == viewmodel.AvailabilityBlocked:
		lines = append(lines, m.th.Styles.Warning.Render("Traffic blocked — "+format.ReasonText(t.Reason)))
	case t.Availability == viewmodel.AvailabilityError:
		lines = append(lines, m.th.Styles.Warning.Render("Traffic error — "+trafficReasonText(t)))
	case t.Availability == viewmodel.AvailabilityUnknown:
		lines = append(lines, m.th.Styles.Muted.Render("Traffic unavailable — "+trafficReasonText(t)))
	default:
		if t.RateValid {
			lines = append(lines, m.th.Styles.Value.Render(
				m.th.Symbols.Down+" "+format.Rate(t.DownRate)+"    "+
					m.th.Symbols.Up+" "+format.Rate(t.UpRate)))
		} else {
			// Priming: no interval yet, so no rate is claimed.
			lines = append(lines, m.th.Styles.Muted.Render("Measuring traffic… (first sample)"))
		}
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
		// Only real positive intervals yield a plotted rate. Priming samples and
		// gaps are blanks, never fabricated zeros.
		if s.Missing || s.Interval <= 0 {
			samples = append(samples, 0)
			missing = append(missing, true)
			continue
		}
		rate := float64(s.Down+s.Up) / s.Interval.Seconds()
		samples = append(samples, rate)
		missing = append(missing, false)
	}
	return components.Sparkline(m.th, components.SparklineSpec{Width: width, Height: 1, Samples: samples, Missing: missing})
}

func (m *Model) activityPanel(r layout.Rect) string {
	if r.H < 4 {
		return components.FitBlock("", r.W, r.H)
	}
	// Body capacity excludes the top/bottom borders and the title row.
	bodyCap := max(1, r.H-3)
	lines := make([]string, 0, bodyCap)
	if len(m.snap.Activity) == 0 {
		lines = append(lines, m.th.Styles.Muted.Render("No meaningful state changes yet."))
	} else {
		for _, a := range m.snap.Activity {
			if len(lines) >= bodyCap {
				break
			}
			level := a.Level
			if format.LogLevelRank(level) == 0 {
				level = viewmodel.LogLevelInfo
			}
			line := m.th.Styles.Muted.Render(format.Clock(&a.At)) + " " +
				m.th.StatusStyle(levelStatus(level)).Render(format.LogLevelLabel(level)) + " " +
				components.SanitizeLine(a.Message)
			lines = append(lines, line)
		}
	}
	panel := components.BoundedPanel(m.th, components.PanelSpec{Rect: r, Title: "Recent activity", Body: strings.Join(lines, "\n"), PaddingH: 1})
	return fitPanelRows(panel, r.W, r.H)
}

// fitPanelRows guarantees an exact w x h block while preserving the panel's
// closing border. Some render paths return one row short of the requested
// height; padding must go above the final border, never after it.
func fitPanelRows(panel string, w, h int) string {
	if h <= 0 || w <= 0 {
		return ""
	}
	rows := strings.Split(panel, "\n")
	if len(rows) == h {
		return components.FitBlock(panel, w, h)
	}
	if len(rows) > h {
		// Keep the top and the closing border; drop body rows from the middle.
		kept := append([]string{}, rows[:h-1]...)
		kept = append(kept, rows[len(rows)-1])
		return components.FitBlock(strings.Join(kept, "\n"), w, h)
	}
	// Too short: insert blanks before the closing border.
	pad := h - len(rows)
	kept := append([]string{}, rows[:len(rows)-1]...)
	for i := 0; i < pad; i++ {
		kept = append(kept, "")
	}
	kept = append(kept, rows[len(rows)-1])
	return components.FitBlock(strings.Join(kept, "\n"), w, h)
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
				m.routingHeroLine(),
				"Start or check the daemon:",
				m.th.Styles.Value.Render("systemctl --user status kurcld"),
			},
			footer: []string{"R Retry"}}
	case len(s.Nodes) == 0 && len(s.Subs) == 0:
		// True first use: no configured sources. This outranks any core
		// diagnostic because nothing has been configured to load yet.
		return heroView{title: "FIRST RUN", status: theme.StatusInfo,
			lines: []string{
				"No subscriptions yet. Add a provider URL to import nodes.",
				"Adding the first subscription starts auto-connect automatically.",
				m.heroActions("a Add subscription"),
			}}
	case status.Desired == viewmodel.DesiredDisconnected:
		return heroView{title: "DISCONNECTED (manual)", status: theme.StatusMuted,
			lines: []string{
				"Desired connectivity is manual-off. The proxy is not routing traffic.",
				m.routingHeroLine(),
				"Auto-connect will not run until you connect explicitly.",
				m.heroActions("c Connect", "m Routing mode"),
			}}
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
		}
		if d.BinaryPath != "" {
			lines = append(lines, m.field("Binary", d.BinaryPath, ""))
		}
		if d.VersionDetectionError != "" {
			lines = append(lines, m.th.Styles.Warning.Render(components.SanitizeLine(d.VersionDetectionError)))
		}
		lines = append(lines,
			m.th.Styles.Warning.Render(components.SanitizeLine(format.ReasonText(d.VersionCheck.Reason))),
			m.heroActions("I Install core", "R Retry"),
		)
		return heroView{title: title, status: theme.StatusDanger, lines: lines}
	case d.ProcessState == viewmodel.CoreStateStopped:
		return heroView{title: "CORE STOPPED", status: theme.StatusWarning,
			lines: []string{
				"The daemon is alive, but the proxy core is not running.",
				"Daemon logs remain available. Traffic is NOT proxied while the core is stopped.",
				m.heroActions("4 Logs"),
			}}
	case len(s.Nodes) == 0 && len(s.Subs) > 0:
		// Sources exist but imported nothing, and the core is usable: a
		// refresh/inspect problem, not a core failure.
		return heroView{title: "NO NODES YET", status: theme.StatusWarning,
			lines: []string{
				"Subscriptions exist but no nodes are imported yet.",
				"Refresh a source or inspect its last error.",
				m.heroActions("3 Subscriptions"),
			}}
	case s.Pool.Imported > 0 && s.Pool.Eligible == 0:
		return heroView{title: "NO USABLE NODES", status: theme.StatusDanger,
			lines: []string{
				fmtPool(s.Pool.Imported, s.Pool.Eligible, s.Pool.Loaded, s.Pool.Tested),
				m.field("Excluded", fmtCount(s.Pool.Incompatible)+" incompatible", fmtCount(s.Pool.Disabled)+" disabled"),
				m.th.Styles.Warning.Render(components.SanitizeLine(m.blockerReason())),
				"No working proxy right now — traffic is NOT proxied.",
			},
			footer: []string{"2 Inspect nodes", "5 Core diagnostics", "R Retry"}}
	}

	switch status.State {
	case viewmodel.StateConnected:
		addr := status.SOCKS5.ConfiguredAddress
		if addr == "" {
			addr = status.SOCKS5Address
		}
		socks := "SOCKS5/HTTP " + dash(addr)
		if !m.proxyVerified() {
			socks = "Configured SOCKS5/HTTP " + dash(addr) + " (not verified)"
		}
		core := status.Core.ID
		if core == "" {
			core = d.CoreID
		}
		version := status.Core.Version
		if version == "" {
			version = d.InstalledVersion
		}
		// Priority: state, selected node (+right-aligned latency), endpoint,
		// duration/version, protocol (dropped first when height is tight).
		lines := []string{m.th.Styles.Success.Render(m.th.Symbols.Active + " CONNECTED")}
		if status.Routing.Balanced() {
			lines = append(lines, m.th.Styles.Info.Render("ROUND-ROBIN")+"  "+
				m.th.Styles.Value.Render(format.Progress(uint32(len(status.Routing.Members)), 0)+" verified members"))
			lines = append(lines, m.th.Styles.Muted.Render("No single globally active node; per-member checks are in Nodes."))
		} else if hasActive {
			lines = append(lines, m.metricLine(components.SanitizeLine(active.Name), format.Latency(active.LatencyMS)))
			if active.Health == viewmodel.HealthDegraded {
				lines = append(lines, m.th.Styles.Warning.Render("DEGRADED — fallback path active"))
			}
		} else {
			lines = append(lines, m.th.Styles.Muted.Render("Selection details pending"))
		}
		lines = append(lines, m.routingHeroLine())
		lines = append(lines, m.th.Styles.Value.Render(socks))
		lines = append(lines, m.th.Styles.Muted.Render("up "+format.Uptime(status.Uptime)+" · "+dash(core)+" "+dash(version)))
		if hasActive && !status.Routing.Balanced() {
			lines = append(lines, m.th.Styles.Muted.Render(format.ProtocolTransport(active.Protocol, active.Transport)+" · "+format.SecurityLabel(active.Security)))
		}
		return heroView{title: "Connection", status: theme.StatusSuccess, lines: lines}
	case viewmodel.StateFailover:
		return heroView{title: "FAILOVER", status: theme.StatusWarning,
			lines: append([]string{
				"Your proxy stopped responding.",
				m.routingHeroLine(),
				m.progressLine(),
			}, m.retryLine()...),
			footer: []string{"T Test all", "4 Logs", "R Retry"}}
	case viewmodel.StateConnecting:
		return heroView{title: "CONNECTING", status: theme.StatusInfo,
			lines: append([]string{
				"Testing candidates and verifying the production SOCKS path.",
				m.routingHeroLine(),
				m.progressLine(),
			}, m.retryLine()...),
			footer: []string{"4 Logs"}}
	case viewmodel.StateNoAvailable:
		return heroView{title: "NO USABLE NODES", status: theme.StatusDanger,
			lines: append([]string{
				fmtPool(s.Pool.Imported, s.Pool.Eligible, s.Pool.Loaded, s.Pool.Tested),
				m.th.Styles.Warning.Render(components.SanitizeLine(m.blockerReason())),
				"No working proxy right now — traffic is NOT proxied.",
			}, m.retryLine()...),
			footer: []string{"2 Inspect nodes", "T Test all", "R Retry"}}
	case viewmodel.StateCoreError:
		return heroView{title: "CORE ERROR", status: theme.StatusDanger,
			lines: []string{
				"The proxy core reported an error. Traffic is NOT proxied.",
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
			m.routingHeroLine(),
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

// heroActions renders visible action affordances inside the hero for empty and
// failure states. Connected actions live in the generated footer, so they are
// not repeated here.
func (m *Model) heroActions(actions ...string) string {
	parts := make([]string, 0, len(actions))
	for _, a := range actions {
		parts = append(parts, m.th.Styles.Accent.Render("[ "+a+" ]"))
	}
	return strings.Join(parts, "  ")
}

// metricLine left-aligns the label and right-aligns the value within the hero
// panel, so latency never floats mid-row.
func (m *Model) metricLine(label, value string) string {
	w := m.heroW
	if w <= 0 {
		w = max(20, m.rect.W*2/3)
	}
	return components.Metric(m.th, components.MetricSpec{Label: label, Value: value, Status: theme.StatusNeutral, Width: w})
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

// routingText is the compact, always-visible routing summary. It deliberately
// separates configured intent from the verified effective route and never
// describes round-robin as one active node.
func (m *Model) routingText() string {
	r := m.snap.Status.Routing
	if !r.Present {
		return "Auto-switch: unavailable (legacy default)"
	}
	var text string
	switch r.EffectiveMode {
	case viewmodel.RouteModeSingle:
		text = "Auto-switch: OFF"
		if r.PinnedID != "" {
			text += " · pinned to " + m.routingIDRef(r.PinnedID)
		}
	case viewmodel.RouteModeRoundRobin:
		text = "Auto-switch: ON · spreading across " + format.Progress(uint32(len(r.Members)), 0) + " members"
	default:
		text = "Auto-switch: ON"
	}
	if r.State != viewmodel.RouteApplyStateApplied {
		text += " · " + format.RouteApplyStateLabel(r.State)
	}
	if r.State == viewmodel.RouteApplyStateRejected || r.State == viewmodel.RouteApplyStateUnavailable {
		if reason := strings.TrimSpace(format.ReasonText(r.Reason)); reason != "" {
			text += " — " + reason
		}
	}
	if m.snap.RPCOffline {
		text += " (stale)"
	}
	return text
}

func (m *Model) routingHeroLine() string {
	r := m.snap.Status.Routing
	status := routingStateStatus(r.State)
	if !r.Present || !r.Supported {
		status = theme.StatusWarning
	}
	if m.snap.RPCOffline {
		status = theme.StatusMuted
	}
	return m.th.StatusStyle(status).Render(components.SanitizeLine(m.routingText()))
}

// routingCompactText omits the pinned/active node name so a narrow hero can
// keep both the routing mode and the SOCKS endpoint on one row.
func (m *Model) routingCompactText() string {
	r := m.snap.Status.Routing
	if !r.Present {
		return "Auto-switch: unavailable"
	}
	var text string
	switch r.EffectiveMode {
	case viewmodel.RouteModeSingle:
		text = "Auto-switch: OFF"
	case viewmodel.RouteModeRoundRobin:
		text = "Auto-switch: ON · " + format.Progress(uint32(len(r.Members)), 0) + " members"
	default:
		text = "Auto-switch: ON"
	}
	if r.State != viewmodel.RouteApplyStateApplied {
		text += " · " + format.RouteApplyStateLabel(r.State)
	}
	return text
}

func (m *Model) routingCompactLine() string {
	r := m.snap.Status.Routing
	status := routingStateStatus(r.State)
	if !r.Present || !r.Supported {
		status = theme.StatusWarning
	}
	if m.snap.RPCOffline {
		status = theme.StatusMuted
	}
	return m.th.StatusStyle(status).Render(components.SanitizeLine(m.routingCompactText()))
}

func (m *Model) routingIDRef(id string) string {
	for _, n := range m.snap.Nodes {
		if n.ID == id {
			return components.SanitizeLine(id)
		}
	}
	return components.SanitizeLine(id) + " (not in pool)"
}

func routingStateStatus(s viewmodel.RouteApplyState) theme.Status {
	switch s {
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
