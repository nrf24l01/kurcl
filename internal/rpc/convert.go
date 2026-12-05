package rpc

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
)

func timestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value)
}

func duration(value time.Duration) *durationpb.Duration {
	if value == 0 {
		return nil
	}
	return durationpb.New(value)
}

func latencyPointer(value *time.Duration) *float64 {
	if value == nil || *value <= 0 {
		return nil
	}
	milliseconds := float64(*value) / float64(time.Millisecond)
	return &milliseconds
}

func daemonStateToProto(state contract.DaemonState) kurclv1.DaemonState {
	switch state {
	case contract.DaemonStarting:
		return kurclv1.DaemonState_DAEMON_STATE_STARTING
	case contract.DaemonIdle:
		return kurclv1.DaemonState_DAEMON_STATE_IDLE
	case contract.DaemonConnecting:
		return kurclv1.DaemonState_DAEMON_STATE_CONNECTING
	case contract.DaemonConnected:
		return kurclv1.DaemonState_DAEMON_STATE_CONNECTED
	case contract.DaemonFailover:
		return kurclv1.DaemonState_DAEMON_STATE_FAILOVER
	case contract.DaemonNoAvailableNodes:
		return kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES
	case contract.DaemonCoreError:
		return kurclv1.DaemonState_DAEMON_STATE_CORE_ERROR
	case contract.DaemonStopping:
		return kurclv1.DaemonState_DAEMON_STATE_STOPPING
	default:
		return kurclv1.DaemonState_DAEMON_STATE_UNSPECIFIED
	}
}

func desiredToProto(desired storage.DesiredConnectivity) kurclv1.DesiredConnectivity {
	switch desired {
	case storage.DesiredConnected:
		return kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO
	case storage.DesiredDisconnected:
		return kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED
	default:
		return kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_UNSPECIFIED
	}
}

func coreStateToProto(state core.State) kurclv1.CoreLifecycleState {
	switch state {
	case core.StateStopped:
		return kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPED
	case core.StateStarting:
		return kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STARTING
	case core.StateReady:
		return kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_READY
	case core.StateDegraded:
		return kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_DEGRADED
	case core.StateError:
		return kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_ERROR
	case core.StateStopping:
		return kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_STOPPING
	default:
		return kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_UNSPECIFIED
	}
}

func healthStateToProto(state selector.HealthStatus) kurclv1.HealthState {
	switch state {
	case selector.HealthHealthy:
		return kurclv1.HealthState_HEALTH_STATE_HEALTHY
	case selector.HealthDegraded:
		return kurclv1.HealthState_HEALTH_STATE_DEGRADED
	case selector.HealthUnhealthy:
		return kurclv1.HealthState_HEALTH_STATE_UNHEALTHY
	case selector.HealthIncompatible:
		return kurclv1.HealthState_HEALTH_STATE_INCOMPATIBLE
	case selector.HealthDisabled:
		return kurclv1.HealthState_HEALTH_STATE_DISABLED
	case selector.HealthUnknown:
		return kurclv1.HealthState_HEALTH_STATE_UNKNOWN
	default:
		return kurclv1.HealthState_HEALTH_STATE_UNSPECIFIED
	}
}

func checkToProto(check core.ProbeKind) kurclv1.CheckType {
	switch check {
	case core.ProbeVPNConnect:
		return kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT
	case core.ProbeFallbackConnect:
		return kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT
	case core.ProbePing:
		return kurclv1.CheckType_CHECK_TYPE_PING
	default:
		return kurclv1.CheckType_CHECK_TYPE_UNSPECIFIED
	}
}

func checkFromProto(check kurclv1.CheckType) (core.ProbeKind, error) {
	switch check {
	case kurclv1.CheckType_CHECK_TYPE_UNSPECIFIED:
		return "", nil
	case kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT:
		return core.ProbeVPNConnect, nil
	case kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT:
		return core.ProbeFallbackConnect, nil
	case kurclv1.CheckType_CHECK_TYPE_PING:
		return core.ProbePing, nil
	default:
		return "", fmt.Errorf("unknown check type %d", check)
	}
}

func protocolToProto(protocol node.Protocol) kurclv1.Protocol {
	switch protocol {
	case node.ProtocolVLESS:
		return kurclv1.Protocol_PROTOCOL_VLESS
	case node.ProtocolVMess:
		return kurclv1.Protocol_PROTOCOL_VMESS
	case node.ProtocolTrojan:
		return kurclv1.Protocol_PROTOCOL_TROJAN
	case node.ProtocolHysteria2:
		return kurclv1.Protocol_PROTOCOL_HYSTERIA2
	case node.ProtocolShadowsocks:
		return kurclv1.Protocol_PROTOCOL_SHADOWSOCKS
	case node.ProtocolTUIC:
		return kurclv1.Protocol_PROTOCOL_TUIC
	default:
		return kurclv1.Protocol_PROTOCOL_UNSPECIFIED
	}
}

func transportToProto(transport node.Transport) kurclv1.Transport {
	switch transport {
	case node.TransportTCP:
		return kurclv1.Transport_TRANSPORT_TCP
	case node.TransportWebSocket:
		return kurclv1.Transport_TRANSPORT_WS
	case node.TransportGRPC:
		return kurclv1.Transport_TRANSPORT_GRPC
	case node.TransportHTTP:
		return kurclv1.Transport_TRANSPORT_HTTP
	case node.TransportH2:
		return kurclv1.Transport_TRANSPORT_H2
	case node.TransportXHTTP:
		return kurclv1.Transport_TRANSPORT_XHTTP
	case node.TransportQUIC:
		return kurclv1.Transport_TRANSPORT_QUIC
	case node.TransportKCP:
		return kurclv1.Transport_TRANSPORT_KCP
	default:
		return kurclv1.Transport_TRANSPORT_UNSPECIFIED
	}
}

func securityToProto(security node.SecurityMode) kurclv1.SecurityMode {
	switch security {
	case node.SecurityNone:
		return kurclv1.SecurityMode_SECURITY_MODE_NONE
	case node.SecurityTLS:
		return kurclv1.SecurityMode_SECURITY_MODE_TLS
	case node.SecurityReality:
		return kurclv1.SecurityMode_SECURITY_MODE_REALITY
	default:
		return kurclv1.SecurityMode_SECURITY_MODE_UNSPECIFIED
	}
}

func logLevelToProto(level core.LogLevel) kurclv1.LogLevel {
	switch level {
	case core.LogDebug:
		return kurclv1.LogLevel_LOG_LEVEL_DEBUG
	case core.LogInfo:
		return kurclv1.LogLevel_LOG_LEVEL_INFO
	case core.LogWarn:
		return kurclv1.LogLevel_LOG_LEVEL_WARN
	case core.LogError:
		return kurclv1.LogLevel_LOG_LEVEL_ERROR
	default:
		return kurclv1.LogLevel_LOG_LEVEL_UNSPECIFIED
	}
}

func logLevelFromProto(level kurclv1.LogLevel) core.LogLevel {
	switch level {
	case kurclv1.LogLevel_LOG_LEVEL_DEBUG:
		return core.LogDebug
	case kurclv1.LogLevel_LOG_LEVEL_INFO:
		return core.LogInfo
	case kurclv1.LogLevel_LOG_LEVEL_WARN:
		return core.LogWarn
	case kurclv1.LogLevel_LOG_LEVEL_ERROR:
		return core.LogError
	default:
		return ""
	}
}

func logLevelRank(level core.LogLevel) int {
	switch level {
	case core.LogDebug:
		return 1
	case core.LogInfo:
		return 2
	case core.LogWarn:
		return 3
	case core.LogError:
		return 4
	default:
		return 0
	}
}

func statusToProto(status contract.Status) *kurclv1.DaemonStatus {
	message := &kurclv1.DaemonStatus{
		State:               daemonStateToProto(status.State),
		DesiredConnectivity: desiredToProto(status.Desired),
		Core:                coreStatusToProto(status.Core),
		Socks5Address:       status.SOCKS5Address,
		UptimeSeconds:       int64(status.Uptime / time.Second),
		EventSequence:       status.EventSequence,
		AppVersion:          status.AppVersion,
		ConfigPath:          status.ConfigPath,
		LastError:           sanitizeMessage(status.LastError),
	}
	if status.Selection != nil {
		message.Selection = selectionToProto(*status.Selection)
	}
	return message
}

func selectionToProto(selection contract.Selection) *kurclv1.Selection {
	return &kurclv1.Selection{
		NodeId:     selection.NodeID,
		Generation: selection.Generation,
		SelectedAt: timestamp(selection.SelectedAt),
	}
}

func coreStatusToProto(status contract.CoreStatus) *kurclv1.CoreStatus {
	message := &kurclv1.CoreStatus{
		Id:        status.ID,
		Version:   status.Version,
		State:     coreStateToProto(status.State),
		Since:     timestamp(status.Since),
		LastError: sanitizeMessage(status.LastError),
	}
	for _, listener := range status.Listeners {
		message.Listeners = append(message.Listeners, &kurclv1.ListenerStatus{
			Name:       listener.Name,
			Network:    listener.Network,
			Address:    listener.Address,
			Listening:  listener.Listening,
			VerifiedAt: timestamp(listener.VerifiedAt),
		})
	}
	return message
}

func snapshotToProto(snapshot contract.Snapshot) *kurclv1.GetSnapshotResponse {
	response := &kurclv1.GetSnapshotResponse{
		Status:           statusToProto(snapshot.Status),
		CoreCapabilities: capabilitiesToProto(snapshot.CoreCapabilities),
		Cursor: &kurclv1.EventCursor{
			Sequence:   snapshot.Cursor.Sequence,
			SnapshotId: snapshot.Cursor.SnapshotID,
		},
	}
	for _, n := range snapshot.Nodes {
		response.Nodes = append(response.Nodes, nodeSummaryToProto(n))
	}
	for _, sub := range snapshot.Subscriptions {
		response.Subscriptions = append(response.Subscriptions, subscriptionToProto(sub))
	}
	return response
}

func nodeSummaryToProto(value contract.Node) *kurclv1.NodeSummary {
	n := value.Node
	summary := &kurclv1.NodeSummary{
		Id:           string(n.ID),
		Name:         n.Name,
		Enabled:      n.Enabled,
		Protocol:     protocolToProto(n.Protocol),
		Transport:    transportToProto(n.Transport.Type),
		Security:     securityToProto(n.Security.Mode),
		Server:       n.Server,
		Port:         uint32(n.Port),
		Health:       healthStateToProto(value.Health.State),
		LatencyMs:    latencyPointer(value.Health.Latency),
		LastChecked:  timestamp(value.Health.LastChecked),
		SourceIds:    append([]string(nil), value.SourceIDs...),
		Active:       value.Active,
		HealthReason: sanitizeMessage(value.Health.Reason),
		Warnings:     mergeWarnings(value.Warnings, n.SecurityWarnings()),
	}
	if len(summary.SourceIds) == 0 {
		summary.SourceIds = append([]string(nil), n.Metadata.SubscriptionIDs...)
	}
	return summary
}

func nodeDetailToProto(value contract.Node) *kurclv1.NodeDetail {
	// Centralize redaction: the default RPC serializer must not maintain its own
	// policy. internal/node owns redaction; we serialize its display-only copy and
	// only detect whether the transport path changed to attach a warning.
	redacted := value.Node.Redacted()
	detail := &kurclv1.NodeDetail{
		Summary:    nodeSummaryToProto(value),
		Connection: connectionToProto(redacted, redacted.Transport.Path != value.Node.Transport.Path),
	}
	for _, check := range value.Health.Checks {
		detail.Checks = append(detail.Checks, healthResultToProto(check))
	}
	return detail
}

// connectionToProto maps an already-redacted node (see node.Node.Redacted) into
// its DTO. It performs no redaction of its own: paths, headers and protocol
// options are copied verbatim so the RPC view can never be weaker than the
// centralized node policy.
func connectionToProto(n node.Node, pathRedacted bool) *kurclv1.NodeConnection {
	warnings := mergeWarnings(nil, n.SecurityWarnings())
	if pathRedacted {
		warnings = mergeWarnings(warnings, []string{"transport path redacted (may contain a credential)"})
	}
	connection := &kurclv1.NodeConnection{
		Protocol:             protocolToProto(n.Protocol),
		Server:               n.Server,
		Port:                 uint32(n.Port),
		Transport:            transportToProto(n.Transport.Type),
		Security:             securityToProto(n.Security.Mode),
		ServerName:           n.Security.ServerName,
		Alpn:                 append([]string(nil), n.Security.ALPN...),
		Fingerprint:          n.Security.Fingerprint,
		AllowInsecure:        n.Security.AllowInsecure,
		TransportHost:        n.Transport.Host,
		TransportPath:        n.Transport.Path,
		TransportMode:        n.Transport.Mode,
		Flow:                 n.ProtocolOptions.Flow,
		Udp:                  boolExtra(n.ProtocolOptions.Extra, "udp"),
		Warnings:             warnings,
		TransportServiceName: n.Transport.ServiceName,
		Headers:              mapHeaders(n.Transport.Headers),
		ProtocolOptions:      mapProtocolOptions(n.ProtocolOptions.Extra),
	}
	if n.Security.Reality != nil {
		connection.RealityPublicKey = n.Security.Reality.PublicKey
		connection.RealityShortId = n.Security.Reality.ShortID
	}
	return connection
}

func healthResultToProto(result contract.HealthResult) *kurclv1.HealthCheckResult {
	message := &kurclv1.HealthCheckResult{
		NodeId:        result.NodeID,
		Check:         checkToProto(result.Check),
		State:         healthStateToProto(result.State),
		At:            timestamp(result.At),
		Duration:      duration(result.Duration),
		LatencyMs:     latencyPointer(result.Latency),
		StatusCode:    int32(result.StatusCode),
		ErrorCategory: result.ErrorCategory,
		InProgress:    result.InProgress,
		Target:        result.Target,
		SamplesTotal:  result.SamplesTotal,
		SamplesFailed: result.SamplesFailed,
		FailureReason: sanitizeMessage(result.FailureReason),
	}
	for _, sample := range result.Samples {
		message.Samples = append(message.Samples, &kurclv1.ProbeSample{
			LatencyMs:  latencyPointer(sample.Latency),
			StatusCode: int32(sample.StatusCode),
			Ok:         sample.OK,
			Failure:    sample.Failure,
		})
	}
	return message
}

func subscriptionToProto(view subscription.SubscriptionView) *kurclv1.Subscription {
	return &kurclv1.Subscription{
		Id:              view.ID,
		Name:            view.Name,
		RedactedUrl:     view.RedactedURL,
		Enabled:         view.Enabled,
		NodeCount:       uint32(view.NodeCount),
		LastRefresh:     timestamp(view.LastRefresh),
		LastError:       sanitizeMessage(view.LastError),
		RefreshInterval: duration(view.RefreshInterval),
	}
}

func capabilitiesToProto(capabilities core.Capabilities) *kurclv1.CoreCapabilities {
	message := &kurclv1.CoreCapabilities{
		Reload: &kurclv1.ReloadCapability{
			Supported:        capabilities.Reload.Supported,
			Atomic:           capabilities.Reload.Atomic,
			DisruptsSessions: capabilities.Reload.DisruptsSessions,
			Reason:           sanitizeMessage(capabilities.Reload.Reason),
		},
		Streams: &kurclv1.StreamCapabilities{
			Traffic:   capabilities.Streams.Traffic,
			Logs:      capabilities.Streams.Logs,
			Lifecycle: capabilities.Streams.Lifecycle,
		},
		Probe: &kurclv1.ProbeCapabilities{
			Supported:       capabilities.Probe.Supported,
			ExactHttpStatus: capabilities.Probe.ExactHTTPStatus,
			Latency:         capabilities.Probe.Latency,
			Reason:          sanitizeMessage(capabilities.Probe.Reason),
		},
		Select: capabilities.Select,
		Reject: &kurclv1.RejectCapability{
			Supported:     capabilities.Reject.Supported,
			StopsListener: capabilities.Reject.StopsListener,
			Reason:        sanitizeMessage(capabilities.Reject.Reason),
		},
		UdpAssociate: capabilities.UDPAssociate,
		MaxNodes:     uint32(capabilities.MaxNodes),
	}
	protocols := make([]node.Protocol, 0, len(capabilities.Protocols))
	for protocol := range capabilities.Protocols {
		protocols = append(protocols, protocol)
	}
	sort.Slice(protocols, func(i, j int) bool { return protocols[i] < protocols[j] })
	for _, protocol := range protocols {
		capability := capabilities.Protocols[protocol]
		message.Protocols = append(message.Protocols, &kurclv1.ProtocolCapability{
			Protocol:  protocolToProto(protocol),
			Supported: capability.Supported,
			Reason:    sanitizeMessage(capability.Reason),
			Missing:   append([]string(nil), capability.Missing...),
		})
	}
	return message
}

func eventToProto(event contract.Event) (*kurclv1.Event, error) {
	message := &kurclv1.Event{
		Sequence:   event.Sequence,
		At:         timestamp(event.At),
		SnapshotId: event.SnapshotID,
	}
	switch event.Kind {
	case contract.EventStatusChanged:
		if event.Status == nil {
			return nil, fmt.Errorf("status event has no status payload")
		}
		message.Payload = &kurclv1.Event_StatusChanged{StatusChanged: statusToProto(*event.Status)}
	case contract.EventSelectionChanged:
		if event.Selection == nil {
			return nil, fmt.Errorf("selection event has no selection payload")
		}
		message.Payload = &kurclv1.Event_SelectionChanged{SelectionChanged: selectionToProto(*event.Selection)}
	case contract.EventNodesChanged:
		if event.NodesChanged == nil {
			return nil, fmt.Errorf("nodes changed event has no payload")
		}
		message.Payload = &kurclv1.Event_NodesChanged{NodesChanged: &kurclv1.NodesChanged{
			Revision:       event.NodesChanged.Revision,
			ChangedNodeIds: append([]string(nil), event.NodesChanged.ChangedNodeIDs...),
			FullResync:     event.NodesChanged.FullResync,
		}}
	case contract.EventSubscriptionsChanged:
		if event.SubscriptionsChanged == nil {
			return nil, fmt.Errorf("subscriptions changed event has no payload")
		}
		message.Payload = &kurclv1.Event_SubscriptionsChanged{SubscriptionsChanged: &kurclv1.SubscriptionsChanged{
			Revision:               event.SubscriptionsChanged.Revision,
			ChangedSubscriptionIds: append([]string(nil), event.SubscriptionsChanged.ChangedSubscriptionIDs...),
			FullResync:             event.SubscriptionsChanged.FullResync,
		}}
	case contract.EventCoreLifecycle:
		if event.CoreLifecycle == nil {
			return nil, fmt.Errorf("core lifecycle event has no payload")
		}
		message.Payload = &kurclv1.Event_CoreLifecycle{CoreLifecycle: &kurclv1.CoreLifecycleEvent{
			At:         timestamp(event.CoreLifecycle.At),
			CoreId:     event.CoreLifecycle.CoreID,
			Event:      event.CoreLifecycle.Event,
			Generation: event.CoreLifecycle.Generation,
			Message:    sanitizeMessage(event.CoreLifecycle.Message),
		}}
	case contract.EventLog:
		if event.Log == nil {
			return nil, fmt.Errorf("log event has no payload")
		}
		message.Payload = &kurclv1.Event_Log{Log: logRecordToProto(*event.Log)}
	case contract.EventTraffic:
		if event.Traffic == nil {
			return nil, fmt.Errorf("traffic event has no payload")
		}
		message.Payload = &kurclv1.Event_Traffic{Traffic: trafficToProto(*event.Traffic)}
	case contract.EventResyncRequired:
		if event.Resync == nil {
			return nil, fmt.Errorf("resync event has no payload")
		}
		message.Payload = &kurclv1.Event_ResyncRequired{ResyncRequired: resyncToProto(*event.Resync)}
	default:
		return nil, fmt.Errorf("unknown event kind %q", event.Kind)
	}
	return message, nil
}

func resyncToProto(resync contract.ResyncRequired) *kurclv1.ResyncRequired {
	return &kurclv1.ResyncRequired{
		Reason: sanitizeMessage(resync.Reason),
		Latest: &kurclv1.EventCursor{
			Sequence:   resync.Latest.Sequence,
			SnapshotId: resync.Latest.SnapshotID,
		},
	}
}

func logRecordToProto(record contract.LogRecord) *kurclv1.LogEntry {
	fields := make(map[string]string, len(record.Fields))
	for key, value := range record.Fields {
		if sensitiveLogKey(key) {
			fields[key] = "<redacted>"
			continue
		}
		fields[key] = sanitizeMessage(value)
	}
	return &kurclv1.LogEntry{
		At:       timestamp(record.At),
		Level:    logLevelToProto(record.Level),
		Source:   record.Source,
		Message:  sanitizeMessage(record.Message),
		Fields:   fields,
		Sequence: record.Sequence,
	}
}

func trafficToProto(sample core.TrafficSample) *kurclv1.TrafficSample {
	return &kurclv1.TrafficSample{
		At:                timestamp(sample.At),
		UpBytes:           sample.UpBytes,
		DownBytes:         sample.DownBytes,
		ActiveConnections: uint32(sample.ActiveConnections),
	}
}

func testEventToProto(event contract.TestEvent) *kurclv1.TestEvent {
	message := &kurclv1.TestEvent{
		NodeId: event.NodeID,
		Check:  checkToProto(event.Check),
		Progress: &kurclv1.Progress{
			Completed: event.Progress.Completed,
			Total:     event.Progress.Total,
		},
		Error: sanitizeMessage(event.Error),
		Done:  event.Done,
	}
	if event.Result != nil {
		message.Result = healthResultToProto(*event.Result)
	}
	return message
}

func refreshEventToProto(event contract.RefreshEvent) *kurclv1.RefreshEvent {
	message := &kurclv1.RefreshEvent{
		SubscriptionId: event.SubscriptionID,
		Progress: &kurclv1.Progress{
			Completed: event.Progress.Completed,
			Total:     event.Progress.Total,
		},
		Error: sanitizeMessage(event.Error),
		Done:  event.Done,
	}
	if event.Subscription != nil {
		message.Subscription = subscriptionToProto(*event.Subscription)
	}
	return message
}

func mergeWarnings(extra, derived []string) []string {
	seen := make(map[string]struct{}, len(extra)+len(derived))
	out := make([]string, 0, len(extra)+len(derived))
	for _, values := range [][]string{extra, derived} {
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, ok := seen[value]; ok {
				continue
			}
			seen[value] = struct{}{}
			out = append(out, value)
		}
	}
	return out
}

func boolExtra(extra map[string]string, key string) bool {
	value, ok := extra[key]
	if !ok {
		return false
	}
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}

func mapHeaders(headers []node.Header) []*kurclv1.Header {
	if len(headers) == 0 {
		return nil
	}
	out := make([]*kurclv1.Header, 0, len(headers))
	for _, header := range headers {
		out = append(out, &kurclv1.Header{Name: header.Name, Value: header.Value})
	}
	return out
}

func mapProtocolOptions(extra map[string]string) []*kurclv1.KeyValue {
	if len(extra) == 0 {
		return nil
	}
	keys := make([]string, 0, len(extra))
	for key := range extra {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]*kurclv1.KeyValue, 0, len(keys))
	for _, key := range keys {
		out = append(out, &kurclv1.KeyValue{Key: key, Value: extra[key]})
	}
	return out
}

// sensitiveLogKey reports whether a daemon log field name names a credential.
// This is only for free-form daemon log fields; node connection metadata is
// redacted centrally by node.Node.Redacted before it reaches this package. The
// token list mirrors internal/node so a log field cannot be weaker than the node
// policy.
func sensitiveLogKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	for _, token := range []string{
		"password", "passwd", "passphrase", "secret", "token", "uuid",
		"authorization", "cookie", "credential", "private-key", "private_key",
		"privatekey", "api-key", "api_key", "apikey", "obfs-password", "psk",
		"pre-shared", "session", "bearer", "auth",
	} {
		if strings.Contains(normalized, token) {
			return true
		}
	}
	return false
}
