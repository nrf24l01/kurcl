// Package logs implements the Logs page. It renders only the bounded log
// projection owned by the root model (viewmodel.LogsView); it never receives
// protobuf messages in View, never opens a stream itself and never shells out
// to journald.
//
// Root owns the authoritative log ring and reconnect loop. This page owns the
// viewport, follow/pause state, source/level filters, the search text input and
// a second, stricter cache bound (2,000 entries, a per-message byte cap and an
// overall byte cap). Daemon logs remain visible independently of the core
// process: the page never disables the whole view because CoreState is STOPPED.
package logs

import (
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

const (
	// MaxEntries is the page-local entry bound. Root also keeps a bounded ring;
	// the page enforces its own limit so a future root implementation cannot
	// make this view unbounded.
	MaxEntries = 2000
	// MaxMessageBytes bounds one sanitized message kept by the page.
	MaxMessageBytes = 8 * 1024
	// MaxTotalBytes bounds the sum of sanitized message bytes in the cache.
	MaxTotalBytes = 1 << 20
	// maxSearchRunes bounds the search input.
	maxSearchRunes = 160
)

const (
	sourceAll          = "all"
	sourceDaemon       = "daemon"
	sourceCore         = "core"
	sourceSubscription = "subscription"
	sourceHealth       = "health"
	sourceSelector     = "selector"
)

// entry is the page-local immutable log row. Message is already sanitized and
// credential-redacted; styling is applied only when lines are built.
type entry struct {
	seq             uint64
	at              time.Time
	level           viewmodel.LogLevel
	source          string
	message         string
	truncated       bool // source reported truncation
	localTruncated  bool // page cap truncated it
	droppedBefore   uint64
	originalBytes   int
	retainedMessage string // sanitized message without the display marker
}

// Model is the concrete Logs page. It implements pages.Page.
type Model struct {
	deps  pages.Deps
	theme theme.Theme
	keys  keymap.KeyMap

	rect          layout.Rect
	focus         keymap.Focus
	loaded        bool
	loadedEntries bool

	stream     viewmodel.CapabilityStatusView
	history    viewmodel.LogHistoryView
	sources    []viewmodel.LogSourceView
	stale      bool
	rpcOffline bool
	coreState  viewmodel.CoreState
	firstSeq   uint64
	lastSeq    uint64

	entries      []entry
	entriesBytes int
	entriesKey   string
	entryGaps    int
	lastReceived *time.Time

	filtered  []int
	lines     []string
	lineEntry []int
	entryLine []int

	viewport viewport.Model
	gutter   *gutterState

	searching    bool
	searchQuery  string
	searchBefore string
	search       textinput.Model

	filterSource string
	filterLevel  viewmodel.LogLevel

	paused   bool
	pauseSeq uint64
	newCount int

	rebuilds int

	headerRect layout.Rect
	bannerRect layout.Rect
	searchRect layout.Rect
}

// gutterState is shared with the viewport gutter closure. Keeping a pointer
// lets Update/SetSnapshot move the selected-entry marker without rebuilding
// the viewport content for every scroll.
type gutterState struct {
	theme        theme.Theme
	selectedLine int
}

func (g *gutterState) render(ctx viewport.GutterContext) string {
	marker := "  "
	if ctx.Index == g.selectedLine {
		marker = g.theme.Symbols.Focus + " "
	}
	return marker
}

// New returns the Logs page. Root keeps the returned concrete *Model behind the
// pages.Page interface and calls SetSnapshot/Resize/View.
func New(deps pages.Deps) pages.Page { return newModel(deps) }

func newModel(deps pages.Deps) *Model {
	g := &gutterState{theme: deps.Theme, selectedLine: -1}
	vp := viewport.New(viewport.WithWidth(1), viewport.WithHeight(1))
	vp.SoftWrap = false
	vp.FillHeight = false
	vp.LeftGutterFunc = g.render

	in := textinput.New()
	in.Prompt = "/ "
	in.Placeholder = "filter messages"
	in.CharLimit = maxSearchRunes
	in.SetWidth(20)

	m := &Model{
		deps:         deps,
		theme:        deps.Theme,
		keys:         deps.Keys,
		focus:        keymap.FocusPrimary,
		viewport:     vp,
		gutter:       g,
		search:       in,
		filterSource: sourceAll,
		filterLevel:  viewmodel.LogLevelInfo,
		paused:       false,
	}
	m.applyTheme()
	return m
}

func (m *Model) applyTheme() {
	m.gutter.theme = m.theme
	m.search.SetStyles(textinput.Styles{
		Focused: textinput.StyleState{
			Text:        m.theme.Styles.Value,
			Placeholder: m.theme.Styles.Muted,
			Suggestion:  m.theme.Styles.Muted,
			Prompt:      m.theme.Styles.Accent,
		},
		Blurred: textinput.StyleState{
			Text:        m.theme.Styles.Value,
			Placeholder: m.theme.Styles.Muted,
			Suggestion:  m.theme.Styles.Muted,
			Prompt:      m.theme.Styles.Muted,
		},
		Cursor: textinput.CursorStyle{Color: m.theme.Styles.Accent.GetForeground()},
	})
}

// Init has no startup RPC: root owns the log stream.
func (m *Model) Init() tea.Cmd { return nil }

// SetTheme updates the page theme and the page-owned widgets.
func (m *Model) SetTheme(t theme.Theme) {
	m.theme = t
	m.applyTheme()
	m.rebuild()
}

// Focus reports the page-owned focus.
func (m *Model) Focus() keymap.Focus { return m.focus }

// SetFocus updates page focus. Root restores focus after a modal closes.
func (m *Model) SetFocus(f keymap.Focus) {
	if f == keymap.FocusText && !m.searching {
		f = keymap.FocusPrimary
	}
	m.focus = f
	if m.searching && f != keymap.FocusText {
		m.commitSearch()
	}
}

// SetSnapshot copies only the fields the page needs. It never retains aliases
// into the snapshot's slices and never mutates the snapshot.
func (m *Model) SetSnapshot(s viewmodel.Snapshot) {
	m.loaded = true
	m.stale = s.Stale || s.Logs.Stale
	m.rpcOffline = s.RPCOffline
	m.coreState = s.Status.Core.State
	m.stream = s.Logs.Stream
	m.history = s.Logs.History
	m.sources = append(m.sources[:0], s.Logs.Sources...)
	m.firstSeq = s.Logs.History.FirstSequence
	m.lastSeq = s.Logs.History.LastSequence

	if s.Logs.LastAt != nil {
		t := *s.Logs.LastAt
		m.lastReceived = &t
	}
	if len(s.Logs.Entries) > 0 {
		last := s.Logs.Entries[len(s.Logs.Entries)-1]
		if m.lastReceived == nil || last.At.After(*m.lastReceived) {
			t := last.At
			m.lastReceived = &t
		}
	}

	key := entriesKey(s.Logs.Entries)
	if key != m.entriesKey || !m.loadedEntries {
		m.absorb(s.Logs.Entries)
		m.entriesKey = key
		m.loadedEntries = true
		m.rebuild()
	}
}
