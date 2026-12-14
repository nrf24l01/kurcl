package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/format"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
	"github.com/nrf24l01/kurcl/pkg/client"
)

// Live routing mode editing is deliberately a thin typed client of the shared
// RoutingAPI. The dialog never reloads/restarts the core, never calls the CLI,
// and never presents a pending or disconnected result as APPLIED/CONNECTED.

var errRoutingUnsupported = errors.New("live routing mode is not supported by this client/daemon")

// routingRun is the root-owned lifecycle for one routing dialog. The request
// identity binds the dialog and any in-flight apply; a late result whose id is
// no longer active is ignored.
type routingRun struct {
	id       uint64
	cancel   context.CancelFunc
	active   bool
	applying bool
}

func (m *Model) startRoutingMode() tea.Cmd {
	if len(m.modals) > 0 {
		return m.notify("Close the current dialog first", "routing mode opens in its own dialog", theme.StatusWarning)
	}
	m.cancelActiveRouting()
	m.routeSeq++
	id := m.routeSeq
	m.route = routingRun{id: id, active: true}
	_, apiOK := m.client.(client.RoutingAPI)
	m.pushModal(newRoutingModal(m.theme, m.keys, id, m.snap, apiOK))
	return nil
}

func (m *Model) handleRoutingApplyRequest(msg routingApplyRequestMsg) tea.Cmd {
	if !m.route.active || msg.id != m.route.id {
		return nil
	}
	dm := m.routingModal(msg.id)
	if dm == nil {
		return nil
	}
	if m.snap.RPCOffline {
		dm.refuse(viewmodel.RouteApplyStateUnavailable, "daemon unreachable — reconnect before changing routing")
		return nil
	}
	if _, ok := m.client.(client.RoutingAPI); !ok {
		dm.refuse(viewmodel.RouteApplyStateUnavailable, errRoutingUnsupported.Error())
		return nil
	}
	r := m.snap.Status.Routing
	if !r.Present || !r.Supported {
		reason := strings.TrimSpace(r.CapabilityReason)
		if reason == "" {
			reason = "daemon did not report live routing capability"
		}
		dm.refuse(viewmodel.RouteApplyStateUnavailable, reason)
		return nil
	}
	mode := msg.mode
	if mode == viewmodel.RouteModeUnspecified {
		dm.refuse(viewmodel.RouteApplyStateRejected, "choose a routing mode")
		return nil
	}
	if mode == viewmodel.RouteModeSingle && strings.TrimSpace(msg.pinnedID) == "" {
		dm.refuse(viewmodel.RouteApplyStateRejected, "single mode requires an eligible pinned node")
		return nil
	}
	if !routingModeAdvertised(r, mode) {
		dm.refuse(viewmodel.RouteApplyStateRejected, format.RouteModeLabel(mode)+" is not supported by this backend")
		return nil
	}
	if m.route.cancel != nil {
		m.route.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.route.cancel = cancel
	m.route.applying = true
	req := &kurclv1.SetRoutingPolicyRequest{Mode: routingModeProto(mode)}
	if mode == viewmodel.RouteModeSingle {
		pin := msg.pinnedID
		req.PinnedNodeId = &pin
	}
	if msg.expected > 0 {
		expected := msg.expected
		req.ExpectedGeneration = &expected
	}
	return applyRoutingPolicyCmd(ctx, m.client, msg.id, req)
}

func (m *Model) handleRoutingApplyResult(msg routingApplyMsg) tea.Cmd {
	if !m.route.active || msg.id != m.route.id {
		// A late completion must not reopen a closed dialog or overwrite a newer
		// dialog/snapshot intent.
		return nil
	}
	m.route.applying = false
	if m.route.cancel != nil {
		m.route.cancel()
		m.route.cancel = nil
	}
	if dm := m.routingModal(msg.id); dm != nil {
		dm.applyResult(msg.resp, msg.err)
	}
	if msg.err == nil {
		if msg.resp != nil && msg.resp.GetRouting() != nil {
			m.applyRoutingResult(viewmodel.ProjectRouting(msg.resp.GetRouting()))
		}
		// Refresh the authoritative projection; the dialog keeps showing the
		// typed response result until the user closes it.
		return m.forceReloadSnapshotCmd()
	}
	if client.IsResyncRequired(msg.err) {
		// Make the newer generation available for an explicit retry. This does
		// not retry or re-apply anything by itself.
		return m.forceReloadSnapshotCmd()
	}
	return nil
}

func (m *Model) routingModal(id uint64) *routingModal {
	for i := len(m.modals) - 1; i >= 0; i-- {
		if rm, ok := m.modals[i].(*routingModal); ok && rm.id == id {
			return rm
		}
	}
	return nil
}

func (m *Model) cancelRouting(id uint64) {
	if id == 0 || id != m.route.id {
		return
	}
	if m.route.cancel != nil {
		m.route.cancel()
	}
	m.route.cancel = nil
	m.route.active = false
	m.route.applying = false
}

func (m *Model) cancelActiveRouting() {
	if m.route.active {
		m.cancelRouting(m.route.id)
	}
}

func routingModeProto(mode viewmodel.RouteMode) kurclv1.RouteMode {
	switch mode {
	case viewmodel.RouteModeSingle:
		return kurclv1.RouteMode_ROUTE_MODE_SINGLE
	case viewmodel.RouteModeRoundRobin:
		return kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN
	case viewmodel.RouteModeSticky:
		return kurclv1.RouteMode_ROUTE_MODE_STICKY
	default:
		return kurclv1.RouteMode_ROUTE_MODE_UNSPECIFIED
	}
}

func routingModeAdvertised(r viewmodel.RoutingView, mode viewmodel.RouteMode) bool {
	if len(r.SupportedModes) == 0 {
		return true
	}
	for _, supported := range r.SupportedModes {
		if supported == mode {
			return true
		}
	}
	return false
}

// applyRoutingRolesToDetails keeps cached node details consistent with the
// authoritative routing projection. It changes only routing role/active flags;
// connection and check data stay untouched.
func (m *Model) applyRoutingRolesToDetails() {
	r := m.snap.Status.Routing
	active := m.snap.ActiveNodeID()
	balanced := r.Balanced()
	for id, d := range m.details {
		d.Summary.Active = !balanced && active != "" && id == active
		d.Summary.Pinned = r.Present && r.ConfiguredMode == viewmodel.RouteModeSingle && id == r.PinnedID
		d.Summary.BalancedMember = balanced && routingContains(r.Members, id)
		m.details[id] = d
	}
}

func routingContains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// applyRoutingResult projects a successful typed response onto the root
// snapshot immediately. The following forced snapshot reload is still
// authoritative, but this prevents a stale in-flight snapshot or tick from
// reverting the just-applied mode before that reload lands.
func (m *Model) applyRoutingResult(r viewmodel.RoutingView) {
	m.snap.Status.Routing = r
	active := r.ActiveID
	if r.Balanced() {
		active = ""
	}
	m.snap.Status.Selection.NodeID = active
	if r.Generation > 0 {
		m.snap.Status.Selection.Generation = r.Generation
	}
	for i := range m.snap.Nodes {
		n := &m.snap.Nodes[i]
		n.Active = active != "" && n.ID == active
		n.Pinned = r.Present && r.ConfiguredMode == viewmodel.RouteModeSingle && n.ID == r.PinnedID
		n.BalancedMember = r.Balanced() && routingContains(r.Members, n.ID)
	}
	m.applyRoutingRolesToDetails()
	if m.snap.Checks.NodeID != active {
		m.snap.Checks = viewmodel.ChecksView{}
	}
	m.pushPages()
}

func routingStateStatus(s viewmodel.RouteApplyState) theme.Status {
	switch s {
	case viewmodel.RouteApplyStateApplied:
		return theme.StatusSuccess
	case viewmodel.RouteApplyStateInactive, viewmodel.RouteApplyStatePending:
		return theme.StatusWarning
	case viewmodel.RouteApplyStateRejected, viewmodel.RouteApplyStateUnavailable:
		return theme.StatusDanger
	default:
		return theme.StatusMuted
	}
}

func routingModeStatus(r viewmodel.RoutingView, mode viewmodel.RouteMode) theme.Status {
	if !r.Present || !r.Supported {
		return theme.StatusMuted
	}
	if mode == r.EffectiveMode {
		return theme.StatusSuccess
	}
	if mode == r.ConfiguredMode {
		return theme.StatusInfo
	}
	return theme.StatusNeutral
}

// --- routing dialog --------------------------------------------------------

type routingNodeChoice struct {
	id     string
	name   string
	health viewmodel.Health
}

type routingModal struct {
	id   uint64
	th   theme.Theme
	keys keymap.KeyMap

	width, height int
	scroll        int

	apiAvailable     bool
	present          bool
	legacy           bool
	supported        bool
	capabilityReason string
	offline          bool

	configured     viewmodel.RouteMode
	effective      viewmodel.RouteMode
	state          viewmodel.RouteApplyState
	reason         viewmodel.Reason
	pinnedID       string
	activeID       string
	members        []string
	supportedModes []viewmodel.RouteMode

	nodes       []routingNodeChoice
	modeIndex   int
	pinIndex    int
	section     int // 0 = modes, 1 = pin list
	modeTouched bool
	pinTouched  bool
	// draftPinID is the stable ID of an explicitly chosen draft pin. It is the
	// source of truth for a touched draft; pinIndex is only the resolved cursor.
	// A rebuilt node list must re-resolve by this ID and never retarget the same
	// index to a different node.
	draftPinID string

	expectedGeneration uint64
	latestGeneration   uint64

	applying      bool
	resultState   viewmodel.RouteApplyState
	resultReason  viewmodel.Reason
	resultMessage string

	closed bool
}

func newRoutingModal(th theme.Theme, keys keymap.KeyMap, id uint64, snap viewmodel.Snapshot, apiAvailable bool) *routingModal {
	r := snap.Status.Routing
	m := &routingModal{
		id: id, th: th, keys: keys,
		apiAvailable:     apiAvailable,
		present:          r.Present,
		legacy:           r.Legacy,
		supported:        apiAvailable && r.Present && r.Supported,
		capabilityReason: r.CapabilityReason,
		offline:          snap.RPCOffline,
		configured:       r.ConfiguredMode,
		effective:        r.EffectiveMode,
		state:            r.State,
		reason:           r.Reason,
		pinnedID:         r.PinnedID,
		activeID:         r.ActiveID,
		members:          append([]string(nil), r.Members...),
		supportedModes:   append([]viewmodel.RouteMode(nil), r.SupportedModes...),
		nodes:            routingNodeChoices(snap),
	}
	if !apiAvailable {
		m.capabilityReason = errRoutingUnsupported.Error()
	}
	m.modeIndex = routeModeIndex(r.ConfiguredMode)
	m.pinIndex = m.defaultPinIndex()
	if r.Present && r.Supported && r.Generation > 0 {
		m.expectedGeneration = r.Generation
	}
	m.latestGeneration = r.Generation
	return m
}

func routingNodeChoices(snap viewmodel.Snapshot) []routingNodeChoice {
	out := make([]routingNodeChoice, 0, len(snap.Nodes))
	for _, n := range snap.Nodes {
		if !n.Enabled {
			continue
		}
		if n.Eligibility != viewmodel.EligibilityEligible {
			continue
		}
		out = append(out, routingNodeChoice{id: n.ID, name: n.Name, health: n.Health})
	}
	return out
}

func (m *routingModal) defaultPinIndex() int {
	for _, id := range []string{m.pinnedID, m.activeID} {
		if id == "" {
			continue
		}
		if idx := m.nodeIndexByID(id); idx >= 0 {
			return idx
		}
	}
	return -1
}

func (m *routingModal) nodeIndexByID(id string) int {
	if id == "" {
		return -1
	}
	for i, n := range m.nodes {
		if n.id == id {
			return i
		}
	}
	return -1
}

// rebuildPinSelection re-resolves the pin cursor after the node list is
// rebuilt. An explicit draft keeps its stable ID: if that node disappeared the
// cursor becomes unresolved (-1) and the user must choose again. It never
// silently retargets to whatever node now sits at the same index. An untouched
// draft follows the live pin/active node by stable ID.
func (m *routingModal) rebuildPinSelection() {
	if !m.pinTouched {
		m.pinIndex = m.defaultPinIndex()
		return
	}
	m.pinIndex = m.nodeIndexByID(m.draftPinID)
}

func routeModeIndex(mode viewmodel.RouteMode) int {
	switch mode {
	case viewmodel.RouteModeSingle:
		return 1
	case viewmodel.RouteModeRoundRobin:
		return 2
	default:
		return 0
	}
}

func routeModeAt(index int) viewmodel.RouteMode {
	switch index {
	case 1:
		return viewmodel.RouteModeSingle
	case 2:
		return viewmodel.RouteModeRoundRobin
	default:
		return viewmodel.RouteModeSticky
	}
}

func (m *routingModal) Kind() keymap.ModalKind { return keymap.ModalRouteMode }

func (m *routingModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "esc":
		m.closed = true
		return m, nil
	case "tab", "right":
		if m.singleSelected() && len(m.nodes) > 0 {
			m.section = 1 - m.section
			m.scrollToSelection()
		}
		return m, nil
	case "left":
		m.section = 0
		m.scrollToSelection()
		return m, nil
	case "up", "k":
		m.move(-1)
		return m, nil
	case "down", "j":
		m.move(1)
		return m, nil
	case "enter":
		return m, m.requestApply(false)
	case "r":
		return m, m.requestApply(true)
	case "1", "2", "3":
		m.modeIndex = int(key.String()[0] - '1')
		m.modeTouched = true
		if m.modeIndex == 1 && !m.pinTouched {
			m.pinIndex = m.defaultPinIndex()
		}
		m.section = 0
		m.clearResult()
		m.scrollToSelection()
		return m, nil
	}
	return m, nil
}

func (m *routingModal) singleSelected() bool {
	return routeModeAt(m.modeIndex) == viewmodel.RouteModeSingle
}

func (m *routingModal) move(delta int) {
	if m.section == 0 {
		m.modeIndex = min(max(0, m.modeIndex+delta), 2)
		m.modeTouched = true
		if m.modeIndex == 1 && !m.pinTouched {
			m.pinIndex = m.defaultPinIndex()
		}
	} else {
		if len(m.nodes) == 0 {
			return
		}
		m.pinIndex = min(max(0, m.pinIndex+delta), len(m.nodes)-1)
		m.pinTouched = true
		m.draftPinID = m.nodes[m.pinIndex].id
	}
	m.clearResult()
	m.scrollToSelection()
}

func (m *routingModal) clearResult() {
	if m.applying {
		return
	}
	m.resultState = ""
	m.resultMessage = ""
	m.resultReason = viewmodel.Reason{}
}

// scrollToStatus brings the configured/effective/apply-state block into view so
// a pending or rejected result is never hidden below a long pin list.
func (m *routingModal) scrollToStatus() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	lines, _, _ := m.bodyLines()
	for i, line := range lines {
		if strings.Contains(line, "Current live policy") {
			m.scroll = max(0, i-1)
			return
		}
	}
	m.scroll = 0
}

func (m *routingModal) requestApply(retry bool) tea.Cmd {
	if m.applying {
		return nil
	}
	mode := routeModeAt(m.modeIndex)
	if !m.supported {
		reason := strings.TrimSpace(m.capabilityReason)
		if reason == "" {
			reason = "live routing mode is unavailable"
		}
		m.refuse(viewmodel.RouteApplyStateUnavailable, reason)
		return nil
	}
	if m.offline {
		m.refuse(viewmodel.RouteApplyStateUnavailable, "daemon unreachable — reconnect before changing routing")
		return nil
	}
	if !routingModeAdvertised(m.liveRouting(), mode) {
		m.refuse(viewmodel.RouteApplyStateRejected, format.RouteModeLabel(mode)+" is not supported by this backend")
		return nil
	}
	pinned := ""
	if mode == viewmodel.RouteModeSingle {
		if m.pinTouched {
			// The explicit draft pin is a stable ID, never an index. If that
			// node disappeared while the dialog was open, refuse and require an
			// explicit new choice instead of silently retargeting to whatever
			// node now occupies the old index.
			idx := m.nodeIndexByID(m.draftPinID)
			if m.draftPinID == "" || idx < 0 {
				reason := "draft pin unavailable — choose another node"
				if m.draftPinID != "" {
					reason = "draft pin " + components.SanitizeLine(m.draftPinID) + " is no longer available — choose another node"
				}
				m.refuse(viewmodel.RouteApplyStateRejected, reason)
				return nil
			}
			m.pinIndex = idx
			pinned = m.draftPinID
		} else {
			if m.pinIndex < 0 || m.pinIndex >= len(m.nodes) {
				m.refuse(viewmodel.RouteApplyStateRejected, "choose an eligible node for single mode")
				return nil
			}
			pinned = m.nodes[m.pinIndex].id
		}
	}
	if retry {
		// Explicit retry re-captures the latest generation. Nothing is retried
		// automatically after a stale conflict.
		m.expectedGeneration = m.latestGeneration
	}
	m.applying = true
	m.resultState = viewmodel.RouteApplyStatePending
	m.resultReason = viewmodel.Reason{}
	m.resultMessage = "PENDING — applying; not yet APPLIED/CONNECTED"
	m.scrollToStatus()
	return func() tea.Msg {
		return routingApplyRequestMsg{
			id: m.id, mode: mode, pinnedID: pinned,
			expected: m.expectedGeneration, retry: retry,
		}
	}
}

func (m *routingModal) liveRouting() viewmodel.RoutingView {
	return viewmodel.RoutingView{
		Present: m.present, Legacy: m.legacy,
		ConfiguredMode: m.configured, EffectiveMode: m.effective,
		Generation: m.latestGeneration, State: m.state, Reason: m.reason,
		PinnedID: m.pinnedID, ActiveID: m.activeID, Members: m.members,
		SupportedModes: m.supportedModes, Supported: m.supported,
		CapabilityReason: m.capabilityReason,
	}
}

func (m *routingModal) refuse(state viewmodel.RouteApplyState, message string) {
	m.applying = false
	m.resultState = state
	m.resultReason = viewmodel.Reason{Message: components.SanitizeLine(message)}
	m.resultMessage = components.SanitizeLine(message)
	m.scrollToStatus()
}

func (m *routingModal) applyResult(resp *kurclv1.SetRoutingPolicyResponse, err error) {
	defer m.scrollToStatus()
	m.applying = false
	if err != nil {
		switch {
		case client.IsResyncRequired(err):
			m.resultState = viewmodel.RouteApplyStateRejected
			m.resultMessage = "STALE — routing changed; nothing was applied. Press r to refresh and retry explicitly."
		case errors.Is(err, context.Canceled):
			m.resultState = viewmodel.RouteApplyStateUnavailable
			m.resultMessage = "CANCELED — nothing was applied"
		case client.IsDaemonUnavailable(err):
			m.resultState = viewmodel.RouteApplyStateUnavailable
			m.resultMessage = "UNAVAILABLE — daemon unreachable"
		default:
			m.resultState = viewmodel.RouteApplyStateRejected
			m.resultMessage = components.SanitizeLine(rpcErrorText(err))
			if strings.TrimSpace(m.resultMessage) == "" {
				m.resultMessage = "routing change was not applied"
			}
		}
		return
	}
	if resp == nil || resp.GetRouting() == nil {
		m.resultState = viewmodel.RouteApplyStateUnavailable
		m.resultMessage = "UNAVAILABLE — daemon returned no routing status"
		return
	}
	r := viewmodel.ProjectRouting(resp.GetRouting())
	m.present = r.Present
	m.legacy = r.Legacy
	m.supported = r.Present && r.Supported
	m.configured = r.ConfiguredMode
	m.effective = r.EffectiveMode
	m.state = r.State
	m.reason = r.Reason
	m.pinnedID = r.PinnedID
	m.activeID = r.ActiveID
	m.members = append([]string(nil), r.Members...)
	m.supportedModes = append([]viewmodel.RouteMode(nil), r.SupportedModes...)
	m.capabilityReason = r.CapabilityReason
	if r.Generation > 0 {
		m.expectedGeneration = r.Generation
		m.latestGeneration = r.Generation
	}
	if !m.modeTouched {
		m.modeIndex = routeModeIndex(r.ConfiguredMode)
	}
	m.rebuildPinSelection()
	m.resultState = r.State
	m.resultReason = r.Reason
	switch r.State {
	case viewmodel.RouteApplyStateApplied:
		m.resultMessage = "APPLIED — effective route verified live; no core reload/restart"
	case viewmodel.RouteApplyStateInactive:
		m.resultMessage = "INACTIVE — saved while disconnected; applies on the next explicit connect"
	case viewmodel.RouteApplyStatePending:
		m.resultMessage = "PENDING — applying; not yet APPLIED/CONNECTED"
	case viewmodel.RouteApplyStateRejected:
		m.resultMessage = routingReasonText(r.Reason, "REJECTED — routing change was not applied")
	case viewmodel.RouteApplyStateUnavailable:
		m.resultMessage = routingReasonText(r.Reason, "UNAVAILABLE — routing change could not be applied")
	default:
		m.resultMessage = "UNSPECIFIED — daemon did not report an apply result"
	}
	m.scrollToSelection()
}

func routingReasonText(r viewmodel.Reason, fallback string) string {
	if text := strings.TrimSpace(format.ReasonText(r)); text != "" {
		return fallback + " — " + components.SanitizeLine(text)
	}
	if msg := strings.TrimSpace(r.Message); msg != "" {
		return fallback + " — " + components.SanitizeLine(msg)
	}
	return fallback
}

// SetSnapshot keeps the dialog's node choices and latest generation fresh
// without overwriting an explicit draft. It never starts an RPC or a retry.
func (m *routingModal) SetSnapshot(snap viewmodel.Snapshot) {
	r := snap.Status.Routing
	// Never let an older snapshot generation overwrite a newer applied result
	// while this dialog is open. The forced post-apply reload will arrive with
	// the matching or newer generation.
	if r.Present && r.Generation > 0 && m.latestGeneration > 0 && r.Generation < m.latestGeneration {
		m.offline = snap.RPCOffline
		prevMode, prevPin := m.modeIndex, m.pinIndex
		m.nodes = routingNodeChoices(snap)
		m.rebuildPinSelection()
		m.followSelectionChange(prevMode, prevPin)
		return
	}
	m.present = r.Present
	m.legacy = r.Legacy
	m.supported = m.apiAvailable && r.Present && r.Supported
	m.configured = r.ConfiguredMode
	m.effective = r.EffectiveMode
	m.state = r.State
	m.reason = r.Reason
	m.pinnedID = r.PinnedID
	m.activeID = r.ActiveID
	m.members = append([]string(nil), r.Members...)
	m.supportedModes = append([]viewmodel.RouteMode(nil), r.SupportedModes...)
	m.capabilityReason = r.CapabilityReason
	m.offline = snap.RPCOffline
	if r.Generation > 0 {
		m.latestGeneration = r.Generation
	}
	prevMode, prevPin := m.modeIndex, m.pinIndex
	if !m.modeTouched {
		m.modeIndex = routeModeIndex(r.ConfiguredMode)
	}
	m.nodes = routingNodeChoices(snap)
	m.rebuildPinSelection()
	m.followSelectionChange(prevMode, prevPin)
}

// followSelectionChange only repositions the viewport when the selection cursor
// actually moved during a rebuild. An unchanged tick preserves the current
// viewport so a visible apply result is not scrolled away (notably at 40x12).
// When a result message is showing, keep that result in view instead.
func (m *routingModal) followSelectionChange(prevMode, prevPin int) {
	if m.modeIndex == prevMode && m.pinIndex == prevPin {
		return
	}
	if m.draftPinMissing() || strings.TrimSpace(m.resultMessage) != "" {
		m.scrollToStatus()
		return
	}
	m.scrollToSelection()
}

// draftPinMissing reports an explicit draft pin whose node is no longer in the
// eligible pool. Such a draft must be re-chosen; it is never auto-retargeted.
func (m *routingModal) draftPinMissing() bool {
	return m.pinTouched && m.draftPinID != "" && m.nodeIndexByID(m.draftPinID) < 0
}

func (m *routingModal) SetTheme(th theme.Theme) { m.th = th }

func (m *routingModal) Resize(width, height int) {
	if width == m.width && height == m.height {
		// Root re-resizes the modal on every render. Only reposition when the
		// geometry actually changes so an apply result stays in view.
		return
	}
	m.width, m.height = width, height
	m.scrollToSelection()
}

func (m *routingModal) DesiredSize(termW, termH int) (int, int, bool) {
	w := min(88, max(44, termW-8))
	h := min(30, max(16, termH-6))
	return w, h, termW < 60 || termH < 18
}

func (m *routingModal) Closed() bool              { return m.closed }
func (m *routingModal) Result() tea.Msg           { return nil }
func (m *routingModal) ReturnFocus() keymap.Focus { return keymap.FocusPrimary }
func (m *routingModal) Destructive() bool         { return false }
func (m *routingModal) Reset()                    { m.closed = true }

func (m *routingModal) bodyHeight() int {
	inner := components.PanelInner(layout.Rect{W: m.width, H: m.height}, 1, 0, false)
	return max(1, inner.H-2)
}

func (m *routingModal) scrollToSelection() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	lines, modeLines, pinLines := m.bodyLines()
	line := -1
	if m.section == 1 && m.pinIndex >= 0 && m.pinIndex < len(pinLines) {
		line = pinLines[m.pinIndex]
	} else if m.modeIndex >= 0 && m.modeIndex < len(modeLines) {
		line = modeLines[m.modeIndex]
	}
	if line < 0 {
		return
	}
	h := m.bodyHeight()
	if line < m.scroll {
		m.scroll = line
	}
	if line >= m.scroll+h {
		m.scroll = line - h + 1
	}
	maxScroll := max(0, len(lines)-h)
	m.scroll = min(max(0, m.scroll), maxScroll)
}

func (m *routingModal) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if width != m.width || height != m.height {
		m.width, m.height = width, height
	}
	lines, _, _ := m.bodyLines()
	h := m.bodyHeight()
	scroll := min(max(0, m.scroll), max(0, len(lines)-h))
	if scroll > len(lines) {
		scroll = 0
	}
	end := min(len(lines), scroll+h)
	body := strings.Join(lines[scroll:end], "\n")
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect:     layout.Rect{W: width, H: height},
		Title:    "Routing mode",
		Body:     body,
		Footer:   m.footer(),
		Focused:  true,
		PaddingH: 1,
	})
}

func (m *routingModal) footer() string {
	if m.applying {
		return "Applying… · Esc close (does not claim APPLIED) · ↑↓ navigate"
	}
	return "↑↓ choose · Tab mode/pin · Enter apply · r retry · Esc close"
}

// bodyLines builds the complete dialog body and reports the line index of each
// mode/pin row so scrolling can keep the selected row visible.
func (m *routingModal) bodyLines() ([]string, []int, []int) {
	width := max(20, components.PanelInner(layout.Rect{W: max(1, m.width), H: max(1, m.height)}, 1, 0, false).W)
	var lines []string
	var modeLines, pinLines []int

	add := func(s string) int {
		lines = append(lines, s)
		return len(lines) - 1
	}
	addWrapped := func(prefix, text string, style func(...string) string) {
		wrapped := components.Wrap(components.SanitizeLine(text), max(1, width-len(prefix)))
		for i, part := range strings.Split(wrapped, "\n") {
			p := prefix
			if i > 0 {
				p = strings.Repeat(" ", len(prefix))
			}
			add(style(p + part))
		}
	}

	add(m.th.Styles.Section.Render("Choose a routing mode"))
	// State first: the user opens this dialog to answer "is auto-switch on?".
	// Narrow dialogs drop it — the option labels themselves answer the question.
	if width >= 60 {
		switch m.effective {
		case viewmodel.RouteModeSingle:
			add(m.th.Styles.Warning.Render("Auto-switch: OFF"))
		case viewmodel.RouteModeRoundRobin:
			add(m.th.Styles.Success.Render("Auto-switch: ON · spreading traffic"))
		default:
			add(m.th.Styles.Success.Render("Auto-switch: ON"))
		}
		add("")
	}
	modeLabels := []string{
		"Auto-switch (recommended)",
		"Pin this node",
		"Spread traffic (round-robin)",
	}
	modeDescriptions := []string{
		"If a proxy stops working, kurcl automatically moves you to the next working proxy. The lowest ping wins.",
		"Always use one node. Nothing switches automatically while it stays healthy.",
		"New connections rotate across verified healthy nodes.",
	}
	if width < 60 {
		modeDescriptions = []string{
			"Auto-switch: moves you if a proxy dies.",
			"Always one node; nothing switches.",
			"Rotate connections across healthy nodes.",
		}
	}
	for i, label := range modeLabels {
		marker := "  "
		style := m.th.Styles.Value
		if i == m.modeIndex {
			marker = m.th.Symbols.Focus + " "
			style = m.th.Styles.Accent
		}
		if m.section == 0 && i == m.modeIndex {
			marker = "[" + m.th.Symbols.Focus + "] "
		}
		line := marker + label
		if !routingModeAdvertised(m.liveRouting(), routeModeAt(i)) {
			line += "  (unsupported)"
		}
		modeLines = append(modeLines, add(style.Render(line)))
		addWrapped("    ", modeDescriptions[i], m.th.Styles.Muted.Render)
	}

	add("")
	add(m.th.Styles.Section.Render("Current live policy"))
	stateText := format.RouteApplyStateLabel(m.state)
	if m.resultState != "" {
		stateText = format.RouteApplyStateLabel(m.resultState)
	}
	add(m.th.Styles.Info.Render("Apply state: ") + m.th.StatusStyle(m.displayStateStatus()).Render(stateText))
	add(m.liveLine("Configured", m.configured, m.configuredStatus()))
	add(m.liveLine("Effective", m.effective, m.effectiveStatus()))
	if m.expectedGeneration > 0 {
		add(m.th.Styles.Info.Render("Generation: ") + m.th.Styles.Value.Render(fmt.Sprintf("%d", m.expectedGeneration)) +
			m.th.Styles.Muted.Render(" (expected CAS; latest ") + m.th.Styles.Value.Render(fmt.Sprintf("%d", m.latestGeneration)) + m.th.Styles.Muted.Render(")"))
	}
	if m.pinnedID != "" {
		add(m.th.Styles.Info.Render("Pinned: ") + m.th.Styles.Value.Render(m.nodeRef(m.pinnedID)))
	}
	if m.liveRouting().Balanced() {
		add(m.th.Styles.Info.Render("Members: ") + m.th.Styles.Value.Render(fmt.Sprintf("%d", len(m.members))) +
			m.th.Styles.Muted.Render(" · per-member checks are on Nodes"))
	}
	if m.activeID != "" {
		add(m.th.Styles.Info.Render("Active: ") + m.th.Styles.Value.Render(m.nodeRef(m.activeID)))
	} else if m.liveRouting().Balanced() {
		add(m.th.Styles.Info.Render("Active: ") + m.th.Styles.Muted.Render("none — round-robin has no single active node"))
	}
	if m.supported {
		add(m.th.Styles.Info.Render("Backend: ") + m.th.Styles.Success.Render("supported"))
	} else {
		reason := strings.TrimSpace(m.capabilityReason)
		if reason == "" {
			reason = "daemon did not report live routing capability"
		}
		add(m.th.Styles.Info.Render("Backend: ") + m.th.Styles.Danger.Render("unavailable — "+components.SanitizeLine(reason)))
	}
	if text := strings.TrimSpace(m.resultMessage); text != "" {
		add(m.th.StatusStyle(m.displayStateStatus()).Render(text))
	} else if m.draftPinMissing() {
		add(m.th.Styles.Warning.Render("Draft pin " + components.SanitizeLine(m.draftPinID) + " is no longer available — choose another node."))
	} else if m.reason.Message != "" && (m.state == viewmodel.RouteApplyStateRejected || m.state == viewmodel.RouteApplyStateUnavailable) {
		add(m.th.StatusStyle(routingStateStatus(m.state)).Render(routingReasonText(m.reason, "Routing policy")))
	}

	if m.singleSelected() {
		add("")
		add(m.th.Styles.Section.Render("Pinned node (single mode)"))
		if len(m.nodes) == 0 {
			addWrapped("", "No eligible imported node is available. Enable an eligible node on the Nodes page first.", m.th.Styles.Warning.Render)
		}
		for i, n := range m.nodes {
			marker := "  "
			style := m.th.Styles.Value
			if m.section == 1 && i == m.pinIndex {
				marker = "[" + m.th.Symbols.Focus + "] "
				style = m.th.Styles.Accent
			}
			name := components.SanitizeLine(n.name)
			if strings.TrimSpace(name) == "" {
				name = components.SanitizeLine(n.id)
			}
			line := marker + name + "  (" + components.SanitizeLine(n.id) + ")  " + format.HealthLabel(n.health)
			pinLines = append(pinLines, add(style.Render(line)))
		}
		if m.pinnedID != "" && !m.hasNode(m.pinnedID) {
			addWrapped("", "Current pin "+components.SanitizeLine(m.pinnedID)+" is not in the eligible pool; choose another node.", m.th.Styles.Warning.Render)
		}
		if m.pinTouched && m.draftPinID != "" && !m.hasNode(m.draftPinID) {
			addWrapped("", "Draft pin "+components.SanitizeLine(m.draftPinID)+" is no longer available — choose another node.", m.th.Styles.Warning.Render)
		} else if m.pinIndex < 0 && len(m.nodes) > 0 {
			addWrapped("", "A pin choice is required before applying single mode.", m.th.Styles.Warning.Render)
		}
	}

	add("")
	addWrapped("", "Live apply only: this dialog never reloads or restarts the core. A disconnected save stays INACTIVE until the next explicit connect.", m.th.Styles.Muted.Render)
	return lines, modeLines, pinLines
}

func (m *routingModal) liveLine(label string, mode viewmodel.RouteMode, status theme.Status) string {
	return m.th.Styles.Info.Render(label+": ") + m.th.StatusStyle(status).Render(format.RouteModeLabel(mode))
}

func (m *routingModal) configuredStatus() theme.Status {
	if m.resultState == viewmodel.RouteApplyStateRejected || m.resultState == viewmodel.RouteApplyStateUnavailable {
		return theme.StatusWarning
	}
	return theme.StatusInfo
}

func (m *routingModal) effectiveStatus() theme.Status {
	if m.resultState != "" {
		return routingStateStatus(m.resultState)
	}
	return routingStateStatus(m.state)
}

func (m *routingModal) displayStateStatus() theme.Status {
	if m.resultState != "" {
		return routingStateStatus(m.resultState)
	}
	return routingStateStatus(m.state)
}

func (m *routingModal) hasNode(id string) bool {
	for _, n := range m.nodes {
		if n.id == id {
			return true
		}
	}
	return false
}

func (m *routingModal) nodeRef(id string) string {
	for _, n := range m.nodes {
		if n.id != id {
			continue
		}
		name := components.SanitizeLine(n.name)
		if strings.TrimSpace(name) == "" {
			name = components.SanitizeLine(n.id)
		}
		return name + " (" + components.SanitizeLine(n.id) + ")"
	}
	return components.SanitizeLine(id) + " (not in eligible pool)"
}

var _ pages.Modal = (*routingModal)(nil)
var _ pages.SnapshotAware = (*routingModal)(nil)
var _ pages.ThemeAware = (*routingModal)(nil)
