// Package format renders viewmodel values into compact terminal-safe labels.
// It is pure and shared by the root shell and every page so units, status
// words and protocol labels never diverge. It performs no styling; callers
// apply theme styles after sanitizing text.
package format

import (
	"fmt"
	"strings"
	"time"

	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

// Dash is the explicit "absent value" marker. Latency never renders 0 ms for a
// timeout or an untested node.
const Dash = "—"

// RouteModeLabel renders a routing mode in user vocabulary: the mode is named
// by its outcome (auto-switch vs pinned), matching the CLI labels.
func RouteModeLabel(m viewmodel.RouteMode) string {
	switch m {
	case viewmodel.RouteModeSticky:
		return "auto-switch"
	case viewmodel.RouteModeSingle:
		return "pinned"
	case viewmodel.RouteModeRoundRobin:
		return "round-robin"
	default:
		return "unspecified"
	}
}

// RouteApplyStateLabel renders the routing apply state without collapsing
// pending/inactive into applied.
func RouteApplyStateLabel(s viewmodel.RouteApplyState) string {
	switch s {
	case viewmodel.RouteApplyStateApplied:
		return "APPLIED"
	case viewmodel.RouteApplyStateInactive:
		return "INACTIVE"
	case viewmodel.RouteApplyStatePending:
		return "PENDING"
	case viewmodel.RouteApplyStateRejected:
		return "REJECTED"
	case viewmodel.RouteApplyStateUnavailable:
		return "UNAVAILABLE"
	default:
		return "UNSPECIFIED"
	}
}

// Latency renders a latency in milliseconds, or Dash when absent.
func Latency(ms *float64) string {
	if ms == nil || *ms <= 0 {
		return Dash
	}
	if *ms < 10 {
		return fmt.Sprintf("%.1f ms", *ms)
	}
	return fmt.Sprintf("%.0f ms", *ms)
}

// Age renders a compact relative age. Zero time renders Dash.
func Age(at *time.Time, now time.Time) string {
	if at == nil || at.IsZero() {
		return Dash
	}
	d := now.Sub(*at)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Second:
		return "now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// Clock renders a wall-clock time (HH:MM:SS).
func Clock(at *time.Time) string {
	if at == nil || at.IsZero() {
		return Dash
	}
	return at.Format("15:04:05")
}

// Time renders a full timestamp.
func Time(at *time.Time) string {
	if at == nil || at.IsZero() {
		return Dash
	}
	return at.Format("2006-01-02 15:04:05")
}

// Until renders a compact future countdown, or Dash when unknown.
func Until(at *time.Time, now time.Time) string {
	if at == nil || at.IsZero() {
		return Dash
	}
	d := at.Sub(now)
	if d <= 0 {
		return "due"
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("in %ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("in %dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("in %dd %dh", int(d.Hours()/24), int(d.Hours())%24)
	}
}

// Uptime renders a compact duration.
func Uptime(d time.Duration) string {
	if d < 0 {
		return Dash
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	secs := int(d.Seconds()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %02dm %02ds", hours, mins, secs)
	}
	return fmt.Sprintf("%dm %02ds", mins, secs)
}

// Bytes renders a binary byte count.
func Bytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// Rate renders bytes per second.
func Rate(bytesPerSecond float64) string {
	if bytesPerSecond <= 0 {
		return "0 B/s"
	}
	return Bytes(uint64(bytesPerSecond)) + "/s"
}

// Progress renders real completed/total progress; total zero is indeterminate
// and never a fabricated percentage.
func Progress(completed, total uint32) string {
	if total == 0 {
		return fmt.Sprintf("%d", completed)
	}
	return fmt.Sprintf("%d/%d", completed, total)
}

// StateLabel renders a daemon state.
func StateLabel(s viewmodel.State) string {
	switch s {
	case viewmodel.StateStarting:
		return "STARTING"
	case viewmodel.StateIdle:
		return "IDLE"
	case viewmodel.StateConnecting:
		return "CONNECTING"
	case viewmodel.StateConnected:
		return "CONNECTED"
	case viewmodel.StateFailover:
		return "FAILOVER"
	case viewmodel.StateNoAvailable:
		return "NO AVAILABLE NODES"
	case viewmodel.StateCoreError:
		return "CORE ERROR"
	case viewmodel.StateStopping:
		return "STOPPING"
	default:
		return "UNKNOWN"
	}
}

// DesiredLabel renders the persisted desired connectivity.
func DesiredLabel(d viewmodel.Desired) string {
	switch d {
	case viewmodel.DesiredAuto:
		return "automatic"
	case viewmodel.DesiredDisconnected:
		return "disconnected (manual)"
	default:
		return "unknown"
	}
}

// CoreStateLabel renders a core lifecycle state.
func CoreStateLabel(s viewmodel.CoreState) string {
	switch s {
	case viewmodel.CoreStateStopped:
		return "STOPPED"
	case viewmodel.CoreStateStarting:
		return "STARTING"
	case viewmodel.CoreStateReady:
		return "READY"
	case viewmodel.CoreStateDegraded:
		return "DEGRADED"
	case viewmodel.CoreStateError:
		return "ERROR"
	case viewmodel.CoreStateStopping:
		return "STOPPING"
	default:
		return "UNKNOWN"
	}
}

// HealthLabel renders the node-level aggregate health.
func HealthLabel(h viewmodel.Health) string {
	switch h {
	case viewmodel.HealthHealthy:
		return "HEALTHY"
	case viewmodel.HealthDegraded:
		return "DEGRADED"
	case viewmodel.HealthUnhealthy:
		return "FAILED"
	case viewmodel.HealthIncompatible:
		return "INCOMPATIBLE"
	case viewmodel.HealthDisabled:
		return "DISABLED"
	default:
		return "UNKNOWN"
	}
}

// HealthRank orders health for stable sorting (healthy first).
func HealthRank(h viewmodel.Health) int {
	switch h {
	case viewmodel.HealthHealthy:
		return 0
	case viewmodel.HealthDegraded:
		return 1
	case viewmodel.HealthUnknown:
		return 2
	case viewmodel.HealthUnhealthy:
		return 3
	case viewmodel.HealthIncompatible:
		return 4
	case viewmodel.HealthDisabled:
		return 5
	default:
		return 2
	}
}

// EligibilityLabel renders node pool eligibility.
func EligibilityLabel(e viewmodel.Eligibility) string {
	switch e {
	case viewmodel.EligibilityEligible:
		return "ELIGIBLE"
	case viewmodel.EligibilityDisabled:
		return "DISABLED"
	case viewmodel.EligibilityIncompatible:
		return "INCOMPATIBLE"
	case viewmodel.EligibilityCapacity:
		return "CAPACITY EXCLUDED"
	case viewmodel.EligibilityNotInPool:
		return "NOT IN POOL"
	case viewmodel.EligibilityBlocked:
		return "BLOCKED"
	default:
		return "UNKNOWN"
	}
}

// LoadLabel renders whether the running core accepted the node.
func LoadLabel(l viewmodel.LoadState) string {
	switch l {
	case viewmodel.LoadStateLoaded:
		return "LOADED"
	case viewmodel.LoadStateNotLoaded:
		return "NOT LOADED"
	default:
		return "UNKNOWN"
	}
}

// CheckOutcomeLabel renders the authoritative per-check result.
func CheckOutcomeLabel(o viewmodel.CheckOutcome) string {
	switch o {
	case viewmodel.CheckOutcomeNotRun:
		return "NOT RUN"
	case viewmodel.CheckOutcomeChecking:
		return "CHECKING"
	case viewmodel.CheckOutcomePass:
		return "PASS"
	case viewmodel.CheckOutcomeFail:
		return "FAIL"
	case viewmodel.CheckOutcomeSkipped:
		return "SKIPPED"
	case viewmodel.CheckOutcomeStale:
		return "STALE"
	case viewmodel.CheckOutcomeUnsupported:
		return "UNSUPPORTED"
	case viewmodel.CheckOutcomeUnavailable:
		return "UNAVAILABLE"
	case viewmodel.CheckOutcomeNotNeeded:
		return "NOT NEEDED"
	default:
		return "NOT RUN"
	}
}

// CheckKindLabel renders a logical check name.
func CheckKindLabel(k viewmodel.CheckKind) string {
	switch k {
	case viewmodel.CheckKindVPN:
		return "VPN connect"
	case viewmodel.CheckKindFallback:
		return "Fallback"
	case viewmodel.CheckKindPing:
		return "Ping"
	default:
		return "Check"
	}
}

// ProtocolLabel renders a compact protocol label.
func ProtocolLabel(p viewmodel.Protocol) string {
	switch p {
	case viewmodel.ProtocolVLESS:
		return "VLESS"
	case viewmodel.ProtocolVMess:
		return "VMESS"
	case viewmodel.ProtocolTrojan:
		return "TROJAN"
	case viewmodel.ProtocolHysteria2:
		return "HY2"
	case viewmodel.ProtocolShadowsocks:
		return "SS"
	case viewmodel.ProtocolTUIC:
		return "TUIC"
	case viewmodel.ProtocolAnyTLS:
		return "ANYTLS"
	case viewmodel.ProtocolMieru:
		return "MIERU"
	case viewmodel.ProtocolSudoku:
		return "SUDOKU"
	case viewmodel.ProtocolSnell:
		return "SNELL"
	case viewmodel.ProtocolShadowsocksR:
		return "SSR"
	case viewmodel.ProtocolHysteria:
		return "HY"
	case viewmodel.ProtocolShadowQUIC:
		return "SQUIC"
	case viewmodel.ProtocolWireGuard:
		return "WG"
	case viewmodel.ProtocolMASQUE:
		return "MASQUE"
	case viewmodel.ProtocolOpenVPN:
		return "OVPN"
	default:
		return "UNKNOWN"
	}
}

// TransportLabel renders a compact transport label.
func TransportLabel(t viewmodel.Transport) string {
	switch t {
	case viewmodel.TransportTCP:
		return "TCP"
	case viewmodel.TransportWS:
		return "WS"
	case viewmodel.TransportGRPC:
		return "GRPC"
	case viewmodel.TransportHTTP:
		return "HTTP"
	case viewmodel.TransportH2:
		return "H2"
	case viewmodel.TransportXHTTP:
		return "XHTTP"
	case viewmodel.TransportQUIC:
		return "QUIC"
	case viewmodel.TransportKCP:
		return "KCP"
	default:
		return Dash
	}
}

// ProtocolTransport renders "VLESS/XHTTP" or just the protocol.
func ProtocolTransport(p viewmodel.Protocol, t viewmodel.Transport) string {
	label := ProtocolLabel(p)
	if tr := TransportLabel(t); tr != Dash {
		return label + "/" + tr
	}
	return label
}

// SecurityLabel renders the security mode.
func SecurityLabel(s viewmodel.Security) string {
	switch s {
	case viewmodel.SecurityNone:
		return "NONE"
	case viewmodel.SecurityTLS:
		return "TLS"
	case viewmodel.SecurityReality:
		return "REALITY"
	default:
		return Dash
	}
}

// CapabilityLabel renders support+availability as distinct words, never a bare
// boolean.
func CapabilityLabel(c viewmodel.CapabilityStatusView) string {
	support := strings.ToLower(string(c.Support))
	if support == "unspecified" || support == "" {
		support = "unknown"
	}
	switch c.Availability {
	case viewmodel.AvailabilityReady:
		return "available"
	case viewmodel.AvailabilityStopped:
		return "unavailable — core stopped"
	case viewmodel.AvailabilityBlocked:
		if c.Support == viewmodel.SupportUnknown {
			return "blocked — verification failed"
		}
		return "blocked"
	case viewmodel.AvailabilityError:
		return "error — see diagnostics"
	}
	return support
}

// ListenerLabel renders the SOCKS5 listener state.
func ListenerLabel(s viewmodel.ListenerState) string {
	switch s {
	case viewmodel.ListenerConfigured:
		return "configured"
	case viewmodel.ListenerListening:
		return "listening"
	case viewmodel.ListenerVerified:
		return "verified"
	case viewmodel.ListenerStopped:
		return "stopped"
	case viewmodel.ListenerError:
		return "error"
	default:
		return "unknown"
	}
}

// ReasonText returns the redacted display message, or a short code fallback.
func ReasonText(r viewmodel.Reason) string {
	if r.Message != "" {
		return r.Message
	}
	if r.Code == "" || r.Code == viewmodel.ReasonNone {
		return ""
	}
	return strings.ReplaceAll(string(r.Code), "_", " ")
}

// LogLevelLabel renders a log level.
func LogLevelLabel(l viewmodel.LogLevel) string {
	switch l {
	case viewmodel.LogLevelDebug:
		return "DEBUG"
	case viewmodel.LogLevelInfo:
		return "INFO"
	case viewmodel.LogLevelWarn:
		return "WARN"
	case viewmodel.LogLevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

// LogLevelRank orders levels for filtering.
func LogLevelRank(l viewmodel.LogLevel) int {
	switch l {
	case viewmodel.LogLevelDebug:
		return 1
	case viewmodel.LogLevelInfo:
		return 2
	case viewmodel.LogLevelWarn:
		return 3
	case viewmodel.LogLevelError:
		return 4
	default:
		return 0
	}
}

// BoolYesNo renders a boolean as yes/no.
func BoolYesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
