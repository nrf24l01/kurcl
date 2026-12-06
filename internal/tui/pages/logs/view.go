package logs

import (
	"fmt"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// Resize is the only place the page's widgets receive dimensions. It always
// captures the visible-entry anchor before geometry changes, so height-only
// resizes keep a paused anchor and follow mode returns to the bottom.
func (m *Model) Resize(rect layout.Rect) {
	oldW := m.rect.W
	anchor := m.captureAnchor()
	m.rect = rect
	m.layout()
	if oldW != rect.W {
		// Wrapping changed; rebuild the line cache and restore the anchor.
		m.rebuilds++
		m.rebuildFromAnchor(anchor)
		return
	}
	// Same width: the cached lines are still valid. Only follow/anchor state
	// needs to react to the new viewport height.
	m.applyScroll(anchor)
}

// layout reserves the header, banner/search lines and the viewport. It never
// rebuilds content and never renders.
func (m *Model) layout() {
	r := m.rect
	m.headerRect = layout.Rect{}
	m.bannerRect = layout.Rect{}
	m.searchRect = layout.Rect{}
	if r.Empty() {
		m.viewport.SetWidth(0)
		m.viewport.SetHeight(0)
		return
	}
	y := r.Y
	headerH := 0
	if r.H >= 1 {
		m.headerRect = layout.Rect{X: r.X, Y: y, W: r.W, H: 1}
		headerH = 1
		y++
	}
	bannerH := 0
	if m.bannerVisible() && r.H-headerH >= 2 {
		m.bannerRect = layout.Rect{X: r.X, Y: y, W: r.W, H: 1}
		bannerH = 1
		y++
	}
	searchH := 0
	if r.H-headerH-bannerH >= 2 {
		m.searchRect = layout.Rect{X: r.X, Y: y, W: r.W, H: 1}
		searchH = 1
		y++
	}
	vpH := max(0, r.H-headerH-bannerH-searchH)
	m.viewport.SetWidth(max(0, r.W))
	m.viewport.SetHeight(vpH)
	// Height changes alone can leave a paused offset past the new bottom.
	m.viewport.SetYOffset(m.viewport.YOffset())
	m.search.SetWidth(max(1, r.W-2))
}

func (m *Model) bannerVisible() bool {
	if !m.loaded {
		return false
	}
	if m.rpcOffline || m.stale {
		return true
	}
	if m.stream.Support == viewmodel.SupportUnsupported {
		return true
	}
	switch m.stream.Availability {
	case viewmodel.AvailabilityReady, viewmodel.AvailabilityUnspecified, "":
	default:
		return true
	}
	return m.entryGaps > 0 || m.history.Dropped > 0
}

func (m *Model) bannerLine() (string, theme.Status) {
	var parts []string
	status := theme.StatusWarning
	if m.rpcOffline {
		parts = append(parts, "RPC reconnecting")
		status = theme.StatusDanger
	} else if m.stale {
		parts = append(parts, "log stream stale")
	}
	if m.stream.Support == viewmodel.SupportUnsupported {
		parts = append(parts, "stream unsupported by adapter")
		status = theme.StatusDanger
	} else {
		switch m.stream.Availability {
		case viewmodel.AvailabilityStopped, viewmodel.AvailabilityBlocked,
			viewmodel.AvailabilityError, viewmodel.AvailabilityUnknown:
			parts = append(parts, "stream "+string(m.stream.Availability))
			if m.stream.Availability == viewmodel.AvailabilityError {
				status = theme.StatusDanger
			}
		}
	}
	if r := reasonText(m.stream.Reason); r != "" && (m.rpcOffline || m.stale || m.stream.Reason.Code != viewmodel.ReasonNone) {
		parts = append(parts, r)
	}
	if t := formatClockPtr(m.lastReceived); t != "" {
		parts = append(parts, "last received "+t)
	}
	if m.entryGaps > 0 {
		parts = append(parts, fmt.Sprintf("gaps %d", m.entryGaps))
	}
	if m.history.Dropped > 0 {
		parts = append(parts, fmt.Sprintf("dropped %d", m.history.Dropped))
	}
	if len(parts) == 0 {
		return "", theme.StatusMuted
	}
	return "! " + strings.Join(parts, " · "), status
}

func (m *Model) retainedLabel() string {
	if m.history.Retained > 0 {
		return fmt.Sprintf("%d retained", m.history.Retained)
	}
	if n := len(m.entries); n > 0 {
		return fmt.Sprintf("%d retained", n)
	}
	if m.history.Capacity == 0 && m.history.LastSequence == 0 && m.loaded {
		return "live"
	}
	return "live"
}

func (m *Model) headerLine() string {
	src := m.filterSource
	if src == "" {
		src = sourceAll
	}
	srcLabel := titleSource(src)
	lev := levelLabel(m.filterLevel) + "+"
	follow := "FOLLOW"
	if m.paused {
		follow = fmt.Sprintf("PAUSED · %d NEW", m.newCount)
	}
	detail := fmt.Sprintf("Source [%s]   Level [%s]   %s", srcLabel, lev, follow)
	return components.SectionHeader(m.theme, components.SectionHeaderSpec{
		Width:   m.rect.W,
		Title:   "Logs",
		Detail:  detail,
		Right:   m.retainedLabel(),
		Focused: m.focus == keymap.FocusPrimary,
	})
}

func (m *Model) searchLine() string {
	if m.searching {
		return components.FitLine(m.search.View(), m.rect.W)
	}
	if q := strings.TrimSpace(m.searchQuery); q != "" {
		return components.FitLine(m.theme.Styles.Muted.Render("Search: \""+components.SanitizeLine(q)+"\"  · / edit"), m.rect.W)
	}
	hint := "Search: / filter messages"
	if m.rect.W < 44 {
		hint = "/ search"
	}
	return components.FitLine(m.theme.Styles.Muted.Render(hint), m.rect.W)
}

func (m *Model) emptyView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	noHistory := len(m.entries) == 0 && m.history.Capacity == 0 && m.history.LastSequence == 0
	title := "Waiting for daemon log entries"
	message := "Daemon logs are independent of the proxy core."
	status := theme.StatusMuted
	hint := "journal fallback: journalctl --user -u kurcld.service -f"

	switch {
	case !m.loaded:
		title = "Waiting for the first snapshot"
		message = "The daemon has not returned a log projection yet."
	case m.rpcOffline:
		title = "Disconnected from daemon"
		message = "Reconnecting automatically. Retained entries remain visible when available."
		status = theme.StatusDanger
	case m.stream.Support == viewmodel.SupportUnsupported:
		title = "Log stream unsupported by adapter"
		message = "Support: UNSUPPORTED. " + reasonText(m.stream.Reason)
		status = theme.StatusDanger
	case m.sourceUnavailable():
		title = "Core logs unavailable"
		message = "Daemon logs remain available independently of the core. Source: " + m.filterSource
		if r := m.sourceReason(); r != "" {
			message += " · " + r
		}
		status = theme.StatusWarning
		hint = "Press f and choose All or Daemon; daemon logs do not require a running core."
	case m.stream.Availability == viewmodel.AvailabilityError:
		title = "Log stream error"
		message = "Availability: ERROR. " + reasonText(m.stream.Reason)
		status = theme.StatusDanger
	case m.stream.Availability == viewmodel.AvailabilityStopped || m.stream.Availability == viewmodel.AvailabilityBlocked:
		title = "Log stream unavailable"
		message = "Availability: " + string(m.stream.Availability) + ". " + reasonText(m.stream.Reason)
		status = theme.StatusWarning
	case m.stream.Availability == viewmodel.AvailabilityUnknown:
		title = "Log stream availability unknown"
		message = "The adapter did not report operational state. " + reasonText(m.stream.Reason)
		status = theme.StatusMuted
	case noHistory:
		title = "Live logs from now"
		message = "No retained history was available from the daemon. New entries appear as they arrive."
		status = theme.StatusInfo
	case m.filterActive():
		title = "No entries match the current filters"
		message = fmt.Sprintf("%d retained · source %s · level %s+", len(m.entries), m.filterSource, levelLabel(m.filterLevel))
		status = theme.StatusMuted
		hint = "Press / to search, f for source, l for level."
	}
	if noHistory && !strings.Contains(strings.ToLower(message), "live logs from now") {
		message += " Live logs from now."
	}
	if height >= 4 && hint != "" {
		message += "\n\n" + hint
	}
	return components.EmptyState(m.theme, components.EmptyStateSpec{
		Rect:    layout.Rect{X: 0, Y: 0, W: width, H: height},
		Title:   title,
		Message: message,
		Status:  status,
	})
}

func (m *Model) filterActive() bool {
	return m.filterSource != sourceAll || strings.TrimSpace(m.searchQuery) != "" || m.filterLevel != viewmodel.LogLevelInfo
}

func (m *Model) sourceUnavailable() bool {
	if m.filterSource == sourceAll || m.filterSource == sourceDaemon || m.filterSource == "" {
		return false
	}
	for _, s := range m.sources {
		if normalizeSource(s.Source) != m.filterSource {
			continue
		}
		if s.Status.Support == viewmodel.SupportUnsupported {
			return true
		}
		switch s.Status.Availability {
		case viewmodel.AvailabilityReady, viewmodel.AvailabilityUnspecified, "":
			return false
		default:
			return true
		}
	}
	return false
}

func (m *Model) sourceReason() string {
	for _, s := range m.sources {
		if normalizeSource(s.Source) != m.filterSource {
			continue
		}
		if r := reasonText(s.Status.Reason); r != "" {
			return r
		}
		if s.Status.Availability != "" {
			return string(s.Status.Availability)
		}
	}
	return ""
}

func reasonText(r viewmodel.Reason) string {
	code := strings.TrimSpace(string(r.Code))
	msg := cleanLine(r.Message)
	switch {
	case code != "" && code != "NONE" && msg != "":
		return code + ": " + msg
	case code != "" && code != "NONE":
		return code
	default:
		return msg
	}
}

func formatClockPtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Local().Format("15:04:05")
}

// View renders exactly rect.W x rect.H display cells. It is pure: all sorting,
// filtering and wrapping happened in Update/SetSnapshot/Resize.
func (m *Model) View(rect layout.Rect) string {
	if rect.Empty() {
		return ""
	}
	lines := make([]string, 0, rect.H)
	if !m.headerRect.Empty() {
		lines = append(lines, m.headerLine())
	}
	if !m.bannerRect.Empty() {
		text, status := m.bannerLine()
		lines = append(lines, components.FitLine(m.theme.StatusStyle(status).Render(components.SanitizeLine(text)), rect.W))
	}
	if !m.searchRect.Empty() {
		lines = append(lines, m.searchLine())
	}
	vpH := rect.H - len(lines)
	if vpH > 0 {
		if len(m.filtered) == 0 {
			lines = append(lines, strings.Split(m.emptyView(rect.W, vpH), "\n")...)
		} else {
			lines = append(lines, strings.Split(m.viewport.View(), "\n")...)
		}
	}
	// If no layout happened yet (or the rect changed without Resize), render a
	// safe summary rather than a negative-height widget.
	if len(lines) == 0 {
		lines = append(lines, components.FitLine(m.headerLine(), rect.W))
	}
	return components.FitBlock(strings.Join(lines, "\n"), rect.W, rect.H)
}
