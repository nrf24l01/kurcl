package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/pkg/client"
)

// Direct endpoint/SNI diagnostics are deliberately independent of proxy health,
// production selection and the core lifecycle. They stream the daemon's
// sanitized actual curl transcript; the TUI never invents a network result.
const (
	// maxDiagnosticTranscriptBytes bounds retained transcript text. The summary,
	// viewport and panel overhead are fixed-size and small.
	maxDiagnosticTranscriptBytes = 32 * 1024
	// maxDiagnosticTranscriptLines additionally bounds per-line overhead.
	maxDiagnosticTranscriptLines = 1024
	// maxDiagnosticAddressBytes bounds the sanitized address retained per
	// transcript line so repeated oversized addresses cannot grow memory beyond
	// the transcript cap plus fixed overhead. 255 bytes fits an IPv6 literal
	// with a scope/zone or a maximum-length DNS name.
	maxDiagnosticAddressBytes = 255
)

// errDiagnosticUnsupported is the explicit typed reason for a legacy client or
// daemon that cannot open the diagnostic stream.
var errDiagnosticUnsupported = errors.New("endpoint diagnostics are not supported by this client/daemon")

// diagnosticRun is the root-owned lifecycle for one diagnostic stream.
type diagnosticRun struct {
	id     uint64
	nodeID string
	cancel context.CancelFunc
	stream DiagnosticStream
	active bool
}

func openDiagnosticCmd(ctx context.Context, c Client, id uint64, nodeID string) tea.Cmd {
	return func() tea.Msg {
		api, ok := c.(client.EndpointDiagnosticAPI)
		if !ok {
			return diagnosticOpenMsg{id: id, nodeID: nodeID, err: errDiagnosticUnsupported}
		}
		stream, err := api.DiagnoseEndpoint(ctx, &kurclv1.DiagnoseEndpointRequest{NodeId: nodeID})
		return diagnosticOpenMsg{id: id, nodeID: nodeID, stream: stream, err: err}
	}
}

func recvDiagnosticCmd(id uint64, stream DiagnosticStream) tea.Cmd {
	return func() tea.Msg {
		event, err := stream.Recv()
		return diagnosticEventMsg{id: id, stream: stream, event: event, err: err}
	}
}

func (m *Model) startDiagnostic(nodeID string) tea.Cmd {
	if nodeID == "" {
		return nil
	}
	if len(m.modals) > 0 {
		return m.notify("Close the current dialog first", "diagnostics open in their own dialog", theme.StatusWarning)
	}
	name := nodeID
	for _, n := range m.snap.Nodes {
		if n.ID == nodeID {
			if strings.TrimSpace(n.Name) != "" {
				name = n.Name
			}
			break
		}
	}
	m.cancelActiveDiagnostic()
	ctx, cancel := context.WithCancel(m.ctx)
	m.diagSeq++
	id := m.diagSeq
	m.diag = diagnosticRun{id: id, nodeID: nodeID, cancel: cancel, active: true}
	m.pushModal(newDiagnosticModal(m.theme, m.keys, id, nodeID, name))
	return openDiagnosticCmd(ctx, m.client, id, nodeID)
}

func (m *Model) handleDiagnosticOpen(msg diagnosticOpenMsg) tea.Cmd {
	if !m.diag.active || msg.id != m.diag.id {
		// A late open after close/replacement must release its stream and never
		// reopen a dialog or attach to another node.
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return nil
	}
	dm := m.diagnosticModal(msg.id)
	if msg.err != nil {
		// A production client returns either a stream or an error, but never
		// rely on that: release any stream that arrived alongside the error.
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		if dm != nil {
			dm.setUnavailable(msg.err)
		}
		m.finishDiagnostic(msg.id)
		return nil
	}
	if msg.stream == nil {
		if dm != nil {
			dm.setUnavailable(errors.New("daemon returned no diagnostic stream"))
		}
		m.finishDiagnostic(msg.id)
		return nil
	}
	m.diag.stream = msg.stream
	return recvDiagnosticCmd(msg.id, msg.stream)
}

func (m *Model) handleDiagnosticEvent(msg diagnosticEventMsg) tea.Cmd {
	if !m.diag.active || msg.id != m.diag.id {
		if msg.stream != nil && msg.stream != m.diag.stream {
			_ = msg.stream.Close()
		}
		return nil
	}
	dm := m.diagnosticModal(msg.id)
	if msg.err != nil {
		if dm != nil {
			dm.finishStream(msg.err)
		}
		m.finishDiagnostic(msg.id)
		return nil
	}
	if msg.stream == nil {
		if dm != nil {
			dm.finishStream(errors.New("diagnostic stream is nil"))
		}
		m.finishDiagnostic(msg.id)
		return nil
	}
	if dm != nil {
		dm.applyEvent(msg.event)
	}
	if msg.event != nil && msg.event.GetFinal() != nil {
		// The final result is always last; release the stream without waiting
		// for a redundant receive.
		m.finishDiagnostic(msg.id)
		return nil
	}
	return recvDiagnosticCmd(msg.id, msg.stream)
}

func (m *Model) finishDiagnostic(id uint64) {
	if id == 0 || id != m.diag.id {
		return
	}
	if m.diag.cancel != nil {
		m.diag.cancel()
	}
	if m.diag.stream != nil {
		_ = m.diag.stream.Close()
	}
	m.diag.stream = nil
	m.diag.cancel = nil
	m.diag.active = false
}

func (m *Model) cancelDiagnostic(id uint64) { m.finishDiagnostic(id) }

func (m *Model) cancelActiveDiagnostic() {
	if m.diag.active {
		m.finishDiagnostic(m.diag.id)
	}
}

func (m *Model) diagnosticModal(id uint64) *diagnosticModal {
	for i := len(m.modals) - 1; i >= 0; i-- {
		if dm, ok := m.modals[i].(*diagnosticModal); ok && dm.id == id {
			return dm
		}
	}
	return nil
}

// --- modal -----------------------------------------------------------------

type diagnosticLine struct {
	scheme  kurclv1.EndpointDiagnosticScheme
	stage   kurclv1.EndpointDiagnosticStage
	address string
	port    uint32
	elapsed time.Duration
	text    string
	status  *int32
}

type diagnosticModal struct {
	id       uint64
	nodeID   string
	nodeName string
	th       theme.Theme
	keys     keymap.KeyMap

	vp         viewport.Model
	width      int
	height     int
	transcript int

	lines           []diagnosticLine
	transcriptBytes int
	final           *kurclv1.EndpointDiagnosticResult
	running         bool
	ended           bool
	canceled        bool
	timedOut        bool
	unavailable     bool
	unavailableWhy  string
	streamErr       string
	closed          bool
}

func newDiagnosticModal(th theme.Theme, keys keymap.KeyMap, id uint64, nodeID, name string) *diagnosticModal {
	vp := viewport.New(viewport.WithWidth(1), viewport.WithHeight(1))
	vp.SoftWrap = true
	vp.KeyMap = keys.ViewportKeyMap()
	// Node name/ID come from subscriptions and are untrusted. Sanitize once at
	// assignment so every render path (summary, title, truncation) sees inert
	// text; trusted Lip Gloss styling is applied afterwards.
	name = components.SanitizeLine(name)
	nodeID = components.SanitizeLine(nodeID)
	if strings.TrimSpace(name) == "" {
		name = nodeID
	}
	return &diagnosticModal{
		id: id, nodeID: nodeID, nodeName: name, th: th, keys: keys,
		vp: vp, running: true,
	}
}

func (m *diagnosticModal) Kind() keymap.ModalKind { return keymap.ModalDiagnostic }

func (m *diagnosticModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		if m.keys.Matches(key, keymap.ActionBack) || key.String() == "esc" {
			m.closed = true
			return m, nil
		}
		if m.keys.Matches(key, keymap.ActionTop) {
			m.vp.GotoTop()
			return m, nil
		}
		if m.keys.Matches(key, keymap.ActionBottom) {
			m.vp.GotoBottom()
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)
	return m, cmd
}

func (m *diagnosticModal) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	inner := components.PanelInner(layout.Rect{W: width, H: height}, 1, 0, false)
	bodyH := max(0, inner.H-2)
	summaryH := min(m.summaryLineCount(inner.W), max(0, bodyH-1))
	summary := components.WrapBlockTail(strings.Join(m.summaryLines(inner.W), "\n"), max(1, inner.W), summaryH, 0, m.th.Symbols.Ellipsis)
	body := summary
	if bodyH-summaryH > 0 {
		body += "\n" + m.vp.View()
	}
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect:     layout.Rect{W: width, H: height},
		Title:    "Endpoint diagnostic · " + components.SanitizeLine(m.nodeName),
		Body:     body,
		Footer:   "TLS=system CA · REALITY/pins/ALPN untested · Esc cancel/close · ↑↓ scroll",
		Focused:  true,
		PaddingH: 1,
	})
}

func (m *diagnosticModal) Resize(width, height int) {
	m.width, m.height = width, height
	inner := components.PanelInner(layout.Rect{W: width, H: height}, 1, 0, false)
	bodyH := max(0, inner.H-2)
	summaryH := min(m.summaryLineCount(inner.W), max(0, bodyH-1))
	m.transcript = max(0, bodyH-summaryH)
	m.vp.SetWidth(max(1, inner.W))
	m.vp.SetHeight(max(1, m.transcript))
	m.rebuild()
}

func (m *diagnosticModal) DesiredSize(termW, termH int) (int, int, bool) {
	w := min(88, max(48, termW-8))
	h := min(30, max(16, termH-6))
	return w, h, termW < 60 || termH < 18
}

func (m *diagnosticModal) Closed() bool              { return m.closed }
func (m *diagnosticModal) Result() tea.Msg           { return nil }
func (m *diagnosticModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (m *diagnosticModal) Destructive() bool         { return false }
func (m *diagnosticModal) Reset()                    {}

func (m *diagnosticModal) SetTheme(th theme.Theme) {
	m.th = th
	m.rebuild()
}

func (m *diagnosticModal) applyEvent(event *kurclv1.EndpointDiagnosticEvent) {
	if event == nil {
		return
	}
	if final := event.GetFinal(); final != nil {
		m.final = final
		m.running = false
		m.ended = true
		m.rebuild()
		return
	}
	text := components.SanitizeMultiline(event.GetText())
	address := clipAddress(components.SanitizeLine(event.GetAddress()), maxDiagnosticAddressBytes)
	elapsed := time.Duration(0)
	if d := event.GetElapsed(); d != nil {
		elapsed = d.AsDuration()
	}
	var status *int32
	if event.HttpStatus != nil {
		v := *event.HttpStatus
		status = &v
	}
	for _, line := range strings.Split(text, "\n") {
		m.lines = append(m.lines, diagnosticLine{
			scheme: event.GetScheme(), stage: event.GetStage(),
			address: address, port: event.GetPort(), elapsed: elapsed,
			text: line, status: status,
		})
		// Count the retained address too so repeated oversized addresses stay
		// within the transcript cap plus fixed overhead.
		m.transcriptBytes += len(line) + len(address)
	}
	m.capTranscript()
	m.rebuild()
}

func (m *diagnosticModal) finishStream(err error) {
	if m.ended {
		return
	}
	m.running = false
	m.ended = true
	switch {
	case err == nil || errors.Is(err, io.EOF):
		m.streamErr = "diagnostic stream ended before a final result"
	case errors.Is(err, context.Canceled):
		m.canceled = true
	case errors.Is(err, context.DeadlineExceeded):
		m.timedOut = true
		m.streamErr = "diagnostic stream deadline exceeded"
	default:
		m.streamErr = components.SanitizeLine(rpcErrorText(err))
		if strings.TrimSpace(m.streamErr) == "" {
			m.streamErr = "diagnostic stream failed"
		}
	}
	m.rebuild()
}

func (m *diagnosticModal) setUnavailable(err error) {
	m.running = false
	m.ended = true
	m.unavailable = true
	reason := rpcErrorText(err)
	if strings.TrimSpace(reason) == "" && err != nil {
		reason = err.Error()
	}
	if strings.TrimSpace(reason) == "" {
		reason = "diagnostic API unavailable"
	}
	m.unavailableWhy = components.SanitizeLine(reason)
	m.rebuild()
}

func (m *diagnosticModal) capTranscript() {
	for (m.transcriptBytes > maxDiagnosticTranscriptBytes || len(m.lines) > maxDiagnosticTranscriptLines) && len(m.lines) > 1 {
		m.transcriptBytes -= len(m.lines[0].text) + len(m.lines[0].address)
		m.lines = m.lines[1:]
	}
	if len(m.lines) > 0 && m.transcriptBytes > maxDiagnosticTranscriptBytes {
		last := &m.lines[len(m.lines)-1]
		last.text = trimUTF8Front(last.text, max(0, maxDiagnosticTranscriptBytes-len(last.address)))
		m.transcriptBytes = len(last.text) + len(last.address)
	}
	if m.transcriptBytes < 0 {
		m.transcriptBytes = 0
	}
}

// clipAddress keeps at most limit bytes of an already-sanitized address without
// splitting a multi-byte rune.
func clipAddress(s string, limit int) string {
	if limit < 0 || len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// trimUTF8Front keeps the tail of s within limit bytes without splitting a
// multi-byte rune.
func trimUTF8Front(s string, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if len(s) <= limit {
		return s
	}
	cut := len(s) - limit
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}

func (m *diagnosticModal) rebuild() {
	if m.width <= 0 {
		return
	}
	atBottom := m.vp.AtBottom()
	m.vp.SetContent(m.transcriptView())
	if atBottom {
		m.vp.GotoBottom()
	}
}

func (m *diagnosticModal) transcriptView() string {
	if len(m.lines) == 0 {
		if m.unavailable {
			return m.th.Styles.Muted.Render("Diagnostic did not start.")
		}
		if m.running {
			return m.th.Styles.Muted.Render("Waiting for the first transcript line…")
		}
		return m.th.Styles.Muted.Render("No transcript lines were received.")
	}
	rendered := make([]string, 0, len(m.lines))
	for _, line := range m.lines {
		rendered = append(rendered, m.renderLine(line))
	}
	return strings.Join(rendered, "\n")
}

func (m *diagnosticModal) renderLine(line diagnosticLine) string {
	parts := []string{
		m.th.Styles.Accent.Render(diagnosticSchemeLabel(line.scheme)),
		m.th.StatusStyle(diagnosticStageStatus(line.stage, line.status)).Render(diagnosticStageLabel(line.stage)),
	}
	if line.address != "" {
		target := line.address
		if line.port > 0 {
			target = fmt.Sprintf("%s:%d", line.address, line.port)
		}
		parts = append(parts, m.th.Styles.Info.Render(target))
	}
	if line.elapsed > 0 {
		parts = append(parts, m.th.Styles.Muted.Render(diagnosticDuration(line.elapsed)))
	}
	if line.status != nil {
		parts = append(parts, m.th.StatusStyle(diagnosticHTTPStatus(*line.status)).Render(fmt.Sprintf("HTTP %d", *line.status)))
	}
	if line.text != "" {
		parts = append(parts, m.th.Styles.Value.Render(line.text))
	}
	return strings.Join(parts, "  ")
}

func (m *diagnosticModal) summaryLineCount(width int) int {
	if width < 60 {
		return 6
	}
	return 7
}

func (m *diagnosticModal) summaryLines(width int) []string {
	clip := func(s string, reserved int) string {
		return components.ClipTail(s, max(1, width-reserved), m.th.Symbols.Ellipsis)
	}
	line := func(label, value string, style func(...string) string) string {
		return m.th.Styles.Info.Render(label) + style(clip(value, len(label)))
	}
	status := m.statusText()
	statusStyle := m.th.StatusStyle(m.statusKind()).Render
	lines := make([]string, 0, 7)
	if width >= 60 {
		lines = append(lines, line("Node: ", m.nodeName+" ("+components.TruncateMiddleTheme(m.th, m.nodeID, 18)+")", m.th.Styles.Value.Render))
	}
	lines = append(lines,
		m.th.Styles.Accent.Render("DIRECT — not proxy health"),
		line("Status: ", status, statusStyle),
		line("HTTPS 443: ", m.schemeSummary(kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS), m.th.Styles.Value.Render),
		line("HTTP 80: ", m.schemeSummary(kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP), m.th.Styles.Value.Render),
		m.th.Styles.Muted.Render("TLS uses the system CA store."),
	)
	if width >= 60 {
		lines = append(lines, m.th.Styles.Muted.Render("REALITY, proxy credentials, pins, configured ALPN not tested."))
	} else {
		lines = append(lines, m.th.Styles.Muted.Render("REALITY/creds/pins/ALPN not tested."))
	}
	return lines
}

func (m *diagnosticModal) statusText() string {
	if m.unavailable {
		return "UNAVAILABLE — " + m.unavailableWhy
	}
	if m.final != nil {
		if m.final.GetUnavailable() {
			reason := m.final.GetUnavailableReason()
			if strings.TrimSpace(reason) == "" {
				reason = "diagnostic unavailable"
			}
			return "UNAVAILABLE — " + components.SanitizeLine(reason)
		}
		status := "COMPLETE"
		if m.final.GetCanceled() {
			status = "CANCELED"
		} else if m.final.GetTimedOut() {
			status = "TIMED OUT"
		}
		if m.final.GetTruncated() {
			status += " · transcript truncated"
		}
		return status
	}
	if m.running {
		return "RUNNING — waiting for the actual transcript"
	}
	if m.canceled {
		return "CANCELED"
	}
	if m.timedOut {
		return "TIMED OUT"
	}
	if m.streamErr != "" {
		return "STREAM ERROR — " + m.streamErr
	}
	return "COMPLETE"
}

func (m *diagnosticModal) statusKind() theme.Status {
	if m.unavailable || (m.final != nil && m.final.GetUnavailable()) {
		return theme.StatusDanger
	}
	if m.final != nil {
		if m.final.GetCanceled() || m.final.GetTimedOut() || m.final.GetTruncated() {
			return theme.StatusWarning
		}
		return theme.StatusSuccess
	}
	if m.running {
		return theme.StatusWarning
	}
	if m.canceled || m.timedOut {
		return theme.StatusWarning
	}
	if m.streamErr != "" {
		return theme.StatusDanger
	}
	return theme.StatusNeutral
}

func (m *diagnosticModal) schemeSummary(scheme kurclv1.EndpointDiagnosticScheme) string {
	if m.unavailable {
		return "not run — diagnostic unavailable"
	}
	if m.final == nil {
		switch {
		case m.running:
			return "running…"
		case m.canceled:
			return "canceled"
		case m.streamErr != "":
			return "not completed — " + m.streamErr
		default:
			return "not attempted"
		}
	}
	final := m.final
	attempts := diagnosticAttemptsForScheme(final.GetAttempts(), scheme)
	if len(attempts) == 0 {
		if final.GetResolveError() != "" {
			return "failed at resolve — " + components.SanitizeLine(final.GetResolveError())
		}
		return "not attempted"
	}
	parts := make([]string, 0, len(attempts))
	for _, attempt := range attempts {
		if attempt.HttpStatus != nil {
			status := *attempt.HttpStatus
			parts = append(parts, fmt.Sprintf("responded HTTP %d — endpoint response, not tunnel success", status))
			continue
		}
		if attempt.GetOutcome() == kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE {
			parts = append(parts, "complete response")
			continue
		}
		part := "failed at " + diagnosticStageLabel(attempt.GetOutcome())
		if attempt.GetError() != "" {
			part += " — " + components.SanitizeLine(attempt.GetError())
		}
		if attempt.GetTimedOut() {
			part += " (timed out)"
		}
		if attempt.GetCanceled() {
			part += " (canceled)"
		}
		if attempt.GetTruncated() {
			part += " (truncated)"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "; ")
}

func diagnosticAttemptsForScheme(attempts []*kurclv1.EndpointDiagnosticAttempt, scheme kurclv1.EndpointDiagnosticScheme) []*kurclv1.EndpointDiagnosticAttempt {
	out := make([]*kurclv1.EndpointDiagnosticAttempt, 0, len(attempts))
	for _, attempt := range attempts {
		if attempt.GetScheme() == scheme {
			out = append(out, attempt)
		}
	}
	return out
}

func diagnosticSchemeLabel(scheme kurclv1.EndpointDiagnosticScheme) string {
	switch scheme {
	case kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS:
		return "HTTPS"
	case kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP:
		return "HTTP"
	default:
		return "EVENT"
	}
}

func diagnosticStageLabel(stage kurclv1.EndpointDiagnosticStage) string {
	switch stage {
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESOLVE:
		return "resolve"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP:
		return "tcp"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS:
		return "tls"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_REQUEST:
		return "request"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESPONSE:
		return "response"
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE:
		return "complete"
	default:
		return "event"
	}
}

// diagnosticStageStatus classifies a transcript line only by its typed stage and
// optional HTTP status. It never parses free text for the word "error", so an
// arbitrary string can never be presented as node health.
func diagnosticStageStatus(stage kurclv1.EndpointDiagnosticStage, status *int32) theme.Status {
	if status != nil {
		return diagnosticHTTPStatus(*status)
	}
	switch stage {
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESOLVE,
		kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_REQUEST:
		return theme.StatusInfo
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP,
		kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS:
		return theme.StatusNeutral
	case kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESPONSE,
		kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE:
		return theme.StatusSuccess
	default:
		return theme.StatusMuted
	}
}

func diagnosticHTTPStatus(status int32) theme.Status {
	switch {
	case status >= 400:
		return theme.StatusWarning
	case status >= 200:
		return theme.StatusSuccess
	default:
		return theme.StatusInfo
	}
}

func diagnosticDuration(d time.Duration) string {
	if d <= 0 {
		return "0ms"
	}
	if d < time.Millisecond {
		return d.Round(time.Microsecond).String()
	}
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(10 * time.Millisecond).String()
}
