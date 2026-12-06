package viewmodel

import (
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestProjectExtendedFields proves the projection consumes the extended
// snapshot fields the UI depends on instead of dropping them: core capability
// statuses, the subscription last-refresh timestamp and a check's redacted
// failure reason.
func TestProjectExtendedFields(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	resp := &kurclv1.GetSnapshotResponse{
		CoreCapabilities: &kurclv1.CoreCapabilities{
			Protocols: []*kurclv1.ProtocolCapability{{
				Protocol:  kurclv1.Protocol_PROTOCOL_VLESS,
				Supported: true,
				Status: &kurclv1.CapabilityStatus{
					Support:      kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
					Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_READY,
				},
			}},
			SelectStatus: &kurclv1.CapabilityStatus{
				Support:      kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED,
				Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_READY,
			},
			UdpStatus: &kurclv1.CapabilityStatus{
				Support:      kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_UNKNOWN,
				Availability: kurclv1.AvailabilityState_AVAILABILITY_STATE_UNKNOWN,
			},
		},
		Subscriptions: []*kurclv1.Subscription{{
			Id:          "sub-1",
			Name:        "Personal",
			LastRefresh: timestamppb.New(now.Add(-4 * time.Minute)),
		}},
	}

	s := Project(resp, now)
	if len(s.CoreCapabilities) == 0 {
		t.Fatal("core capabilities were not projected")
	}
	var sawSelect, sawProtocol bool
	for _, c := range s.CoreCapabilities {
		switch c.Name {
		case "select":
			sawSelect = true
		case "protocol:VLESS":
			sawProtocol = true
		}
	}
	if !sawSelect || !sawProtocol {
		t.Fatalf("missing projected capabilities: %+v", s.CoreCapabilities)
	}
	if len(s.Subs) != 1 || s.Subs[0].LastRefresh == nil {
		t.Fatalf("last_refresh not projected: %+v", s.Subs)
	}

	c := projectCheck(&kurclv1.HealthCheckResult{
		NodeId:        "n1",
		Check:         kurclv1.CheckType_CHECK_TYPE_VPN_CONNECT,
		Outcome:       kurclv1.CheckOutcome_CHECK_OUTCOME_FAIL,
		FailureReason: "connection refused",
	})
	if c.FailureReason != "connection refused" {
		t.Fatalf("failure_reason not projected: %q", c.FailureReason)
	}
}
