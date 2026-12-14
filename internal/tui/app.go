package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/format"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/pages/logs"
	"github.com/nrf24l01/kurcl/internal/tui/pages/nodes"
	"github.com/nrf24l01/kurcl/internal/tui/pages/overview"
	"github.com/nrf24l01/kurcl/internal/tui/pages/settings"
	"github.com/nrf24l01/kurcl/internal/tui/pages/subscriptions"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

// Options configures the root program. Zero values select production defaults.
type Options struct {
	Theme            theme.Options
	ThemeExplicit    bool
	InitialPage      keymap.Page
	Clock            pages.Clock
	Banner           string
	ReducedMotion    bool
	DisableLiveTicks bool
	// InitialStale marks the first snapshot stale/offline (fixture F10).
	InitialStale bool
	// InitialWidth/InitialHeight inject one synthetic window size for headless
	// fixture runs. A real terminal always sends tea.WindowSizeMsg, which then
	// remains the sole authoritative size.
	InitialWidth  int
	InitialHeight int
	// AutoInput is a deterministic scripted input sequence applied once after
	// the first snapshot. Test/fixture only; production leaves it empty.
	AutoInput []InputStep
}

// Model is the single root Bubble Tea model. It owns the authoritative
// projection, stream lifecycle, navigation, focus restoration and modal stack.
type Model struct {
	ctx    context.Context
	cancel context.CancelFunc
	client Client
	opts   Options
	keys   keymap.KeyMap
	theme  theme.Theme
	clock  pages.Clock
	banner string

	width  int
	height int
	lay    layout.Layout

	page  keymap.Page
	pages map[keymap.Page]pages.Page

	snap  viewmodel.Snapshot
	ready bool
	now   time.Time

	// snapshotRequestID is monotonic per issued request; snapshotPending is the
	// request currently in flight (0 = none); snapshotQueued means a reload was
	// requested while one was in flight; snapshotEpoch bumps on reconnect so a
	// response from a previous connection cannot be applied.
	snapshotRequestID uint64
	snapshotPending   uint64
	snapshotQueued    bool
	snapshotEpoch     uint64

	eventStream     EventStream
	eventGen        uint64
	eventConnecting bool
	eventAttempt    int

	logStream     LogStream
	logGen        uint64
	logConnecting bool
	logAttempt    int
	logResets     int

	trafficStream     TrafficStream
	trafficGen        uint64
	trafficConnecting bool
	trafficAttempt    int

	lastEventSeq uint64
	snapshotID   string
	lastLogSeq   uint64
	logSeen      map[uint64]struct{}
	logSeenQueue []uint64

	logRing          []viewmodel.LogEntryView
	logsDirty        bool
	logStale         bool
	activity         []viewmodel.ActivityView
	details          map[string]viewmodel.NodeDetailView
	detailRev        map[string]uint64
	detailFetchedAt  map[string]time.Time
	detailsQueued    map[string]uint64
	detailQueuedAt   map[string]time.Time
	trafficSamples   []viewmodel.TrafficSampleView
	trafficPrev      *viewmodel.TrafficSampleView
	sessionUp        uint64
	sessionDown      uint64
	upRate           float64
	downRate         float64
	trafficReset     bool
	trafficStale     bool
	trafficEpoch     uint64
	trafficRateValid bool

	modals       []pages.Modal
	modalOrigins []keymap.Page
	pending      map[string]pendingOp
	nextOp       uint64

	diag    diagnosticRun
	diagSeq uint64

	route    routingRun
	routeSeq uint64

	toast    toastState
	toastSeq uint64
	// settingsSeq identifies one settings editor modal instance.
	settingsSeq uint64

	clockStarted bool
	quitting     bool

	inputQueue   []tea.Msg
	inputApplied bool
}

type toastState struct {
	message string
	detail  string
	status  theme.Status
	visible bool
	seq     uint64
}

// NewWithOptions builds the root model. Run owns the terminal program.
func NewWithOptions(ctx context.Context, cancel context.CancelFunc, client Client, opts Options) *Model {
	if opts.Clock == nil {
		opts.Clock = pages.RealClock{}
	}
	if opts.Theme == (theme.Options{}) {
		opts.Theme = detectThemeOptions()
	}
	opts.Theme.ReducedMotion = opts.Theme.ReducedMotion || opts.ReducedMotion
	m := &Model{
		ctx:             ctx,
		cancel:          cancel,
		client:          client,
		opts:            opts,
		keys:            keymap.Default(),
		theme:           theme.New(opts.Theme),
		clock:           opts.Clock,
		banner:          opts.Banner,
		page:            opts.InitialPage,
		pages:           map[keymap.Page]pages.Page{},
		now:             opts.Clock.Now(),
		logSeen:         map[uint64]struct{}{},
		details:         map[string]viewmodel.NodeDetailView{},
		detailRev:       map[string]uint64{},
		detailFetchedAt: map[string]time.Time{},
		detailsQueued:   map[string]uint64{},
		detailQueuedAt:  map[string]time.Time{},
		pending:         map[string]pendingOp{},
		trafficSamples:  make([]viewmodel.TrafficSampleView, 0, trafficHistorySize),
	}
	deps := pages.Deps{Client: client, Clock: opts.Clock, Theme: m.theme, Keys: m.keys}
	m.pages[keymap.PageOverview] = overview.New(deps)
	m.pages[keymap.PageNodes] = nodes.New(deps)
	m.pages[keymap.PageSubscriptions] = subscriptions.New(deps)
	m.pages[keymap.PageLogs] = logs.New(deps)
	m.pages[keymap.PageSettings] = settings.New(deps)
	if opts.InitialStale {
		m.snap.Stale = true
		m.snap.RPCOffline = true
	}
	m.relayout()
	return m
}

// Init starts the first snapshot, the background color probe and the clock.
func (m *Model) Init() tea.Cmd {
	m.snapshotRequestID++
	m.snapshotPending = m.snapshotRequestID
	cmds := []tea.Cmd{
		loadSnapshotCmd(m.ctx, m.client, m.snapshotPending, m.snapshotEpoch),
		getConfigCmd(m.ctx, m.client),
		tea.RequestBackgroundColor,
	}
	if !m.opts.DisableLiveTicks {
		m.clockStarted = true
		cmds = append(cmds, clockTickCmd())
	}
	if m.opts.InitialWidth > 0 && m.opts.InitialHeight > 0 && m.width == 0 {
		w, h := m.opts.InitialWidth, m.opts.InitialHeight
		cmds = append(cmds, func() tea.Msg { return tea.WindowSizeMsg{Width: w, Height: h} })
	}
	for _, p := range m.pages {
		if c := p.Init(); c != nil {
			cmds = append(cmds, c)
		}
	}
	return tea.Batch(cmds...)
}

// Update is the single serial event loop. All I/O happens in returned commands.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if step, ok := msg.(inputStepMsg); ok {
		_, cmd := m.Update(step.inner)
		return m, tea.Batch(cmd, scheduleInputAdvance())
	}
	if _, ok := msg.(inputAdvanceMsg); ok {
		return m, m.nextInputCmd()
	}
	if _, ok := msg.(inputWaitMsg); ok {
		return m, m.nextInputCmd()
	}

	// Page/root actions are processed before widget routing so a page can hand
	// work to root without knowing how it is executed.
	if handled, cmd := m.handleActionMsg(msg); handled {
		return m, cmd
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(1, msg.Width)
		m.height = max(1, msg.Height)
		m.relayout()
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.KeyReleaseMsg:
		return m, nil

	case tea.BackgroundColorMsg:
		if !m.opts.ThemeExplicit {
			mode := theme.ModeDark
			if !msg.IsDark() {
				mode = theme.ModeLight
			}
			m.applyThemeMode(mode)
		}
		return m, nil
	case tea.ColorProfileMsg:
		if !m.opts.ThemeExplicit {
			m.applyColorProfile(msg.Profile)
		}
		return m, nil

	case snapshotMsg:
		return m.handleSnapshot(msg)
	case detailMsg:
		return m.handleDetail(msg)
	case configMsg:
		return m.handleConfig(msg)
	case mutationMsg:
		return m.handleMutation(msg)
	case opEndMsg:
		return m.handleOpEnd(msg)

	case connectResultMsg:
		return m.handleSimpleResult("Connected", msg.err)
	case disconnectResultMsg:
		return m.handleSimpleResult("Disconnected (manual)", msg.err)
	case reconnectResultMsg:
		return m.handleSimpleResult("Reconnecting", msg.err)
	case restartCoreResultMsg:
		return m.handleSimpleResult("Core restart requested", msg.err)
	case reloadConfigResultMsg:
		return m.handleReloadConfigResult(msg)
	case settingsSaveRequest:
		return m, saveSettingCmd(m.ctx, m.client, msg)
	case installMihomoResultMsg:
		return m.handleInstallCoreResult(msg)
	case settingsSavedMsg:
		// Deliver the typed result to the editor so it can show restart-required.
		for i := len(m.modals) - 1; i >= 0; i-- {
			if _, ok := m.modals[i].(*settingsEditorModal); ok {
				next, cmd := m.modals[i].Update(msg)
				m.modals[i] = next
				return m, cmd
			}
		}
		return m, nil
	case selectNodeResultMsg:
		if msg.err != nil {
			return m, m.notifyCmd("Select failed", rpcErrorText(msg.err), theme.StatusDanger)
		}
		return m, tea.Batch(m.notifyCmd("Node selected", "", theme.StatusSuccess), m.reloadSnapshotCmd())

	case eventStreamReadyMsg:
		return m.handleEventStreamReady(msg)
	case eventMsg:
		return m.handleEvent(msg)
	case logStreamReadyMsg:
		return m.handleLogStreamReady(msg)
	case logEntryMsg:
		return m.handleLogEntry(msg)
	case trafficStreamReadyMsg:
		return m.handleTrafficStreamReady(msg)
	case trafficSampleMsg:
		return m.handleTrafficSample(msg)

	case testStreamReadyMsg:
		return m.handleTestStreamReady(msg)
	case testEventMsg:
		return m.handleTestEvent(msg)
	case refreshStreamReadyMsg:
		return m.handleRefreshStreamReady(msg)
	case refreshEventMsg:
		return m.handleRefreshEvent(msg)

	case diagnosticOpenMsg:
		return m, m.handleDiagnosticOpen(msg)
	case diagnosticEventMsg:
		return m, m.handleDiagnosticEvent(msg)
	case routingApplyRequestMsg:
		return m, m.handleRoutingApplyRequest(msg)
	case routingApplyMsg:
		return m, m.handleRoutingApplyResult(msg)

	case reconnectTickMsg:
		return m.handleReconnectTick(msg)
	case streamRetryMsg:
		return m.handleStreamRetry(msg)
	case clockTickMsg:
		m.now = m.clock.Now()
		m.snap.CapturedAt = m.now
		if m.logsDirty {
			m.logsDirty = false
			m.snap.Logs.Entries = m.logRing
			m.snap.Logs.Stale = false
			if len(m.logRing) > 0 {
				last := m.logRing[len(m.logRing)-1].At
				m.snap.Logs.LastAt = &last
			}
		}
		follow := m.pushPages()
		if p := m.activePage(); p != nil {
			next, c := p.Update(pages.Tick{})
			m.pages[m.page] = next
			follow = tea.Batch(follow, c)
		}
		// Bounded fallback: refresh the active node's detail at most once per
		// tick and only when stale (never polls the whole pool).
		follow = tea.Batch(follow, m.maybeRefreshActiveDetail())
		if !m.opts.DisableLiveTicks && !m.quitting {
			return m, tea.Batch(clockTickCmd(), follow)
		}
		return m, follow
	case toastExpireMsg:
		if msg.seq == m.toast.seq {
			m.toast.visible = false
		}
		return m, nil
	}

	// While a modal is open it owns every non-global message, not just keys.
	// Huh/Bubbles emit command messages (next-field, blink, cursor) that must
	// return to the modal or its focus controller never advances.
	if len(m.modals) > 0 {
		top := m.modals[len(m.modals)-1]
		next, cmd := top.Update(msg)
		m.modals[len(m.modals)-1] = next
		if next.Closed() {
			if closeCmd := m.closeTopModal(); closeCmd != nil {
				return m, tea.Batch(cmd, closeCmd)
			}
		}
		return m, cmd
	}

	// Any other message is forwarded to the active page (widget ticks, form
	// messages, mutation results already handled above).
	return m.forwardPage(msg)
}

// View renders the shell and the active page. It is a pure function of state.
func (m *Model) View() tea.View {
	if m.width <= 0 || m.height <= 0 {
		return tea.NewView("")
	}
	bg := m.renderShell()
	if len(m.modals) > 0 {
		top := m.modals[len(m.modals)-1]
		w, h, fullscreen := m.modalSize(top)
		if fullscreen {
			// A fixture label must stay inside the real terminal even when a
			// fullscreen modal replaces the shell. Reserve exactly one top row
			// for a non-empty Options.Banner and inset the modal into the
			// remaining rows. Production leaves Banner empty, so ordinary
			// fullscreen modal layout is unchanged.
			modalH := max(1, h)
			modalW := max(1, w)
			if m.banner != "" && m.height > 1 {
				modalW = max(1, m.width)
				modalH = max(1, m.height-1)
			}
			top.Resize(modalW, modalH)
			content := top.View(modalW, modalH)
			if m.banner != "" && m.height > 1 {
				bg = components.FitBlock(m.renderBannerRow(modalW)+"\n"+content, m.width, m.height)
			} else {
				bg = components.FitBlock(content, m.width, m.height)
			}
		} else {
			top.Resize(w, h)
			content := top.View(w, h)
			ov := components.Overlay{Content: content, Fullscreen: false}
			ov.Rect = layout.Center(m.width, m.height, w, h)
			bg = components.RenderOverlay(bg, ov, m.width, m.height)
		}
	}
	v := tea.NewView(bg)
	v.AltScreen = true
	return v
}

func (m *Model) activePage() pages.Page { return m.pages[m.page] }

func (m *Model) setPage(p keymap.Page) tea.Cmd {
	if p < keymap.PageOverview || p > keymap.PageSettings {
		return nil
	}
	m.page = p
	var follow tea.Cmd
	if pg := m.activePage(); pg != nil {
		pg.SetSnapshot(m.snap)
		pg.SetTheme(m.theme)
		if la, ok := pg.(pages.LayoutAware); ok {
			la.SetLayout(m.lay)
		}
		pg.Resize(m.lay.Body)
		if sc, ok := pg.(pages.SnapshotCommands); ok {
			follow = sc.AfterSnapshot()
		}
	}
	return follow
}

func (m *Model) relayout() {
	m.lay = layout.Compute(m.width, m.height)
	for _, p := range m.pages {
		if la, ok := p.(pages.LayoutAware); ok {
			la.SetLayout(m.lay)
		}
		p.Resize(m.lay.Body)
	}
	for _, modal := range m.modals {
		w, h, _ := m.modalSize(modal)
		modal.Resize(w, h)
	}
}

func (m *Model) modalSize(modal pages.Modal) (int, int, bool) {
	w, h, full := modal.DesiredSize(m.width, m.height)
	if m.width < 60 || m.height < 18 {
		return max(1, m.width), max(1, m.height), true
	}
	r, fits := layout.OverlayRect(m.width, m.height, w, h, 1)
	if !fits {
		return max(1, m.width), max(1, m.height), true
	}
	return r.W, r.H, full
}

func (m *Model) pushPages() tea.Cmd {
	for _, p := range m.pages {
		p.SetSnapshot(m.snap)
	}
	for _, modal := range m.modals {
		if sa, ok := modal.(pages.SnapshotAware); ok {
			sa.SetSnapshot(m.snap)
		}
	}
	if p := m.activePage(); p != nil {
		if sc, ok := p.(pages.SnapshotCommands); ok {
			if cmd := sc.AfterSnapshot(); cmd != nil {
				return cmd
			}
		}
	}
	return nil
}

func (m *Model) applyThemeMode(mode theme.Mode) {
	if m.opts.Theme.Mode == mode && m.theme.Mode == mode {
		return
	}
	m.opts.Theme.Mode = mode
	m.theme = theme.New(m.opts.Theme)
	for _, p := range m.pages {
		p.SetTheme(m.theme)
	}
	for _, modal := range m.modals {
		if ta, ok := modal.(pages.ThemeAware); ok {
			ta.SetTheme(m.theme)
		}
	}
}

func (m *Model) applyColorProfile(p colorprofile.Profile) {
	switch {
	case p <= colorprofile.ASCII:
		m.opts.Theme.Profile = theme.ProfileNone
	case p <= colorprofile.ANSI:
		m.opts.Theme.Profile = theme.ProfileANSI16
	case p == colorprofile.ANSI256:
		m.opts.Theme.Profile = theme.ProfileANSI256
	default:
		m.opts.Theme.Profile = theme.ProfileTrueColor
	}
	m.theme = theme.New(m.opts.Theme)
	for _, page := range m.pages {
		page.SetTheme(m.theme)
	}
	for _, modal := range m.modals {
		if ta, ok := modal.(pages.ThemeAware); ok {
			ta.SetTheme(m.theme)
		}
	}
}

// renderShell composes the fixed shell: header, tabs, divider, body, footer.
func (m *Model) renderShell() string {
	l := m.lay
	var blocks []string
	if l.Header.H > 0 {
		blocks = append(blocks, m.renderHeader())
	}
	if l.Tabs.H > 0 {
		blocks = append(blocks, m.renderTabs())
	}
	if l.Divider.H > 0 {
		blocks = append(blocks, m.renderDivider())
	}
	body := ""
	if p := m.activePage(); p != nil {
		body = p.View(l.Body)
	}
	blocks = append(blocks, components.FitBlock(body, max(0, l.Body.W), max(0, l.Body.H)))
	if l.FooterSeparator.H > 0 {
		blocks = append(blocks, m.renderDivider())
	}
	if l.Footer.H > 0 {
		blocks = append(blocks, m.renderFooter())
	}
	return components.FitBlock(strings.Join(blocks, "\n"), m.width, m.height)
}

func (m *Model) renderHeader() string {
	w := m.width
	left := m.theme.Styles.Title.Render("KURCL")
	if m.banner != "" {
		left += "  " + m.theme.Styles.Warning.Render(components.SanitizeLine(m.banner))
	}
	sym := m.theme.Symbols.Active
	rpc := "RPC " + sym + " online"
	rpcStatus := theme.StatusSuccess
	if m.snap.RPCOffline || !m.ready {
		rpc = "RPC " + m.theme.Symbols.Cross + " offline"
		rpcStatus = theme.StatusDanger
		if !m.ready && !m.snap.RPCOffline {
			rpc = "RPC " + m.theme.Symbols.Bullet + " connecting"
			rpcStatus = theme.StatusWarning
		}
	}
	proxy := "PROXY " + sym + " ok"
	proxyStatus := theme.StatusSuccess
	if !m.proxyVerified() {
		proxy = "PROXY " + format.ListenerLabel(m.snap.Status.SOCKS5.State)
		proxyStatus = theme.StatusWarning
		if m.snap.RPCOffline {
			proxyStatus = theme.StatusMuted
		}
	}
	right := m.theme.StatusStyle(rpcStatus).Render(rpc) + "   " + m.theme.StatusStyle(proxyStatus).Render(proxy)
	lw := components.CellWidth(left)
	rw := components.CellWidth(right)
	if lw+rw+1 > w {
		right = components.ClipTail(right, max(0, w/2), m.theme.Symbols.Ellipsis)
		rw = components.CellWidth(right)
	}
	if lw+rw+1 > w {
		left = components.ClipTail(left, max(0, w-rw-1), m.theme.Symbols.Ellipsis)
	}
	gap := max(1, w-lw-rw)
	return components.Pad(left+strings.Repeat(" ", gap)+right, w)
}

// renderBannerRow renders the fixture label as exactly one terminal row. It is
// only called for a non-empty Options.Banner, so production never gains this
// row.
func (m *Model) renderBannerRow(width int) string {
	width = max(1, width)
	label := components.SanitizeLine(m.banner)
	if label == "" {
		return components.Pad("", width)
	}
	styled := m.theme.Styles.Warning.Render(label)
	styled = components.ClipTail(styled, width, m.theme.Symbols.Ellipsis)
	return components.Pad(styled, width)
}

func (m *Model) renderTabs() string {
	tabs := []components.Tab{
		{Label: "Overview", ShortLabel: "Over", Number: 1},
		{Label: "Nodes", ShortLabel: "Nodes", Number: 2},
		{Label: "Subscriptions", ShortLabel: "Subs", Number: 3},
		{Label: "Logs", ShortLabel: "Logs", Number: 4},
		{Label: "Settings", ShortLabel: "Set", Number: 5},
	}
	return components.TabBar(m.theme, components.TabBarSpec{
		Width:   m.width,
		Tabs:    tabs,
		Active:  int(m.page),
		Compact: m.lay.Mode == layout.ModeCompact || m.lay.Mode == layout.ModeNarrow,
	})
}

func (m *Model) renderDivider() string {
	ch := "─"
	if m.theme.IsNoColor() {
		ch = "-"
	}
	return m.theme.Styles.Muted.Render(strings.Repeat(ch, max(0, m.width)))
}

func (m *Model) renderFooter() string {
	var hints []key.Binding
	if len(m.modals) > 0 {
		hints = m.keys.Hints([]keymap.Action{keymap.ActionBack, keymap.ActionHelp})
	} else {
		actions := make([]keymap.Action, 0, 10)
		// Help and quit are always reachable and must survive truncation.
		actions = append(actions, keymap.ActionHelp, keymap.ActionQuit)
		if p := m.activePage(); p != nil {
			actions = append(actions, p.Hints()...)
		}
		hints = m.keys.Hints(actions)
	}
	notification := ""
	right := m.footerRight()
	if m.lay.Footer.H >= 2 {
		notification = m.notificationLine()
	} else if m.toast.visible {
		right = components.SanitizeLine(m.toast.message)
	}
	return components.Footer(m.theme, components.FooterSpec{
		Rect:               m.lay.Footer,
		Notification:       notification,
		NotificationStatus: m.notificationStatus(),
		Hints:              hints,
		Right:              right,
		Compact:            m.lay.Height <= layout.HeightEssential,
	})
}
func (m *Model) pageFocus() keymap.Focus {
	if p := m.activePage(); p != nil {
		return p.Focus()
	}
	return keymap.FocusPrimary
}

func (m *Model) enabledActions() func(keymap.Action) bool {
	set := map[keymap.Action]bool{}
	if p := m.activePage(); p != nil {
		for _, a := range p.Hints() {
			set[a] = true
		}
	}
	// Root-owned navigation/help/quit are always available in normal mode.
	for _, a := range []keymap.Action{
		keymap.ActionPageOverview, keymap.ActionPageNodes, keymap.ActionPageSubs,
		keymap.ActionPageLogs, keymap.ActionPageSettings, keymap.ActionFocusNext,
		keymap.ActionFocusPrev, keymap.ActionHelp, keymap.ActionQuit,
	} {
		set[a] = true
	}
	return func(a keymap.Action) bool { return set[a] }
}

func (m *Model) notificationLine() string {
	if m.toast.visible {
		if m.toast.detail != "" {
			return components.SanitizeLine(m.toast.message) + " — " + components.SanitizeLine(m.toast.detail)
		}
		return components.SanitizeLine(m.toast.message)
	}
	if m.snap.RPCOffline {
		return "Daemon unreachable — live actions disabled, reconnecting"
	}
	if m.snap.Stale {
		return "State may be stale — resynchronising"
	}
	mode := m.snap.Status.Routing.EffectiveMode
	if mode == "" || mode == viewmodel.RouteModeUnspecified {
		mode = m.snap.Status.Routing.ConfiguredMode
	}
	switch m.snap.Status.State {
	case viewmodel.StateConnected:
		if mode == viewmodel.RouteModeSingle {
			return "Connected · auto-switch off (pinned)"
		}
		if mode == viewmodel.RouteModeRoundRobin {
			return "Connected · auto-switch on (round-robin)"
		}
		return "Connected · auto-switch on — moves you if this proxy dies"
	case viewmodel.StateFailover:
		if mode == viewmodel.RouteModeSingle {
			return "Checking pinned route — auto-switch off"
		}
		if mode == viewmodel.RouteModeRoundRobin {
			return "Auto-switch in progress — updating balanced members"
		}
		return "Auto-switch in progress — moving you to a working proxy"
	case viewmodel.StateConnecting:
		if mode == viewmodel.RouteModeSingle {
			return "Connecting — verifying pinned node"
		}
		if mode == viewmodel.RouteModeRoundRobin {
			return "Connecting — verifying balanced members"
		}
		return "Connecting — testing candidates"
	case viewmodel.StateNoAvailable:
		return "No working proxy — traffic is not proxied"
	case viewmodel.StateCoreError:
		return "Core error — see Settings diagnostics"
	}
	if m.snap.Status.Desired == viewmodel.DesiredDisconnected {
		return "Disconnected (manual) — proxy is not routing"
	}
	return "Daemon " + strings.ToLower(string(m.snap.Status.State))
}

func (m *Model) notificationStatus() theme.Status {
	if m.toast.visible {
		return m.toast.status
	}
	if m.snap.RPCOffline || m.snap.Stale {
		return theme.StatusWarning
	}
	switch m.snap.Status.State {
	case viewmodel.StateConnected:
		return theme.StatusSuccess
	case viewmodel.StateNoAvailable, viewmodel.StateCoreError:
		return theme.StatusDanger
	case viewmodel.StateFailover, viewmodel.StateConnecting:
		return theme.StatusWarning
	}
	return theme.StatusNeutral
}

func (m *Model) footerRight() string {
	// The bottom-right used to duplicate the state (top bar + hero) and the
	// app version (Settings → General). Leave it empty; tiny-height layouts
	// still borrow it for toasts.
	return ""
}

func (m *Model) proxyVerified() bool {
	return m.snap.Status.SOCKS5.State == viewmodel.ListenerVerified
}

func (m *Model) notifyCmd(message, detail string, status theme.Status) tea.Cmd {
	seq := m.toastSeq + 1
	m.toastSeq = seq
	return func() tea.Msg {
		return notifyRequest{message: message, detail: detail, status: status, seq: seq}
	}
}

// notifyRequest is an internal message so notifyCmd can be used inside a
// tea.Cmd without mutating the model from a goroutine.
type notifyRequest struct {
	message string
	detail  string
	status  theme.Status
	seq     uint64
}

func (m *Model) forwardPage(msg tea.Msg) (tea.Model, tea.Cmd) {
	p := m.activePage()
	if p == nil {
		return m, nil
	}
	next, cmd := p.Update(msg)
	m.pages[m.page] = next
	return m, cmd
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.keys.Matches(msg, keymap.ActionForceQuit) {
		m.quitting = true
		m.cancelActiveDiagnostic()
		m.cancelActiveRouting()
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}
	if len(m.modals) > 0 {
		top := m.modals[len(m.modals)-1]
		next, cmd := top.Update(msg)
		m.modals[len(m.modals)-1] = next
		var cmds []tea.Cmd
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
		if next.Closed() {
			if c := m.closeTopModal(); c != nil {
				cmds = append(cmds, c)
			}
		}
		return m, tea.Batch(cmds...)
	}
	// A focused text input owns printable keys: never let q/c/R/1 fire here.
	if m.pageFocus() == keymap.FocusText {
		return m.forwardPage(msg)
	}
	if m.keys.Matches(msg, keymap.ActionPageOverview) {
		return m, m.setPage(keymap.PageOverview)
	}
	if m.keys.Matches(msg, keymap.ActionPageNodes) {
		return m, m.setPage(keymap.PageNodes)
	}
	if m.keys.Matches(msg, keymap.ActionPageSubs) {
		return m, m.setPage(keymap.PageSubscriptions)
	}
	if m.keys.Matches(msg, keymap.ActionPageLogs) {
		return m, m.setPage(keymap.PageLogs)
	}
	if m.keys.Matches(msg, keymap.ActionPageSettings) {
		cmd := m.setPage(keymap.PageSettings)
		if !m.snap.Config.Loaded {
			cmd = tea.Batch(cmd, getConfigCmd(m.ctx, m.client))
		}
		return m, cmd
	}
	if m.keys.Matches(msg, keymap.ActionHelp) {
		m.pushHelp()
		return m, nil
	}
	if m.keys.Matches(msg, keymap.ActionQuit) {
		m.quitting = true
		m.cancelActiveDiagnostic()
		m.cancelActiveRouting()
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}
	return m.forwardPage(msg)
}

func (m *Model) pushModal(modal pages.Modal) tea.Cmd {
	if modal == nil {
		return nil
	}
	if len(m.modals) >= 2 {
		return m.notify("Dialog stack full", "close the current dialog first", theme.StatusWarning)
	}
	m.modals = append(m.modals, modal)
	m.modalOrigins = append(m.modalOrigins, m.page)
	w, h, _ := m.modalSize(modal)
	modal.Resize(w, h)
	return nil
}

// popModal removes the top layer and returns its origin page.
func (m *Model) popModal() (pages.Modal, keymap.Page) {
	n := len(m.modals)
	top := m.modals[n-1]
	origin := m.page
	if len(m.modalOrigins) == n {
		origin = m.modalOrigins[n-1]
		m.modalOrigins = m.modalOrigins[:n-1]
	}
	m.modals = m.modals[:n-1]
	return top, origin
}

func (m *Model) closeTopModal() tea.Cmd {
	if len(m.modals) == 0 {
		return nil
	}
	top, origin := m.popModal()
	if dm, ok := top.(*diagnosticModal); ok {
		m.cancelDiagnostic(dm.id)
	}
	if rm, ok := top.(*routingModal); ok {
		m.cancelRouting(rm.id)
	}
	top.Reset()
	if p := m.pages[origin]; p != nil {
		p.SetFocus(top.ReturnFocus())
	}
	if res := top.Result(); res != nil {
		return m.dispatchModalResult(res, origin)
	}
	return nil
}

// dispatchModalResult routes a closed modal's result. Root actions are executed
// once by root; any other result is a page-owned message (for example a logs
// filter choice) and is delivered exactly once to the page that opened the
// modal. Background keys are never routed here.
func (m *Model) dispatchModalResult(res tea.Msg, origin keymap.Page) tea.Cmd {
	if handled, cmd := m.handleActionMsg(res); handled {
		return cmd
	}
	if wrapped, ok := res.(pages.PageMessage); ok {
		origin = keymap.Page(wrapped.PageID)
		res = wrapped.Msg
	}
	p := m.pages[origin]
	if p == nil {
		return nil
	}
	next, cmd := p.Update(res)
	m.pages[origin] = next
	return cmd
}

func (m *Model) pushHelp() {
	ctx := keymap.Context{Page: m.page, Focus: m.pageFocus()}
	groups := m.keys.FullHelpFor(ctx, m.enabledActions())
	lines := make([]string, 0, 24)
	for _, group := range groups {
		row := make([]string, 0, len(group))
		for _, b := range group {
			h := b.Help()
			if h.Key == "" && h.Desc == "" {
				continue
			}
			row = append(row, h.Key+" "+h.Desc)
		}
		if len(row) > 0 {
			lines = append(lines, strings.Join(row, "   "))
		}
	}
	m.pushModal(newHelpModal(m.theme, m.page.String(), lines))
}

// handleActionMsg processes page/root action messages. It returns handled=true
// when the message was a known action.
// liveAction reports whether a page action requires a live RPC connection.
// When the daemon is unreachable these are refused with a visible reason
// instead of firing an RPC that can only fail.
func liveAction(msg tea.Msg) bool {
	switch msg.(type) {
	case pages.Connect, pages.Disconnect, pages.Reconnect, pages.SelectNode,
		pages.DiagnoseEndpoint, pages.TestNodes, pages.SetNodeEnabled, pages.AddNode,
		pages.AddSubscription, pages.EditSubscription, pages.RemoveSubscription,
		pages.SetSubscriptionEnabled, pages.RefreshSubscriptions,
		pages.RestartCore, pages.ReloadConfig:
		return true
	}
	return false
}

func (m *Model) handleActionMsg(msg tea.Msg) (bool, tea.Cmd) {
	if m.snap.RPCOffline && liveAction(msg) {
		return true, m.notify("Daemon unreachable", "live actions are disabled until RPC reconnects", theme.StatusWarning)
	}
	switch a := msg.(type) {
	case notifyRequest:
		if a.seq != 0 {
			m.toastSeq = max(m.toastSeq, a.seq)
		}
		m.toast = toastState{message: a.message, detail: a.detail, status: a.status, visible: true, seq: a.seq}
		return true, toastExpireCmd(a.seq)
	case pages.Notify:
		return true, m.notify(a.Message, a.Detail, a.Status)
	case pages.SwitchPage:
		return true, m.setPage(a.Page)
	case pages.OpenModal:
		return true, m.pushModal(a.Modal)
	case pages.CloseModal:
		return true, m.closeTopModal()
	case pages.Quit:
		m.quitting = true
		m.cancelActiveDiagnostic()
		m.cancelActiveRouting()
		if m.cancel != nil {
			m.cancel()
		}
		return true, tea.Quit
	case pages.ReloadSnapshot:
		return true, m.reloadSnapshotCmd()
	case pages.ReloadStreams:
		m.resetStreams()
		return true, m.reloadSnapshotCmd()
	case pages.ReloadConfigView:
		return true, getConfigCmd(m.ctx, m.client)
	case pages.RequestNodeDetail:
		return true, m.requestDetail(a.NodeID, m.snap.Revision)
	case pages.Connect:
		return true, connectCmd(m.ctx, m.client)
	case pages.Disconnect:
		return true, disconnectCmd(m.ctx, m.client)
	case pages.Reconnect:
		return true, reconnectCmd(m.ctx, m.client, a.NodeID)
	case pages.SelectNode:
		return true, selectNodeCmd(m.ctx, m.client, a.NodeID)
	case pages.DiagnoseEndpoint:
		return true, m.startDiagnostic(a.NodeID)
	case pages.OpenSettingsEditor:
		return true, m.openSettingsEditor()
	case pages.OpenInstallCore:
		if len(m.modals) > 0 {
			return true, m.notify("Close the current dialog first", "the installer opens in its own dialog", theme.StatusWarning)
		}
		m.pushModal(newInstallCoreModal(m.theme))
		return true, nil
	case pages.InstallMihomo:
		return true, m.startInstallCore(a.Dir)
	case pages.OpenRoutingMode:
		return true, m.startRoutingMode()
	case pages.TestNodes:
		return true, m.startTest(a)
	case pages.SetNodeEnabled:
		key := fmt.Sprintf("node-%s-%t", a.NodeID, a.Enabled)
		return true, setNodeEnabledCmd(m.ctx, m.client, key, a.NodeID, a.Enabled)
	case pages.AddNode:
		return true, addNodeCmd(m.ctx, m.client, "node.add", a.URI)
	case pages.AddSubscription:
		return true, addSubscriptionCmd(m.ctx, m.client, "subscription.add", a)
	case pages.EditSubscription:
		return true, editSubscriptionCmd(m.ctx, m.client, "subscription.edit", a)
	case pages.RemoveSubscription:
		return true, removeSubscriptionCmd(m.ctx, m.client, "subscription.remove", a.ID)
	case pages.SetSubscriptionEnabled:
		key := fmt.Sprintf("sub-%s-%t", a.ID, a.Enabled)
		return true, setSubscriptionEnabledCmd(m.ctx, m.client, key, a.ID, a.Enabled)
	case pages.RefreshSubscriptions:
		return true, m.startRefresh(a)
	case pages.RestartCore:
		return true, restartCoreCmd(m.ctx, m.client)
	case pages.ReloadConfig:
		return true, reloadConfigCmd(m.ctx, m.client, a.Confirm)
	case pages.OpBegin:
		m.pending[a.ID] = pendingOp{id: a.ID, kind: a.Kind, entityIDs: a.EntityIDs, total: a.Total}
		return true, nil
	case pages.OpProgress:
		if op, ok := m.pending[a.ID]; ok {
			op.completed = a.Completed
			op.total = a.Total
			m.pending[a.ID] = op
		}
		return true, nil
	case pages.OpEnd:
		return true, m.finishOp(a.ID, a.Err)
	case pages.OpenAddSubscription:
		return true, m.openAddSubscription()
	case pages.OpenNodeDetail:
		return true, m.openNodeDetail(a.NodeID)
	case pages.OpenSettingsCategory:
		return true, m.openSettingsCategory(a.Name)
	}
	if om, ok := msg.(pages.OpMessage); ok {
		return true, m.finishOp(om.OperationID(), nil)
	}
	return false, nil
}

func (m *Model) notify(message, detail string, status theme.Status) tea.Cmd {
	seq := m.toastSeq + 1
	m.toastSeq = seq
	m.toast = toastState{message: message, detail: detail, status: status, visible: true, seq: seq}
	return toastExpireCmd(seq)
}

func (m *Model) reloadSnapshotCmd() tea.Cmd {
	if m.snapshotPending != 0 {
		// Coalesce: an in-flight request is still valid; issue the next one when
		// its response arrives. Never invalidate the active request.
		m.snapshotQueued = true
		return nil
	}
	m.snapshotRequestID++
	m.snapshotPending = m.snapshotRequestID
	return loadSnapshotCmd(m.ctx, m.client, m.snapshotPending, m.snapshotEpoch)
}

// bumpSnapshotEpoch starts a new connection generation. Any in-flight request
// from the old epoch is abandoned (its late response is ignored), and the pending
// slot is cleared so a fresh request can be issued.
func (m *Model) bumpSnapshotEpoch() {
	m.snapshotEpoch++
	m.snapshotPending = 0
	m.snapshotQueued = false
}

// forceReloadSnapshotCmd abandons any in-flight snapshot request and issues a
// fresh one. It is used after a typed routing change so a stale pre-change
// snapshot cannot remain the authoritative projection or wedge the coalescing
// queue.
func (m *Model) forceReloadSnapshotCmd() tea.Cmd {
	m.bumpSnapshotEpoch()
	m.snapshotRequestID++
	m.snapshotPending = m.snapshotRequestID
	return loadSnapshotCmd(m.ctx, m.client, m.snapshotPending, m.snapshotEpoch)
}

// requestDetail fetches a node's detail at a given snapshot revision. It
// dedupes in-flight requests by ID+revision and skips a request when the cached
// detail is already at least as fresh. It never polls the whole pool.
func (m *Model) requestDetail(id string, rev uint64) tea.Cmd {
	return m.requestDetailOpt(id, rev, false)
}

// requestDetailOpt issues a GetNode request. force bypasses the revision
// freshness check (used when a cached detail is stale by age at the same
// revision); in-flight requests are still deduped by ID+revision so a stale
// detail is refreshed once, not on every tick.
func (m *Model) requestDetailOpt(id string, rev uint64, force bool) tea.Cmd {
	if id == "" {
		return nil
	}
	if cached, ok := m.detailRev[id]; ok && cached >= rev && !force {
		return nil
	}
	// Dedupe an in-flight request by ID+revision, but treat a marker older than
	// detailInflightTTL as lost (an abandoned/failed request must not block
	// refreshes forever). A forced refresh (age-stale at the same revision)
	// bypasses the in-flight guard; it is rate-limited by the ~1 Hz tick and by
	// a successful response updating detailFetchedAt.
	if !force {
		if queued, ok := m.detailsQueued[id]; ok && queued >= rev {
			if at, ok := m.detailQueuedAt[id]; ok && m.now.Sub(at) < detailInflightTTL {
				return nil
			}
		}
	}
	m.detailsQueued[id] = rev
	m.detailQueuedAt[id] = m.now
	return getNodeDetailCmd(m.ctx, m.client, id, rev, m.snapshotEpoch)
}

// maybeRefreshActiveDetail refreshes only the active node's detail. It runs on
// snapshot changes and on the ~1 Hz tick, and is bounded: one GetNode for the
// active node at most, deduped while in flight.
func (m *Model) maybeRefreshActiveDetail() tea.Cmd {
	id := m.snap.ActiveNodeID()
	if id == "" {
		return nil
	}
	rev := m.snap.Revision
	if _, ok := m.details[id]; ok {
		fresh := m.detailRev[id] >= rev
		recent := m.now.Sub(m.detailFetchedAt[id]) < 15*time.Second
		if fresh && recent {
			return nil
		}
		// Force when the revision is already current but the fetch is stale by
		// age; otherwise the normal revision path applies.
		return m.requestDetailOpt(id, rev, fresh)
	}
	return m.requestDetail(id, rev)
}

// opRunning reports whether a pending operation of the given kind is already
// accepted/running, so duplicate destructive actions can be refused with a
// visible reason (never a broad global freeze).
func (m *Model) opRunning(kind viewmodel.OperationKind) bool {
	for _, p := range m.pending {
		if p.kind == string(kind) {
			return true
		}
	}
	return false
}

func (m *Model) startTest(a pages.TestNodes) tea.Cmd {
	if m.opRunning(viewmodel.OperationKindTest) {
		return m.notify("Test already running", "wait for the current probe to finish", theme.StatusWarning)
	}
	m.nextOp++
	id := fmt.Sprintf("test-%d", m.nextOp)
	total := uint32(len(a.NodeIDs))
	if a.All {
		total = m.snap.Pool.Eligible
	}
	m.pending[id] = pendingOp{id: id, kind: string(viewmodel.OperationKindTest), entityIDs: a.NodeIDs, total: total}
	m.snap.Operations = m.mergedOperations()
	return startTestCmd(m.ctx, m.client, id, a.NodeIDs, a.All)
}

func (m *Model) startRefresh(a pages.RefreshSubscriptions) tea.Cmd {
	if m.opRunning(viewmodel.OperationKindRefresh) {
		return m.notify("Refresh already running", "wait for the current refresh to finish", theme.StatusWarning)
	}
	m.nextOp++
	id := fmt.Sprintf("refresh-%d", m.nextOp)
	total := uint32(len(a.IDs))
	if a.All {
		total = uint32(len(m.snap.Subs))
	}
	m.pending[id] = pendingOp{id: id, kind: string(viewmodel.OperationKindRefresh), entityIDs: a.IDs, total: total}
	m.snap.Operations = m.mergedOperations()
	return startRefreshCmd(m.ctx, m.client, id, a.IDs, a.All)
}

func (m *Model) finishOp(id string, err error) tea.Cmd {
	op, ok := m.pending[id]
	if !ok {
		return nil
	}
	delete(m.pending, id)
	if err != nil {
		return m.notify(opLabel(op.kind)+" failed", rpcErrorText(err), theme.StatusDanger)
	}
	return tea.Batch(m.notify(opLabel(op.kind)+" complete", "", theme.StatusSuccess), m.reloadSnapshotCmd())
}

func opLabel(kind string) string {
	switch kind {
	case string(viewmodel.OperationKindTest):
		return "Test"
	case string(viewmodel.OperationKindRefresh):
		return "Refresh"
	case string(viewmodel.OperationKindRestartCore):
		return "Core restart"
	case string(viewmodel.OperationKindConfigReload):
		return "Config reload"
	}
	return "Operation"
}

func (m *Model) openAddSubscription() tea.Cmd {
	if p := m.pages[keymap.PageSubscriptions]; p != nil {
		if opener, ok := p.(pages.AddFormOpener); ok {
			if modal, cmd := opener.OpenAddForm(); modal != nil {
				m.page = keymap.PageSubscriptions
				m.pushPages()
				return tea.Batch(cmd, m.pushModal(modal))
			}
		}
	}
	return m.notify("Add subscription unavailable", "the subscriptions page is not available in this build", theme.StatusWarning)
}

func (m *Model) openNodeDetail(nodeID string) tea.Cmd {
	if p := m.pages[keymap.PageNodes]; p != nil {
		if opener, ok := p.(pages.NodeDetailOpener); ok {
			m.page = keymap.PageNodes
			m.pushPages()
			return opener.OpenNodeDetail(nodeID)
		}
	}
	return nil
}

func (m *Model) openSettingsCategory(name string) tea.Cmd {
	if p := m.pages[keymap.PageSettings]; p != nil {
		if opener, ok := p.(pages.CategoryOpener); ok {
			m.page = keymap.PageSettings
			m.pushPages()
			opener.OpenCategory(name)
		}
	}
	return nil
}

func (m *Model) handleSimpleResult(message string, err error) (tea.Model, tea.Cmd) {
	if err != nil {
		return m, m.notify(message+" failed", rpcErrorText(err), theme.StatusDanger)
	}
	return m, tea.Batch(m.notify(message, "", theme.StatusSuccess), m.reloadSnapshotCmd())
}

func (m *Model) handleReloadConfigResult(msg reloadConfigResultMsg) (tea.Model, tea.Cmd) {
	var res pages.MutationResult
	res.Kind = "config.reload"
	if msg.err != nil {
		res.Err = msg.err
		res.Message = "reload failed"
	} else {
		// The message is display-only; the page renders apply state from the
		// typed snapshot it refetches below. Never claim APPLIED when the
		// daemon reported a restart requirement.
		switch msg.resp.GetApplyState() {
		case kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED:
			res.Message = "restart required"
		case kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_VALIDATION_FAILED:
			res.Message = "validation failed"
		case kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_APPLIED:
			res.Message = "applied"
		default:
			res.Message = "not applied"
		}
	}
	if msg.err == nil && msg.resp.GetRequiresConfirmation() {
		// The daemon described a connection-breaking change instead of applying
		// it. Show exactly what breaks and only re-issue the reload with
		// confirmation if the user accepts.
		m.pushModal(newDisruptiveReloadModal(m.theme, msg.resp.GetDisruptive()))
		return m, nil
	}
	status := theme.StatusSuccess
	if msg.err != nil {
		status = theme.StatusDanger
	}
	cmds := []tea.Cmd{m.notify("Config reload", res.Message, status)}
	for page, p := range m.pages {
		next, cmd := p.Update(res)
		m.pages[page] = next
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	// Refetch the config projection so the page shows the daemon's real
	// apply_state/restart_required rather than a client-side guess.
	cmds = append(cmds, getConfigCmd(m.ctx, m.client))
	return m, tea.Batch(cmds...)
}
