package rpc

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
	"github.com/nrf24l01/kurcl/internal/selector"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/subscription"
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

func supportToProto(state core.SupportState) kurclv1.CapabilitySupport {
	switch state {
	case core.SupportSupported:
		return kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED
	case core.SupportUnsupported:
		return kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNSUPPORTED
	case core.SupportUnknown:
		return kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNKNOWN
	default:
		return kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNSPECIFIED
	}
}

func availabilityToProto(state core.AvailabilityState) kurclv1.AvailabilityState {
	switch state {
	case core.AvailabilityReady:
		return kurclv1.AvailabilityState_AVAILABILITY_STATE_READY
	case core.AvailabilityStopped:
		return kurclv1.AvailabilityState_AVAILABILITY_STATE_STOPPED
	case core.AvailabilityBlocked:
		return kurclv1.AvailabilityState_AVAILABILITY_STATE_BLOCKED
	case core.AvailabilityError:
		return kurclv1.AvailabilityState_AVAILABILITY_STATE_ERROR
	case core.AvailabilityUnknown:
		return kurclv1.AvailabilityState_AVAILABILITY_STATE_UNKNOWN
	default:
		return kurclv1.AvailabilityState_AVAILABILITY_STATE_UNSPECIFIED
	}
}

func reasonCodeToProto(code core.ReasonCode) kurclv1.ReasonCode {
	switch code {
	case core.ReasonNone:
		return kurclv1.ReasonCode_REASON_CODE_NONE
	case core.ReasonDiagnosticsUnavailable:
		return kurclv1.ReasonCode_REASON_CODE_DIAGNOSTICS_UNAVAILABLE
	case core.ReasonVersionMismatch:
		return kurclv1.ReasonCode_REASON_CODE_VERSION_MISMATCH
	case core.ReasonVersionUnverified:
		return kurclv1.ReasonCode_REASON_CODE_VERSION_UNVERIFIED
	case core.ReasonVersionDetectionFailed:
		return kurclv1.ReasonCode_REASON_CODE_VERSION_DETECTION_FAILED
	case core.ReasonBinaryNotFound:
		return kurclv1.ReasonCode_REASON_CODE_BINARY_NOT_FOUND
	case core.ReasonBinaryNotExecutable:
		return kurclv1.ReasonCode_REASON_CODE_BINARY_NOT_EXECUTABLE
	case core.ReasonCoreStopped:
		return kurclv1.ReasonCode_REASON_CODE_CORE_STOPPED
	case core.ReasonCoreStarting:
		return kurclv1.ReasonCode_REASON_CODE_CORE_STARTING
	case core.ReasonCoreError:
		return kurclv1.ReasonCode_REASON_CODE_CORE_ERROR
	case core.ReasonCapabilityUnsupported:
		return kurclv1.ReasonCode_REASON_CODE_CAPABILITY_UNSUPPORTED
	case core.ReasonCapabilityUnknown:
		return kurclv1.ReasonCode_REASON_CODE_CAPABILITY_UNKNOWN
	case core.ReasonValidationFailed:
		return kurclv1.ReasonCode_REASON_CODE_VALIDATION_FAILED
	case core.ReasonStartFailed:
		return kurclv1.ReasonCode_REASON_CODE_START_FAILED
	case core.ReasonNodeIncompatible:
		return kurclv1.ReasonCode_REASON_CODE_NODE_INCOMPATIBLE
	case core.ReasonNodeDisabled:
		return kurclv1.ReasonCode_REASON_CODE_NODE_DISABLED
	case core.ReasonNodeCapacityExceeded:
		return kurclv1.ReasonCode_REASON_CODE_NODE_CAPACITY_EXCEEDED
	case core.ReasonNodeNotInPool:
		return kurclv1.ReasonCode_REASON_CODE_NODE_NOT_IN_POOL
	case core.ReasonNodeNotTested:
		return kurclv1.ReasonCode_REASON_CODE_NODE_NOT_TESTED
	case core.ReasonProbeUnsupported:
		return kurclv1.ReasonCode_REASON_CODE_PROBE_UNSUPPORTED
	case core.ReasonProbeUnavailable:
		return kurclv1.ReasonCode_REASON_CODE_PROBE_UNAVAILABLE
	case core.ReasonStreamUnsupported:
		return kurclv1.ReasonCode_REASON_CODE_STREAM_UNSUPPORTED
	case core.ReasonStreamUnavailable:
		return kurclv1.ReasonCode_REASON_CODE_STREAM_UNAVAILABLE
	case core.ReasonConfigReadOnly:
		return kurclv1.ReasonCode_REASON_CODE_CONFIG_READ_ONLY
	case core.ReasonRevisionConflict:
		return kurclv1.ReasonCode_REASON_CODE_REVISION_CONFLICT
	case core.ReasonFetchModeUnavailable:
		return kurclv1.ReasonCode_REASON_CODE_FETCH_MODE_UNAVAILABLE
	case core.ReasonTrafficUnavailable:
		return kurclv1.ReasonCode_REASON_CODE_TRAFFIC_UNAVAILABLE
	case core.ReasonLogsUnavailable:
		return kurclv1.ReasonCode_REASON_CODE_LOGS_UNAVAILABLE
	case core.ReasonCooldownActive:
		return kurclv1.ReasonCode_REASON_CODE_COOLDOWN_ACTIVE
	case core.ReasonNoAvailableNodes:
		return kurclv1.ReasonCode_REASON_CODE_NO_AVAILABLE_NODES
	case core.ReasonPrimarySucceeded:
		return kurclv1.ReasonCode_REASON_CODE_PRIMARY_SUCCEEDED
	case core.ReasonCheckStale:
		return kurclv1.ReasonCode_REASON_CODE_CHECK_STALE
	case core.ReasonCheckNotRun:
		return kurclv1.ReasonCode_REASON_CODE_CHECK_NOT_RUN
	default:
		return kurclv1.ReasonCode_REASON_CODE_UNSPECIFIED
	}
}

func reasonToProto(reason core.Reason) *kurclv1.Reason {
	if reason.Code == "" && reason.Message == "" {
		return nil
	}
	return &kurclv1.Reason{
		Code:    reasonCodeToProto(reason.Code),
		Message: sanitizeMessage(reason.Message),
	}
}

func capabilityStatusToProto(status core.CapabilityStatus) *kurclv1.CapabilityStatus {
	if status.Name == "" && status.Support == "" && status.Availability == "" && status.Reason.Code == "" {
		return nil
	}
	return &kurclv1.CapabilityStatus{
		Support:      supportToProto(status.Support),
		Availability: availabilityToProto(status.Availability),
		Reason:       reasonToProto(status.Reason),
		Name:         status.Name,
	}
}

func checkOutcomeToProto(outcome core.CheckOutcome) kurclv1.CheckOutcome {
	switch outcome {
	case core.CheckNotRun:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_RUN
	case core.CheckChecking:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_CHECKING
	case core.CheckPass:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_PASS
	case core.CheckFail:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_FAIL
	case core.CheckSkipped:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_SKIPPED
	case core.CheckStale:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_STALE
	case core.CheckUnsupported:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_UNSUPPORTED
	case core.CheckUnavailable:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_UNAVAILABLE
	case core.CheckNotNeeded:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_NEEDED
	default:
		return kurclv1.CheckOutcome_CHECK_OUTCOME_UNSPECIFIED
	}
}

func listenerStateToProto(state core.ListenerState) kurclv1.ListenerState {
	switch state {
	case core.ListenerStateConfigured:
		return kurclv1.ListenerState_LISTENER_STATE_CONFIGURED
	case core.ListenerStateListening:
		return kurclv1.ListenerState_LISTENER_STATE_LISTENING
	case core.ListenerStateVerified:
		return kurclv1.ListenerState_LISTENER_STATE_VERIFIED
	case core.ListenerStateStopped:
		return kurclv1.ListenerState_LISTENER_STATE_STOPPED
	case core.ListenerStateError:
		return kurclv1.ListenerState_LISTENER_STATE_ERROR
	case core.ListenerStateUnknown:
		return kurclv1.ListenerState_LISTENER_STATE_UNKNOWN
	default:
		return kurclv1.ListenerState_LISTENER_STATE_UNSPECIFIED
	}
}

func nodeEligibilityToProto(value string) kurclv1.NodeEligibility {
	switch value {
	case "ELIGIBLE":
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_ELIGIBLE
	case "DISABLED":
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_DISABLED
	case "INCOMPATIBLE":
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_INCOMPATIBLE
	case "CAPACITY_EXCLUDED":
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_CAPACITY_EXCLUDED
	case "NOT_IN_POOL":
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_NOT_IN_POOL
	case "BLOCKED":
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_BLOCKED
	case "UNKNOWN":
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_UNKNOWN
	default:
		return kurclv1.NodeEligibility_NODE_ELIGIBILITY_UNSPECIFIED
	}
}

func nodeLoadStateToProto(value string) kurclv1.NodeLoadState {
	switch value {
	case "LOADED":
		return kurclv1.NodeLoadState_NODE_LOAD_STATE_LOADED
	case "NOT_LOADED":
		return kurclv1.NodeLoadState_NODE_LOAD_STATE_NOT_LOADED
	case "UNKNOWN":
		return kurclv1.NodeLoadState_NODE_LOAD_STATE_UNKNOWN
	default:
		return kurclv1.NodeLoadState_NODE_LOAD_STATE_UNSPECIFIED
	}
}

func operationKindToProto(value string) kurclv1.OperationKind {
	switch value {
	case "TEST":
		return kurclv1.OperationKind_OPERATION_KIND_TEST
	case "REFRESH":
		return kurclv1.OperationKind_OPERATION_KIND_REFRESH
	case "CONNECT":
		return kurclv1.OperationKind_OPERATION_KIND_CONNECT
	case "DISCONNECT":
		return kurclv1.OperationKind_OPERATION_KIND_DISCONNECT
	case "RECONNECT":
		return kurclv1.OperationKind_OPERATION_KIND_RECONNECT
	case "SELECT":
		return kurclv1.OperationKind_OPERATION_KIND_SELECT
	case "RESTART_CORE":
		return kurclv1.OperationKind_OPERATION_KIND_RESTART_CORE
	case "CONFIG_RELOAD":
		return kurclv1.OperationKind_OPERATION_KIND_CONFIG_RELOAD
	default:
		return kurclv1.OperationKind_OPERATION_KIND_UNSPECIFIED
	}
}

func operationStateToProto(value string) kurclv1.OperationState {
	switch value {
	case "ACCEPTED":
		return kurclv1.OperationState_OPERATION_STATE_ACCEPTED
	case "RUNNING":
		return kurclv1.OperationState_OPERATION_STATE_RUNNING
	case "SUCCEEDED":
		return kurclv1.OperationState_OPERATION_STATE_SUCCEEDED
	case "FAILED":
		return kurclv1.OperationState_OPERATION_STATE_FAILED
	case "CANCELED":
		return kurclv1.OperationState_OPERATION_STATE_CANCELED
	default:
		return kurclv1.OperationState_OPERATION_STATE_UNSPECIFIED
	}
}

func routeModeToProto(mode core.RouteMode) kurclv1.RouteMode {
	switch mode {
	case core.RouteModeSticky:
		return kurclv1.RouteMode_ROUTE_MODE_STICKY
	case core.RouteModeSingle:
		return kurclv1.RouteMode_ROUTE_MODE_SINGLE
	case core.RouteModeRoundRobin:
		return kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN
	default:
		return kurclv1.RouteMode_ROUTE_MODE_UNSPECIFIED
	}
}

func routeModeFromProto(mode kurclv1.RouteMode) (core.RouteMode, error) {
	switch mode {
	case kurclv1.RouteMode_ROUTE_MODE_STICKY:
		return core.RouteModeSticky, nil
	case kurclv1.RouteMode_ROUTE_MODE_SINGLE:
		return core.RouteModeSingle, nil
	case kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN:
		return core.RouteModeRoundRobin, nil
	default:
		return "", fmt.Errorf("routing mode must be sticky, single or round_robin")
	}
}

func routeApplyStateToProto(state contract.RouteApplyState) kurclv1.RouteApplyState {
	switch state {
	case contract.RouteApplyApplied:
		return kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED
	case contract.RouteApplyInactive:
		return kurclv1.RouteApplyState_ROUTE_APPLY_STATE_INACTIVE
	case contract.RouteApplyPending:
		return kurclv1.RouteApplyState_ROUTE_APPLY_STATE_PENDING
	case contract.RouteApplyRejected:
		return kurclv1.RouteApplyState_ROUTE_APPLY_STATE_REJECTED
	case contract.RouteApplyUnavailable:
		return kurclv1.RouteApplyState_ROUTE_APPLY_STATE_UNAVAILABLE
	default:
		return kurclv1.RouteApplyState_ROUTE_APPLY_STATE_UNSPECIFIED
	}
}

func routingStatusToProto(status contract.RoutingStatus) *kurclv1.RoutingStatus {
	configured := status.ConfiguredMode
	if configured == "" {
		configured = core.RouteModeSticky
	}
	effective := status.EffectiveMode
	if effective == "" {
		effective = configured
	}
	out := &kurclv1.RoutingStatus{
		ConfiguredMode:      routeModeToProto(configured),
		EffectiveMode:       routeModeToProto(effective),
		Generation:          status.Generation,
		EffectiveGeneration: status.EffectiveGeneration,
		State:               routeApplyStateToProto(status.State),
		Reason:              reasonToProto(status.Reason),
		PinnedNodeId:        status.PinnedID,
		ActiveNodeId:        status.ActiveID,
		BalancedMemberIds:   append([]string(nil), status.Members...),
		LiveMembership:      status.LiveMembership,
		Supported:           status.Supported,
		CapabilityReason:    sanitizeMessage(status.CapabilityReason),
	}
	for _, mode := range status.SupportedModes {
		out.SupportedModes = append(out.SupportedModes, routeModeToProto(mode))
	}
	return out
}

func configApplyStateToProto(value contract.ConfigApplyState) kurclv1.ConfigApplyState {
	switch value {
	case contract.ConfigApplied:
		return kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_APPLIED
	case contract.ConfigNotApplied:
		return kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_NOT_APPLIED
	case contract.ConfigRestartRequired:
		return kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED
	case contract.ConfigValidationFailed:
		return kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_VALIDATION_FAILED
	case contract.ConfigApplyUnknown:
		return kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_UNKNOWN
	default:
		return kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_UNSPECIFIED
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
	case node.ProtocolAnyTLS:
		return kurclv1.Protocol_PROTOCOL_ANYTLS
	case node.ProtocolMieru:
		return kurclv1.Protocol_PROTOCOL_MIERU
	case node.ProtocolSudoku:
		return kurclv1.Protocol_PROTOCOL_SUDOKU
	case node.ProtocolSnell:
		return kurclv1.Protocol_PROTOCOL_SNELL
	case node.ProtocolShadowsocksR:
		return kurclv1.Protocol_PROTOCOL_SHADOWSOCKSR
	case node.ProtocolHysteria:
		return kurclv1.Protocol_PROTOCOL_HYSTERIA
	case node.ProtocolShadowQUIC:
		return kurclv1.Protocol_PROTOCOL_SHADOWQUIC
	case node.ProtocolWireGuard:
		return kurclv1.Protocol_PROTOCOL_WIREGUARD
	case node.ProtocolMASQUE:
		return kurclv1.Protocol_PROTOCOL_MASQUE
	case node.ProtocolOpenVPN:
		return kurclv1.Protocol_PROTOCOL_OPENVPN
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
		Socks5:              socks5ToProto(status.SOCKS5),
		UptimeSeconds:       int64(status.Uptime / time.Second),
		EventSequence:       status.EventSequence,
		Revision:            status.Revision,
		AppVersion:          status.AppVersion,
		ConfigPath:          status.ConfigPath,
		LastError:           sanitizeMessage(status.LastError),
		RetryPhase:          status.RetryPhase,
		RetryAt:             timestamp(status.RetryAt),
		RetryAttempt:        int32(status.RetryAttempt),
		TrafficStream:       capabilityStatusToProto(status.TrafficStream),
		LogStream:           capabilityStatusToProto(status.LogStream),
		LogHistory:          logHistoryToProto(status.LogHistory),
		LogSources:          logSourcesToProto(status.LogSources),
		Routing:             routingStatusToProto(status.Routing),
	}
	if status.Selection != nil {
		message.Selection = selectionToProto(*status.Selection)
	}
	return message
}

func socks5ToProto(status contract.Socks5Status) *kurclv1.Socks5Status {
	return &kurclv1.Socks5Status{
		ConfiguredAddress: status.ConfiguredAddress,
		State:             listenerStateToProto(status.State),
		VerifiedAt:        timestamp(status.VerifiedAt),
		LastResult:        checkOutcomeToProto(status.LastResult),
		Reason:            reasonToProto(status.Reason),
	}
}

func poolToProto(pool contract.PoolSummary) *kurclv1.PoolSummary {
	return &kurclv1.PoolSummary{
		Imported:     pool.Imported,
		Eligible:     pool.Eligible,
		Loaded:       pool.Loaded,
		Tested:       pool.Tested,
		Healthy:      pool.Healthy,
		Degraded:     pool.Degraded,
		Failed:       pool.Failed,
		Untested:     pool.Untested,
		Incompatible: pool.Incompatible,
		Disabled:     pool.Disabled,
	}
}

func operationToProto(op contract.Operation) *kurclv1.Operation {
	progress := &kurclv1.Progress{Completed: op.Progress.Completed, Total: op.Progress.Total}
	return &kurclv1.Operation{
		Id:          op.ID,
		Kind:        operationKindToProto(op.Kind),
		State:       operationStateToProto(op.State),
		EntityIds:   append([]string(nil), op.EntityIDs...),
		Progress:    progress,
		AcceptedAt:  timestamp(op.AcceptedAt),
		StartedAt:   timestamp(op.StartedAt),
		CompletedAt: timestamp(op.CompletedAt),
		Error:       reasonToProto(op.Error),
	}
}

func operationsToProto(operations []contract.Operation) []*kurclv1.Operation {
	out := make([]*kurclv1.Operation, 0, len(operations))
	for _, op := range operations {
		out = append(out, operationToProto(op))
	}
	return out
}

func logHistoryToProto(history contract.LogHistory) *kurclv1.LogHistory {
	if history.Capacity == 0 && history.Retained == 0 && history.LastSequence == 0 {
		return nil
	}
	return &kurclv1.LogHistory{
		Capacity:      uint32(history.Capacity),
		Retained:      uint32(history.Retained),
		FirstSequence: history.FirstSequence,
		LastSequence:  history.LastSequence,
		Dropped:       history.Dropped,
	}
}

func logSourcesToProto(sources []contract.LogSourceStatus) []*kurclv1.LogSourceStatus {
	out := make([]*kurclv1.LogSourceStatus, 0, len(sources))
	for _, source := range sources {
		out = append(out, &kurclv1.LogSourceStatus{
			Source: source.Source,
			Status: capabilityStatusToProto(source.Status),
		})
	}
	return out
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
		CoreCapabilities: capabilitiesToProtoWithDiagnostics(snapshot.CoreCapabilities, snapshot.CoreDiagnostics),
		Pool:             poolToProto(snapshot.Pool),
		Socks5:           socks5ToProto(snapshot.Status.SOCKS5),
		Operations:       operationsToProto(snapshot.Operations),
		CoreDiagnostics:  diagnosticsToProto(snapshot.CoreDiagnostics),
		Revision:         snapshot.Status.Revision,
		TrafficStream:    capabilityStatusToProto(snapshot.Status.TrafficStream),
		LogStream:        capabilityStatusToProto(snapshot.Status.LogStream),
		LogHistory:       logHistoryToProto(snapshot.Status.LogHistory),
		LogSources:       logSourcesToProto(snapshot.Status.LogSources),
		Cursor: &kurclv1.EventCursor{
			Sequence:   snapshot.Cursor.Sequence,
			SnapshotId: snapshot.Cursor.SnapshotID,
		},
	}
	response.Status.Pool = poolToProto(snapshot.Pool)
	response.Status.Operations = response.Operations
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
		Id:                   string(n.ID),
		Name:                 n.Name,
		Enabled:              n.Enabled,
		Protocol:             protocolToProto(n.Protocol),
		Transport:            transportToProto(n.Transport.Type),
		Security:             securityToProto(n.Security.Mode),
		Server:               n.Server,
		Port:                 uint32(n.Port),
		Health:               healthStateToProto(value.Health.State),
		LatencyMs:            latencyPointer(value.Health.Latency),
		LastChecked:          timestamp(value.Health.LastChecked),
		SourceIds:            append([]string(nil), value.SourceIDs...),
		Active:               value.Active,
		HealthReason:         sanitizeMessage(value.Health.Reason),
		Warnings:             mergeWarnings(value.Warnings, n.SecurityWarnings()),
		Eligibility:          nodeEligibilityToProto(value.Eligibility),
		EligibilityReason:    reasonToProto(value.EligibilityReason),
		LoadState:            nodeLoadStateToProto(value.LoadState),
		CompatibilitySupport: supportToProto(value.Compatibility.Support),
		CompatibilityReason:  reasonToProto(value.Compatibility.Reason),
		Tested:               value.Tested,
		Loaded:               value.Loaded,
		InPool:               value.InPool,
		CooldownUntil:        timestamp(value.CooldownUntil),
		BalancedMember:       value.BalancedMember,
		Pinned:               value.Pinned,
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
		NodeId:         result.NodeID,
		Check:          checkToProto(result.Check),
		State:          healthStateToProto(result.State),
		Outcome:        checkOutcomeToProto(result.Outcome),
		At:             timestamp(result.At),
		Duration:       duration(result.Duration),
		LatencyMs:      latencyPointer(result.Latency),
		StatusCode:     int32(result.StatusCode),
		ExpectedStatus: int32(result.ExpectedStatus),
		ErrorCategory:  result.ErrorCategory,
		InProgress:     result.InProgress,
		Stale:          result.Stale,
		Target:         result.Target,
		SamplesTotal:   result.SamplesTotal,
		SamplesFailed:  result.SamplesFailed,
		FailureReason:  sanitizeMessage(result.FailureReason),
		FailureCode:    reasonToProto(result.FailureCode),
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
	message := &kurclv1.Subscription{
		Id:              view.ID,
		Name:            view.Name,
		RedactedUrl:     view.RedactedURL,
		Enabled:         view.Enabled,
		NodeCount:       uint32(view.NodeCount),
		SharedNodeCount: uint32(view.SharedNodeCount),
		Revision:        view.Revision,
		LastRefresh:     timestamp(view.LastRefresh),
		LastAttempt:     timestamp(view.LastAttempt),
		LastSuccess:     timestamp(view.LastSuccess),
		NextRefresh:     timestamp(view.NextRefresh),
		FetchMode:       view.FetchMode,
		LastError:       sanitizeMessage(view.LastError),
		RefreshInterval: duration(view.RefreshInterval),
	}
	if view.LastError != "" {
		message.LastErrorDetail = reasonToProto(core.Reason{
			Code:    core.ReasonCheckNotRun,
			Message: view.LastError,
		})
	}
	return message
}

func capabilitiesToProto(capabilities core.Capabilities) *kurclv1.CoreCapabilities {
	return capabilitiesToProtoWithDiagnostics(capabilities, core.Diagnostics{})
}

func capabilitiesToProtoWithDiagnostics(capabilities core.Capabilities, diagnostics core.Diagnostics) *kurclv1.CoreCapabilities {
	known := diagnosticsCapabilityMap(diagnostics)
	status := func(name string, supported bool, message string) core.CapabilityStatus {
		return resolveCapability(name, supported, diagnostics, known, message)
	}

	reload := status("reload", capabilities.Reload.Supported, capabilities.Reload.Reason)
	streamTraffic := status("traffic", capabilities.Streams.Traffic, "")
	streamLogs := status("logs", capabilities.Streams.Logs, "")
	streamLifecycle := status("lifecycle", capabilities.Streams.Lifecycle, "")
	probe := status("probe", capabilities.Probe.Supported, capabilities.Probe.Reason)
	selectStatus := status("select", capabilities.Select, "")
	reject := status("reject", capabilities.Reject.Supported, capabilities.Reject.Reason)
	udp := status("udp_associate", capabilities.UDPAssociate, "")
	mixed := status("mixed_proxy", capabilities.MixedProxy, "")

	message := &kurclv1.CoreCapabilities{
		Reload: &kurclv1.ReloadCapability{
			Supported:        reload.Support == core.SupportSupported,
			Atomic:           capabilities.Reload.Atomic,
			DisruptsSessions: capabilities.Reload.DisruptsSessions,
			Reason:           sanitizeMessage(capabilities.Reload.Reason),
			Status:           capabilityStatusToProto(reload),
		},
		Streams: &kurclv1.StreamCapabilities{
			Traffic:         streamTraffic.Support == core.SupportSupported,
			Logs:            streamLogs.Support == core.SupportSupported,
			Lifecycle:       streamLifecycle.Support == core.SupportSupported,
			TrafficStatus:   capabilityStatusToProto(streamTraffic),
			LogsStatus:      capabilityStatusToProto(streamLogs),
			LifecycleStatus: capabilityStatusToProto(streamLifecycle),
		},
		Probe: &kurclv1.ProbeCapabilities{
			Supported:       probe.Support == core.SupportSupported,
			ExactHttpStatus: capabilities.Probe.ExactHTTPStatus,
			Latency:         capabilities.Probe.Latency,
			Reason:          sanitizeMessage(capabilities.Probe.Reason),
			Status:          capabilityStatusToProto(probe),
		},
		MixedProxy:   mixed.Support == core.SupportSupported,
		Select:       selectStatus.Support == core.SupportSupported,
		SelectStatus: capabilityStatusToProto(selectStatus),
		Reject: &kurclv1.RejectCapability{
			Supported:     reject.Support == core.SupportSupported,
			StopsListener: capabilities.Reject.StopsListener,
			Reason:        sanitizeMessage(capabilities.Reject.Reason),
			Status:        capabilityStatusToProto(reject),
		},
		UdpAssociate: udp.Support == core.SupportSupported,
		UdpStatus:    capabilityStatusToProto(udp),
		MaxNodes:     uint32(capabilities.MaxNodes),
	}
	protocols := make([]node.Protocol, 0, len(capabilities.Protocols))
	for protocol := range capabilities.Protocols {
		protocols = append(protocols, protocol)
	}
	sort.Slice(protocols, func(i, j int) bool { return protocols[i] < protocols[j] })
	for _, protocol := range protocols {
		capability := capabilities.Protocols[protocol]
		protocolStatus := status("protocol:"+string(protocol), capability.Supported, capability.Reason)
		message.Protocols = append(message.Protocols, &kurclv1.ProtocolCapability{
			Protocol:  protocolToProto(protocol),
			Supported: protocolStatus.Support == core.SupportSupported,
			Reason:    sanitizeMessage(capability.Reason),
			Missing:   append([]string(nil), capability.Missing...),
			Status:    capabilityStatusToProto(protocolStatus),
		})
	}
	return message
}

// diagnosticsCapabilityMap indexes the adapter's truthful capability inventory
// by name. It is the single source that keeps GetDiagnostics, CoreService and
// GetSnapshot.CoreCapabilities consistent.
func diagnosticsCapabilityMap(diagnostics core.Diagnostics) map[string]core.CapabilityStatus {
	out := make(map[string]core.CapabilityStatus, len(diagnostics.Capabilities))
	for _, capability := range diagnostics.Capabilities {
		if capability.Name == "" {
			continue
		}
		out[capability.Name] = capability
	}
	return out
}

func resolveCapability(name string, supported bool, diagnostics core.Diagnostics, known map[string]core.CapabilityStatus, message string) core.CapabilityStatus {
	if status, ok := known[name]; ok {
		if status.Support == "" {
			status.Support = core.SupportUnknown
		}
		if status.Availability == "" {
			status.Availability = core.AvailabilityUnknown
		}
		if status.Name == "" {
			status.Name = name
		}
		return status
	}
	return fallbackCapabilityStatus(name, supported, diagnostics, message)
}

// fallbackCapabilityStatus is used only when the adapter does not provide a
// truthful inventory. It never maps a supported capability that is merely
// starting/stopping to CAPABILITY_UNSUPPORTED.
func fallbackCapabilityStatus(name string, supported bool, diagnostics core.Diagnostics, message string) core.CapabilityStatus {
	support := core.SupportUnsupported
	if supported {
		support = core.SupportSupported
	}
	availability := core.AvailabilityUnknown
	reason := core.Reason{}
	switch {
	case support == core.SupportUnsupported:
		availability = core.AvailabilityBlocked
		reason = core.Reason{Code: core.ReasonCapabilityUnsupported, Message: message}
	case diagnostics.VersionCheck.Availability == core.AvailabilityBlocked:
		availability = core.AvailabilityBlocked
		reason = diagnostics.VersionCheck.Reason
		if reason.Code == "" {
			reason = core.Reason{Code: core.ReasonVersionMismatch}
		}
	case diagnostics.ProcessState == core.StateReady || diagnostics.ProcessState == core.StateDegraded:
		availability = core.AvailabilityReady
		reason = core.Reason{Code: core.ReasonNone}
	case diagnostics.ProcessState == core.StateStopped:
		availability = core.AvailabilityStopped
		reason = core.Reason{Code: core.ReasonCoreStopped}
	case diagnostics.ProcessState == core.StateStarting:
		availability = core.AvailabilityBlocked
		reason = core.Reason{Code: core.ReasonCoreStarting}
	case diagnostics.ProcessState == core.StateStopping:
		availability = core.AvailabilityBlocked
		reason = core.Reason{Code: core.ReasonCoreStopped}
	case diagnostics.ProcessState == core.StateError:
		availability = core.AvailabilityError
		reason = core.Reason{Code: core.ReasonCoreError, Message: diagnostics.LastStartError}
	default:
		reason = core.Reason{Code: core.ReasonCapabilityUnknown}
	}
	return core.CapabilityStatus{Name: name, Support: support, Availability: availability, Reason: reason}
}

func diagnosticsToProto(diagnostics core.Diagnostics) *kurclv1.CoreDiagnostics {
	if diagnostics.CoreID == "" && diagnostics.InstalledVersion == "" && diagnostics.RequiredVersion == "" &&
		diagnostics.VersionCheck.Support == "" && len(diagnostics.Capabilities) == 0 {
		return nil
	}
	message := &kurclv1.CoreDiagnostics{
		CoreId:                diagnostics.CoreID,
		BinaryPath:            diagnostics.BinaryPath,
		InstalledVersion:      diagnostics.InstalledVersion,
		VersionDetectionError: sanitizeMessage(diagnostics.VersionDetectionError),
		RequiredVersion:       diagnostics.RequiredVersion,
		ProcessState:          coreStateToProto(diagnostics.ProcessState),
		VersionCheck:          capabilityStatusToProto(diagnostics.VersionCheck),
		LastValidationError:   sanitizeMessage(diagnostics.LastValidationError),
		LastStartError:        sanitizeMessage(diagnostics.LastStartError),
	}
	for _, capability := range diagnostics.Capabilities {
		status := capabilityStatusToProto(capability)
		if status == nil {
			continue
		}
		message.Capabilities = append(message.Capabilities, status)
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
		Reason:       sanitizeMessage(resync.Reason),
		ReasonDetail: reasonToProto(resync.ReasonDetail),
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
		At:            timestamp(record.At),
		Level:         logLevelToProto(record.Level),
		Source:        record.Source,
		Message:       sanitizeMessage(record.Message),
		Fields:        fields,
		Sequence:      record.Sequence,
		Truncated:     record.Truncated,
		DroppedBefore: record.DroppedBefore,
	}
}

func trafficToProto(sample core.TrafficSample) *kurclv1.TrafficSample {
	return &kurclv1.TrafficSample{
		At:                timestamp(sample.At),
		UpBytes:           sample.UpBytes,
		DownBytes:         sample.DownBytes,
		ActiveConnections: uint32(sample.ActiveConnections),
		Interval:          duration(sample.Interval),
		SessionUpBytes:    sample.SessionUpBytes,
		SessionDownBytes:  sample.SessionDownBytes,
		HasTotals:         sample.HasTotals,
		UpTotal:           sample.UpTotal,
		DownTotal:         sample.DownTotal,
		CounterReset:      sample.CounterReset,
		CounterEpoch:      sample.CounterEpoch,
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
	if event.Operation != nil {
		message.Operation = operationToProto(*event.Operation)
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
	if event.Operation != nil {
		message.Operation = operationToProto(*event.Operation)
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

func endpointDiagnosticSchemeToProto(value string) kurclv1.EndpointDiagnosticScheme {
	switch value {
	case "https":
		return kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTPS
	case "http":
		return kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_HTTP
	default:
		return kurclv1.EndpointDiagnosticScheme_ENDPOINT_DIAGNOSTIC_SCHEME_UNSPECIFIED
	}
}

func endpointDiagnosticStageToProto(value string) kurclv1.EndpointDiagnosticStage {
	switch value {
	case "resolve":
		return kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESOLVE
	case "tcp":
		return kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TCP
	case "tls":
		return kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_TLS
	case "request":
		return kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_REQUEST
	case "response":
		return kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_RESPONSE
	case "complete":
		return kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_COMPLETE
	default:
		return kurclv1.EndpointDiagnosticStage_ENDPOINT_DIAGNOSTIC_STAGE_UNSPECIFIED
	}
}

func optionalStatusProto(value *int) *int32 {
	if value == nil {
		return nil
	}
	converted := int32(*value)
	return &converted
}

func endpointDiagnosticEventToProto(event contract.EndpointDiagnosticEvent) *kurclv1.EndpointDiagnosticEvent {
	out := &kurclv1.EndpointDiagnosticEvent{
		NodeId:     event.NodeID,
		Scheme:     endpointDiagnosticSchemeToProto(event.Scheme),
		Stage:      endpointDiagnosticStageToProto(event.Stage),
		Address:    event.Address,
		Port:       uint32(event.Port),
		Text:       event.Text,
		Elapsed:    duration(event.Elapsed),
		HttpStatus: optionalStatusProto(event.Status),
	}
	if event.Final != nil {
		out.Final = endpointDiagnosticResultToProto(*event.Final)
	}
	return out
}

func endpointDiagnosticResultToProto(result contract.EndpointDiagnosticResult) *kurclv1.EndpointDiagnosticResult {
	out := &kurclv1.EndpointDiagnosticResult{
		NodeId:            result.NodeID,
		Name:              result.Name,
		Addresses:         append([]string(nil), result.Addresses...),
		ResolveError:      result.ResolveError,
		Unavailable:       result.Unavailable,
		UnavailableReason: result.UnavailableReason,
		Canceled:          result.Canceled,
		TimedOut:          result.TimedOut,
		Truncated:         result.Truncated,
		Elapsed:           duration(result.Elapsed),
		Attempts:          make([]*kurclv1.EndpointDiagnosticAttempt, 0, len(result.Attempts)),
	}
	for _, attempt := range result.Attempts {
		out.Attempts = append(out.Attempts, &kurclv1.EndpointDiagnosticAttempt{
			Scheme:       endpointDiagnosticSchemeToProto(attempt.Scheme),
			Address:      attempt.Address,
			Port:         uint32(attempt.Port),
			Outcome:      endpointDiagnosticStageToProto(attempt.Outcome),
			HttpStatus:   optionalStatusProto(attempt.Status),
			ExitCode:     int32(attempt.ExitCode),
			Error:        attempt.Error,
			Elapsed:      duration(attempt.Elapsed),
			NameLookup:   duration(attempt.NameLookup),
			Connect:      duration(attempt.Connect),
			TlsHandshake: duration(attempt.TLSHandshake),
			FirstByte:    duration(attempt.FirstByte),
			TimedOut:     attempt.TimedOut,
			Canceled:     attempt.Canceled,
			Truncated:    attempt.Truncated,
		})
	}
	return out
}
