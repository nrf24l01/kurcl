package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	// maxLogEntries bounds the in-memory log buffer. The daemon may emit more,
	// but the TUI never grows without bound.
	maxLogEntries = 2000
	// maxDetailBytes bounds cached node detail text per node.
	maxDetailBytes = 64 * 1024
	// maxLogSeenSlack bounds the per-generation seen-sequence set slightly
	// above the log buffer so replay dedupe stays effective without unbounded
	// memory growth.
	maxLogSeenSlack = 64
)

func formatTimestamp(ts *timestamppb.Timestamp) string {
	if ts == nil || (ts.Seconds == 0 && ts.Nanos == 0) {
		return "—"
	}
	return ts.AsTime().Local().Format("2006-01-02 15:04:05")
}

func formatClock(ts *timestamppb.Timestamp) string {
	if ts == nil || (ts.Seconds == 0 && ts.Nanos == 0) {
		return "—"
	}
	return ts.AsTime().Local().Format("15:04:05")
}

func formatAge(ts *timestamppb.Timestamp, now time.Time) string {
	if ts == nil || (ts.Seconds == 0 && ts.Nanos == 0) {
		return "—"
	}
	d := now.Sub(ts.AsTime())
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

func formatUptime(seconds int64) string {
	if seconds < 0 {
		return "—"
	}
	d := time.Duration(seconds) * time.Second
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

func formatLatency(ms float64, present bool) string {
	if !present || ms <= 0 {
		return "—"
	}
	if ms < 10 {
		return fmt.Sprintf("%.1f ms", ms)
	}
	return fmt.Sprintf("%.0f ms", ms)
}

func formatBytes(n uint64) string {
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

func formatRate(bytesPerSecond float64) string {
	if bytesPerSecond <= 0 {
		return "0 B/s"
	}
	return formatBytes(uint64(bytesPerSecond)) + "/s"
}

func formatPercent(completed, total uint32) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%d/%d", completed, total)
}

func daemonStateLabel(s kurclv1.DaemonState) string {
	switch s {
	case kurclv1.DaemonState_DAEMON_STATE_STARTING:
		return "STARTING"
	case kurclv1.DaemonState_DAEMON_STATE_IDLE:
		return "IDLE"
	case kurclv1.DaemonState_DAEMON_STATE_CONNECTING:
		return "CONNECTING"
	case kurclv1.DaemonState_DAEMON_STATE_CONNECTED:
		return "CONNECTED"
	case kurclv1.DaemonState_DAEMON_STATE_FAILOVER:
		return "FAILOVER"
	case kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES:
		return "NO_AVAILABLE_NODES"
	case kurclv1.DaemonState_DAEMON_STATE_CORE_ERROR:
		return "CORE_ERROR"
	case kurclv1.DaemonState_DAEMON_STATE_STOPPING:
		return "STOPPING"
	default:
		return "UNKNOWN"
	}
}

func desiredLabel(d kurclv1.DesiredConnectivity) string {
	switch d {
	case kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO:
		return "AUTO"
	case kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED:
		return "DISCONNECTED"
	default:
		return "UNSPECIFIED"
	}
}

func coreStateLabel(s kurclv1.CoreLifecycleState) string {
	switch s {
	case kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPED:
		return "STOPPED"
	case kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STARTING:
		return "STARTING"
	case kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_READY:
		return "READY"
	case kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_DEGRADED:
		return "DEGRADED"
	case kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_ERROR:
		return "ERROR"
	case kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPING:
		return "STOPPING"
	default:
		return "UNKNOWN"
	}
}

func healthLabel(s kurclv1.HealthState) string {
	switch s {
	case kurclv1.HealthState_HEALTH_STATE_HEALTHY:
		return "OK"
	case kurclv1.HealthState_HEALTH_STATE_DEGRADED:
		return "DEGRADED"
	case kurclv1.HealthState_HEALTH_STATE_UNHEALTHY:
		return "FAIL"
	case kurclv1.HealthState_HEALTH_STATE_INCOMPATIBLE:
		return "INCOMPATIBLE"
	case kurclv1.HealthState_HEALTH_STATE_DISABLED:
		return "DISABLED"
	case kurclv1.HealthState_HEALTH_STATE_UNKNOWN:
		return "UNKNOWN"
	default:
		return "UNKNOWN"
	}
}

func healthRank(s kurclv1.HealthState) int {
	switch s {
	case kurclv1.HealthState_HEALTH_STATE_HEALTHY:
		return 0
	case kurclv1.HealthState_HEALTH_STATE_DEGRADED:
		return 1
	case kurclv1.HealthState_HEALTH_STATE_UNKNOWN:
		return 2
	case kurclv1.HealthState_HEALTH_STATE_UNHEALTHY:
		return 3
	case kurclv1.HealthState_HEALTH_STATE_INCOMPATIBLE:
		return 4
	case kurclv1.HealthState_HEALTH_STATE_DISABLED:
		return 5
	default:
		return 2
	}
}

func protocolLabel(p kurclv1.Protocol) string {
	switch p {
	case kurclv1.Protocol_PROTOCOL_VLESS:
		return "VLESS"
	case kurclv1.Protocol_PROTOCOL_VMESS:
		return "VMess"
	case kurclv1.Protocol_PROTOCOL_TROJAN:
		return "Trojan"
	case kurclv1.Protocol_PROTOCOL_HYSTERIA2:
		return "Hysteria2"
	case kurclv1.Protocol_PROTOCOL_SHADOWSOCKS:
		return "Shadowsocks"
	case kurclv1.Protocol_PROTOCOL_TUIC:
		return "TUIC"
	default:
		return "Unknown"
	}
}

func transportLabel(t kurclv1.Transport) string {
	switch t {
	case kurclv1.Transport_TRANSPORT_TCP:
		return "TCP"
	case kurclv1.Transport_TRANSPORT_WS:
		return "WS"
	case kurclv1.Transport_TRANSPORT_GRPC:
		return "gRPC"
	case kurclv1.Transport_TRANSPORT_HTTP:
		return "HTTP"
	case kurclv1.Transport_TRANSPORT_H2:
		return "H2"
	case kurclv1.Transport_TRANSPORT_XHTTP:
		return "XHTTP"
	case kurclv1.Transport_TRANSPORT_QUIC:
		return "QUIC"
	case kurclv1.Transport_TRANSPORT_KCP:
		return "KCP"
	default:
		return "—"
	}
}

func securityLabel(s kurclv1.SecurityMode) string {
	switch s {
	case kurclv1.SecurityMode_SECURITY_MODE_NONE:
		return "none"
	case kurclv1.SecurityMode_SECURITY_MODE_TLS:
		return "TLS"
	case kurclv1.SecurityMode_SECURITY_MODE_REALITY:
		return "REALITY"
	default:
		return "—"
	}
}

func checkLabel(c kurclv1.CheckType) string {
	switch c {
	case kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT:
		return "vpn"
	case kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT:
		return "fallback"
	case kurclv1.CheckType_CHECK_TYPE_PING:
		return "ping"
	default:
		return "check"
	}
}

func logLevelLabel(l kurclv1.LogLevel) string {
	switch l {
	case kurclv1.LogLevel_LOG_LEVEL_DEBUG:
		return "DEBUG"
	case kurclv1.LogLevel_LOG_LEVEL_INFO:
		return "INFO"
	case kurclv1.LogLevel_LOG_LEVEL_WARN:
		return "WARN"
	case kurclv1.LogLevel_LOG_LEVEL_ERROR:
		return "ERROR"
	default:
		return "INFO"
	}
}

func protocolTransport(n *kurclv1.NodeSummary) string {
	if n == nil {
		return "—"
	}
	p := protocolLabel(n.GetProtocol())
	if t := transportLabel(n.GetTransport()); t != "—" {
		return p + "/" + t
	}
	return p
}

func sourceNames(ids []string, subs []*kurclv1.Subscription) string {
	if len(ids) == 0 {
		return "manual"
	}
	byID := make(map[string]string, len(subs))
	for _, sub := range subs {
		if sub != nil {
			byID[sub.GetId()] = sub.GetName()
		}
	}
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if name, ok := byID[id]; ok && name != "" {
			names = append(names, sanitizeLine(name))
		} else if id != "" {
			names = append(names, sanitizeLine(id))
		}
	}
	if len(names) == 0 {
		return "manual"
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func shortID(id string) string {
	id = sanitizeLine(id)
	if len(id) <= 12 {
		return id
	}
	return id[:12] + "…"
}

func boolLabel(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func trimForWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if len([]rune(s)) <= width {
		return s
	}
	runes := []rune(s)
	if width <= 1 {
		return string(runes[:width])
	}
	return string(runes[:width-1]) + "…"
}

func scalarString(v any) string {
	switch x := v.(type) {
	case nil:
		return "—"
	case string:
		if x == "" {
			return `""`
		}
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}
