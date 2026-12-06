package subscriptions

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// View renders the page body inside rect. It is pure: it never resizes widgets,
// performs I/O, starts work or mutates page state.
func (p *page) View(rect layout.Rect) string {
	if rect.W <= 0 || rect.H <= 0 {
		return ""
	}
	if p.isMinimal(rect) {
		return p.minimalView(rect)
	}
	header := p.header(rect)
	main, detail, hasDetail := p.layoutFor(rect)
	body := layout.Rect{X: rect.X, Y: rect.Y + 1, W: rect.W, H: max(0, rect.H-1)}

	var bodyView string
	switch {
	case len(p.subs) == 0:
		bodyView = p.emptyView(body)
	case p.showDetail && !hasDetail:
		bodyView = p.detailPanel(body)
	case hasDetail:
		bodyView = components.SplitPane(components.SplitPaneSpec{
			Rect:       body,
			MainRect:   main,
			DetailRect: detail,
			Main:       p.tablePanel(main),
			Detail:     p.detailPanel(detail),
			Gap:        1,
		})
	default:
		bodyView = p.tablePanel(body)
	}
	return components.FitBlock(header+"\n"+bodyView, rect.W, rect.H)
}

func (p *page) isMinimal(rect layout.Rect) bool {
	return rect.W < 60 || rect.H < 18
}

func (p *page) header(rect layout.Rect) string {
	t := p.deps.Theme
	title := fmt.Sprintf("Subscriptions (%d)", len(p.subs))
	summary := fmt.Sprintf("%d sources · %d unique nodes", len(p.subs), p.poolImported)
	if running, total, ok := p.aggregateProgress(); ok {
		summary = fmt.Sprintf("%d sources · refreshing %d/%d", len(p.subs), running, total)
	}
	switch {
	case p.offline:
		summary = "DAEMON UNREACHABLE · showing the last known snapshot"
	case p.stale:
		summary += " · snapshot stale"
	}
	right := "a Add   r Refresh   R Refresh all"
	if p.offline {
		right = "live actions disabled"
	} else if len(p.subs) == 0 {
		right = "a Add"
	}
	return components.SectionHeader(t, components.SectionHeaderSpec{
		Width:   rect.W,
		Title:   title,
		Detail:  summary,
		Right:   right,
		Focused: p.focus == keymap.FocusPrimary,
	})
}

func (p *page) minimalView(rect layout.Rect) string {
	t := p.deps.Theme
	lines := []string{fmt.Sprintf("Subscriptions (%d)", len(p.subs))}
	if sub, ok := p.selected(); ok {
		line := fmt.Sprintf("%s %s  %s  %d nodes",
			t.FocusMarker(p.focus == keymap.FocusPrimary),
			displayName(sub),
			enabledLabel(sub.Enabled),
			sub.NodeCount,
		)
		lines = append(lines, line)
	} else if len(p.subs) == 0 {
		lines = append(lines, "No subscriptions yet")
	}
	if p.offline {
		lines = append(lines, "DAEMON UNREACHABLE — resize or restore the connection")
	}
	hint := "a Add · r Refresh · Enter details · ? Help"
	if p.offline {
		hint = "daemon offline · ? Help"
	}
	lines = append(lines, t.Styles.Muted.Render(hint))
	for i := range lines {
		line := components.SanitizeLine(lines[i])
		lines[i] = components.ClipTail(line, rect.W, t.Symbols.Ellipsis)
	}
	return components.FitBlock(strings.Join(lines, "\n"), rect.W, rect.H)
}

func (p *page) emptyView(rect layout.Rect) string {
	t := p.deps.Theme
	actions := []components.Action{
		{ID: "add", Label: "Add subscription", Kind: components.ActionPrimary, Enabled: !p.offline},
	}
	message := "Add your first subscription URL. The daemon imports nodes from every enabled source and can auto-connect."
	if p.offline {
		message = "The daemon is unreachable, so no sources can be shown or added. Restore the daemon connection, then press a to add a subscription."
		actions[0].DisabledReason = "daemon unreachable"
	}
	return components.EmptyState(t, components.EmptyStateSpec{
		Rect:    rect,
		Title:   "NO SUBSCRIPTIONS",
		Message: message,
		Status:  theme.StatusInfo,
		Actions: actions,
	})
}

func (p *page) tablePanel(rect layout.Rect) string {
	t := p.deps.Theme
	if rect.Empty() {
		return ""
	}
	footer := ""
	footerRaw := false
	if p.notice != "" {
		footer = t.StatusStyle(p.noticeStatus).Render(components.ClipTail(p.notice, max(0, rect.W-4), t.Symbols.Ellipsis))
		footerRaw = true
	}
	inner := components.PanelInner(rect, 1, 0, false)
	tableRect := inner
	tableRect.H = max(0, tableRect.H-1) // panel title
	if footer != "" {
		tableRect.H = max(0, tableRect.H-1)
	}
	table := p.table.WithRect(tableRect)
	return components.BoundedPanel(t, components.PanelSpec{
		Rect:      rect,
		Title:     "Sources",
		Body:      table.View(t),
		Footer:    footer,
		Focused:   p.focus == keymap.FocusPrimary,
		PaddingH:  1,
		WrapBody:  false,
		FooterRaw: footerRaw,
	})
}

func (p *page) detailPanel(rect layout.Rect) string {
	t := p.deps.Theme
	if rect.Empty() {
		return ""
	}
	sub, ok := p.selected()
	if !ok {
		return components.EmptyState(t, components.EmptyStateSpec{
			Rect:    rect,
			Title:   "NO SOURCE SELECTED",
			Message: "Move the selection to inspect a subscription.",
			Status:  theme.StatusMuted,
		})
	}
	inner := components.PanelInner(rect, 1, 0, false)
	bodyH := max(0, inner.H-2) // title + footer
	body := components.ScrollBlock(p.detailText(rect), inner.W, bodyH, p.detailScroll)
	return components.BoundedPanel(t, components.PanelSpec{
		Rect:      rect,
		Title:     "Subscription",
		Body:      body,
		Footer:    p.detailFooter(sub),
		Focused:   p.focus == keymap.FocusDetail,
		PaddingH:  1,
		WrapBody:  false,
		FooterRaw: true,
	})
}

func (p *page) detailText(rect layout.Rect) string {
	sub, ok := p.selected()
	if !ok {
		return ""
	}
	inner := components.PanelInner(rect, 1, 0, false)
	w := max(10, inner.W)
	fields := make([]string, 0, 20)
	field := func(label, value string, status theme.Status, wrap bool) {
		fields = append(fields, detailField(p.deps.Theme, label, value, status, w, wrap))
	}

	field("Name", displayName(sub), theme.StatusNeutral, false)
	origin := safeOrigin(sub.RedactedURL)
	if origin == "" && strings.TrimSpace(sub.RedactedURL) != "" {
		origin = "origin unavailable"
	}
	if origin == "" {
		origin = "—"
	}
	// A long safe origin wraps inside the scrollable detail viewport; the full
	// scheme/host is reachable here after Enter. Path/query/tokens never appear.
	field("Source", origin, theme.StatusNeutral, true)
	state := enabledLabel(sub.Enabled)
	stateStatus := theme.StatusSuccess
	if !sub.Enabled {
		stateStatus = theme.StatusMuted
	}
	field("Enabled", state, stateStatus, false)
	field("Unique nodes", strconv.FormatUint(uint64(sub.NodeCount), 10), theme.StatusNeutral, false)
	field("Shared nodes", strconv.FormatUint(uint64(sub.SharedNodeCount), 10), theme.StatusNeutral, false)
	field("Exclusive", strconv.FormatUint(uint64(sub.ExclusiveNodeCount()), 10), theme.StatusNeutral, false)
	field("Refresh", formatInterval(sub.RefreshInterval), theme.StatusNeutral, false)
	field("Fetch mode", fetchModeLabel(sub.FetchMode), theme.StatusNeutral, false)
	// The table shows only the compact real age. The detail row carries both the
	// compact age and the full timestamp; when the pane is narrow it wraps as a
	// stacked value instead of clipping the clock.
	field("Last attempt", formatWhen(sub.LastAttempt, p.now), theme.StatusNeutral, false)
	field("Last success", formatWhen(sub.LastSuccess, p.now), theme.StatusNeutral, false)
	nextStatus := theme.StatusNeutral
	next := formatNext(sub.NextRefresh, p.now)
	if !sub.Enabled {
		next = "paused (disabled)"
		nextStatus = theme.StatusMuted
	}
	field("Next refresh", next, nextStatus, false)
	field("Next at", formatStamp(sub.NextRefresh), theme.StatusMuted, false)

	if op, ok := p.refreshOperation(sub.ID); ok {
		progress := strings.ToLower(string(op.State))
		if op.Total > 0 {
			progress = fmt.Sprintf("%s %d/%d", strings.ToLower(string(op.State)), op.Completed, op.Total)
		}
		field("Operation", progress, theme.StatusInfo, false)
	}
	if p.stale || p.offline {
		field("Snapshot", staleLabel(p.stale, p.offline), theme.StatusWarning, true)
	}
	if sub.LastError != "" {
		errText := redactText(sub.LastError)
		if code := string(sub.LastErrorDetail.Code); code != "" && code != "NONE" && code != "UNSPECIFIED" {
			errText = code + ": " + errText
		}
		field("Last error", errText, theme.StatusDanger, true)
		if sub.LastSuccess != nil {
			field("Refresh state", "Refresh failed — using last valid snapshot", theme.StatusWarning, true)
		}
	} else {
		field("Last error", "None", theme.StatusMuted, false)
	}
	if !p.canEdit() {
		field("Edit", "Read-only — this daemon does not expose the subscription edit RPC.", theme.StatusMuted, true)
	}
	return strings.Join(fields, "\n")
}

// detailField renders one metadata row without truncating its label. Wide
// panes use an aligned label/value row; narrow detail panes stack the label
// above wrapped value lines so full labels and values remain readable.
func detailField(t theme.Theme, label, value string, status theme.Status, width int, wrap bool) string {
	label = components.SanitizeLine(label)
	value = components.SanitizeMultiline(value)
	width = max(8, width)
	const labelW = 12
	valueW := max(1, width-labelW-1)
	stacked := wrap || width < labelW+2 || components.CellWidth(value) > valueW
	if stacked {
		out := []string{components.FitLine(t.Styles.Label.Render(components.ClipTail(label, width, t.Symbols.Ellipsis)), width)}
		wrapped := components.Wrap(value, width)
		for _, line := range strings.Split(wrapped, "\n") {
			out = append(out, t.StatusStyle(status).Render(components.FitLine(line, width)))
		}
		return strings.Join(out, "\n")
	}
	left := components.FitLine(t.Styles.Label.Render(components.ClipTail(label, labelW, t.Symbols.Ellipsis)), labelW)
	right := t.StatusStyle(status).Render(components.Pad(value, valueW))
	return left + " " + right
}

func (p *page) detailFooter(sub viewmodel.SubscriptionView) string {
	t := p.deps.Theme
	if p.offline {
		return components.KeyHint(t, components.KeyHintSpec{Keys: "esc", Description: "back · daemon offline", Enabled: true})
	}
	hints := []string{
		components.KeyHint(t, components.KeyHintSpec{Keys: "e", Description: "edit", Enabled: p.canEdit()}),
		components.KeyHint(t, components.KeyHintSpec{Keys: "r", Description: "refresh", Enabled: true}),
		components.KeyHint(t, components.KeyHintSpec{Keys: "space", Description: toggleLabel(sub.Enabled), Enabled: true}),
		components.KeyHint(t, components.KeyHintSpec{Keys: "d", Description: "remove", Enabled: true}),
	}
	out := make([]string, 0, len(hints)+1)
	for _, h := range hints {
		if h != "" {
			out = append(out, h)
		}
	}
	out = append(out, components.KeyHint(t, components.KeyHintSpec{Keys: "esc", Description: "back", Enabled: true}))
	return strings.Join(out, "  ")
}

func (p *page) rows() []components.TableRow {
	rows := make([]components.TableRow, 0, len(p.subs))
	for _, sub := range p.subs {
		pending := p.refreshPending(sub.ID)
		state := enabledLabel(sub.Enabled)
		stateStatus := theme.StatusSuccess
		if !sub.Enabled {
			stateStatus = theme.StatusMuted
		}
		if pending {
			state = p.refreshStateLabel(sub.ID)
			stateStatus = theme.StatusWarning
		}
		refresh := formatAge(sub.LastSuccess, p.now)
		refreshStatus := theme.StatusNeutral
		if sub.LastSuccess == nil {
			refreshStatus = theme.StatusMuted
		}
		errCell := ""
		errStatus := theme.StatusNeutral
		if sub.LastError != "" {
			errCell = "failed"
			errStatus = theme.StatusDanger
		}
		rows = append(rows, components.TableRow{
			ID: sub.ID,
			Cells: []components.TableCell{
				{Text: displayName(sub), Muted: !sub.Enabled},
				{Text: state, Status: stateStatus},
				{Text: strconv.FormatUint(uint64(sub.NodeCount), 10), Align: layout.AlignRight},
				{Text: refresh, Align: layout.AlignRight, Status: refreshStatus, Muted: sub.LastSuccess == nil},
				{Text: errCell, Status: errStatus},
			},
			Disabled: !sub.Enabled,
			Pending:  pending,
		})
	}
	return rows
}

func (p *page) aggregateProgress() (int, int, bool) {
	completed, total := 0, 0
	count := 0
	for _, op := range p.operations {
		if op.Kind != viewmodel.OperationKindRefresh || !op.Running() || op.Total == 0 {
			continue
		}
		count++
		completed += int(op.Completed)
		total += int(op.Total)
	}
	if count == 0 || total == 0 {
		return 0, 0, false
	}
	return completed, total, true
}

func (p *page) refreshStateLabel(subID string) string {
	op, ok := p.refreshOperation(subID)
	if !ok {
		return "REFRESHING"
	}
	switch op.State {
	case viewmodel.OperationAccepted:
		return "QUEUED"
	case viewmodel.OperationRunning:
		return "REFRESHING"
	default:
		return strings.ToUpper(string(op.State))
	}
}

func (p *page) refreshPending(subID string) bool {
	_, ok := p.refreshOperation(subID)
	return ok
}

func (p *page) refreshOperation(subID string) (viewmodel.OperationView, bool) {
	for _, op := range p.operations {
		if op.Kind != viewmodel.OperationKindRefresh || !op.Running() {
			continue
		}
		if len(op.EntityIDs) == 0 {
			return op, true
		}
		for _, id := range op.EntityIDs {
			if id == subID {
				return op, true
			}
		}
	}
	return viewmodel.OperationView{}, false
}

func enabledLabel(enabled bool) string {
	if enabled {
		return "ENABLED"
	}
	return "DISABLED"
}

func toggleLabel(enabled bool) string {
	if enabled {
		return "disable"
	}
	return "enable"
}

func fetchModeLabel(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "direct", "":
		return "Direct"
	case "proxy", "through_proxy", "through-proxy":
		return "Through active proxy"
	default:
		return mode
	}
}

func staleLabel(stale, offline bool) string {
	switch {
	case offline:
		return "daemon unreachable — last known values"
	case stale:
		return "stream gap — waiting for resync"
	default:
		return "current"
	}
}
