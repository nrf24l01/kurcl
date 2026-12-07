// Package settings implements the structured Settings and Core Diagnostics
// pages. It renders the daemon's typed, redacted projection: it never parses
// YAML to obtain runtime values, never edits the configuration locally and
// never invents capabilities, versions or health-check constants.
//
// Configuration is read-only in this release. The page exposes the real
// external workflow (edit the file with an editor, then `kurctctl config
// reload`) and never renders an Apply/Edit button without a working typed RPC.
//
// New returns a pages.Page whose concrete *Model also implements
// pages.CategoryOpener. Root can jump directly to Diagnostics with:
//
//	settings := settings.New(deps)
//	if opener, ok := settings.(pages.CategoryOpener); ok {
//	    opener.OpenCategory("Diagnostics")
//	}
package settings

import (
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

const (
	CategoryGeneral       = "General"
	CategorySOCKS5        = "SOCKS5"
	CategoryCore          = "Core"
	CategorySelection     = "Selection"
	CategoryHealth        = "Health checks"
	CategorySubscriptions = "Subscriptions"
	CategoryLogging       = "Logging"
	CategoryDiagnostics   = "Diagnostics"
	CategoryRaw           = "Raw config"
)

type category struct {
	name  string
	label string
	desc  string
}

var categoryDefs = []category{
	{CategoryGeneral, "General", "Daemon, config and pool status"},
	{CategorySOCKS5, "SOCKS5", "Listener and proxy capabilities"},
	{CategoryCore, "Core", "Adapter, versions and process"},
	{CategorySelection, "Selection", "Sticky policy and cooldowns"},
	{CategoryHealth, "Health checks", "Targets, scheduling and results"},
	{CategorySubscriptions, "Subscriptions", "Refresh defaults and limits"},
	{CategoryLogging, "Logging", "Daemon formatting and streams"},
	{CategoryDiagnostics, "Diagnostics", "Version gate, capabilities and counts"},
	{CategoryRaw, "Raw config", "Redacted YAML, read-only"},
}

// applied is the page-local immutable config/runtime projection. It contains no
// aliases into the root snapshot: slices are copied and secrets are never kept
// outside the daemon's redacted ConfigView.
type applied struct {
	loaded     bool
	revision   uint64
	stale      bool
	rpcOffline bool

	daemonState viewmodel.State
	desired     viewmodel.Desired
	appVersion  string
	configPath  string
	socksAddr   string
	lastError   string
	uptime      time.Duration

	coreID        string
	coreVersion   string
	coreState     viewmodel.CoreState
	coreLastError string

	socks     viewmodel.SOCKS5View
	selection viewmodel.SelectionView
	routing   viewmodel.RoutingView
	pool      viewmodel.PoolView
	checks    viewmodel.ChecksView
	nodes     []viewmodel.NodeView

	activeID        string
	activeName      string
	activeProtocol  viewmodel.Protocol
	activeTransport viewmodel.Transport

	config      viewmodel.ConfigView
	diagnostics viewmodel.DiagnosticsView
	logSources  []viewmodel.LogSourceView
	subs        []viewmodel.SubscriptionView

	trafficStream viewmodel.CapabilityStatusView
	logStream     viewmodel.CapabilityStatusView
}

// Model is the concrete Settings page.
type Model struct {
	deps  pages.Deps
	theme theme.Theme
	keys  keymap.KeyMap

	rect  layout.Rect
	focus keymap.Focus
	snap  applied

	categories []category
	selected   int
	detailOpen bool

	list     list.Model
	delegate *categoryDelegate

	viewport      viewport.Model
	detailContent string
	detailWidth   int
	detailCat     int

	listRect   layout.Rect
	detailRect layout.Rect
	headerRect layout.Rect
	split      bool

	notice       string
	noticeStatus theme.Status

	pendingConfirm bool
	lastReload     string
	lastReloadErr  string
}

// New returns the Settings page. The concrete value also implements
// pages.CategoryOpener.
func New(deps pages.Deps) pages.Page { return newModel(deps) }

func newModel(deps pages.Deps) *Model {
	items := make([]list.Item, 0, len(categoryDefs))
	for _, c := range categoryDefs {
		items = append(items, categoryItem{cat: c})
	}
	d := &categoryDelegate{theme: &deps.Theme}
	l := list.New(items, d, 24, 10)
	l.SetShowTitle(false)
	l.SetShowFilter(false)
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(false)
	l.KeyMap.CursorUp = deps.Keys.Binding(keymap.ActionNavUp)
	l.KeyMap.CursorDown = deps.Keys.Binding(keymap.ActionNavDown)
	l.KeyMap.PrevPage = deps.Keys.Binding(keymap.ActionPageUp)
	l.KeyMap.NextPage = deps.Keys.Binding(keymap.ActionPageDn)
	l.KeyMap.GoToStart = deps.Keys.Binding(keymap.ActionTop)
	l.KeyMap.GoToEnd = deps.Keys.Binding(keymap.ActionBottom)
	l.KeyMap.Filter = key.NewBinding(key.WithDisabled())
	l.KeyMap.ClearFilter = key.NewBinding(key.WithDisabled())
	l.KeyMap.Quit = key.NewBinding(key.WithDisabled())
	l.KeyMap.ForceQuit = key.NewBinding(key.WithDisabled())

	vp := viewport.New(viewport.WithWidth(1), viewport.WithHeight(1))
	vp.SoftWrap = false
	vp.KeyMap = deps.Keys.ViewportKeyMap()

	return &Model{
		deps:       deps,
		theme:      deps.Theme,
		keys:       deps.Keys,
		focus:      keymap.FocusPrimary,
		categories: append([]category(nil), categoryDefs...),
		list:       l,
		delegate:   d,
		viewport:   vp,
	}
}

// Init has no startup RPC: root owns snapshot and config retrieval.
func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) SetTheme(t theme.Theme) {
	m.theme = t
	m.delegate.theme = &m.theme
	m.rebuildDetail(true)
}

func (m *Model) Focus() keymap.Focus { return m.focus }

func (m *Model) SetFocus(f keymap.Focus) {
	if m.rect.W < compactWidth {
		switch f {
		case keymap.FocusDetail, keymap.FocusActions:
			m.detailOpen = true
		case keymap.FocusPrimary:
			m.detailOpen = false
		}
	}
	m.focus = f
	m.layout()
	m.rebuildDetail(false)
}

// SetSnapshot copies only the fields this page uses. It never mutates the
// snapshot and never keeps aliases to its slices.
func (m *Model) SetSnapshot(s viewmodel.Snapshot) {
	a := applied{
		loaded:        true,
		revision:      s.Revision,
		stale:         s.Stale,
		rpcOffline:    s.RPCOffline,
		daemonState:   s.Status.State,
		desired:       s.Status.Desired,
		appVersion:    s.Status.AppVersion,
		configPath:    s.Status.ConfigPath,
		socksAddr:     s.Status.SOCKS5Address,
		lastError:     s.Status.LastError,
		uptime:        s.Status.Uptime,
		coreID:        s.Status.Core.ID,
		coreVersion:   s.Status.Core.Version,
		coreState:     s.Status.Core.State,
		coreLastError: s.Status.Core.LastError,
		socks:         s.Status.SOCKS5,
		selection:     s.Status.Selection,
		routing:       s.Status.Routing,
		pool:          s.Pool,
		checks:        s.Checks,
		config:        copyConfig(s.Config),
		diagnostics:   copyDiagnostics(s.Diagnostics),
		trafficStream: s.Status.TrafficStream,
		logStream:     s.Status.LogStream,
	}
	if n, ok := s.ActiveNode(); ok {
		a.activeID = n.ID
		a.activeName = n.Name
		a.activeProtocol = n.Protocol
		a.activeTransport = n.Transport
	}
	a.logSources = make([]viewmodel.LogSourceView, 0, len(s.Status.LogSources))
	for _, src := range s.Status.LogSources {
		a.logSources = append(a.logSources, src)
	}
	a.subs = make([]viewmodel.SubscriptionView, 0, len(s.Subs))
	for _, sub := range s.Subs {
		a.subs = append(a.subs, sub)
	}
	a.nodes = make([]viewmodel.NodeView, 0, len(s.Nodes))
	for _, n := range s.Nodes {
		a.nodes = append(a.nodes, n)
	}
	m.snap = a
	m.rebuildDetail(false)
}

func copyConfig(c viewmodel.ConfigView) viewmodel.ConfigView {
	out := c
	out.Warnings = append([]string(nil), c.Warnings...)
	out.RestartRequired = append([]string(nil), c.RestartRequired...)
	out.Categories = make([]viewmodel.ConfigCategoryView, 0, len(c.Categories))
	for _, cat := range c.Categories {
		nc := viewmodel.ConfigCategoryView{Name: cat.Name, Label: cat.Label}
		nc.Fields = append([]viewmodel.ConfigFieldView(nil), cat.Fields...)
		out.Categories = append(out.Categories, nc)
	}
	return out
}

func copyDiagnostics(d viewmodel.DiagnosticsView) viewmodel.DiagnosticsView {
	out := d
	out.Capabilities = append([]viewmodel.CapabilityStatusView(nil), d.Capabilities...)
	return out
}

func (m *Model) selectedCategory() category {
	if m.selected < 0 || m.selected >= len(m.categories) {
		return m.categories[0]
	}
	return m.categories[m.selected]
}

// OpenCategory implements pages.CategoryOpener. It accepts the frozen display
// names and tolerant aliases ("diagnostics", "core diagnostics", "health").
func (m *Model) OpenCategory(name string) {
	want := normalize(name)
	for i, c := range m.categories {
		if normalize(c.name) == want || normalize(c.label) == want {
			m.selected = i
			m.list.Select(i)
			if m.rect.W < compactWidth {
				m.detailOpen = true
				m.focus = keymap.FocusDetail
			}
			m.layout()
			m.rebuildDetail(true)
			return
		}
	}
	switch want {
	case "health", "healthcheck", "healthchecks":
		m.OpenCategory(CategoryHealth)
	case "raw", "config", "yaml", "rawyaml":
		m.OpenCategory(CategoryRaw)
	case "corediagnostics", "corediag", "diagnostics":
		m.OpenCategory(CategoryDiagnostics)
	}
}

// compactWidth is the standard breakpoint after the 1-cell shell inset.
const (
	standardWidth = 96
	compactWidth  = standardWidth - 2
)

var _ pages.Page = (*Model)(nil)
var _ pages.CategoryOpener = (*Model)(nil)
