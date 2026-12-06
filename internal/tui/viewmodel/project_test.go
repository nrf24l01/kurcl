package viewmodel

import (
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestProjectSnapshot(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	latency := 24.5
	resp := &kurclv1.GetSnapshotResponse{
		Revision: 7,
		Status: &kurclv1.DaemonStatus{
			State:               kurclv1.DaemonState_DAEMON_STATE_CONNECTED,
			DesiredConnectivity: kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_AUTO,
			UptimeSeconds:       1122,
			AppVersion:          "v0.1.0",
			Socks5Address:       "127.0.0.1:1080",
			Revision:            7,
			Selection:           &kurclv1.Selection{NodeId: "node-1", Generation: 3},
			Core: &kurclv1.CoreStatus{
				Id:      "mihomo",
				Version: "1.19.34",
				State:   kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_READY,
			},
		},
		Pool: &kurclv1.PoolSummary{
			Imported: 1, Eligible: 1, Loaded: 1, Tested: 1, Healthy: 1,
		},
		Socks5: &kurclv1.Socks5Status{
			ConfiguredAddress: "127.0.0.1:1080",
			State:             kurclv1.ListenerState_LISTENER_STATE_VERIFIED,
			LastResult:        kurclv1.CheckOutcome_CHECK_OUTCOME_PASS,
		},
		TrafficStream: &kurclv1.CapabilityStatus{
			Support:      kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
			Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_READY,
		},
		LogStream: &kurclv1.CapabilityStatus{
			Support:      kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
			Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_READY,
		},
		Nodes: []*kurclv1.NodeSummary{{
			Id:          "node-1",
			Name:        "Finland 3",
			Enabled:     true,
			Protocol:    kurclv1.Protocol_PROTOCOL_VLESS,
			Transport:   kurclv1.Transport_TRANSPORT_XHTTP,
			Security:    kurclv1.SecurityMode_SECURITY_MODE_TLS,
			Health:      kurclv1.HealthState_HEALTH_STATE_HEALTHY,
			LatencyMs:   &latency,
			Active:      false, // must be derived from selection
			Eligibility: kurclv1.NodeEligibility_NODE_ELIGIBILITY_ELIGIBLE,
			LoadState:   kurclv1.NodeLoadState_NODE_LOAD_STATE_LOADED,
			Tested:      true,
			Loaded:      true,
			InPool:      true,
		}},
		Subscriptions: []*kurclv1.Subscription{{
			Id:              "sub-1",
			Name:            "Personal",
			RedactedUrl:     "https://provider.example/…",
			Enabled:         true,
			NodeCount:       3,
			SharedNodeCount: 1,
			Revision:        2,
			RefreshInterval: durationpb.New(6 * time.Hour),
		}},
		CoreDiagnostics: &kurclv1.CoreDiagnostics{
			CoreId:           "mihomo",
			BinaryPath:       "/usr/bin/mihomo",
			InstalledVersion: "1.19.34",
			RequiredVersion:  "1.19.34",
			ProcessState:     kurclv1.CoreLifecycleState_CORE_LIFECYCLE_STATE_READY,
			VersionCheck: &kurclv1.CapabilityStatus{
				Support:      kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
				Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_READY,
			},
		},
	}

	s := Project(resp, now)
	if s.Revision != 7 {
		t.Fatalf("revision = %d, want 7", s.Revision)
	}
	if s.Status.State != StateConnected {
		t.Fatalf("state = %q, want CONNECTED", s.Status.State)
	}
	if s.Status.Core.State != CoreStateReady {
		t.Fatalf("core state = %q, want READY", s.Status.Core.State)
	}
	if s.Pool.Imported != 1 || s.Pool.Eligible != 1 {
		t.Fatalf("pool = %+v", s.Pool)
	}
	if s.Status.SOCKS5.State != ListenerVerified {
		t.Fatalf("socks state = %q, want VERIFIED", s.Status.SOCKS5.State)
	}
	if s.Traffic.Support != SupportSupported || s.Traffic.Availability != AvailabilityReady {
		t.Fatalf("traffic = %+v", s.Traffic)
	}
	if len(s.Nodes) != 1 {
		t.Fatalf("nodes = %d", len(s.Nodes))
	}
	n := s.Nodes[0]
	if !n.Active {
		t.Fatalf("node active must derive from selection")
	}
	if n.LatencyMS == nil || *n.LatencyMS != 24.5 {
		t.Fatalf("latency = %v", n.LatencyMS)
	}
	if n.Eligibility != EligibilityEligible || n.LoadState != LoadStateLoaded {
		t.Fatalf("eligibility/load = %q/%q", n.Eligibility, n.LoadState)
	}
	if len(s.Subs) != 1 || s.Subs[0].ExclusiveNodeCount() != 2 {
		t.Fatalf("subs = %+v", s.Subs)
	}
	if s.Diagnostics.InstalledVersion != "1.19.34" || s.Diagnostics.RequiredVersion != "1.19.34" {
		t.Fatalf("diagnostics = %+v", s.Diagnostics)
	}
	if s.CapturedAt != now {
		t.Fatalf("capturedAt = %v", s.CapturedAt)
	}
	if s.Details == nil {
		t.Fatalf("details map must be initialised")
	}
}

// A version-gated adapter that supports traffic but cannot currently expose it
// must project as SUPPORTED/UNKNOWN with an actionable reason, never as
// UNSUPPORTED and never as a valid (fabricated) rate.
func TestProjectPreservesSupportedUnknownTraffic(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	resp := &kurclv1.GetSnapshotResponse{
		Status: &kurclv1.DaemonStatus{
			TrafficStream: &kurclv1.CapabilityStatus{
				Support:      kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
				Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_UNKNOWN,
				Reason: &kurclv1.Reason{
					Code:    kurclv1.ReasonCode_REASON_CODE_VERSION_DETECTION_FAILED,
					Message: "mihomo.VersionCheck: unavailable: mihomo -v failed",
				},
			},
		},
	}
	s := Project(resp, now)
	if s.Traffic.Support != SupportSupported {
		t.Fatalf("traffic support = %q, want SUPPORTED", s.Traffic.Support)
	}
	if s.Traffic.Availability != AvailabilityUnknown {
		t.Fatalf("traffic availability = %q, want UNKNOWN", s.Traffic.Availability)
	}
	if s.Traffic.Reason.Code != ReasonVersionDetectionFailed {
		t.Fatalf("traffic reason = %+v", s.Traffic.Reason)
	}
	if s.Traffic.RateValid {
		t.Fatal("unknown traffic availability must not claim a valid rate")
	}
}

func TestProjectNilSnapshot(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Project(nil, now)
	if s.Revision != 0 || s.CapturedAt != now || s.Details == nil {
		t.Fatalf("unexpected zero snapshot: %+v", s)
	}
	if _, ok := s.Node("missing"); ok {
		t.Fatalf("missing node must not resolve")
	}
}

func TestChecksFor(t *testing.T) {
	at := timestamppb.New(time.Date(2026, 1, 1, 0, 0, 10, 0, time.UTC))
	latency := 31.0
	// Build via the real projection so timestamp/outcome mapping is exercised.
	detail := ProjectNodeDetail(&kurclv1.NodeDetail{
		Summary: &kurclv1.NodeSummary{Id: "node-1", Name: "Finland"},
		Checks: []*kurclv1.HealthCheckResult{
			{NodeId: "node-1", Check: kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT, Outcome: kurclv1.CheckOutcome_CHECK_OUTCOME_PASS, At: at, LatencyMs: &latency},
			{NodeId: "node-1", Check: kurclv1.CheckType_CHECK_TYPE_FALLBACK_CONNECT, Outcome: kurclv1.CheckOutcome_CHECK_OUTCOME_NOT_NEEDED},
			{NodeId: "node-1", Check: kurclv1.CheckType_CHECK_TYPE_PING, Outcome: kurclv1.CheckOutcome_CHECK_OUTCOME_PASS, LatencyMs: &latency},
		},
	}, "node-1", time.Now())
	checks := ChecksFor(detail)
	if !checks.Present || checks.NodeID != "node-1" {
		t.Fatalf("checks = %+v", checks)
	}
	if checks.Primary.Outcome != CheckOutcomePass || checks.Fallback.Outcome != CheckOutcomeNotNeeded {
		t.Fatalf("primary/fallback = %q/%q", checks.Primary.Outcome, checks.Fallback.Outcome)
	}
	if checks.Ping.Outcome != CheckOutcomePass {
		t.Fatalf("ping = %q", checks.Ping.Outcome)
	}
	if checks.CheckedAt == nil {
		t.Fatalf("checkedAt must be set")
	}
}
