package viewmodel

import (
	"sort"
	"strings"
	"time"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Project maps one daemon snapshot into the immutable TUI projection. It is
// pure: it never mutates resp and performs no RPC. Stream-derived state
// (traffic history, log ring, details, stale/offline flags, operation
// transitions) is merged by root after projection.
func Project(resp *kurclv1.GetSnapshotResponse, now time.Time) Snapshot {
	out := Snapshot{
		Details:    map[string]NodeDetailView{},
		CapturedAt: now,
	}
	if resp == nil {
		return out
	}

	status := resp.GetStatus()
	activeID := status.GetSelection().GetNodeId()

	pool := resp.GetPool()
	if pool == nil {
		pool = status.GetPool()
	}
	socks := resp.GetSocks5()
	if socks == nil {
		socks = status.GetSocks5()
	}
	trafficStream := resp.GetTrafficStream()
	if trafficStream == nil {
		trafficStream = status.GetTrafficStream()
	}
	logStream := resp.GetLogStream()
	if logStream == nil {
		logStream = status.GetLogStream()
	}
	logHistory := resp.GetLogHistory()
	if logHistory == nil {
		logHistory = status.GetLogHistory()
	}
	logSources := resp.GetLogSources()
	if len(logSources) == 0 {
		logSources = status.GetLogSources()
	}
	ops := resp.GetOperations()
	if len(ops) == 0 {
		ops = status.GetOperations()
	}
	revision := resp.GetRevision()
	if revision == 0 {
		revision = status.GetRevision()
	}

	out.Revision = revision
	out.Pool = projectPool(pool)
	out.Operations = projectOperations(ops)
	out.Status = DaemonView{
		State:         State(trimEnum(status.GetState().String(), "DAEMON_STATE_")),
		Desired:       Desired(trimEnum(status.GetDesiredConnectivity().String(), "DESIRED_CONNECTIVITY_")),
		Core:          projectCoreStatus(status.GetCore()),
		Selection:     projectSelection(status.GetSelection()),
		Routing:       ProjectRouting(status.GetRouting()),
		SOCKS5Address: status.GetSocks5Address(),
		SOCKS5:        projectSOCKS5(socks),
		Uptime:        time.Duration(status.GetUptimeSeconds()) * time.Second,
		EventSequence: status.GetEventSequence(),
		AppVersion:    status.GetAppVersion(),
		ConfigPath:    status.GetConfigPath(),
		LastError:     status.GetLastError(),
		Revision:      revision,
		RetryPhase:    status.GetRetryPhase(),
		RetryAt:       timePtr(status.GetRetryAt()),
		RetryAttempt:  status.GetRetryAttempt(),
		Pool:          out.Pool,
		Operations:    out.Operations,
		TrafficStream: projectCapability(trafficStream),
		LogStream:     projectCapability(logStream),
		LogHistory:    projectLogHistory(logHistory),
		LogSources:    projectLogSources(logSources),
	}

	for _, n := range resp.GetNodes() {
		out.Nodes = append(out.Nodes, projectNode(n, activeID, out.Status.Routing.Balanced()))
	}
	for _, s := range resp.GetSubscriptions() {
		out.Subs = append(out.Subs, projectSubscription(s))
	}
	out.Diagnostics = projectDiagnostics(resp.GetCoreDiagnostics())
	out.CoreCapabilities = projectCoreCapabilities(resp.GetCoreCapabilities())
	out.Traffic = TrafficView{
		Support:      out.Status.TrafficStream.Support,
		Availability: out.Status.TrafficStream.Availability,
		Reason:       out.Status.TrafficStream.Reason,
	}
	out.Logs = LogsView{
		Stream:  out.Status.LogStream,
		History: out.Status.LogHistory,
		Sources: out.Status.LogSources,
	}
	return out
}

// ProjectNodeDetail maps a GetNode response detail. It is used by root for the
// per-node detail cache; pages read the result through Snapshot.Detail.
func ProjectNodeDetail(d *kurclv1.NodeDetail, activeID string, now time.Time) NodeDetailView {
	out := NodeDetailView{FetchedAt: now}
	if d == nil {
		return out
	}
	out.Summary = projectNode(d.GetSummary(), activeID, false)
	out.Connection = projectConnection(d.GetConnection())
	for _, c := range d.GetChecks() {
		out.Checks = append(out.Checks, projectCheck(c))
	}
	return out
}

// ChecksFor builds the three-check view for the active node from a detail.
func ChecksFor(d NodeDetailView) ChecksView {
	out := ChecksView{NodeID: d.Summary.ID, Present: true}
	var latest *time.Time
	for _, c := range d.Checks {
		var target *CheckView
		switch c.Kind {
		case CheckKindVPN:
			target = &out.Primary
		case CheckKindFallback:
			target = &out.Fallback
		case CheckKindPing:
			target = &out.Ping
		}
		if target == nil {
			continue
		}
		*target = c
		if c.At != nil && (latest == nil || c.At.After(*latest)) {
			t := *c.At
			latest = &t
		}
	}
	out.CheckedAt = latest
	return out
}

func projectPool(p *kurclv1.PoolSummary) PoolView {
	if p == nil {
		return PoolView{}
	}
	return PoolView{
		Imported:     p.GetImported(),
		Eligible:     p.GetEligible(),
		Loaded:       p.GetLoaded(),
		Tested:       p.GetTested(),
		Healthy:      p.GetHealthy(),
		Degraded:     p.GetDegraded(),
		Failed:       p.GetFailed(),
		Untested:     p.GetUntested(),
		Incompatible: p.GetIncompatible(),
		Disabled:     p.GetDisabled(),
	}
}

func projectSOCKS5(s *kurclv1.Socks5Status) SOCKS5View {
	if s == nil {
		return SOCKS5View{}
	}
	return SOCKS5View{
		ConfiguredAddress: s.GetConfiguredAddress(),
		State:             ListenerState(trimEnum(s.GetState().String(), "LISTENER_STATE_")),
		VerifiedAt:        timePtr(s.GetVerifiedAt()),
		LastResult:        CheckOutcome(trimEnum(s.GetLastResult().String(), "CHECK_OUTCOME_")),
		Reason:            projectReason(s.GetReason()),
	}
}

func projectSelection(s *kurclv1.Selection) SelectionView {
	if s == nil {
		return SelectionView{}
	}
	return SelectionView{
		NodeID:     s.GetNodeId(),
		Generation: s.GetGeneration(),
		SelectedAt: timePtr(s.GetSelectedAt()),
	}
}

// ProjectRouting maps the additive routing status. A nil status (an older
// daemon) is projected as the legacy sticky default without claiming support.
func ProjectRouting(r *kurclv1.RoutingStatus) RoutingView {
	if r == nil {
		return RoutingView{
			Legacy:         true,
			ConfiguredMode: RouteModeSticky,
			EffectiveMode:  RouteModeSticky,
		}
	}
	configured := projectRouteMode(r.GetConfiguredMode())
	effective := projectRouteMode(r.GetEffectiveMode())
	legacy := r.GetConfiguredMode() == kurclv1.RouteMode_ROUTE_MODE_UNSPECIFIED
	if legacy {
		configured = RouteModeSticky
		if effective == RouteModeUnspecified {
			effective = RouteModeSticky
		}
	}
	return RoutingView{
		Present:             true,
		Legacy:              legacy,
		ConfiguredMode:      configured,
		EffectiveMode:       effective,
		Generation:          r.GetGeneration(),
		EffectiveGeneration: r.GetEffectiveGeneration(),
		State:               projectRouteApplyState(r.GetState()),
		Reason:              projectReason(r.GetReason()),
		PinnedID:            r.GetPinnedNodeId(),
		ActiveID:            r.GetActiveNodeId(),
		Members:             append([]string(nil), r.GetBalancedMemberIds()...),
		SupportedModes:      projectRouteModes(r.GetSupportedModes()),
		LiveMembership:      r.GetLiveMembership(),
		Supported:           r.GetSupported(),
		CapabilityReason:    r.GetCapabilityReason(),
	}
}

func projectRouteMode(m kurclv1.RouteMode) RouteMode {
	switch m {
	case kurclv1.RouteMode_ROUTE_MODE_STICKY:
		return RouteModeSticky
	case kurclv1.RouteMode_ROUTE_MODE_SINGLE:
		return RouteModeSingle
	case kurclv1.RouteMode_ROUTE_MODE_ROUND_ROBIN:
		return RouteModeRoundRobin
	default:
		return RouteModeUnspecified
	}
}

func projectRouteApplyState(s kurclv1.RouteApplyState) RouteApplyState {
	switch s {
	case kurclv1.RouteApplyState_ROUTE_APPLY_STATE_APPLIED:
		return RouteApplyStateApplied
	case kurclv1.RouteApplyState_ROUTE_APPLY_STATE_INACTIVE:
		return RouteApplyStateInactive
	case kurclv1.RouteApplyState_ROUTE_APPLY_STATE_PENDING:
		return RouteApplyStatePending
	case kurclv1.RouteApplyState_ROUTE_APPLY_STATE_REJECTED:
		return RouteApplyStateRejected
	case kurclv1.RouteApplyState_ROUTE_APPLY_STATE_UNAVAILABLE:
		return RouteApplyStateUnavailable
	default:
		return RouteApplyStateUnspecified
	}
}

func projectRouteModes(modes []kurclv1.RouteMode) []RouteMode {
	if len(modes) == 0 {
		return nil
	}
	out := make([]RouteMode, 0, len(modes))
	for _, m := range modes {
		if v := projectRouteMode(m); v != RouteModeUnspecified {
			out = append(out, v)
		}
	}
	return out
}

func projectCoreStatus(c *kurclv1.CoreStatus) CoreStatusView {
	if c == nil {
		return CoreStatusView{}
	}
	out := CoreStatusView{
		ID:        c.GetId(),
		Version:   c.GetVersion(),
		State:     CoreState(trimEnum(c.GetState().String(), "CORE_LIFECYCLE_STATE_")),
		Since:     timePtr(c.GetSince()),
		LastError: c.GetLastError(),
	}
	for _, l := range c.GetListeners() {
		out.Listeners = append(out.Listeners, ListenerView{
			Name:       l.GetName(),
			Network:    l.GetNetwork(),
			Address:    l.GetAddress(),
			Listening:  l.GetListening(),
			VerifiedAt: timePtr(l.GetVerifiedAt()),
		})
	}
	return out
}

func projectCapability(c *kurclv1.CapabilityStatus) CapabilityStatusView {
	if c == nil {
		return CapabilityStatusView{}
	}
	return CapabilityStatusView{
		Name:         c.GetName(),
		Support:      CapabilitySupport(trimEnum(c.GetSupport().String(), "CAPABILITY_SUPPORT_")),
		Availability: Availability(trimEnum(c.GetAvailability().String(), "AVAILABILITY_STATE_")),
		Reason:       projectReason(c.GetReason()),
	}
}

func projectReason(r *kurclv1.Reason) Reason {
	if r == nil {
		return Reason{}
	}
	return Reason{
		Code:    ReasonCode(trimEnum(r.GetCode().String(), "REASON_CODE_")),
		Message: r.GetMessage(),
	}
}

func projectLogHistory(h *kurclv1.LogHistory) LogHistoryView {
	if h == nil {
		return LogHistoryView{}
	}
	return LogHistoryView{
		Capacity:      h.GetCapacity(),
		Retained:      h.GetRetained(),
		FirstSequence: h.GetFirstSequence(),
		LastSequence:  h.GetLastSequence(),
		Dropped:       h.GetDropped(),
	}
}

func projectLogSources(ss []*kurclv1.LogSourceStatus) []LogSourceView {
	out := make([]LogSourceView, 0, len(ss))
	for _, s := range ss {
		if s == nil {
			continue
		}
		out = append(out, LogSourceView{Source: s.GetSource(), Status: projectCapability(s.GetStatus())})
	}
	return out
}

func projectOperations(ops []*kurclv1.Operation) []OperationView {
	out := make([]OperationView, 0, len(ops))
	for _, o := range ops {
		if o == nil {
			continue
		}
		ov := OperationView{
			ID:          o.GetId(),
			Kind:        OperationKind(trimEnum(o.GetKind().String(), "OPERATION_KIND_")),
			State:       OperationState(trimEnum(o.GetState().String(), "OPERATION_STATE_")),
			EntityIDs:   append([]string(nil), o.GetEntityIds()...),
			AcceptedAt:  timePtr(o.GetAcceptedAt()),
			StartedAt:   timePtr(o.GetStartedAt()),
			CompletedAt: timePtr(o.GetCompletedAt()),
			Error:       projectReason(o.GetError()),
		}
		if p := o.GetProgress(); p != nil {
			ov.Completed = p.GetCompleted()
			ov.Total = p.GetTotal()
		}
		out = append(out, ov)
	}
	return out
}

func projectNode(n *kurclv1.NodeSummary, activeID string, suppressActive bool) NodeView {
	if n == nil {
		return NodeView{}
	}
	active := n.GetActive()
	if activeID != "" {
		active = n.GetId() == activeID
	}
	if suppressActive {
		active = false
	}
	v := NodeView{
		ID:                   n.GetId(),
		Name:                 n.GetName(),
		Enabled:              n.GetEnabled(),
		Protocol:             Protocol(trimEnum(n.GetProtocol().String(), "PROTOCOL_")),
		Transport:            Transport(trimEnum(n.GetTransport().String(), "TRANSPORT_")),
		Security:             Security(trimEnum(n.GetSecurity().String(), "SECURITY_MODE_")),
		Server:               n.GetServer(),
		Port:                 n.GetPort(),
		Health:               Health(trimEnum(n.GetHealth().String(), "HEALTH_STATE_")),
		LatencyMS:            floatPtr(n.LatencyMs),
		LastChecked:          timePtr(n.GetLastChecked()),
		SourceIDs:            append([]string(nil), n.GetSourceIds()...),
		Active:               active,
		HealthReason:         n.GetHealthReason(),
		Warnings:             append([]string(nil), n.GetWarnings()...),
		BalancedMember:       n.GetBalancedMember(),
		Pinned:               n.GetPinned(),
		Eligibility:          Eligibility(trimEnum(n.GetEligibility().String(), "NODE_ELIGIBILITY_")),
		EligibilityReason:    projectReason(n.GetEligibilityReason()),
		LoadState:            LoadState(trimEnum(n.GetLoadState().String(), "NODE_LOAD_STATE_")),
		CompatibilitySupport: CapabilitySupport(trimEnum(n.GetCompatibilitySupport().String(), "CAPABILITY_SUPPORT_")),
		CompatibilityReason:  projectReason(n.GetCompatibilityReason()),
		Tested:               n.GetTested(),
		Loaded:               n.GetLoaded(),
		InPool:               n.GetInPool(),
		CooldownUntil:        timePtr(n.GetCooldownUntil()),
	}
	return v
}

func projectSubscription(s *kurclv1.Subscription) SubscriptionView {
	if s == nil {
		return SubscriptionView{}
	}
	return SubscriptionView{
		ID:              s.GetId(),
		Name:            s.GetName(),
		RedactedURL:     s.GetRedactedUrl(),
		Enabled:         s.GetEnabled(),
		NodeCount:       s.GetNodeCount(),
		SharedNodeCount: s.GetSharedNodeCount(),
		Revision:        s.GetRevision(),
		LastAttempt:     timePtr(s.GetLastAttempt()),
		LastSuccess:     timePtr(s.GetLastSuccess()),
		NextRefresh:     timePtr(s.GetNextRefresh()),
		RefreshInterval: duration(s.GetRefreshInterval()),
		FetchMode:       s.GetFetchMode(),
		LastError:       s.GetLastError(),
		LastErrorDetail: projectReason(s.GetLastErrorDetail()),
		LastRefresh:     timePtr(s.GetLastRefresh()),
	}
}

func projectConnection(c *kurclv1.NodeConnection) ConnectionView {
	if c == nil {
		return ConnectionView{}
	}
	out := ConnectionView{
		Protocol:             Protocol(trimEnum(c.GetProtocol().String(), "PROTOCOL_")),
		Server:               c.GetServer(),
		Port:                 c.GetPort(),
		Transport:            Transport(trimEnum(c.GetTransport().String(), "TRANSPORT_")),
		Security:             Security(trimEnum(c.GetSecurity().String(), "SECURITY_MODE_")),
		ServerName:           c.GetServerName(),
		ALPN:                 append([]string(nil), c.GetAlpn()...),
		Fingerprint:          c.GetFingerprint(),
		AllowInsecure:        c.GetAllowInsecure(),
		TransportHost:        c.GetTransportHost(),
		TransportPath:        c.GetTransportPath(),
		TransportMode:        c.GetTransportMode(),
		TransportServiceName: c.GetTransportServiceName(),
		Flow:                 c.GetFlow(),
		UDP:                  c.GetUdp(),
		Warnings:             append([]string(nil), c.GetWarnings()...),
		RealityPublicKey:     c.GetRealityPublicKey(),
		RealityShortID:       c.GetRealityShortId(),
	}
	for _, h := range c.GetHeaders() {
		out.Headers = append(out.Headers, HeaderView{Name: h.GetName(), Value: h.GetValue()})
	}
	for _, kv := range c.GetProtocolOptions() {
		out.ProtocolOptions = append(out.ProtocolOptions, KeyValueView{Key: kv.GetKey(), Value: kv.GetValue()})
	}
	return out
}

func projectCheck(c *kurclv1.HealthCheckResult) CheckView {
	if c == nil {
		return CheckView{}
	}
	return CheckView{
		NodeID:         c.GetNodeId(),
		Kind:           CheckKind(trimEnum(c.GetCheck().String(), "CHECK_TYPE_")),
		Outcome:        CheckOutcome(trimEnum(c.GetOutcome().String(), "CHECK_OUTCOME_")),
		At:             timePtr(c.GetAt()),
		Duration:       duration(c.GetDuration()),
		LatencyMS:      floatPtr(c.LatencyMs),
		StatusCode:     c.GetStatusCode(),
		ExpectedStatus: c.GetExpectedStatus(),
		Stale:          c.GetStale(),
		Failure:        projectReason(c.GetFailureCode()),
		ErrorCategory:  c.GetErrorCategory(),
		Target:         c.GetTarget(),
		SamplesTotal:   c.GetSamplesTotal(),
		SamplesFailed:  c.GetSamplesFailed(),
		InProgress:     c.GetInProgress(),
		FailureReason:  c.GetFailureReason(),
	}
}

// projectCoreCapabilities flattens protocol/reload/stream/probe/select/udp
// capability statuses so pages never lose typed capability data.
func projectCoreCapabilities(c *kurclv1.CoreCapabilities) []CapabilityStatusView {
	if c == nil {
		return nil
	}
	out := make([]CapabilityStatusView, 0, len(c.GetProtocols())+6)
	for _, p := range c.GetProtocols() {
		v := projectCapability(p.GetStatus())
		v.Name = "protocol:" + trimEnum(p.GetProtocol().String(), "PROTOCOL_")
		if v.Support == SupportUnspecified {
			if p.GetSupported() {
				v.Support = SupportSupported
			} else {
				v.Support = SupportUnsupported
			}
		}
		out = append(out, v)
	}
	if r := c.GetReload(); r != nil && r.GetStatus() != nil {
		v := projectCapability(r.GetStatus())
		v.Name = "reload"
		out = append(out, v)
	}
	if st := c.GetStreams(); st != nil {
		if st.GetTrafficStatus() != nil {
			v := projectCapability(st.GetTrafficStatus())
			v.Name = "traffic"
			out = append(out, v)
		}
		if st.GetLogsStatus() != nil {
			v := projectCapability(st.GetLogsStatus())
			v.Name = "logs"
			out = append(out, v)
		}
	}
	if v := projectCapability(c.GetSelectStatus()); v.Support != SupportUnspecified || v.Availability != AvailabilityUnspecified {
		v.Name = "select"
		out = append(out, v)
	}
	if v := projectCapability(c.GetUdpStatus()); v.Support != SupportUnspecified || v.Availability != AvailabilityUnspecified {
		v.Name = "udp"
		out = append(out, v)
	}
	return out
}

func projectDiagnostics(d *kurclv1.CoreDiagnostics) DiagnosticsView {
	if d == nil {
		return DiagnosticsView{}
	}
	out := DiagnosticsView{
		CoreID:                d.GetCoreId(),
		BinaryPath:            d.GetBinaryPath(),
		InstalledVersion:      d.GetInstalledVersion(),
		VersionDetectionError: d.GetVersionDetectionError(),
		RequiredVersion:       d.GetRequiredVersion(),
		ProcessState:          CoreState(trimEnum(d.GetProcessState().String(), "CORE_LIFECYCLE_STATE_")),
		VersionCheck:          projectCapability(d.GetVersionCheck()),
		LastValidationError:   d.GetLastValidationError(),
		LastStartError:        d.GetLastStartError(),
		Loaded:                true,
	}
	for _, c := range d.GetCapabilities() {
		out.Capabilities = append(out.Capabilities, projectCapability(c))
	}
	return out
}

// ProjectTrafficSample maps one stream sample. interval is the actual elapsed
// time; clients never synthesize session counters.
func ProjectTrafficSample(s *kurclv1.TrafficSample) TrafficSampleView {
	if s == nil {
		return TrafficSampleView{}
	}
	return TrafficSampleView{
		At:           timeValue(s.GetAt()),
		Up:           s.GetUpBytes(),
		Down:         s.GetDownBytes(),
		Interval:     duration(s.GetInterval()),
		SessionUp:    s.GetSessionUpBytes(),
		SessionDown:  s.GetSessionDownBytes(),
		ActiveConns:  s.GetActiveConnections(),
		HasTotals:    s.GetHasTotals(),
		UpTotal:      s.GetUpTotal(),
		DownTotal:    s.GetDownTotal(),
		CounterReset: s.GetCounterReset(),
		CounterEpoch: s.GetCounterEpoch(),
	}
}

// ProjectLogEntry maps one stream log entry.
func ProjectLogEntry(e *kurclv1.LogEntry) LogEntryView {
	if e == nil {
		return LogEntryView{}
	}
	out := LogEntryView{
		At:            timeValue(e.GetAt()),
		Level:         LogLevel(trimEnum(e.GetLevel().String(), "LOG_LEVEL_")),
		Source:        e.GetSource(),
		Message:       e.GetMessage(),
		Sequence:      e.GetSequence(),
		Truncated:     e.GetTruncated(),
		DroppedBefore: e.GetDroppedBefore(),
	}
	if fields := e.GetFields(); len(fields) > 0 {
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out.Fields = make([]LogFieldView, 0, len(keys))
		for _, k := range keys {
			out.Fields = append(out.Fields, LogFieldView{Key: k, Value: fields[k]})
		}
	}
	return out
}

// ProjectConfig maps a GetConfig response.
func ProjectConfig(r *kurclv1.GetConfigResponse) ConfigView {
	if r == nil {
		return ConfigView{}
	}
	out := ConfigView{
		Revision:        r.GetRevision(),
		ReadOnly:        r.GetReadOnly(),
		Path:            r.GetPath(),
		YAML:            r.GetYaml(),
		Warnings:        append([]string(nil), r.GetWarnings()...),
		Status:          ConfigApplyState(trimEnum(r.GetStatus().String(), "CONFIG_APPLY_STATE_")),
		RestartRequired: append([]string(nil), r.GetRestartRequired()...),
		Loaded:          true,
	}
	for _, c := range r.GetCategories() {
		cat := ConfigCategoryView{Name: c.GetName(), Label: c.GetLabel()}
		for _, f := range c.GetFields() {
			cat.Fields = append(cat.Fields, ConfigFieldView{
				Key:      f.GetKey(),
				Label:    f.GetLabel(),
				Value:    f.GetValue(),
				ReadOnly: f.GetReadOnly(),
				Secret:   f.GetSecret(),
				Kind:     f.GetKind(),
				Options:  append([]string(nil), f.GetOptions()...),
			})
		}
		out.Categories = append(out.Categories, cat)
	}
	return out
}

func trimEnum(s, prefix string) string {
	s = strings.TrimPrefix(s, prefix)
	if s == "" {
		return "UNSPECIFIED"
	}
	return s
}

func timePtr(t *timestamppb.Timestamp) *time.Time {
	if t == nil || !t.IsValid() {
		return nil
	}
	v := t.AsTime()
	return &v
}

func timeValue(t *timestamppb.Timestamp) time.Time {
	if t == nil || !t.IsValid() {
		return time.Time{}
	}
	return t.AsTime()
}

func duration(d *durationpb.Duration) time.Duration {
	if d == nil {
		return 0
	}
	return d.AsDuration()
}

func floatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	out := *v
	return &out
}
