package nodes

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/format"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

func (m *Model) detailPanel(rect layout.Rect) string {
	id := m.table.SelectedID()
	d, ok := m.snap.Detail(id)
	if !ok || id == "" {
		msg := "Select a node to inspect its redacted connection details, eligibility and check results."
		if m.wide() {
			msg = "This node's detail is loading. " + msg
		}
		return components.EmptyState(m.th, components.EmptyStateSpec{
			Rect: rect, Title: "Node details", Message: msg, Status: theme.StatusMuted,
		})
	}
	name := d.Summary.Name
	if strings.TrimSpace(name) == "" {
		name = components.TruncateMiddle(d.Summary.ID, 24)
	}
	footer := "D DIRECT diagnostic"
	if !m.wide() {
		footer = "Esc back · D DIRECT diagnostic"
	}
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect:     rect,
		Title:    "Node details · " + components.SanitizeLine(name),
		Body:     m.detail.View(),
		Footer:   footer,
		Focused:  m.focus == keymap.FocusDetail,
		PaddingH: 1,
	})
}

func (m *Model) setDetailContent(id string) {
	d, ok := m.snap.Detail(id)
	if !ok {
		return
	}
	w := max(20, m.detail.Width())
	m.detail.SetContent(m.detailText(d, w))
}

func (m *Model) detailText(d viewmodel.NodeDetailView, width int) string {
	n := d.Summary
	var b strings.Builder
	field := func(label, value string, status theme.Status) {
		if strings.TrimSpace(value) == "" {
			value = format.Dash
		}
		b.WriteString(components.DetailField(m.th, components.DetailFieldSpec{
			Label: label, Value: value, Width: width, LabelWidth: 14, Status: status, Wrap: true,
		}))
		b.WriteByte('\n')
	}
	name := n.Name
	if strings.TrimSpace(name) == "" {
		name = components.TruncateMiddle(n.ID, 24)
	}
	b.WriteString(m.th.Styles.Title.Render(components.SanitizeLine(name)))
	b.WriteByte('\n')
	if n.Active {
		b.WriteString(m.th.Styles.Success.Render(m.th.Symbols.Active+" ACTIVE") + "  ")
	}
	state, status, _ := nodeState(n)
	b.WriteString(m.th.StatusStyle(status).Render(state))
	b.WriteByte('\n')
	b.WriteByte('\n')

	field("Stable ID", components.TruncateMiddle(n.ID, max(8, width-16)), theme.StatusMuted)
	field("Issuer", m.sourceLabel(n.SourceIDs), theme.StatusNeutral)
	field("Endpoint", n.Server+":"+fmt.Sprint(n.Port), theme.StatusNeutral)
	field("Protocol", format.ProtocolTransport(n.Protocol, n.Transport), theme.StatusNeutral)
	field("Security", format.SecurityLabel(n.Security), securityStatus(n.Security))
	field("Admin", enabledLabel(n.Enabled), adminStatus(n.Enabled))
	if n.BalancedMember {
		field("Balanced member", "yes — round-robin member", theme.StatusSuccess)
	}
	if n.Pinned {
		field("Pinned", "yes — persistent single-mode pin", theme.StatusSuccess)
	}
	if !n.BalancedMember && !n.Pinned {
		field("Routing role", "not a member or pin", theme.StatusMuted)
	}
	elig := format.EligibilityLabel(n.Eligibility)
	if r := format.ReasonText(n.EligibilityReason); r != "" {
		elig += " — " + r
	}
	field("Eligibility", elig, eligibilityStatus(n.Eligibility))
	field("Load state", format.LoadLabel(n.LoadState), loadStatus(n.LoadState))
	if n.CompatibilitySupport != viewmodel.SupportUnspecified {
		compat := string(n.CompatibilitySupport)
		if r := format.ReasonText(n.CompatibilityReason); r != "" {
			compat += " — " + r
		}
		field("Compat", compat, compatStatus(n.CompatibilitySupport))
	}
	field("Health", format.HealthLabel(n.Health), healthStatus(n.Health))
	field("Latency", format.Latency(n.LatencyMS), theme.StatusNeutral)
	field("Checked", format.Age(n.LastChecked, m.now()), theme.StatusMuted)
	if n.CooldownUntil != nil {
		field("Cooldown", "until "+format.Time(n.CooldownUntil), theme.StatusWarning)
	}
	if n.HealthReason != "" {
		field("Health why", n.HealthReason, theme.StatusWarning)
	}

	if len(d.Checks) > 0 {
		b.WriteByte('\n')
		b.WriteString(m.th.Styles.Section.Render("Checks"))
		b.WriteByte('\n')
		for _, c := range d.Checks {
			line := format.CheckKindLabel(c.Kind) + "  " + format.CheckOutcomeLabel(c.Outcome)
			if c.LatencyMS != nil && c.Outcome == viewmodel.CheckOutcomePass {
				line += "  " + format.Latency(c.LatencyMS)
			}
			if c.At != nil {
				line += "  " + format.Age(c.At, m.now())
			}
			if c.Stale {
				line += "  (stale)"
			}
			b.WriteString(m.th.StatusStyle(checkStatus(c.Outcome)).Render(line))
			b.WriteByte('\n')
			if reason := format.ReasonText(c.Failure); reason != "" {
				b.WriteString(components.DetailField(m.th, components.DetailFieldSpec{
					Label: "Reason", Value: reason, Width: width, LabelWidth: 14, Status: checkStatus(c.Outcome), Wrap: true,
				}))
				b.WriteByte('\n')
			}
			if c.ExpectedStatus > 0 {
				b.WriteString(m.th.Styles.Muted.Render(fmt.Sprintf("  expected HTTP %d", c.ExpectedStatus)))
				b.WriteByte('\n')
			}
		}
	} else if n.Tested {
		b.WriteByte('\n')
		b.WriteString(m.th.Styles.Muted.Render("Checks reported no per-check rows."))
		b.WriteByte('\n')
	} else {
		b.WriteByte('\n')
		b.WriteString(m.th.Styles.Muted.Render("Not tested — no probe has run for this node."))
		b.WriteByte('\n')
	}

	if c := d.Connection; c.Protocol != viewmodel.ProtocolUnspecified || c.Server != "" {
		b.WriteByte('\n')
		b.WriteString(m.th.Styles.Section.Render("Connection (redacted)"))
		b.WriteByte('\n')
		field("Server name", c.ServerName, theme.StatusNeutral)
		if len(c.ALPN) > 0 {
			field("ALPN", strings.Join(c.ALPN, ", "), theme.StatusNeutral)
		}
		field("Mode", c.TransportMode, theme.StatusNeutral)
		field("gRPC service", c.TransportServiceName, theme.StatusNeutral)
		field("Flow", c.Flow, theme.StatusNeutral)
		field("UDP", format.BoolYesNo(c.UDP), theme.StatusNeutral)
		field("Fingerprint", c.Fingerprint, theme.StatusMuted)
		if c.AllowInsecure {
			field("TLS verify", "DISABLED — provider requested insecure mode", theme.StatusDanger)
		}
		for _, w := range c.Warnings {
			b.WriteString(m.th.Styles.Warning.Render("! "+components.SanitizeLine(w)) + "\n")
		}
	}

	warnings := make([]string, 0, len(n.Warnings))
	for _, w := range n.Warnings {
		if strings.TrimSpace(w) != "" {
			warnings = append(warnings, w)
		}
	}
	if len(warnings) > 0 {
		b.WriteByte('\n')
		b.WriteString(m.th.Styles.Section.Render("Warnings"))
		b.WriteByte('\n')
		for _, w := range warnings {
			b.WriteString(m.th.Styles.Warning.Render("! "+components.SanitizeLine(w)) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *Model) sourceLabel(ids []string) string {
	if len(ids) == 0 {
		return "manual import"
	}
	return sourceNames(ids, m.snap.Subs)
}

func healthStatus(h viewmodel.Health) theme.Status {
	switch h {
	case viewmodel.HealthHealthy:
		return theme.StatusSuccess
	case viewmodel.HealthDegraded:
		return theme.StatusWarning
	case viewmodel.HealthUnhealthy:
		return theme.StatusDanger
	}
	return theme.StatusMuted
}

func eligibilityStatus(e viewmodel.Eligibility) theme.Status {
	switch e {
	case viewmodel.EligibilityEligible:
		return theme.StatusSuccess
	case viewmodel.EligibilityIncompatible, viewmodel.EligibilityBlocked, viewmodel.EligibilityCapacity:
		return theme.StatusWarning
	case viewmodel.EligibilityDisabled:
		return theme.StatusMuted
	}
	return theme.StatusNeutral
}

func loadStatus(l viewmodel.LoadState) theme.Status {
	switch l {
	case viewmodel.LoadStateLoaded:
		return theme.StatusSuccess
	case viewmodel.LoadStateNotLoaded:
		return theme.StatusWarning
	}
	return theme.StatusMuted
}

func compatStatus(s viewmodel.CapabilitySupport) theme.Status {
	switch s {
	case viewmodel.SupportSupported:
		return theme.StatusSuccess
	case viewmodel.SupportUnsupported:
		return theme.StatusDanger
	case viewmodel.SupportUnknown:
		return theme.StatusWarning
	}
	return theme.StatusMuted
}

func securityStatus(s viewmodel.Security) theme.Status {
	switch s {
	case viewmodel.SecurityTLS, viewmodel.SecurityReality:
		return theme.StatusSuccess
	case viewmodel.SecurityNone:
		return theme.StatusWarning
	}
	return theme.StatusMuted
}

func adminStatus(enabled bool) theme.Status {
	if enabled {
		return theme.StatusSuccess
	}
	return theme.StatusMuted
}

func enabledLabel(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func checkStatus(o viewmodel.CheckOutcome) theme.Status {
	switch o {
	case viewmodel.CheckOutcomePass:
		return theme.StatusSuccess
	case viewmodel.CheckOutcomeFail:
		return theme.StatusDanger
	case viewmodel.CheckOutcomeChecking, viewmodel.CheckOutcomeStale:
		return theme.StatusWarning
	case viewmodel.CheckOutcomeUnsupported, viewmodel.CheckOutcomeUnavailable:
		return theme.StatusWarning
	}
	return theme.StatusMuted
}

// --- filter/sort menu -------------------------------------------------------

type menuItem struct {
	label  string
	action tea.Msg
}

type menuModal struct {
	th     theme.Theme
	title  string
	items  []menuItem
	cursor int
	closed bool
}

func newMenu(th theme.Theme, title string, items []menuItem, cursor int) *menuModal {
	if cursor < 0 || cursor >= len(items) {
		cursor = 0
	}
	return &menuModal{th: th, title: title, items: items, cursor: cursor}
}

func (mm *menuModal) Kind() keymap.ModalKind { return keymap.ModalTextDetail }

func (mm *menuModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return mm, nil
	}
	switch key.String() {
	case "esc", "q":
		mm.closed = true
	case "up", "k":
		mm.cursor = max(0, mm.cursor-1)
	case "down", "j":
		mm.cursor = min(len(mm.items)-1, mm.cursor+1)
	case "enter":
		if len(mm.items) == 0 {
			mm.closed = true
			return mm, nil
		}
		action := mm.items[mm.cursor].action
		mm.closed = true
		return mm, func() tea.Msg { return action }
	}
	return mm, nil
}

func (mm *menuModal) View(width, height int) string {
	lines := make([]string, 0, len(mm.items))
	for i, item := range mm.items {
		marker := "  "
		style := mm.th.Styles.Value
		if i == mm.cursor {
			marker = mm.th.Symbols.Focus + " "
			style = mm.th.Styles.Accent
		}
		lines = append(lines, style.Render(marker+components.SanitizeLine(item.label)))
	}
	body := components.ScrollBlock(strings.Join(lines, "\n"), max(1, width-2), max(0, height-2), 0)
	return components.BoundedPanel(mm.th, components.PanelSpec{
		Rect: layout.Rect{W: width, H: height}, Title: mm.title, Body: body,
		Focused: true, PaddingH: 1, Footer: "↑↓ move · Enter choose · Esc cancel",
	})
}

func (mm *menuModal) Resize(int, int) {}
func (mm *menuModal) DesiredSize(termW, termH int) (int, int, bool) {
	h := min(len(mm.items)+5, max(8, termH-6))
	w := min(48, max(30, termW-8))
	return w, h, termW < 60 || termH < 18
}
func (mm *menuModal) Closed() bool              { return mm.closed }
func (mm *menuModal) Result() tea.Msg           { return nil }
func (mm *menuModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (mm *menuModal) Destructive() bool         { return false }
func (mm *menuModal) Reset()                    {}

// --- add manual URI modal ---------------------------------------------------

type uriModal struct {
	th     theme.Theme
	input  textinput.Model
	err    string
	closed bool
}

func newURIModal(th theme.Theme) *uriModal {
	ti := textinput.New()
	ti.Placeholder = "vless://…"
	ti.EchoMode = textinput.EchoPassword
	ti.CharLimit = 4096
	ti.Focus()
	return &uriModal{th: th, input: ti}
}

func (u *uriModal) Kind() keymap.ModalKind { return keymap.ModalTextDetail }

func (u *uriModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		var cmd tea.Cmd
		u.input, cmd = u.input.Update(msg)
		return u, cmd
	}
	switch key.String() {
	case "esc":
		u.Reset()
		u.closed = true
		return u, nil
	case "ctrl+r":
		if u.input.EchoMode == textinput.EchoPassword {
			u.input.EchoMode = textinput.EchoNormal
		} else {
			u.input.EchoMode = textinput.EchoPassword
		}
		return u, nil
	case "enter":
		value := strings.TrimSpace(u.input.Value())
		if value == "" {
			u.err = "Enter a proxy URI first."
			return u, nil
		}
		if !strings.Contains(value, "://") {
			u.err = "That does not look like a proxy URI."
			return u, nil
		}
		u.input.SetValue("")
		u.closed = true
		return u, func() tea.Msg { return pages.AddNode{URI: value} }
	}
	var cmd tea.Cmd
	u.input, cmd = u.input.Update(msg)
	u.err = ""
	return u, cmd
}

func (u *uriModal) View(width, height int) string {
	lines := []string{
		u.th.Styles.FieldLabel.Render("Proxy URI (masked)"),
		components.Pad(u.input.View(), max(1, width-4)),
		"",
		u.th.Styles.Muted.Render("Ctrl+R reveal · Enter import · Esc cancel"),
	}
	if u.err != "" {
		lines = append(lines, u.th.Styles.Danger.Render(u.err))
	}
	return components.BoundedPanel(u.th, components.PanelSpec{
		Rect: layout.Rect{W: width, H: height}, Title: "Add node", Body: strings.Join(lines, "\n"),
		Focused: true, PaddingH: 1, Footer: "Credentials are never logged.",
	})
}

func (u *uriModal) Resize(int, int) {}
func (u *uriModal) DesiredSize(termW, termH int) (int, int, bool) {
	return min(64, max(36, termW-8)), min(11, max(9, termH-4)), termW < 60 || termH < 18
}
func (u *uriModal) Closed() bool              { return u.closed }
func (u *uriModal) Result() tea.Msg           { return nil }
func (u *uriModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (u *uriModal) Destructive() bool         { return false }
func (u *uriModal) Reset()                    { u.input.SetValue(""); u.err = "" }
