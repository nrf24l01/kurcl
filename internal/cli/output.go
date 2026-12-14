package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
)

func enumLabel(value fmt.Stringer, prefix string) string {
	text := value.String()
	text = strings.TrimPrefix(text, prefix)
	if text == "" {
		return "UNSPECIFIED"
	}
	return text
}

func daemonStateLabel(state kurclv1.DaemonState) string {
	if state == kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES {
		return "NO WORKING PROXY"
	}
	return enumLabel(state, "DAEMON_STATE_")
}

func desiredLabel(desired kurclv1.DesiredConnectivity) string {
	return enumLabel(desired, "DESIRED_CONNECTIVITY_")
}

// autoSwitchLabel answers "will kurcl move me if this proxy dies?" from the
// effective routing mode; absent/unsupported routing reports honestly.
func autoSwitchLabel(routing *kurclv1.RoutingStatus) string {
	if routing == nil || !routing.GetSupported() {
		return "unsupported by this daemon"
	}
	switch routing.GetEffectiveMode() {
	case kurclv1.RouteMode_ROUTE_MODE_SINGLE:
		return "off (pinned)"
	case kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN:
		return "on (round-robin)"
	case kurclv1.RouteMode_ROUTE_MODE_STICKY:
		return "on"
	default:
		return "unknown"
	}
}

func coreStateLabel(state kurclv1.CoreLifecycleState) string {
	return enumLabel(state, "CORE_LIFECYCLE_STATE_")
}

func healthLabel(state kurclv1.HealthState) string {
	return enumLabel(state, "HEALTH_STATE_")
}

func protocolLabel(protocol kurclv1.Protocol) string {
	return enumLabel(protocol, "PROTOCOL_")
}

func transportLabel(transport kurclv1.Transport) string {
	return enumLabel(transport, "TRANSPORT_")
}

func securityLabel(security kurclv1.SecurityMode) string {
	return enumLabel(security, "SECURITY_MODE_")
}

func checkLabel(check kurclv1.CheckType) string {
	return strings.ToLower(enumLabel(check, "CHECK_TYPE_"))
}

func logLevelLabel(level kurclv1.LogLevel) string {
	return strings.ToLower(enumLabel(level, "LOG_LEVEL_"))
}

func formatDuration(value time.Duration) string {
	if value <= 0 {
		return "-"
	}
	if value < time.Second {
		return value.Round(time.Millisecond).String()
	}
	return value.Round(time.Second).String()
}

func formatUptime(seconds int64) string {
	if seconds <= 0 {
		return "-"
	}
	return formatDuration(time.Duration(seconds) * time.Second)
}

func formatTimestamp(ts *timestamppb.Timestamp) string {
	if ts == nil || !ts.IsValid() {
		return "-"
	}
	return ts.AsTime().Local().Format("2006-01-02 15:04:05")
}

func formatLatency(milliseconds float64) string {
	if milliseconds <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f ms", milliseconds)
}

func formatBytes(value uint64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	div, exp := uint64(unit), 0
	for n := value / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(value)/float64(div), "KMGTPE"[exp])
}

func formatRate(bytes uint64) string {
	return formatBytes(bytes) + "/s"
}

func shortID(id string) string {
	id = sanitizeLine(id)
	if len(id) <= 12 {
		return id
	}
	// Truncate on a rune boundary so a multi-byte id is never split.
	runes := []rune(id)
	if len(runes) <= 12 {
		return string(runes)
	}
	return string(runes[:12])
}

func newTable(out io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
}

func selectedNode(nodes []*kurclv1.NodeSummary, id string) *kurclv1.NodeSummary {
	if id == "" {
		return nil
	}
	for _, node := range nodes {
		if node.GetId() == id {
			return node
		}
	}
	return nil
}

func printSnapshot(cmdOut io.Writer, snapshot *kurclv1.GetSnapshotResponse) {
	status := snapshot.GetStatus()
	fmt.Fprintf(cmdOut, "State:        %s\n", daemonStateLabel(status.GetState()))
	fmt.Fprintf(cmdOut, "Desired:      %s\n", desiredLabel(status.GetDesiredConnectivity()))
	fmt.Fprintf(cmdOut, "Auto-switch:  %s\n", autoSwitchLabel(status.GetRouting()))
	core := status.GetCore()
	fmt.Fprintf(cmdOut, "Core:         %s %s (%s)\n", sanitizeLine(core.GetId()), sanitizeLine(core.GetVersion()), coreStateLabel(core.GetState()))
	fmt.Fprintf(cmdOut, "SOCKS5/HTTP:  %s\n", sanitizeLine(status.GetSocks5Address()))
	if selection := status.GetSelection(); selection != nil {
		label := sanitizeLine(selection.GetNodeId())
		if node := selectedNode(snapshot.GetNodes(), selection.GetNodeId()); node != nil {
			label = sanitizeLine(node.GetName()) + " (" + shortID(node.GetId()) + ")"
			if latency := formatLatency(node.GetLatencyMs()); latency != "-" {
				label += ", " + latency
			}
		}
		fmt.Fprintf(cmdOut, "Selected:     %s\n", label)
	} else {
		fmt.Fprintln(cmdOut, "Selected:     none")
	}
	fmt.Fprintf(cmdOut, "Uptime:       %s\n", formatUptime(status.GetUptimeSeconds()))
	fmt.Fprintf(cmdOut, "Config:       %s\n", sanitizeLine(status.GetConfigPath()))
	if status.GetLastError() != "" {
		fmt.Fprintf(cmdOut, "Last error:   %s\n", sanitizeLine(status.GetLastError()))
	}
	if core.GetLastError() != "" {
		fmt.Fprintf(cmdOut, "Core error:   %s\n", sanitizeLine(core.GetLastError()))
	}
}

func printStatusShort(out io.Writer, status *kurclv1.DaemonStatus) {
	if status == nil {
		fmt.Fprintln(out, "state=UNSPECIFIED")
		return
	}
	fmt.Fprintf(out, "state=%s desired=%s core=%s socks5=%s",
		daemonStateLabel(status.GetState()),
		desiredLabel(status.GetDesiredConnectivity()),
		coreStateLabel(status.GetCore().GetState()),
		sanitizeLine(status.GetSocks5Address()))
	if selection := status.GetSelection(); selection != nil {
		fmt.Fprintf(out, " selected=%s", sanitizeLine(selection.GetNodeId()))
	}
	fmt.Fprintln(out)
}
