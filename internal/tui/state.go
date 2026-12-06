package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/table"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

func nodeColumnLayout(width int) ([]table.Column, []string) {
	switch {
	case width >= 100:
		return []table.Column{
			{Title: "Name", Width: max(16, width-72)},
			{Title: "Source", Width: 12},
			{Title: "Protocol", Width: 12},
			{Title: "Health", Width: 9},
			{Title: "Ping", Width: 7},
			{Title: "Last", Width: 10},
			{Title: "Active", Width: 7},
		}, []string{"name", "source", "proto", "health", "ping", "last", "active"}
	case width >= 80:
		return []table.Column{
			{Title: "Name", Width: max(16, width-58)},
			{Title: "Source", Width: 10},
			{Title: "Protocol", Width: 11},
			{Title: "Health", Width: 9},
			{Title: "Ping", Width: 7},
			{Title: "Active", Width: 7},
		}, []string{"name", "source", "proto", "health", "ping", "active"}
	case width >= 60:
		return []table.Column{
			{Title: "Name", Width: max(14, width-45)},
			{Title: "Protocol", Width: 10},
			{Title: "Health", Width: 9},
			{Title: "Ping", Width: 7},
			{Title: "Active", Width: 7},
		}, []string{"name", "proto", "health", "ping", "active"}
	default:
		return []table.Column{
			{Title: "Name", Width: max(8, width-24)},
			{Title: "Health", Width: 9},
			{Title: "Ping", Width: 7},
		}, []string{"name", "health", "ping"}
	}
}

func nodeColumns(width int) []table.Column {
	cols, _ := nodeColumnLayout(width)
	return cols
}

func (m Model) nodeRow(n *kurclv1.NodeSummary, fields []string) table.Row {
	active := n.GetId() == m.activeNodeID()
	row := make(table.Row, 0, len(fields))
	for _, field := range fields {
		switch field {
		case "name":
			name := sanitizeLine(n.GetName())
			if name == "" {
				name = shortID(n.GetId())
			}
			if active && !containsField(fields, "active") {
				name = "*" + name
			}
			row = append(row, name)
		case "source":
			row = append(row, sourceNames(n.GetSourceIds(), m.subs))
		case "proto":
			row = append(row, protocolTransport(n))
		case "health":
			row = append(row, healthLabel(n.GetHealth()))
		case "ping":
			row = append(row, formatLatency(n.GetLatencyMs(), n.LatencyMs != nil))
		case "last":
			row = append(row, formatAge(n.GetLastChecked(), time.Now()))
		case "active":
			if active {
				row = append(row, "ACTIVE")
			} else {
				row = append(row, "")
			}
		}
	}
	return row
}

func containsField(fields []string, want string) bool {
	for _, f := range fields {
		if f == want {
			return true
		}
	}
	return false
}

func (m Model) filteredNodes() []*kurclv1.NodeSummary {
	filter := strings.ToLower(strings.TrimSpace(m.nodeFilter))
	out := make([]*kurclv1.NodeSummary, 0, len(m.nodes))
	for _, n := range m.nodes {
		if n == nil {
			continue
		}
		if filter != "" {
			haystack := strings.ToLower(strings.Join([]string{
				n.GetName(), n.GetId(), n.GetServer(), protocolTransport(n),
				healthLabel(n.GetHealth()), sourceNames(n.GetSourceIds(), m.subs),
			}, " "))
			if !strings.Contains(haystack, filter) {
				continue
			}
		}
		out = append(out, n)
	}
	activeID := m.activeNodeID()
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch m.nodeSort {
		case sortName:
			return lessName(a, b)
		case sortHealth:
			ra, rb := healthRank(a.GetHealth()), healthRank(b.GetHealth())
			if ra != rb {
				return ra < rb
			}
			return lessName(a, b)
		case sortLatency:
			la, oka := nodeLatency(a)
			lb, okb := nodeLatency(b)
			if oka != okb {
				return oka
			}
			if oka && la != lb {
				return la < lb
			}
			return lessName(a, b)
		case sortLastCheck:
			ta, oka := nodeTime(a)
			tb, okb := nodeTime(b)
			if oka != okb {
				return oka
			}
			if oka && !ta.Equal(tb) {
				return ta.After(tb)
			}
			return lessName(a, b)
		default:
			aa := a.GetId() == activeID
			ba := b.GetId() == activeID
			if aa != ba {
				return aa
			}
			return lessName(a, b)
		}
	})
	return out
}

func lessName(a, b *kurclv1.NodeSummary) bool {
	an := strings.ToLower(a.GetName())
	bn := strings.ToLower(b.GetName())
	if an == bn {
		return a.GetId() < b.GetId()
	}
	return an < bn
}

func nodeLatency(n *kurclv1.NodeSummary) (float64, bool) {
	if n.LatencyMs == nil || n.GetLatencyMs() <= 0 {
		return 0, false
	}
	return n.GetLatencyMs(), true
}

func nodeTime(n *kurclv1.NodeSummary) (time.Time, bool) {
	if n.GetLastChecked() == nil {
		return time.Time{}, false
	}
	return n.GetLastChecked().AsTime(), true
}

func (m *Model) rebuildNodeRows() {
	selected := m.selectedNodeID()
	nodes := m.filteredNodes()
	cols, fields := nodeColumnLayout(max(20, m.nodeTable.Width()))
	rows := make([]table.Row, 0, len(nodes))
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		rows = append(rows, m.nodeRow(n, fields))
		ids = append(ids, n.GetId())
	}
	m.nodeRows = ids
	m.nodeTable.SetColumns(cols)
	m.nodeTable.SetRows(rows)
	cursor := 0
	if selected != "" {
		for i, id := range ids {
			if id == selected {
				cursor = i
				break
			}
		}
	}
	if len(rows) == 0 {
		cursor = 0
	} else if cursor >= len(rows) {
		cursor = len(rows) - 1
	}
	m.nodeTable.SetCursor(cursor)
}

func subscriptionColumnLayout(width int) ([]table.Column, []string) {
	switch {
	case width >= 100:
		return []table.Column{
			{Title: "Name", Width: 18},
			{Title: "URL (redacted)", Width: max(20, width-80)},
			{Title: "Enabled", Width: 8},
			{Title: "Nodes", Width: 6},
			{Title: "Last Refresh", Width: 16},
			{Title: "Error", Width: 18},
		}, []string{"name", "url", "enabled", "nodes", "last", "error"}
	case width >= 80:
		return []table.Column{
			{Title: "Name", Width: 16},
			{Title: "URL (redacted)", Width: max(12, width-72)},
			{Title: "Enabled", Width: 8},
			{Title: "Nodes", Width: 6},
			{Title: "Last", Width: 14},
			{Title: "Error", Width: 14},
		}, []string{"name", "url", "enabled", "nodes", "last", "error"}
	case width >= 50:
		return []table.Column{
			{Title: "Name", Width: max(10, width-44)},
			{Title: "URL (redacted)", Width: 20},
			{Title: "Enabled", Width: 8},
			{Title: "Nodes", Width: 6},
		}, []string{"name", "url", "enabled", "nodes"}
	default:
		return []table.Column{
			{Title: "Name", Width: max(6, width-24)},
			{Title: "URL", Width: 10},
			{Title: "Enabled", Width: 8},
		}, []string{"name", "url", "enabled"}
	}
}

func subscriptionColumns(width int) []table.Column {
	cols, _ := subscriptionColumnLayout(width)
	return cols
}

func (m Model) subscriptionRow(s *kurclv1.Subscription, fields []string) table.Row {
	row := make(table.Row, 0, len(fields))
	for _, field := range fields {
		switch field {
		case "name":
			name := sanitizeLine(s.GetName())
			if name == "" {
				name = shortID(s.GetId())
			}
			row = append(row, name)
		case "url":
			row = append(row, sanitizeLine(s.GetRedactedUrl()))
		case "enabled":
			row = append(row, boolLabel(s.GetEnabled()))
		case "nodes":
			row = append(row, fmt.Sprintf("%d", s.GetNodeCount()))
		case "last":
			row = append(row, formatAge(s.GetLastRefresh(), time.Now()))
		case "error":
			row = append(row, sanitizeLine(s.GetLastError()))
		}
	}
	return row
}

func (m *Model) rebuildSubRows() {
	selected := m.selectedSubID()
	cols, fields := subscriptionColumnLayout(max(20, m.subTable.Width()))
	rows := make([]table.Row, 0, len(m.subs))
	ids := make([]string, 0, len(m.subs))
	for _, s := range m.subs {
		if s == nil {
			continue
		}
		rows = append(rows, m.subscriptionRow(s, fields))
		ids = append(ids, s.GetId())
	}
	m.subRows = ids
	m.subTable.SetColumns(cols)
	m.subTable.SetRows(rows)
	cursor := 0
	if selected != "" {
		for i, id := range ids {
			if id == selected {
				cursor = i
				break
			}
		}
	}
	if len(rows) == 0 {
		cursor = 0
	} else if cursor >= len(rows) {
		cursor = len(rows) - 1
	}
	m.subTable.SetCursor(cursor)
}

func (m *Model) pruneNodeDetails() {
	if len(m.nodeDetails) == 0 && len(m.nodeDetailErr) == 0 && len(m.nodeConnectivity) == 0 {
		return
	}
	keep := make(map[string]bool, len(m.nodes))
	for _, n := range m.nodes {
		if n != nil {
			keep[n.GetId()] = true
		}
	}
	for id := range m.nodeDetails {
		if !keep[id] {
			delete(m.nodeDetails, id)
		}
	}
	for id := range m.nodeDetailErr {
		if !keep[id] {
			delete(m.nodeDetailErr, id)
		}
	}
	for id := range m.nodeConnectivity {
		if !keep[id] {
			delete(m.nodeConnectivity, id)
		}
	}
	if m.detailNodeID != "" && !keep[m.detailNodeID] {
		m.detailNodeID = ""
		m.showDetail = false
	}
}

func (m *Model) syncActiveFlags() {
	id := ""
	if m.status != nil {
		// Status is authoritative: a nil/empty selection means no production
		// node (IDLE/DISCONNECTED/NO_AVAILABLE_NODES), not "keep the old flag".
		if sel := m.status.GetSelection(); sel != nil {
			id = sel.GetNodeId()
		}
	} else {
		for _, n := range m.nodes {
			if n != nil && n.GetActive() {
				id = n.GetId()
				break
			}
		}
	}
	for _, n := range m.nodes {
		if n != nil {
			n.Active = n.GetId() == id
		}
	}
}

func (m *Model) rebuildLogs() {
	lines := make([]string, 0, len(m.logs))
	search := strings.ToLower(strings.TrimSpace(m.logSearch))
	for _, entry := range m.logs {
		if entry == nil {
			continue
		}
		if m.logLevel != kurclv1.LogLevel_LOG_LEVEL_UNSPECIFIED && entry.GetLevel() < m.logLevel {
			continue
		}
		if m.logSource != "" && entry.GetSource() != m.logSource {
			continue
		}
		message := sanitizeMultiline(entry.GetMessage())
		source := sanitizeLine(entry.GetSource())
		if search != "" {
			var b strings.Builder
			b.WriteString(message)
			b.WriteByte(' ')
			b.WriteString(source)
			for k, v := range entry.GetFields() {
				b.WriteByte(' ')
				b.WriteString(sanitizeLine(k))
				b.WriteByte('=')
				b.WriteString(sanitizeLine(v))
			}
			if !strings.Contains(strings.ToLower(b.String()), search) {
				continue
			}
		}
		line := fmt.Sprintf("%s %-5s %-12s %s",
			formatClock(entry.GetAt()),
			logLevelLabel(entry.GetLevel()),
			trimForWidth(source, 12),
			message,
		)
		if len(entry.GetFields()) > 0 {
			keys := make([]string, 0, len(entry.GetFields()))
			for k := range entry.GetFields() {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var parts []string
			for _, k := range keys {
				parts = append(parts, sanitizeLine(k)+"="+sanitizeLine(entry.GetFields()[k]))
			}
			line += "  {" + strings.Join(parts, " ") + "}"
		}
		// Sanitize first, then apply trusted Lip Gloss styling.
		lines = append(lines, m.theme.logStyle(entry.GetLevel()).Render(line))
	}
	if len(lines) == 0 {
		if !m.capabilities.GetStreams().GetLogs() {
			lines = append(lines, "Log stream is not supported by the selected core.")
		} else if len(m.logs) == 0 {
			lines = append(lines, "No log entries received yet.")
		} else {
			lines = append(lines, "No log entries match the current filters.")
		}
	}
	m.logsViewport.SetContent(strings.Join(lines, "\n"))
	if m.logsFollow && !m.logsPaused {
		m.logsViewport.GotoBottom()
	}
}

func sortStrings(s []string) {
	sort.Strings(s)
}

func clipDetail(s string) string {
	const note = "\n… detail truncated by the TUI to keep memory bounded"
	if len(s) <= maxDetailBytes {
		return s
	}
	return s[:maxDetailBytes-len(note)] + note
}

func renderNodeDetail(d *kurclv1.NodeDetail, subs []*kurclv1.Subscription) string {
	if d == nil {
		return "No detail available."
	}
	var b strings.Builder
	s := d.GetSummary()
	if s != nil {
		name := s.GetName()
		if name == "" {
			name = shortID(s.GetId())
		}
		fmt.Fprintf(&b, "%s\n", name)
		fmt.Fprintf(&b, "id: %s\n", s.GetId())
		fmt.Fprintf(&b, "enabled: %s   health: %s   active: %s\n", boolLabel(s.GetEnabled()), healthLabel(s.GetHealth()), boolLabel(s.GetActive()))
		fmt.Fprintf(&b, "server: %s:%d\n", s.GetServer(), s.GetPort())
		fmt.Fprintf(&b, "protocol: %s   security: %s\n", protocolTransport(s), securityLabel(s.GetSecurity()))
		fmt.Fprintf(&b, "latency: %s   last check: %s\n", formatLatency(s.GetLatencyMs(), s.LatencyMs != nil), formatTimestamp(s.GetLastChecked()))
		fmt.Fprintf(&b, "source: %s\n", sourceNames(s.GetSourceIds(), subs))
		if s.GetHealthReason() != "" {
			fmt.Fprintf(&b, "health reason: %s\n", s.GetHealthReason())
		}
		for _, w := range s.GetWarnings() {
			fmt.Fprintf(&b, "warning: %s\n", w)
		}
		b.WriteByte('\n')
	}
	if c := d.GetConnection(); c != nil {
		b.WriteString("connection\n")
		fmt.Fprintf(&b, "  server: %s:%d\n", c.GetServer(), c.GetPort())
		fmt.Fprintf(&b, "  protocol/transport: %s/%s\n", protocolLabel(c.GetProtocol()), transportLabel(c.GetTransport()))
		fmt.Fprintf(&b, "  security: %s\n", securityLabel(c.GetSecurity()))
		if c.GetServerName() != "" {
			fmt.Fprintf(&b, "  server name: %s\n", c.GetServerName())
		}
		if len(c.GetAlpn()) > 0 {
			fmt.Fprintf(&b, "  alpn: %s\n", strings.Join(c.GetAlpn(), ", "))
		}
		if c.GetFingerprint() != "" {
			fmt.Fprintf(&b, "  fingerprint: %s\n", c.GetFingerprint())
		}
		if c.GetAllowInsecure() {
			b.WriteString("  warning: certificate verification is disabled\n")
		}
		if c.GetTransportHost() != "" || c.GetTransportPath() != "" || c.GetTransportMode() != "" {
			fmt.Fprintf(&b, "  transport host/path/mode: %s %s %s\n", c.GetTransportHost(), c.GetTransportPath(), c.GetTransportMode())
		}
		if c.GetTransportServiceName() != "" {
			fmt.Fprintf(&b, "  grpc service: %s\n", c.GetTransportServiceName())
		}
		if c.GetFlow() != "" {
			fmt.Fprintf(&b, "  flow: %s\n", c.GetFlow())
		}
		fmt.Fprintf(&b, "  udp associate: %s\n", boolLabel(c.GetUdp()))
		if c.GetRealityPublicKey() != "" {
			fmt.Fprintf(&b, "  reality public key: %s\n", c.GetRealityPublicKey())
		}
		if c.GetRealityShortId() != "" {
			fmt.Fprintf(&b, "  reality short id: %s\n", c.GetRealityShortId())
		}
		for _, w := range c.GetWarnings() {
			fmt.Fprintf(&b, "  warning: %s\n", w)
		}
		for _, h := range c.GetHeaders() {
			fmt.Fprintf(&b, "  header: %s=%s\n", h.GetName(), h.GetValue())
		}
		for _, kv := range c.GetProtocolOptions() {
			fmt.Fprintf(&b, "  option: %s=%s\n", kv.GetKey(), kv.GetValue())
		}
		b.WriteByte('\n')
	}
	if len(d.GetChecks()) == 0 {
		b.WriteString("checks: none recorded\n")
		return b.String()
	}
	b.WriteString("checks\n")
	for _, r := range d.GetChecks() {
		if r == nil {
			continue
		}
		progress := ""
		if r.GetInProgress() {
			progress = " (in progress)"
		}
		fmt.Fprintf(&b, "  %-8s %-10s %s%s\n", checkLabel(r.GetCheck()), healthLabel(r.GetState()), formatLatency(r.GetLatencyMs(), r.LatencyMs != nil), progress)
		fmt.Fprintf(&b, "    at: %s   status: %d   target: %s\n", formatTimestamp(r.GetAt()), r.GetStatusCode(), r.GetTarget())
		if r.GetSamplesTotal() > 0 {
			fmt.Fprintf(&b, "    samples: %d/%d failed\n", r.GetSamplesFailed(), r.GetSamplesTotal())
		}
		if r.GetErrorCategory() != "" || r.GetFailureReason() != "" {
			fmt.Fprintf(&b, "    error: %s %s\n", r.GetErrorCategory(), r.GetFailureReason())
		}
	}
	return b.String()
}
