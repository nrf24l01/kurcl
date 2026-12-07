// Package nodes implements the interactive node pool: a responsive Bubbles
// table with stable-ID cursor, independent active marker, search/filter/sort,
// detail pane and typed actions. Moving the cursor never changes production
// selection.
package nodes

import (
	"fmt"
	"hash"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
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

// nodeColumnSpecs is the Nodes page column policy. Protocol keeps a minimum
// wide enough for "VLESS/XHTTP"; denser metadata drops before it.
func nodeColumnSpecs() []layout.ColumnSpec {
	return []layout.ColumnSpec{
		{Key: "name", Title: "NAME", Min: 14, Preferred: 28, Max: 40, Flexible: true, Priority: 0},
		{Key: "protocol", Title: "PROTOCOL", Min: 11, Preferred: 12, Max: 13, Priority: 1},
		{Key: "state", Title: "STATE", Min: 8, Preferred: 11, Max: 13, Priority: 1},
		{Key: "ping", Title: "PING", Min: 6, Preferred: 8, Max: 9, Priority: 1, Align: layout.AlignRight},
		{Key: "age", Title: "AGE", Min: 6, Preferred: 8, Max: 9, Priority: 3, Align: layout.AlignRight},
		{Key: "source", Title: "SOURCE", Min: 8, Preferred: 14, Max: 18, Priority: 4},
	}
}

type filterKind int

const (
	filterAll filterKind = iota
	filterHealthy
	filterDegraded
	filterFailed
	filterUnknown
	filterIncompatible
	filterDisabled
	filterActive
)

func (f filterKind) String() string {
	switch f {
	case filterHealthy:
		return "healthy"
	case filterDegraded:
		return "degraded"
	case filterFailed:
		return "failed"
	case filterUnknown:
		return "unknown"
	case filterIncompatible:
		return "incompatible"
	case filterDisabled:
		return "disabled"
	case filterActive:
		return "active"
	default:
		return "all"
	}
}

type sortKind int

const (
	sortLatency sortKind = iota
	sortName
	sortHealth
	sortLastChecked
	sortSubscription
)

func (s sortKind) String() string {
	switch s {
	case sortName:
		return "name"
	case sortHealth:
		return "health"
	case sortLastChecked:
		return "last checked"
	case sortSubscription:
		return "subscription"
	default:
		return "latency"
	}
}

// Model is the Nodes page.
type Model struct {
	deps  pages.Deps
	snap  viewmodel.Snapshot
	th    theme.Theme
	focus keymap.Focus
	rect  layout.Rect
	lay   layout.Layout

	table       components.DataTable
	search      textinput.Model
	searchOn    bool
	filter      filterKind
	sort        sortKind
	showDetail  bool
	compact     bool
	detail      viewport.Model
	detailID    string
	requestedID string

	filtered []viewmodel.NodeView
	cacheKey uint64
	rowsKey  uint64
	footer   string
	notice   string
}

// New builds the Nodes page.
func New(deps pages.Deps) pages.Page {
	ti := textinput.New()
	ti.Placeholder = "name, source, protocol, endpoint"
	ti.CharLimit = 128
	vp := viewport.New()
	return &Model{
		deps: deps, th: deps.Theme, focus: keymap.FocusPrimary,
		table:  components.NewDataTable(nodeColumnSpecs(), components.WithTableEmpty("No nodes match the current search or filter")),
		search: ti, detail: vp, sort: sortLatency,
	}
}

func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) SetTheme(t theme.Theme) {
	m.th = t
	if m.detailID != "" {
		m.setDetailContent(m.detailID)
	}
}
func (m *Model) SetFocus(f keymap.Focus) {
	m.focus = f
	m.table = m.table.WithFocused(f == keymap.FocusPrimary)
	if f == keymap.FocusText {
		m.search.Focus()
	} else if !m.searchOn {
		m.search.Blur()
	}
}
func (m *Model) Focus() keymap.Focus { return m.focus }

func (m *Model) SetLayout(l layout.Layout) { m.lay = l }

func (m *Model) SetSnapshot(s viewmodel.Snapshot) {
	m.snap = s
	m.sync()
}

// AfterSnapshot lets root request the selected node detail after a snapshot and
// surface a notice when the selected node disappeared.
func (m *Model) AfterSnapshot() tea.Cmd {
	cmds := []tea.Cmd{m.syncDetail()}
	if m.notice != "" {
		notice := m.notice
		m.notice = ""
		cmds = append(cmds, func() tea.Msg {
			return pages.Notify{Message: notice, Detail: "cursor moved to the nearest row; production selection unchanged"}
		})
	}
	return tea.Batch(cmds...)
}

func (m *Model) Hints() []keymap.Action {
	out := []keymap.Action{
		keymap.ActionInspect, keymap.ActionSelectNode, keymap.ActionDiagnose,
		keymap.ActionTest, keymap.ActionTestAll, keymap.ActionSearch,
		keymap.ActionFilter, keymap.ActionSort, keymap.ActionToggle,
		keymap.ActionAdd, keymap.ActionRefresh,
	}
	return out
}

func (m *Model) Resize(r layout.Rect) {
	m.rect = r
	m.applyRects()
	wantCompact := r.W > 0 && r.W < layout.BreakpointStandard
	if wantCompact != m.compact {
		id := m.table.SelectedID()
		cols := nodeColumnSpecs()
		if wantCompact {
			cols = layout.NodeColumnsCompact()
		}
		m.table = components.NewDataTable(cols, components.WithTableEmpty("No nodes match the current search or filter"))
		m.compact = wantCompact
		m.cacheKey, m.rowsKey = 0, 0
		m.sync()
		if id != "" {
			for i := range m.filtered {
				if m.filtered[i].ID == id {
					m.table.SetCursor(i)
					break
				}
			}
		}
	}
	m.table = m.table.WithRect(m.tableRect())
	m.detail.SetWidth(m.detailInner().W)
	m.detail.SetHeight(m.detailInner().H)
	if m.detailID != "" {
		m.setDetailContent(m.detailID)
	}
}

func (m *Model) applyRects() {
	if m.rect.Empty() {
		return
	}
	m.table = m.table.WithFocused(m.focus == keymap.FocusPrimary)
}

func (m *Model) contentRect() layout.Rect {
	if m.rect.H <= 1 {
		return layout.Rect{W: m.rect.W, H: 0}
	}
	return layout.Rect{X: m.rect.X, Y: m.rect.Y + 1, W: m.rect.W, H: m.rect.H - 1}
}

func (m *Model) wide() bool {
	c := m.contentRect()
	return (m.lay.HasDetail || c.W >= 120) && c.W >= 90
}

func (m *Model) mainRect() layout.Rect {
	c := m.contentRect()
	if !m.wide() {
		return c
	}
	detailW := min(44, max(28, c.W*32/100))
	main, _ := components.SplitRects(c, detailW, 1)
	return main
}

func (m *Model) detailRect() layout.Rect {
	c := m.contentRect()
	if !m.wide() {
		return c
	}
	detailW := min(44, max(28, c.W*32/100))
	_, detail := components.SplitRects(c, detailW, 1)
	return detail
}

func (m *Model) tableRect() layout.Rect {
	panel := m.mainRect()
	inner := components.PanelInner(panel, 1, 0, false)
	if inner.H <= 1 {
		return layout.Rect{W: inner.W, H: 0}
	}
	return layout.Rect{X: inner.X, Y: inner.Y + 1, W: inner.W, H: inner.H - 1}
}

func (m *Model) detailInner() layout.Rect {
	panel := m.detailRect()
	inner := components.PanelInner(panel, 1, 0, false)
	if inner.H <= 1 {
		return layout.Rect{W: inner.W, H: 0}
	}
	return layout.Rect{X: inner.X, Y: inner.Y + 1, W: inner.W, H: inner.H - 1}
}

func (m *Model) Update(msg tea.Msg) (pages.Page, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case filterChoice:
		m.filter = msg.filter
		m.sync()
		return m, nil
	case sortChoice:
		m.sort = msg.sort
		m.sync()
		return m, nil
	case pages.Tick:
		return m, m.syncDetail()
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (pages.Page, tea.Cmd) {
	s := msg.String()
	if m.searchOn {
		switch s {
		case "esc":
			m.searchOn = false
			m.search.SetValue("")
			m.search.Blur()
			m.focus = keymap.FocusPrimary
			m.sync()
			return m, nil
		case "enter":
			m.searchOn = false
			m.search.Blur()
			m.focus = keymap.FocusPrimary
			return m, nil
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		m.sync()
		return m, cmd
	}
	if s == "tab" || s == "shift+tab" {
		if m.wide() {
			if m.focus == keymap.FocusPrimary {
				m.SetFocus(keymap.FocusDetail)
			} else {
				m.SetFocus(keymap.FocusPrimary)
			}
		}
		return m, nil
	}
	if m.focus == keymap.FocusDetail {
		switch s {
		case "esc":
			if m.wide() {
				m.SetFocus(keymap.FocusPrimary)
			} else {
				m.showDetail = false
				m.SetFocus(keymap.FocusPrimary)
			}
			return m, nil
		}
		if m.deps.Keys.Matches(msg, keymap.ActionDiagnose) {
			return m.diagnoseFocused()
		}
		var cmd tea.Cmd
		m.detail, cmd = m.detail.Update(msg)
		return m, cmd
	}

	action, ok := m.deps.Keys.MatchPage(msg, keymap.PageNodes)
	if ok {
		switch action {
		case keymap.ActionSearch:
			m.searchOn = true
			m.focus = keymap.FocusText
			m.search.Focus()
			return m, nil
		case keymap.ActionFilter:
			items := make([]menuItem, 0, 8)
			for _, f := range []filterKind{filterAll, filterHealthy, filterDegraded, filterFailed, filterUnknown, filterIncompatible, filterDisabled, filterActive} {
				items = append(items, menuItem{label: f.String(), action: filterChoice{filter: f}})
			}
			return m, func() tea.Msg {
				return pages.OpenModal{Modal: newMenu(m.th, "Filter nodes", items, int(m.filter))}
			}
		case keymap.ActionSort:
			items := []menuItem{
				{label: "latency", action: sortChoice{sort: sortLatency}},
				{label: "name", action: sortChoice{sort: sortName}},
				{label: "health", action: sortChoice{sort: sortHealth}},
				{label: "last checked", action: sortChoice{sort: sortLastChecked}},
				{label: "subscription", action: sortChoice{sort: sortSubscription}},
			}
			return m, func() tea.Msg {
				return pages.OpenModal{Modal: newMenu(m.th, "Sort nodes", items, int(m.sort))}
			}
		case keymap.ActionInspect:
			return m.inspect()
		case keymap.ActionDiagnose:
			return m.diagnoseFocused()
		case keymap.ActionSelectNode:
			return m.selectFocused()
		case keymap.ActionTest:
			return m.testFocused()
		case keymap.ActionTestAll:
			return m, func() tea.Msg { return pages.TestNodes{All: true} }
		case keymap.ActionToggle:
			return m.toggleFocused()
		case keymap.ActionAdd:
			return m, func() tea.Msg { return pages.OpenModal{Modal: newURIModal(m.th)} }
		case keymap.ActionRefresh:
			return m, func() tea.Msg { return pages.ReloadSnapshot{} }
		case keymap.ActionNavUp, keymap.ActionNavDown, keymap.ActionPageUp,
			keymap.ActionPageDn, keymap.ActionTop, keymap.ActionBottom:
			// Handled by the table below.
		}
	}

	before := m.table.SelectedID()
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg, m.deps.Keys)
	var follow tea.Cmd
	if m.table.SelectedID() != before {
		follow = m.syncDetail()
	}
	return m, tea.Batch(cmd, follow)
}

func (m *Model) selected() (viewmodel.NodeView, bool) {
	id := m.table.SelectedID()
	if id == "" {
		return viewmodel.NodeView{}, false
	}
	for i := range m.filtered {
		if m.filtered[i].ID == id {
			return m.filtered[i], true
		}
	}
	return viewmodel.NodeView{}, false
}

func (m *Model) inspect() (pages.Page, tea.Cmd) {
	n, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.showDetail = true
	m.detailID = n.ID
	m.requestedID = ""
	// Focus the detail pane so Esc is handled here (closes it at narrow sizes,
	// returns focus at wide sizes) instead of falling through to table keys.
	m.SetFocus(keymap.FocusDetail)
	if _, ok := m.snap.Detail(n.ID); ok {
		m.setDetailContent(n.ID)
		return m, nil
	}
	m.requestedID = n.ID
	return m, func() tea.Msg { return pages.RequestNodeDetail{NodeID: n.ID} }
}

// DetailShown reports whether the detail pane is currently displayed. It lets
// root tests assert narrow Enter/Esc behaviour without reaching into fields.
func (m *Model) DetailShown() bool { return m.showDetail }

func (m *Model) selectFocused() (pages.Page, tea.Cmd) {
	n, ok := m.selected()
	if !ok {
		return m, nil
	}
	if reason := m.blockedReason(n); reason != "" {
		return m, func() tea.Msg {
			return pages.Notify{Message: "Cannot select " + n.Name, Detail: reason, Status: theme.StatusWarning}
		}
	}
	if n.ID == m.snap.ActiveNodeID() {
		return m, func() tea.Msg {
			return pages.Notify{Message: n.Name + " is already the active node"}
		}
	}
	if active, ok := m.snap.ActiveNode(); ok && active.Health == viewmodel.HealthHealthy {
		return m, func() tea.Msg {
			return pages.OpenModal{Modal: confirmdialog.New(m.th,
				"Replace active node?",
				"The current node ("+active.Name+") is healthy. Selecting "+n.Name+" changes production routing for new connections.",
				"Select node", true, pages.SelectNode{NodeID: n.ID})}
		}
	}
	return m.filteredSelect(n.ID)
}

func (m *Model) filteredSelect(id string) (pages.Page, tea.Cmd) {
	return m, func() tea.Msg { return pages.SelectNode{NodeID: id} }
}

func (m *Model) testFocused() (pages.Page, tea.Cmd) {
	n, ok := m.selected()
	if !ok {
		return m, nil
	}
	if reason := m.blockedReason(n); reason != "" {
		return m, func() tea.Msg {
			return pages.Notify{Message: "Cannot test " + n.Name, Detail: reason, Status: theme.StatusWarning}
		}
	}
	return m, func() tea.Msg { return pages.TestNodes{NodeIDs: []string{n.ID}} }
}

// diagnoseFocused starts a DIRECT endpoint/SNI diagnostic for the focused node.
// It deliberately ignores blockedReason: a disabled or incompatible node, or a
// stopped core, must still be diagnosable while RPC is available. It never
// selects the node or starts a probe.
func (m *Model) diagnoseFocused() (pages.Page, tea.Cmd) {
	n, ok := m.selected()
	if !ok {
		return m, nil
	}
	return m, func() tea.Msg { return pages.DiagnoseEndpoint{NodeID: n.ID} }
}

func (m *Model) toggleFocused() (pages.Page, tea.Cmd) {
	n, ok := m.selected()
	if !ok {
		return m, nil
	}
	action := pages.SetNodeEnabled{NodeID: n.ID, Enabled: !n.Enabled}
	if n.Enabled {
		return m, func() tea.Msg {
			return pages.OpenModal{Modal: confirmdialog.New(m.th,
				"Disable node?",
				"Disabling "+n.Name+" removes it from the pool; if it is active, routing fails over.",
				"Disable", true, action)}
		}
	}
	return m, func() tea.Msg { return action }
}

func (m *Model) blockedReason(n viewmodel.NodeView) string {
	if !n.Enabled || n.Eligibility == viewmodel.EligibilityDisabled {
		return "node is administratively disabled"
	}
	if n.Eligibility == viewmodel.EligibilityIncompatible || n.Eligibility == viewmodel.EligibilityBlocked {
		if r := format.ReasonText(n.CompatibilityReason); r != "" {
			return r
		}
		if r := format.ReasonText(n.EligibilityReason); r != "" {
			return r
		}
		return "node is incompatible with the configured core"
	}
	if n.CooldownUntil != nil && n.CooldownUntil.After(m.now()) {
		return "node is in recovery cooldown until " + format.Time(n.CooldownUntil)
	}
	return ""
}

func (m *Model) now() time.Time {
	if !m.snap.CapturedAt.IsZero() {
		return m.snap.CapturedAt
	}
	return m.deps.Clock.Now()
}

// sync recomputes the filtered/sorted index only when inputs change.
func (m *Model) sync() {
	key := m.signature()
	if key == m.cacheKey && m.rowsKey == key {
		return
	}
	m.cacheKey = key
	previous := ""
	if len(m.filtered) > 0 {
		previous = m.table.SelectedID()
	}
	activeID := m.snap.ActiveNodeID()
	needle := strings.ToLower(strings.TrimSpace(m.search.Value()))
	out := make([]viewmodel.NodeView, 0, len(m.snap.Nodes))
	for _, n := range m.snap.Nodes {
		if !m.matchFilter(n, activeID) {
			continue
		}
		if needle != "" && !matchSearch(n, needle, m.snap.Subs) {
			continue
		}
		out = append(out, n)
	}
	sort.SliceStable(out, func(i, j int) bool { return m.less(out[i], out[j]) })
	m.filtered = out
	rows := make([]components.TableRow, 0, len(out))
	for _, n := range out {
		rows = append(rows, m.row(n))
	}
	m.table = m.table.WithRows(rows)
	m.rowsKey = key
	m.footer = fmt.Sprintf("%d matching / %d total", len(out), len(m.snap.Nodes))
	roles := false
	for _, n := range out {
		if n.BalancedMember || n.Pinned {
			roles = true
			break
		}
	}
	if roles {
		m.footer += " · M member · P pin"
	}
	if previous != "" && m.table.SelectedID() != previous {
		found := false
		for _, n := range out {
			if n.ID == previous {
				found = true
				break
			}
		}
		if !found {
			m.notice = "Selected node is no longer in the pool"
		}
	}
}

func (m *Model) signature() uint64 {
	h := fnv.New64a()
	writeHash(h, m.filter.String())
	writeHash(h, m.sort.String())
	writeHash(h, strings.ToLower(m.search.Value()))
	writeHash(h, m.snap.ActiveNodeID())
	writeHash(h, strconv.FormatUint(m.snap.Revision, 10))
	writeHash(h, strconv.Itoa(len(m.snap.Nodes)))
	// Routing roles change without a snapshot revision in some daemons/fixtures.
	// Include the routing generation/modes/member count so role badges and the
	// footer legend are rebuilt when the live policy changes.
	writeHash(h, strconv.FormatUint(m.snap.Status.Routing.Generation, 10))
	writeHash(h, string(m.snap.Status.Routing.ConfiguredMode))
	writeHash(h, string(m.snap.Status.Routing.EffectiveMode))
	writeHash(h, strconv.Itoa(len(m.snap.Status.Routing.Members)))
	// Real snapshots carry a monotonic revision, so a revision change is enough
	// to invalidate the index. For revision-less test/edge snapshots, include a
	// cheap per-node identity so health-only changes are not missed.
	if m.snap.Revision == 0 {
		for _, n := range m.snap.Nodes {
			writeHash(h, n.ID)
			writeHash(h, string(n.Health))
			writeHash(h, string(n.Eligibility))
			writeHash(h, strconv.FormatBool(n.Active))
		}
	}
	return h.Sum64()
}

func writeHash(h hash.Hash64, s string) {
	_, _ = h.Write([]byte(s))
	_, _ = h.Write([]byte{'|'})
}

func (m *Model) matchFilter(n viewmodel.NodeView, activeID string) bool {
	switch m.filter {
	case filterHealthy:
		return n.Health == viewmodel.HealthHealthy
	case filterDegraded:
		return n.Health == viewmodel.HealthDegraded
	case filterFailed:
		return n.Health == viewmodel.HealthUnhealthy
	case filterUnknown:
		return n.Health == viewmodel.HealthUnknown
	case filterIncompatible:
		return n.Eligibility == viewmodel.EligibilityIncompatible || n.Eligibility == viewmodel.EligibilityBlocked
	case filterDisabled:
		return !n.Enabled || n.Eligibility == viewmodel.EligibilityDisabled
	case filterActive:
		return n.ID == activeID
	}
	return true
}

func matchSearch(n viewmodel.NodeView, needle string, subs []viewmodel.SubscriptionView) bool {
	parts := []string{n.Name, n.ID, format.ProtocolTransport(n.Protocol, n.Transport), n.Server}
	parts = append(parts, sourceNames(n.SourceIDs, subs))
	for _, p := range parts {
		if strings.Contains(strings.ToLower(p), needle) {
			return true
		}
	}
	return false
}

func (m *Model) less(a, b viewmodel.NodeView) bool {
	switch m.sort {
	case sortName:
		return lessName(a, b)
	case sortHealth:
		ra, rb := format.HealthRank(a.Health), format.HealthRank(b.Health)
		if ra != rb {
			return ra < rb
		}
		return lessName(a, b)
	case sortLastChecked:
		ta, oka := timeOf(a.LastChecked)
		tb, okb := timeOf(b.LastChecked)
		if oka != okb {
			return oka
		}
		if oka && !ta.Equal(tb) {
			return ta.After(tb)
		}
		return lessName(a, b)
	case sortSubscription:
		sa := strings.ToLower(sourceNames(a.SourceIDs, m.snap.Subs))
		sb := strings.ToLower(sourceNames(b.SourceIDs, m.snap.Subs))
		if sa != sb {
			return sa < sb
		}
		return lessName(a, b)
	default: // latency: missing last
		la, oka := latencyOf(a.LatencyMS)
		lb, okb := latencyOf(b.LatencyMS)
		if oka != okb {
			return oka
		}
		if oka && la != lb {
			return la < lb
		}
		return lessName(a, b)
	}
}

func lessName(a, b viewmodel.NodeView) bool {
	an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
	if an == bn {
		return a.ID < b.ID
	}
	return an < bn
}

func latencyOf(v *float64) (float64, bool) {
	if v == nil || *v <= 0 {
		return 0, false
	}
	return *v, true
}

func timeOf(v *time.Time) (time.Time, bool) {
	if v == nil || v.IsZero() {
		return time.Time{}, false
	}
	return *v, true
}

func (m *Model) row(n viewmodel.NodeView) components.TableRow {
	state, status, _ := nodeState(n)
	name := n.Name
	if strings.TrimSpace(name) == "" {
		name = components.TruncateMiddle(n.ID, 16)
	}
	role := ""
	switch {
	case n.BalancedMember:
		role = "M"
	case n.Pinned:
		role = "P"
	}
	now := m.now()
	var cells []components.TableCell
	if m.compact {
		// Must match layout.NodeColumnsCompact: name, state, ping.
		cells = []components.TableCell{
			{Text: name},
			{Text: state, Status: status},
			{Text: format.Latency(n.LatencyMS), Align: layout.AlignRight, Muted: n.LatencyMS == nil},
		}
	} else {
		cells = []components.TableCell{
			{Text: name},
			{Text: format.ProtocolTransport(n.Protocol, n.Transport), Muted: true},
			{Text: state, Status: status},
			{Text: format.Latency(n.LatencyMS), Align: layout.AlignRight, Muted: n.LatencyMS == nil},
			{Text: format.Age(n.LastChecked, now), Align: layout.AlignRight, Muted: true},
			{Text: sourceNames(n.SourceIDs, m.snap.Subs), Muted: true},
		}
	}
	return components.TableRow{ID: n.ID, Cells: cells, Active: n.Active, Role: role, Disabled: !n.Enabled || n.Eligibility == viewmodel.EligibilityDisabled}
}

func nodeState(n viewmodel.NodeView) (string, theme.Status, string) {
	switch {
	case !n.Enabled || n.Eligibility == viewmodel.EligibilityDisabled:
		return "DISABLED", theme.StatusMuted, "administratively disabled"
	case n.Eligibility == viewmodel.EligibilityIncompatible:
		return "INCOMPAT", theme.StatusWarning, "incompatible with core"
	case n.Eligibility == viewmodel.EligibilityBlocked:
		return "BLOCKED", theme.StatusWarning, "blocked"
	case n.Eligibility == viewmodel.EligibilityNotInPool:
		return "NOT IN POOL", theme.StatusMuted, "not in pool"
	}
	switch n.Health {
	case viewmodel.HealthHealthy:
		return "HEALTHY", theme.StatusSuccess, ""
	case viewmodel.HealthDegraded:
		return "DEGRADED", theme.StatusWarning, ""
	case viewmodel.HealthUnhealthy:
		return "FAILED", theme.StatusDanger, ""
	case viewmodel.HealthDisabled:
		return "DISABLED", theme.StatusMuted, ""
	}
	return "UNKNOWN", theme.StatusMuted, ""
}

func sourceNames(ids []string, subs []viewmodel.SubscriptionView) string {
	if len(ids) == 0 {
		return "manual"
	}
	byID := make(map[string]string, len(subs))
	for _, s := range subs {
		byID[s.ID] = s.Name
	}
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if name, ok := byID[id]; ok && name != "" {
			names = append(names, name)
		} else if id != "" {
			names = append(names, id)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// View renders the page header, table and detail pane.
func (m *Model) View(r layout.Rect) string {
	if r.Empty() {
		return ""
	}
	header := m.header(r.W)
	content := m.viewContent()
	return components.FitBlock(header+"\n"+content, r.W, r.H)
}

func (m *Model) header(width int) string {
	if m.searchOn {
		return components.Pad(m.th.Styles.FieldLabel.Render("Search ")+m.search.View(), width)
	}
	summary := "Filter: " + m.filter.String() + " · Sort: " + m.sort.String() + " ↑ · / Search"
	return components.SectionHeader(m.th, components.SectionHeaderSpec{
		Width:  width,
		Title:  fmt.Sprintf("Nodes (%d)", len(m.snap.Nodes)),
		Detail: summary,
	})
}

func (m *Model) viewContent() string {
	c := m.contentRect()
	if c.Empty() {
		return ""
	}
	detailVisible := m.wide() || m.showDetail
	if m.wide() {
		main := components.BoundedPanel(m.th, components.PanelSpec{
			Rect: m.mainRect(), Title: "Node pool", Body: m.table.View(m.th),
			Focused: m.focus == keymap.FocusPrimary, Footer: m.footer, PaddingH: 1,
		})
		detail := m.detailPanel(m.detailRect())
		return components.SplitPane(components.SplitPaneSpec{
			Rect: c, MainRect: m.mainRect(), DetailRect: m.detailRect(), Main: main, Detail: detail, Gap: 1,
		})
	}
	if detailVisible {
		return m.detailPanel(c)
	}
	panel := components.BoundedPanel(m.th, components.PanelSpec{
		Rect: c, Title: "Node pool", Body: m.table.View(m.th),
		Focused: m.focus == keymap.FocusPrimary, Footer: m.footer, PaddingH: 1,
	})
	return components.FitBlock(panel, c.W, c.H)
}

func (m *Model) syncDetail() tea.Cmd {
	id := m.table.SelectedID()
	if id == "" {
		return nil
	}
	if id != m.detailID {
		m.detailID = id
		m.detail.GotoTop()
		m.requestedID = ""
	}
	if !m.wide() && !m.showDetail {
		return nil
	}
	if _, ok := m.snap.Detail(id); ok {
		m.setDetailContent(id)
		return nil
	}
	if m.requestedID == id {
		return nil
	}
	m.requestedID = id
	return func() tea.Msg { return pages.RequestNodeDetail{NodeID: id} }
}

// filterChoice and sortChoice are page-local messages returned by menu modals.
type filterChoice struct{ filter filterKind }
type sortChoice struct{ sort sortKind }
