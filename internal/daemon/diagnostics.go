package daemon

import (
	"context"
	"sort"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/selector"
)

// CoreDiagnostics returns a truthful projection. When the adapter does not
// implement core.DiagnosticsProvider, every unknown field is reported as
// UNKNOWN with a typed reason; nothing is inferred from human text.
func (s *Service) CoreDiagnostics(ctx context.Context) (core.Diagnostics, error) {
	status, statusErr := s.core.Status(ctx)
	caps, capsErr := s.core.Capabilities(ctx)

	diagnostics := core.Diagnostics{
		CoreID:     s.core.ID(),
		BinaryPath: s.cfg.CoreBinaryPath,
	}
	if statusErr == nil {
		diagnostics.ProcessState = status.State
		diagnostics.InstalledVersion = status.Version
		diagnostics.LastStartError = status.LastError
	}
	provided := false
	if provider, ok := s.core.(core.DiagnosticsProvider); ok {
		if value, err := provider.Diagnostics(ctx); err == nil {
			provided = true
			if value.CoreID != "" {
				diagnostics.CoreID = value.CoreID
			}
			if value.BinaryPath != "" {
				diagnostics.BinaryPath = value.BinaryPath
			}
			diagnostics.InstalledVersion = value.InstalledVersion
			diagnostics.VersionDetectionError = value.VersionDetectionError
			diagnostics.RequiredVersion = value.RequiredVersion
			if value.ProcessState != "" {
				diagnostics.ProcessState = value.ProcessState
			}
			diagnostics.VersionCheck = value.VersionCheck
			diagnostics.LastValidationError = value.LastValidationError
			diagnostics.LastStartError = value.LastStartError
			diagnostics.Capabilities = append([]core.CapabilityStatus(nil), value.Capabilities...)
		} else {
			diagnostics.VersionDetectionError = err.Error()
			diagnostics.VersionCheck = unknownCapability("version_check", core.Reason{
				Code:    core.ReasonDiagnosticsUnavailable,
				Message: "adapter diagnostics failed: " + err.Error(),
			})
		}
	}
	if !provided && diagnostics.VersionCheck.Support == "" {
		diagnostics.VersionCheck = unknownCapability("version_check", core.Reason{
			Code:    core.ReasonDiagnosticsUnavailable,
			Message: "configured core adapter does not implement diagnostics",
		})
	}
	if diagnostics.VersionCheck.Support == "" {
		diagnostics.VersionCheck = unknownCapability("version_check", core.Reason{
			Code:    core.ReasonCapabilityUnknown,
			Message: "adapter did not report a version-check result",
		})
	}
	if diagnostics.VersionCheck.Name == "" {
		diagnostics.VersionCheck.Name = "version_check"
	}

	if len(diagnostics.Capabilities) == 0 {
		diagnostics.Capabilities = capabilitiesFromCore(caps, capsErr, diagnostics)
	} else {
		for i := range diagnostics.Capabilities {
			diagnostics.Capabilities[i] = fillCapabilityStatus(diagnostics.Capabilities[i], diagnostics)
		}
	}
	return diagnostics, nil
}

// GetCoreDiagnostics implements the RPC-facing diagnostics dependency.
func (s *Service) GetCoreDiagnostics(ctx context.Context) (core.Diagnostics, error) {
	return s.CoreDiagnostics(ctx)
}

func capabilitiesFromCore(caps core.Capabilities, capsErr error, diagnostics core.Diagnostics) []core.CapabilityStatus {
	names := []string{"select", "probe", "reload", "reject", "traffic", "logs", "lifecycle", "udp_associate"}
	out := make([]core.CapabilityStatus, 0, len(names)+len(caps.Protocols))
	if capsErr != nil {
		for _, name := range names {
			out = append(out, unknownCapability(name, core.Reason{
				Code:    core.ReasonCapabilityUnknown,
				Message: "core capabilities could not be read",
			}))
		}
		return out
	}
	values := map[string]bool{
		"select":        caps.Select,
		"probe":         caps.Probe.Supported,
		"reload":        caps.Reload.Supported,
		"reject":        caps.Reject.Supported,
		"traffic":       caps.Streams.Traffic,
		"logs":          caps.Streams.Logs,
		"lifecycle":     caps.Streams.Lifecycle,
		"udp_associate": caps.UDPAssociate,
	}
	for _, name := range names {
		out = append(out, statusForCapability(name, values[name], diagnostics, ""))
	}
	protocols := make([]node.Protocol, 0, len(caps.Protocols))
	for protocol := range caps.Protocols {
		protocols = append(protocols, protocol)
	}
	sort.Slice(protocols, func(i, j int) bool { return protocols[i] < protocols[j] })
	for _, protocol := range protocols {
		capability := caps.Protocols[protocol]
		out = append(out, statusForCapability("protocol:"+string(protocol), capability.Supported, diagnostics, capability.Reason))
	}
	return out
}

func fillCapabilityStatus(value core.CapabilityStatus, diagnostics core.Diagnostics) core.CapabilityStatus {
	if value.Support == "" {
		value.Support = core.SupportUnknown
	}
	if value.Availability == "" {
		value.Availability = availabilityFor(diagnostics, value.Support)
	}
	if value.Reason.Code == "" {
		value.Reason = reasonForAvailability(value.Support, value.Availability, diagnostics)
	}
	return value
}

// typedCapabilityStatus returns the adapter-reported typed capability when the
// diagnostics inventory carries one, falling back to the legacy capability bool
// only when the adapter did not report that stream. The typed inventory is the
// source of truth: a version-gated adapter can support a stream while its
// availability is still UNKNOWN (for example when the binary version cannot be
// detected), and that must never be collapsed into UNSUPPORTED.
func typedCapabilityStatus(name string, supported bool, diagnostics core.Diagnostics) core.CapabilityStatus {
	for _, capability := range diagnostics.Capabilities {
		if capability.Name == name {
			return fillCapabilityStatus(capability, diagnostics)
		}
	}
	return statusForCapability(name, supported, diagnostics, "")
}

func statusForCapability(name string, supported bool, diagnostics core.Diagnostics, message string) core.CapabilityStatus {
	support := core.SupportUnsupported
	if supported {
		support = core.SupportSupported
	}
	availability := availabilityFor(diagnostics, support)
	reason := reasonForAvailability(support, availability, diagnostics)
	if message != "" && reason.Message == "" {
		reason.Message = message
	}
	return core.CapabilityStatus{Name: name, Support: support, Availability: availability, Reason: reason}
}

func availabilityFor(diagnostics core.Diagnostics, support core.SupportState) core.AvailabilityState {
	if support == core.SupportUnsupported {
		return core.AvailabilityBlocked
	}
	if diagnostics.VersionCheck.Availability == core.AvailabilityBlocked {
		return core.AvailabilityBlocked
	}
	switch diagnostics.ProcessState {
	case core.StateReady, core.StateDegraded:
		return core.AvailabilityReady
	case core.StateStopped:
		return core.AvailabilityStopped
	case core.StateStarting, core.StateStopping:
		return core.AvailabilityBlocked
	case core.StateError:
		return core.AvailabilityError
	default:
		return core.AvailabilityUnknown
	}
}

func reasonForAvailability(support core.SupportState, availability core.AvailabilityState, diagnostics core.Diagnostics) core.Reason {
	switch {
	case support == core.SupportUnsupported:
		return core.Reason{Code: core.ReasonCapabilityUnsupported, Message: "backend does not support this capability"}
	case availability == core.AvailabilityBlocked && diagnostics.VersionCheck.Availability == core.AvailabilityBlocked:
		return diagnostics.VersionCheck.Reason
	case availability == core.AvailabilityStopped:
		return core.Reason{Code: core.ReasonCoreStopped, Message: "core process is stopped"}
	case availability == core.AvailabilityError:
		return core.Reason{Code: core.ReasonCoreError, Message: diagnostics.LastStartError}
	case availability == core.AvailabilityReady:
		return core.Reason{Code: core.ReasonNone}
	default:
		return core.Reason{Code: core.ReasonCapabilityUnknown, Message: "capability availability is unknown"}
	}
}

func unknownCapability(name string, reason core.Reason) core.CapabilityStatus {
	return core.CapabilityStatus{
		Name:         name,
		Support:      core.SupportUnknown,
		Availability: core.AvailabilityUnknown,
		Reason:       reason,
	}
}

// monitorCapabilitiesWith builds stream availability without conflating daemon
// logs with core logs.
func (s *Service) monitorCapabilitiesWith(ctx context.Context, caps core.Capabilities, diagnostics core.Diagnostics) (MonitorCapabilities, error) {
	status, err := s.core.Status(ctx)
	if err != nil {
		status = core.Status{State: core.StateError, LastError: err.Error()}
	}
	if diagnostics.ProcessState == "" {
		diagnostics.ProcessState = status.State
	}
	if diagnostics.LastStartError == "" {
		diagnostics.LastStartError = status.LastError
	}
	if diagnostics.VersionCheck.Support == "" {
		diagnostics.VersionCheck = core.CapabilityStatus{
			Name: "version_check", Support: core.SupportUnknown, Availability: core.AvailabilityUnknown,
			Reason: core.Reason{Code: core.ReasonDiagnosticsUnavailable},
		}
	}

	traffic := typedCapabilityStatus("traffic", caps.Streams.Traffic, diagnostics)
	logs := core.CapabilityStatus{Name: "logs", Support: core.SupportSupported, Availability: core.AvailabilityReady, Reason: core.Reason{Code: core.ReasonNone}}
	coreLogs := statusForCapability("core_logs", caps.Streams.Logs, diagnostics, "")
	lifecycle := statusForCapability("lifecycle", caps.Streams.Lifecycle, diagnostics, "")

	sources := []LogSourceStatus{
		{Source: "daemon", Status: core.CapabilityStatus{Name: "logs", Support: core.SupportSupported, Availability: core.AvailabilityReady, Reason: core.Reason{Code: core.ReasonNone}}},
		{Source: "core", Status: coreLogs},
		{Source: "subscription", Status: core.CapabilityStatus{Name: "logs", Support: core.SupportSupported, Availability: core.AvailabilityReady}},
		{Source: "health", Status: core.CapabilityStatus{Name: "logs", Support: core.SupportSupported, Availability: core.AvailabilityReady}},
		{Source: "selector", Status: core.CapabilityStatus{Name: "logs", Support: core.SupportSupported, Availability: core.AvailabilityReady}},
	}
	return MonitorCapabilities{
		Traffic:         traffic.Support != core.SupportUnsupported,
		Logs:            true,
		Lifecycle:       caps.Streams.Lifecycle,
		TrafficStatus:   traffic,
		LogStatus:       logs,
		CoreLogsStatus:  coreLogs,
		LogSources:      sources,
		LogHistory:      s.logHistory(),
		LifecycleStatus: lifecycle,
	}, nil
}

func (s *Service) logHistory() LogHistory {
	stats := s.logHub.Stats()
	return LogHistory{
		Capacity:      stats.Capacity,
		Retained:      stats.Retained,
		FirstSequence: stats.FirstSequence,
		LastSequence:  stats.LastSequence,
		Dropped:       stats.Dropped,
	}
}

func (s *Service) setLoaded(nodes []node.Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded = make(map[node.ID]bool, len(nodes))
	for _, n := range nodes {
		s.loaded[n.ID] = true
	}
	s.runtimeLoadedNodes = cloneNodes(nodes)
}

func (s *Service) clearLoaded() {
	s.mu.Lock()
	s.loaded = make(map[node.ID]bool)
	s.runtimeLoadedNodes = nil
	s.mu.Unlock()
}

func (s *Service) registerNodeLoaded(id node.ID) {
	s.mu.Lock()
	if s.loaded == nil {
		s.loaded = make(map[node.ID]bool)
	}
	s.loaded[id] = true
	s.mu.Unlock()
}

func (s *Service) markSocksVerified() {
	s.mu.Lock()
	s.socksVerifiedAt = s.clock.Now()
	s.socksLastResult = core.CheckPass
	s.socksLastReason = core.Reason{Code: core.ReasonNone}
	s.mu.Unlock()
}

func (s *Service) markSocksFailure(code core.ReasonCode, message string) {
	s.mu.Lock()
	s.socksVerifiedAt = time.Time{}
	s.socksLastResult = core.CheckFail
	s.socksLastReason = core.Reason{Code: code, Message: message}
	s.mu.Unlock()
}

// invalidateSocks clears any previously verified production path. It is called
// whenever selection is cleared, the daemon stops or a fail-closed path runs, so
// a stale VERIFIED/PASS can never be projected after the proxy stopped routing.
func (s *Service) invalidateSocks(code core.ReasonCode, message string) {
	s.mu.Lock()
	s.socksVerifiedAt = time.Time{}
	s.socksLastResult = core.CheckNotRun
	s.socksLastReason = core.Reason{Code: code, Message: message}
	s.mu.Unlock()
}

func nodeSet(nodes []node.Node) map[node.ID]struct{} {
	out := make(map[node.ID]struct{}, len(nodes))
	for _, n := range nodes {
		out[n.ID] = struct{}{}
	}
	return out
}

func mergeStrings(primary, secondary []string) []string {
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]string, 0, len(primary)+len(secondary))
	for _, values := range [][]string{primary, secondary} {
		for _, value := range values {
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

func summarizePool(nodes []NodeView) PoolSummary {
	var summary PoolSummary
	for _, view := range nodes {
		summary.Imported++
		if view.Eligibility == EligibilityEligible {
			summary.Eligible++
		}
		if view.Loaded {
			summary.Loaded++
		}
		if view.Tested {
			summary.Tested++
		} else {
			summary.Untested++
		}
		switch view.Health.State {
		case selector.HealthHealthy:
			summary.Healthy++
		case selector.HealthDegraded:
			summary.Degraded++
		case selector.HealthUnhealthy:
			summary.Failed++
		}
		if view.Eligibility == EligibilityIncompatible {
			summary.Incompatible++
		}
		if view.Eligibility == EligibilityDisabled {
			summary.Disabled++
		}
	}
	return summary
}

func cloneLogSources(sources []LogSourceStatus) []LogSourceStatus {
	out := make([]LogSourceStatus, len(sources))
	copy(out, sources)
	return out
}
