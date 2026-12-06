package tui

import (
	"context"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

type viewID int

const (
	viewDashboard viewID = iota
	viewNodes
	viewSubscriptions
	viewLogs
	viewSettings
)

var viewNames = [...]string{"Dashboard", "Nodes", "Subscriptions", "Logs", "Settings"}

func (v viewID) String() string {
	if int(v) < 0 || int(v) >= len(viewNames) {
		return "Dashboard"
	}
	return viewNames[v]
}

type inputMode int

const (
	inputNone inputMode = iota
	inputNodeFilter
	inputNodeURI
	inputSubURL
	inputSubName
	inputLogSearch
)

type connectionState int

const (
	connConnecting connectionState = iota
	connConnected
	connReconnecting
	connOffline
)

func (c connectionState) String() string {
	switch c {
	case connConnected:
		return "CONNECTED"
	case connReconnecting:
		return "RECONNECTING"
	case connOffline:
		return "OFFLINE"
	default:
		return "CONNECTING"
	}
}

type nodeSort int

const (
	sortActiveName nodeSort = iota
	sortName
	sortHealth
	sortLatency
	sortLastCheck
)

func (s nodeSort) String() string {
	switch s {
	case sortName:
		return "name"
	case sortHealth:
		return "health"
	case sortLatency:
		return "latency"
	case sortLastCheck:
		return "last check"
	default:
		return "active/name"
	}
}

type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmRemoveSubscription
	confirmRestartCore
	confirmReloadConfig
	confirmDisconnect
)

type confirmState struct {
	kind    confirmKind
	title   string
	message string
	id      string
}

// nodeConnectivityState holds the latest completed connectivity checks for a
// node. Ping results are intentionally absent: they must never decide the
// aggregate health shown in the table or dashboard.
type nodeConnectivityState struct {
	vpn       kurclv1.HealthState
	fallback  kurclv1.HealthState
	vpnReason string
}

// Model is the root Bubble Tea model. It owns view state only; every remote
// fact is a protobuf response or stream event from Client.
type Model struct {
	ctx    context.Context
	cancel context.CancelFunc
	client Client

	width      int
	height     int
	bodyHeight int
	theme      theme
	keymap     KeyMap

	view     viewID
	input    inputMode
	subField int
	ready    bool

	status           *kurclv1.DaemonStatus
	capabilities     *kurclv1.CoreCapabilities
	snapshotID       string
	lastEventSeq     uint64
	snapshotGen      uint64
	snapshotInFlight bool
	snapshotQueued   bool

	nodes            []*kurclv1.NodeSummary
	subs             []*kurclv1.Subscription
	nodeDetails      map[string]*kurclv1.NodeDetail
	nodeDetailErr    map[string]string
	nodeConnectivity map[string]*nodeConnectivityState
	nodeRows         []string
	subRows          []string
	nodeFilter       string
	nodeSort         nodeSort

	nodeTable      table.Model
	subTable       table.Model
	logsViewport   viewport.Model
	detailViewport viewport.Model
	configViewport viewport.Model
	spinner        spinner.Model
	progress       progress.Model
	help           help.Model
	filterInput    textinput.Model
	uriInput       textinput.Model
	urlInput       textinput.Model
	nameInput      textinput.Model
	logSearchInput textinput.Model

	logs             []*kurclv1.LogEntry
	logsPaused       bool
	logsFollow       bool
	logsDirty        bool
	logLevel         kurclv1.LogLevel
	logSource        string
	logSearch        string
	lastLogSeq       uint64
	logSeen          map[uint64]struct{}
	logSeenQueue     []uint64
	prevTraffic      *kurclv1.TrafficSample
	traffic          *kurclv1.TrafficSample
	trafficUpTotal   uint64
	trafficDownTotal uint64
	upRate           float64
	downRate         float64
	trafficValid     bool

	eventStream        EventStream
	eventGen           uint64
	eventConnecting    bool
	eventErr           string
	reconnectAttempt   int
	reconnectScheduled bool
	connection         connectionState

	logStream             LogStream
	logGen                uint64
	logConnecting         bool
	logErr                string
	logReconnectAttempt   int
	logReconnectScheduled bool
	logResyncResets       int

	trafficStream             TrafficStream
	trafficGen                uint64
	trafficConnecting         bool
	trafficErr                string
	trafficReconnectAttempt   int
	trafficReconnectScheduled bool

	busy          bool
	opID          uint64
	opLabel       string
	opCancel      context.CancelFunc
	opCompleted   uint32
	opTotal       uint32
	testStream    TestStream
	refreshStream RefreshStream

	statusMsg string
	errorMsg  string
	confirm   *confirmState

	showDetail   bool
	detailNodeID string

	configYAML     string
	configPath     string
	configWarnings []string
	configSummary  []string
	configLoaded   bool
}

func newModel(ctx context.Context, cancel context.CancelFunc, client Client) Model {
	km := DefaultKeyMap()
	th := defaultTheme()
	nt := table.New(
		table.WithColumns(nodeColumns(80)),
		table.WithFocused(true),
		table.WithHeight(10),
		table.WithWidth(78),
		table.WithStyles(th.Table),
		table.WithKeyMap(tableKeyMap(km)),
	)
	st := table.New(
		table.WithColumns(subscriptionColumns(80)),
		table.WithFocused(false),
		table.WithHeight(10),
		table.WithWidth(78),
		table.WithStyles(th.Table),
		table.WithKeyMap(tableKeyMap(km)),
	)
	lv := viewport.New(viewport.WithWidth(78), viewport.WithHeight(10))
	lv.KeyMap = viewportKeyMap(km)
	lv.FillHeight = true
	dv := viewport.New(viewport.WithWidth(78), viewport.WithHeight(10))
	dv.KeyMap = viewportKeyMap(km)
	dv.FillHeight = true
	cv := viewport.New(viewport.WithWidth(78), viewport.WithHeight(10))
	cv.KeyMap = viewportKeyMap(km)
	cv.FillHeight = true

	m := Model{
		ctx:              ctx,
		cancel:           cancel,
		client:           client,
		width:            80,
		height:           24,
		theme:            th,
		keymap:           km,
		view:             viewDashboard,
		nodeSort:         sortActiveName,
		nodeDetails:      make(map[string]*kurclv1.NodeDetail),
		nodeDetailErr:    make(map[string]string),
		nodeConnectivity: make(map[string]*nodeConnectivityState),
		nodeTable:        nt,
		subTable:         st,
		logsViewport:     lv,
		detailViewport:   dv,
		configViewport:   cv,
		spinner:          spinner.New(spinner.WithSpinner(spinner.Dot)),
		progress:         progress.New(progress.WithWidth(40), progress.WithoutPercentage()),
		help:             help.New(),
		filterInput:      textinput.New(),
		uriInput:         textinput.New(),
		urlInput:         textinput.New(),
		nameInput:        textinput.New(),
		logSearchInput:   textinput.New(),
		logsFollow:       true,
		logSeen:          make(map[uint64]struct{}),
		connection:       connConnecting,
		// Init always starts one snapshot.
		snapshotGen:      1,
		snapshotInFlight: true,
	}
	m.filterInput.Placeholder = "node name, server or protocol"
	m.uriInput.Placeholder = "vless://… or hysteria2://…"
	m.urlInput.Placeholder = "https://provider.example/sub"
	m.nameInput.Placeholder = "optional display name"
	m.logSearchInput.Placeholder = "search log text"
	m.setInputWidths()
	m.layoutComponents()
	return m
}

// Init starts the initial snapshot. Streams start only after the snapshot
// cursor is known, so no event is silently skipped between process start and
// the first render.
func (m Model) Init() tea.Cmd {
	return tea.Batch(loadSnapshotCmd(m.ctx, m.client, m.snapshotGen), refreshTickCmd())
}

func (m Model) setInputWidths() {
	w := max(10, m.width-12)
	m.filterInput.SetWidth(w)
	m.uriInput.SetWidth(w)
	m.urlInput.SetWidth(w)
	m.nameInput.SetWidth(w)
	m.logSearchInput.SetWidth(w)
}

func (m *Model) layoutComponents() {
	width := m.width
	if width <= 0 {
		width = 80
	}
	height := m.height
	if height <= 0 {
		height = 24
	}
	m.setInputWidths()

	helpHeight := lipglossHeight(m.renderHelp())
	if helpHeight < 1 {
		helpHeight = 1
	}
	inputLines := 0
	switch m.input {
	case inputSubURL, inputSubName:
		inputLines = 2
	case inputNone:
	default:
		inputLines = 1
	}
	busyLine := 0
	if m.busy {
		busyLine = 1
	}
	body := height - 1 - 1 - helpHeight - busyLine - inputLines
	if body < 3 {
		body = 3
	}
	m.bodyHeight = body

	tableWidth := max(20, width-2)
	if m.showDetail && width >= 110 {
		tableWidth = max(20, width*55/100-3)
	}
	m.nodeTable.SetWidth(tableWidth)
	m.nodeTable.SetHeight(body)
	m.nodeTable.SetColumns(nodeColumns(tableWidth))
	m.nodeTable.SetStyles(m.theme.Table)

	subWidth := max(20, width-2)
	m.subTable.SetWidth(subWidth)
	m.subTable.SetHeight(body)
	m.subTable.SetColumns(subscriptionColumns(subWidth))
	m.subTable.SetStyles(m.theme.Table)

	logHeight := body
	if m.view == viewLogs {
		logHeight = max(1, body-1)
	}
	m.logsViewport.SetWidth(max(10, width-2))
	m.logsViewport.SetHeight(logHeight)

	detailWidth := max(10, width-2)
	if m.showDetail && width >= 110 {
		detailWidth = max(10, width-tableWidth-5)
	}
	m.detailViewport.SetWidth(detailWidth)
	m.detailViewport.SetHeight(body)

	configWidth := max(10, width-2)
	configHeight := body
	if width >= 110 {
		configWidth = max(10, width/2-2)
	} else if m.view == viewSettings {
		reserved := min(len(m.settingsSummary())+1, max(2, body/2))
		configHeight = max(2, body-reserved)
	}
	m.configViewport.SetWidth(configWidth)
	m.configViewport.SetHeight(configHeight)

	m.progress.SetWidth(max(10, min(60, width-30)))
	m.help.SetWidth(max(10, width-2))
}

func (m Model) nodeIndex(id string) int {
	for i, n := range m.nodes {
		if n != nil && n.GetId() == id {
			return i
		}
	}
	return -1
}

func (m Model) nodeByID(id string) *kurclv1.NodeSummary {
	if i := m.nodeIndex(id); i >= 0 {
		return m.nodes[i]
	}
	return nil
}

func (m Model) subByID(id string) *kurclv1.Subscription {
	for _, s := range m.subs {
		if s != nil && s.GetId() == id {
			return s
		}
	}
	return nil
}

func (m Model) activeNodeID() string {
	if m.status != nil {
		if sel := m.status.GetSelection(); sel != nil {
			return sel.GetNodeId()
		}
		return ""
	}
	for _, n := range m.nodes {
		if n != nil && n.GetActive() {
			return n.GetId()
		}
	}
	return ""
}

func (m Model) selectedNodeID() string {
	if m.nodeTable.Cursor() < 0 || m.nodeTable.Cursor() >= len(m.nodeRows) {
		return ""
	}
	return m.nodeRows[m.nodeTable.Cursor()]
}

func (m Model) selectedSubID() string {
	if m.subTable.Cursor() < 0 || m.subTable.Cursor() >= len(m.subRows) {
		return ""
	}
	return m.subRows[m.subTable.Cursor()]
}

func (m *Model) activeInput() *textinput.Model {
	switch m.input {
	case inputNodeFilter:
		return &m.filterInput
	case inputNodeURI:
		return &m.uriInput
	case inputSubURL:
		return &m.urlInput
	case inputSubName:
		return &m.nameInput
	case inputLogSearch:
		return &m.logSearchInput
	default:
		return nil
	}
}

func (m *Model) setActiveInput(v textinput.Model) {
	switch m.input {
	case inputNodeFilter:
		m.filterInput = v
	case inputNodeURI:
		m.uriInput = v
	case inputSubURL:
		m.urlInput = v
	case inputSubName:
		m.nameInput = v
	case inputLogSearch:
		m.logSearchInput = v
	}
}

func (m *Model) focusInput(mode inputMode) tea.Cmd {
	m.blurInputs()
	m.input = mode
	m.subField = 0
	in := m.activeInput()
	if in == nil {
		return nil
	}
	m.setInputWidths()
	return in.Focus()
}

func (m *Model) blurInputs() {
	m.filterInput.Blur()
	m.uriInput.Blur()
	m.urlInput.Blur()
	m.nameInput.Blur()
	m.logSearchInput.Blur()
	m.input = inputNone
}

func (m *Model) focusSubField(field int) tea.Cmd {
	m.blurInputs()
	m.subField = field
	if field == 0 {
		m.input = inputSubURL
		return m.urlInput.Focus()
	}
	m.input = inputSubName
	return m.nameInput.Focus()
}

func (m *Model) beginOperation(label string) (context.Context, uint64, tea.Cmd) {
	if m.busy {
		m.statusMsg = "operation already in progress"
		return nil, 0, nil
	}
	m.closeOperationStreams()
	m.opID++
	m.opLabel = label
	m.opCompleted = 0
	m.opTotal = 0
	m.busy = true
	ctx, cancel := context.WithCancel(m.ctx)
	m.opCancel = cancel
	return ctx, m.opID, m.spinner.Tick
}

func (m *Model) closeOperationStreams() {
	if m.testStream != nil {
		_ = m.testStream.Close()
		m.testStream = nil
	}
	if m.refreshStream != nil {
		_ = m.refreshStream.Close()
		m.refreshStream = nil
	}
}

func (m *Model) finishOperation(id uint64) {
	if id != 0 && id != m.opID {
		return
	}
	m.closeOperationStreams()
	if m.opCancel != nil {
		m.opCancel()
		m.opCancel = nil
	}
	m.busy = false
	m.opLabel = ""
	m.opCompleted = 0
	m.opTotal = 0
	m.logsDirty = true
}

func (m *Model) cancelOperation() {
	m.closeOperationStreams()
	if m.opCancel != nil {
		m.opCancel()
		m.opCancel = nil
	}
	if m.busy {
		m.statusMsg = "operation canceled"
	}
	m.busy = false
	m.opLabel = ""
	m.opCompleted = 0
	m.opTotal = 0
	// Invalidate late stream messages from the canceled operation.
	m.opID++
}

func (m *Model) updateProgress(completed, total uint32) tea.Cmd {
	m.opCompleted = completed
	m.opTotal = total
	if total == 0 {
		return nil
	}
	return m.progress.SetPercent(float64(completed) / float64(total))
}

func (m *Model) clearError() {
	m.errorMsg = ""
}

func (m *Model) requestSnapshot() tea.Cmd {
	if m.snapshotInFlight {
		// A state change arrived while a snapshot was in flight. Coalesce it
		// and refresh once more after that response is applied.
		m.snapshotQueued = true
		return nil
	}
	m.snapshotInFlight = true
	m.snapshotGen++
	return loadSnapshotCmd(m.ctx, m.client, m.snapshotGen)
}

func (m *Model) markLogsUnsupported(err error) {
	m.logErr = "log stream unsupported: " + rpcErrorText(err)
	m.logReconnectScheduled = false
	m.logConnecting = false
	if m.logStream != nil {
		_ = m.logStream.Close()
		m.logStream = nil
	}
	if m.capabilities != nil {
		if m.capabilities.Streams == nil {
			m.capabilities.Streams = &kurclv1.StreamCapabilities{}
		}
		m.capabilities.Streams.Logs = false
	}
}

func (m *Model) markTrafficUnsupported(err error) {
	m.trafficErr = "traffic stream unsupported: " + rpcErrorText(err)
	m.trafficReconnectScheduled = false
	m.trafficConnecting = false
	if m.trafficStream != nil {
		_ = m.trafficStream.Close()
		m.trafficStream = nil
	}
	if m.capabilities != nil {
		if m.capabilities.Streams == nil {
			m.capabilities.Streams = &kurclv1.StreamCapabilities{}
		}
		m.capabilities.Streams.Traffic = false
	}
}

func (m *Model) markProbeUnsupported(err error) {
	m.errorMsg = "probe unsupported by core: " + rpcErrorText(err)
	if m.capabilities != nil {
		if m.capabilities.Probe == nil {
			m.capabilities.Probe = &kurclv1.ProbeCapabilities{}
		}
		m.capabilities.Probe.Supported = false
		m.capabilities.Probe.Reason = rpcErrorText(err)
	}
}

func (m *Model) reconcileStreamCapabilities() {
	if m.capabilities == nil {
		return
	}
	if !m.capabilities.GetStreams().GetLogs() {
		if m.logStream != nil {
			_ = m.logStream.Close()
			m.logStream = nil
		}
		m.logConnecting = false
		m.logReconnectScheduled = false
		m.logReconnectAttempt = 0
		m.logErr = ""
	}
	if !m.capabilities.GetStreams().GetTraffic() {
		if m.trafficStream != nil {
			_ = m.trafficStream.Close()
			m.trafficStream = nil
		}
		m.trafficConnecting = false
		m.trafficReconnectScheduled = false
		m.trafficReconnectAttempt = 0
		m.trafficErr = ""
	}
}

func (m *Model) setStatus(msg string) {
	m.statusMsg = msg
	m.errorMsg = ""
}

func (m Model) selectedSubscription() *kurclv1.Subscription {
	return m.subByID(m.selectedSubID())
}

func (m Model) selectedNode() *kurclv1.NodeSummary {
	return m.nodeByID(m.selectedNodeID())
}
