// Package subscriptions implements the Subscriptions page of the Kurcl TUI.
//
// The page owns only presentation and page-local interaction: table cursor,
// detail visibility/scroll, form drafts (through internal/tui/forms) and
// confirmation layers. Root owns the authoritative snapshot, RPC execution,
// operation tracking, modal placement and stream lifecycle. This package never
// imports a daemon, core, storage or network implementation.
package subscriptions

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/forms"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// subscriptionColumns is this page's responsive column policy. It mirrors the
// shared subscriptions columns but raises the LAST REFRESH minimum so the
// header and a compact real age are never truncated, and gives metadata
// priorities ahead of the flexible name column. Foundation columns are not
// modified.
func subscriptionColumns() []layout.ColumnSpec {
	return []layout.ColumnSpec{
		{Key: "name", Title: "NAME", Min: 12, Preferred: 24, Max: 40, Flexible: true, Priority: 4},
		{Key: "state", Title: "STATE", Min: 8, Preferred: 10, Max: 12, Priority: 0},
		{Key: "nodes", Title: "NODES", Min: 5, Preferred: 6, Max: 7, Priority: 1, Align: layout.AlignRight},
		{Key: "refresh", Title: "LAST REFRESH", Min: 12, Preferred: 14, Max: 16, Priority: 1, Align: layout.AlignRight},
		{Key: "error", Title: "ERROR", Min: 6, Preferred: 10, Max: 14, Priority: 2},
	}
}

// page is the frozen pages.Page implementation.
type page struct {
	deps pages.Deps

	subs         []viewmodel.SubscriptionView
	operations   []viewmodel.OperationView
	poolImported uint32
	activeID     string
	activeName   string
	activeSource map[string]bool
	daemonState  viewmodel.State
	socksState   viewmodel.ListenerState
	stale        bool
	offline      bool
	now          time.Time

	rect       layout.Rect
	mainRect   layout.Rect
	detailRect layout.Rect
	hasDetail  bool
	showDetail bool
	focus      keymap.Focus

	table        components.DataTable
	detailScroll int

	pendingFocusID string
	activeForm     *forms.SubscriptionModal
	notice         string
	noticeStatus   theme.Status
}

var (
	_ pages.Page          = (*page)(nil)
	_ pages.AddFormOpener = (*page)(nil)
)

// New constructs the Subscriptions page from the frozen dependency bundle.
func New(deps pages.Deps) pages.Page {
	p := &page{
		deps:         deps,
		focus:        keymap.FocusPrimary,
		noticeStatus: theme.StatusInfo,
		now:          deps.Clock.Now(),
		table: components.NewDataTable(
			subscriptionColumns(),
			components.WithTableEmpty("No subscriptions yet"),
		),
	}
	p.table = p.table.Focus()
	return p
}

// Init performs no eager work: root already owns the snapshot request.
func (p *page) Init() tea.Cmd { return nil }

// Update handles page keys and mutation results forwarded by root.
func (p *page) Update(msg tea.Msg) (pages.Page, tea.Cmd) {
	switch msg := msg.(type) {
	case pages.MutationResult:
		return p.onMutation(msg)
	case pages.Tick:
		// Root redraws after forwarding Tick. Refresh ages from the page clock
		// without starting any work; View stays pure.
		p.now = p.deps.Clock.Now()
		return p, nil
	case tea.KeyPressMsg:
		action, ok := p.deps.Keys.MatchPage(msg, keymap.PageSubscriptions)
		if !ok {
			return p, nil
		}
		return p.handle(action, msg)
	}
	return p, nil
}

// Resize recalculates the page split and the table widget dimensions. View is
// pure and never resizes widgets.
func (p *page) Resize(rect layout.Rect) {
	p.rect = rect
	p.layout()
}

// SetSnapshot copies only the fields this page renders. It never retains the
// snapshot's slices.
func (p *page) SetSnapshot(snapshot viewmodel.Snapshot) {
	oldID := p.table.SelectedID()
	p.stale = snapshot.Stale
	p.offline = snapshot.RPCOffline
	p.now = p.deps.Clock.Now()
	p.poolImported = snapshot.Pool.Imported
	p.activeSource = nil
	if active, ok := snapshot.ActiveNode(); ok {
		p.activeID = active.ID
		p.activeName = active.Name
		p.activeSource = make(map[string]bool, len(active.SourceIDs))
		for _, id := range active.SourceIDs {
			p.activeSource[id] = true
		}
	} else {
		p.activeID = ""
		p.activeName = ""
	}
	p.daemonState = snapshot.Status.State
	p.socksState = snapshot.Status.SOCKS5.State
	p.subs = append(p.subs[:0], snapshot.Subs...)
	p.operations = append(p.operations[:0], snapshot.Operations...)
	p.table.SetRows(p.rows())

	focusMoved := false
	if p.pendingFocusID != "" {
		if idx := p.subIndex(p.pendingFocusID); idx >= 0 {
			p.table.SetCursor(idx)
			focusMoved = true
			p.pendingFocusID = ""
		}
	}
	newID := p.table.SelectedID()
	if !focusMoved && oldID != "" && newID != oldID && p.subIndex(oldID) < 0 {
		p.setNotice("The selected source disappeared; focus moved to the nearest surviving source.", theme.StatusWarning)
	}
	if p.showDetail {
		if _, ok := p.selected(); !ok {
			p.showDetail = false
			p.focus = keymap.FocusPrimary
		}
	}
	p.applyFocus()
	if p.activeForm != nil {
		p.activeForm.SetSnapshot(snapshot)
		if p.activeForm.Closed() {
			p.activeForm = nil
		}
	}
}

// SetTheme replaces the theme used for subsequent renders.
func (p *page) SetTheme(t theme.Theme) { p.deps.Theme = t }

// Focus reports the current focus region.
func (p *page) Focus() keymap.Focus { return p.focus }

// SetFocus changes the page focus region without moving the production node.
func (p *page) SetFocus(focus keymap.Focus) {
	p.focus = focus
	p.applyFocus()
}

// Hints returns only actions that work in the current state. Root intersects
// these with the central keymap to generate contextual help.
func (p *page) Hints() []keymap.Action {
	hasRows := len(p.subs) > 0
	if p.offline {
		out := make([]keymap.Action, 0, 2)
		if hasRows {
			out = append(out, keymap.ActionInspect)
			if p.canGoBack() {
				out = append(out, keymap.ActionBack)
			}
		}
		return out
	}
	out := make([]keymap.Action, 0, 9)
	out = append(out, keymap.ActionAdd)
	if hasRows {
		out = append(out, keymap.ActionInspect, keymap.ActionRefresh, keymap.ActionRefreshAll, keymap.ActionRemove, keymap.ActionToggle)
		if p.canEdit() {
			out = append(out, keymap.ActionEdit)
		}
	}
	if p.canGoBack() {
		out = append(out, keymap.ActionBack)
	}
	return out
}

func (p *page) canGoBack() bool {
	return p.focus == keymap.FocusDetail || (p.showDetail && !p.hasDetail)
}

// OpenAddForm implements pages.AddFormOpener. Root uses it for the Overview
// first-run action; the page itself uses the same method for `a`.
func (p *page) OpenAddForm() (pages.Modal, tea.Cmd) {
	m := forms.NewAddSubscription(p.deps, forms.SubscriptionOptions{
		ProxyAvailable:  p.proxyFetchAvailable(),
		Offline:         p.offline,
		DefaultInterval: forms.DefaultRefreshInterval,
	})
	p.activeForm = m
	return m, m.Init()
}

func (p *page) layout() {
	main, detail, has := p.layoutFor(p.rect)
	p.mainRect = main
	p.detailRect = detail
	p.hasDetail = has
	p.table = p.table.WithRect(p.tableWidgetRect(main))
	p.applyFocus()
	p.detailScroll = clamp(p.detailScroll, 0, p.maxDetailScroll())
}

func (p *page) layoutFor(rect layout.Rect) (main, detail layout.Rect, hasDetail bool) {
	if rect.W <= 0 || rect.H <= 1 {
		return layout.Rect{}, layout.Rect{}, false
	}
	body := layout.Rect{X: rect.X, Y: rect.Y + 1, W: rect.W, H: rect.H - 1}
	if body.W < 96 || body.H < 4 {
		return body, layout.Rect{}, false
	}
	detailW := 0
	switch {
	case body.W >= 120:
		// Wide detail must fit full metadata labels and a full timestamp value
		// inline (>=32 inner cells); cap as DESIGN.md requires.
		detailW = clamp(body.W*3/10, 36, 44)
	case body.W >= 96:
		// Standard: prefer a detail pane wide enough for full labels. If that
		// minimum does not leave the main minimum, do not split at all and let
		// Enter show the full detail in the single pane.
		detailW = clamp(body.W*34/100, 34, 36)
	}
	if detailW <= 0 {
		return body, layout.Rect{}, false
	}
	if body.W-detailW-1 < 48 {
		return body, layout.Rect{}, false
	}
	main = layout.Rect{X: body.X, Y: body.Y, W: body.W - detailW - 1, H: body.H}
	detail = layout.Rect{X: body.X + main.W + 1, Y: body.Y, W: detailW, H: body.H}
	return main, detail, true
}

func (p *page) tableWidgetRect(panel layout.Rect) layout.Rect {
	inner := components.PanelInner(panel, 1, 0, false)
	inner.H = max(0, inner.H-1) // panel title
	if p.notice != "" {
		inner.H = max(0, inner.H-1) // panel footer
	}
	return inner
}

func (p *page) applyFocus() {
	focused := p.focus == keymap.FocusPrimary && !(p.showDetail && !p.hasDetail)
	if focused {
		p.table = p.table.Focus()
	} else {
		p.table = p.table.Blur()
	}
}

func (p *page) handle(action keymap.Action, msg tea.KeyPressMsg) (pages.Page, tea.Cmd) {
	switch action {
	case keymap.ActionNavUp, keymap.ActionNavDown, keymap.ActionPageUp, keymap.ActionPageDn, keymap.ActionTop, keymap.ActionBottom:
		if p.focus == keymap.FocusDetail || (p.showDetail && !p.hasDetail) {
			delta := 1
			switch action {
			case keymap.ActionNavUp:
				delta = -1
			case keymap.ActionPageUp:
				delta = -5
			case keymap.ActionPageDn:
				delta = 5
			case keymap.ActionTop:
				delta = -p.maxDetailScroll()
			case keymap.ActionBottom:
				delta = p.maxDetailScroll()
			}
			p.scrollDetail(delta)
			p.setNotice("", theme.StatusInfo)
			return p, nil
		}
		oldID := p.table.SelectedID()
		p.table, _ = p.table.Update(msg, p.deps.Keys)
		if p.table.SelectedID() != oldID {
			p.setNotice("", theme.StatusInfo)
		}
	case keymap.ActionInspect:
		return p.inspect()
	case keymap.ActionAdd:
		if p.offline {
			return p, p.notify("Cannot add a subscription while the daemon is unreachable.", theme.StatusDanger)
		}
		m, init := p.OpenAddForm()
		return p, tea.Batch(func() tea.Msg { return pages.OpenModal{Modal: m} }, init)
	case keymap.ActionEdit:
		return p.edit()
	case keymap.ActionRefresh:
		return p.refreshSelected()
	case keymap.ActionRefreshAll:
		if p.offline {
			return p, p.notify("Refresh all needs a live daemon connection.", theme.StatusDanger)
		}
		if len(p.subs) == 0 {
			return p, p.notify("There are no subscriptions to refresh.", theme.StatusMuted)
		}
		return p, func() tea.Msg { return pages.RefreshSubscriptions{All: true} }
	case keymap.ActionRemove:
		return p.remove()
	case keymap.ActionToggle:
		return p.toggle()
	case keymap.ActionBack:
		if p.showDetail && !p.hasDetail {
			p.showDetail = false
			p.focus = keymap.FocusPrimary
			p.applyFocus()
			return p, nil
		}
		if p.focus == keymap.FocusDetail {
			p.focus = keymap.FocusPrimary
			p.applyFocus()
			return p, nil
		}
	}
	return p, nil
}

func (p *page) inspect() (pages.Page, tea.Cmd) {
	if _, ok := p.selected(); !ok {
		return p, p.notify("Select a subscription first.", theme.StatusMuted)
	}
	if !p.hasDetail {
		p.showDetail = !p.showDetail
		if p.showDetail {
			p.focus = keymap.FocusDetail
			p.detailScroll = 0
		} else {
			p.focus = keymap.FocusPrimary
		}
		p.applyFocus()
		return p, nil
	}
	if p.focus == keymap.FocusDetail {
		p.focus = keymap.FocusPrimary
	} else {
		p.focus = keymap.FocusDetail
	}
	p.applyFocus()
	return p, nil
}

func (p *page) edit() (pages.Page, tea.Cmd) {
	sub, ok := p.selected()
	if !ok {
		return p, p.notify("Select a subscription first.", theme.StatusMuted)
	}
	if p.offline {
		return p, p.notify("Editing needs a live daemon connection.", theme.StatusDanger)
	}
	if !p.canEdit() {
		return p, p.notify("Edit is not supported by this daemon (subscription edit RPC unavailable).", theme.StatusWarning)
	}
	m := forms.NewEditSubscription(p.deps, sub, forms.SubscriptionOptions{
		ProxyAvailable: p.proxyFetchAvailable(),
		Offline:        p.offline,
	})
	p.activeForm = m
	return p, tea.Batch(func() tea.Msg { return pages.OpenModal{Modal: m} }, m.Init())
}

func (p *page) refreshSelected() (pages.Page, tea.Cmd) {
	sub, ok := p.selected()
	if !ok {
		return p, p.notify("Select a subscription first.", theme.StatusMuted)
	}
	if p.offline {
		return p, p.notify("Refresh needs a live daemon connection.", theme.StatusDanger)
	}
	return p, func() tea.Msg { return pages.RefreshSubscriptions{IDs: []string{sub.ID}} }
}

func (p *page) remove() (pages.Page, tea.Cmd) {
	sub, ok := p.selected()
	if !ok {
		return p, p.notify("Select a subscription first.", theme.StatusMuted)
	}
	if p.offline {
		return p, p.notify("Removing a source needs a live daemon connection.", theme.StatusDanger)
	}
	detail := p.removalImpact(sub)
	m := forms.NewConfirm(p.deps, forms.ConfirmOptions{
		Title:        "Remove subscription?",
		Message:      fmt.Sprintf("Remove source %q?", displayName(sub)),
		Detail:       detail,
		ConfirmLabel: "Remove",
		CancelLabel:  "Cancel",
		Destructive:  true,
		Irreversible: true,
		Action:       pages.RemoveSubscription{ID: sub.ID},
		ReturnFocus:  p.focus,
	})
	return p, func() tea.Msg { return pages.OpenModal{Modal: m} }
}

func (p *page) toggle() (pages.Page, tea.Cmd) {
	sub, ok := p.selected()
	if !ok {
		return p, p.notify("Select a subscription first.", theme.StatusMuted)
	}
	if p.offline {
		return p, p.notify("Enable/disable needs a live daemon connection.", theme.StatusDanger)
	}
	if !sub.Enabled {
		return p, func() tea.Msg {
			return pages.SetSubscriptionEnabled{ID: sub.ID, Enabled: true}
		}
	}
	detail := p.disableImpact(sub)
	m := forms.NewConfirm(p.deps, forms.ConfirmOptions{
		Title:        "Disable subscription?",
		Message:      fmt.Sprintf("Disable source %q?", displayName(sub)),
		Detail:       detail,
		ConfirmLabel: "Disable",
		CancelLabel:  "Cancel",
		Destructive:  true,
		Action:       pages.SetSubscriptionEnabled{ID: sub.ID, Enabled: false},
		ReturnFocus:  p.focus,
	})
	return p, func() tea.Msg { return pages.OpenModal{Modal: m} }
}

func (p *page) removalImpact(sub viewmodel.SubscriptionView) string {
	parts := []string{fmt.Sprintf("%d nodes are associated with this source.", sub.NodeCount)}
	if sub.SharedNodeCount > 0 {
		parts = append(parts, fmt.Sprintf("%d shared nodes still referenced by other sources remain in the pool.", sub.SharedNodeCount))
	} else {
		parts = append(parts, "Nodes used only by this source leave the pool.")
	}
	if p.activeSource != nil && p.activeSource[sub.ID] {
		name := p.activeName
		if name == "" {
			name = p.activeID
		}
		parts = append(parts, fmt.Sprintf("The active node %q is associated with this source and may be replaced.", name))
	} else if p.activeID != "" {
		parts = append(parts, "The current active node is not associated with this source.")
	}
	return strings.Join(parts, " ")
}

func (p *page) disableImpact(sub viewmodel.SubscriptionView) string {
	parts := []string{fmt.Sprintf("Its %d nodes may leave the shared pool.", sub.NodeCount)}
	if p.activeSource != nil && p.activeSource[sub.ID] {
		name := p.activeName
		if name == "" {
			name = p.activeID
		}
		parts = append(parts, fmt.Sprintf("The active node %q is associated with this source and may be replaced.", name))
	} else if p.activeID != "" {
		parts = append(parts, "The current active node is not associated with this source.")
	}
	parts = append(parts, "Other sources remain enabled.")
	return strings.Join(parts, " ")
}

func (p *page) onMutation(res pages.MutationResult) (pages.Page, tea.Cmd) {
	// Root forwards MutationResult to every page and is expected to forward it
	// to the open modal as well. Forwarding it to the form we created keeps the
	// form correct even if the host only forwards to pages; the form ignores a
	// duplicate result after it has closed.
	if p.activeForm != nil {
		p.activeForm.Update(res)
		if p.activeForm.Closed() {
			p.activeForm = nil
		}
	}
	if !p.mutationBelongsToPage(res) {
		// Node/global mutations are root notifications, not subscription rows.
		// Showing a generic "updated" notice here would be a false success.
		return p, nil
	}
	if res.Err != nil {
		p.setNotice("Operation failed: "+mutationError(res.Err), theme.StatusDanger)
		return p, nil
	}
	p.setNotice(mutationSuccess(res), theme.StatusSuccess)
	if res.EntityID != "" && (res.Kind == "subscription.add" || res.Kind == "subscription.edit") {
		p.pendingFocusID = res.EntityID
	}
	return p, nil
}

// mutationBelongsToPage accepts only subscription mutations. Entity IDs must
// identify an existing source for edits/toggles; remove may arrive after the
// source disappeared from the snapshot, so it only requires an ID.
func (p *page) mutationBelongsToPage(res pages.MutationResult) bool {
	kind := strings.ToLower(strings.TrimSpace(res.Kind))
	if !strings.HasPrefix(kind, "subscription.") {
		return false
	}
	switch kind {
	case "subscription.add":
		return true
	case "subscription.remove":
		return res.EntityID != ""
	default:
		if res.EntityID == "" {
			return true
		}
		return p.subIndex(res.EntityID) >= 0
	}
}

func (p *page) setNotice(message string, status theme.Status) {
	p.notice = redactText(components.SanitizeLine(message))
	p.noticeStatus = status
	p.table = p.table.WithRect(p.tableWidgetRect(p.mainRect))
}

func (p *page) notify(message string, status theme.Status) tea.Cmd {
	return func() tea.Msg { return pages.Notify{Message: message, Status: status} }
}

func (p *page) selected() (viewmodel.SubscriptionView, bool) {
	id := p.table.SelectedID()
	if id == "" {
		return viewmodel.SubscriptionView{}, false
	}
	for i := range p.subs {
		if p.subs[i].ID == id {
			return p.subs[i], true
		}
	}
	return viewmodel.SubscriptionView{}, false
}

func (p *page) subIndex(id string) int {
	for i := range p.subs {
		if p.subs[i].ID == id {
			return i
		}
	}
	return -1
}

func (p *page) canEdit() bool {
	_, ok := pages.AsExtended(p.deps.Client)
	return ok
}

func (p *page) proxyFetchAvailable() bool {
	return p.deps.Client != nil &&
		p.daemonState == viewmodel.StateConnected &&
		p.socksState == viewmodel.ListenerVerified
}

func (p *page) scrollDetail(delta int) {
	p.detailScroll = clamp(p.detailScroll+delta, 0, p.maxDetailScroll())
}

func (p *page) maxDetailScroll() int {
	return max(0, p.detailLineCount()-p.detailBodyHeight())
}

func (p *page) currentDetailRect() layout.Rect {
	if p.showDetail && !p.hasDetail && p.rect.H > 1 {
		return layout.Rect{X: p.rect.X, Y: p.rect.Y + 1, W: p.rect.W, H: max(0, p.rect.H-1)}
	}
	return p.detailRect
}

func (p *page) detailBodyHeight() int {
	rect := p.currentDetailRect()
	if rect.Empty() {
		return 0
	}
	inner := components.PanelInner(rect, 1, 0, false)
	return max(0, inner.H-2)
}

func (p *page) detailLineCount() int {
	rect := p.currentDetailRect()
	if rect.Empty() {
		return 0
	}
	return components.Lines(p.detailText(rect))
}

func mutationSuccess(res pages.MutationResult) string {
	switch res.Kind {
	case "subscription.add":
		if res.Message != "" {
			return "Subscription added · " + res.Message
		}
		return "Subscription added."
	case "subscription.edit":
		return "Subscription updated."
	case "subscription.remove":
		if res.Message != "" {
			return "Subscription removed · " + res.Message
		}
		return "Subscription removed."
	case "subscription.enable":
		return "Subscription enabled."
	case "subscription.disable":
		return "Subscription disabled."
	default:
		if res.Message != "" {
			return res.Message
		}
		return "Subscription updated."
	}
}

func mutationError(err error) string {
	if err == nil {
		return ""
	}
	return redactText(components.SanitizeLine(err.Error()))
}

var (
	urlPattern           = regexp.MustCompile(`(?i)https?://[^\s"\']+`)
	schemeLessURLPattern = regexp.MustCompile(`(?i)\b(?:[^\s/"'@]+@)?(?:[a-z0-9][a-z0-9-]*\.)+[a-z]{2,}[/?][^\s"']*`)
)

// redactText removes full subscription URLs (credentials, path, query, token)
// from server-supplied error text. It is a second line of defence after daemon
// redaction; complete diagnostics remain available only as safe origins.
func redactText(text string) string {
	text = urlPattern.ReplaceAllStringFunc(text, func(match string) string {
		trimmed := strings.TrimRight(match, "),.;:")
		suffix := match[len(trimmed):]
		origin := safeOrigin(trimmed)
		if origin == "" {
			origin = "origin unavailable"
		}
		return origin + suffix
	})
	return schemeLessURLPattern.ReplaceAllStringFunc(text, func(match string) string {
		trimmed := strings.TrimRight(match, "),.;:")
		suffix := match[len(trimmed):]
		return "origin unavailable" + suffix
	})
}

func displayName(sub viewmodel.SubscriptionView) string {
	if name := components.SanitizeLine(sub.Name); strings.TrimSpace(name) != "" {
		return name
	}
	if origin := safeOrigin(sub.RedactedURL); origin != "" {
		return origin
	}
	if sub.ID != "" {
		return "source " + components.TruncateMiddle(sub.ID, 12)
	}
	return "unnamed source"
}

// safeOrigin returns only scheme://host for an absolute http(s) URL. A value
// without a scheme is treated as untrusted: it may contain a path, query or
// token, so it yields no origin rather than leaking any of those.
func safeOrigin(value string) string {
	value = components.SanitizeLine(value)
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return strings.ToLower(u.Scheme) + "://" + u.Host
	default:
		return ""
	}
}

func formatInterval(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return d.String()
}

func formatAge(at *time.Time, now time.Time) string {
	if at == nil || at.IsZero() {
		return "—"
	}
	d := now.Sub(*at)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		if m == 0 {
			return fmt.Sprintf("%dh ago", h)
		}
		return fmt.Sprintf("%dh %dm ago", h, m)
	default:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	}
}

// formatStamp is the full, unfoldable local timestamp. It is shown only as a
// dedicated detail row (or in the scrollable detail pane), never squeezed into
// a table cell or combined with an age string.
func formatStamp(at *time.Time) string {
	if at == nil || at.IsZero() {
		return "—"
	}
	return at.Format("2006-01-02 15:04:05")
}

func formatWhen(at *time.Time, now time.Time) string {
	if at == nil || at.IsZero() {
		return "—"
	}
	return formatAge(at, now) + " · " + at.Format("15:04:05")
}

func formatNext(at *time.Time, now time.Time) string {
	if at == nil || at.IsZero() {
		return "—"
	}
	if at.After(now) {
		d := at.Sub(now)
		if d < time.Minute {
			return "in <1m"
		}
		if d < time.Hour {
			return fmt.Sprintf("in %dm", int(d/time.Minute))
		}
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		if m == 0 {
			return fmt.Sprintf("in %dh", h)
		}
		return fmt.Sprintf("in %dh %dm", h, m)
	}
	return "due " + formatAge(at, now)
}

func clamp(v, low, high int) int {
	if high < low {
		high = low
	}
	return min(max(v, low), high)
}
