package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
)

// unreadableCapabilityCore models a real adapter whose binary/version cannot be
// inspected (for example a missing Mihomo binary): Capabilities returns an
// error, while Diagnostics still truthfully reports what the adapter supports.
type unreadableCapabilityCore struct {
	*fake.Core
	diagnostics core.Diagnostics
}

func (c *unreadableCapabilityCore) Capabilities(context.Context) (core.Capabilities, error) {
	return core.Capabilities{}, core.NewError(core.ErrorKindUnavailable, "mihomo.Capabilities", nil, "mihomo -v failed")
}

func (c *unreadableCapabilityCore) Diagnostics(context.Context) (core.Diagnostics, error) {
	return c.diagnostics, nil
}

func newTrafficCapabilityService(t *testing.T, coreImpl core.Core) *Service {
	t.Helper()
	store := newFakeStore()
	svc, err := New(DefaultConfig(), Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: &fakeSubs{store: store},
		Clock:         newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:   false,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return svc
}

// The real missing-binary daemon reports traffic SUPPORTED/UNKNOWN with
// VERSION_DETECTION_FAILED in diagnostics. Snapshot must preserve that typed
// status instead of collapsing the unreadable capability bool into UNSUPPORTED.
func TestSnapshotPreservesSupportedUnknownTrafficWhenCapabilitiesUnreadable(t *testing.T) {
	const detection = "mihomo.VersionCheck: unavailable: mihomo -v failed"
	coreImpl := &unreadableCapabilityCore{
		Core: fake.New(fake.Config{ID: "mihomo"}),
		diagnostics: core.Diagnostics{
			CoreID:                "mihomo",
			BinaryPath:            "/usr/bin/mihomo",
			RequiredVersion:       "1.19.34",
			ProcessState:          core.StateStopped,
			VersionDetectionError: detection,
			VersionCheck: core.CapabilityStatus{
				Name:         "version_check",
				Support:      core.SupportUnknown,
				Availability: core.AvailabilityError,
				Reason:       core.Reason{Code: core.ReasonVersionDetectionFailed, Message: detection},
			},
			Capabilities: []core.CapabilityStatus{{
				Name:         "traffic",
				Support:      core.SupportSupported,
				Availability: core.AvailabilityUnknown,
				Reason:       core.Reason{Code: core.ReasonVersionDetectionFailed, Message: detection},
			}},
		},
	}
	svc := newTrafficCapabilityService(t, coreImpl)

	snapshot, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	traffic := snapshot.Status.TrafficStream
	if traffic.Support != core.SupportSupported {
		t.Fatalf("traffic support = %q, want SUPPORTED", traffic.Support)
	}
	if traffic.Availability != core.AvailabilityUnknown {
		t.Fatalf("traffic availability = %q, want UNKNOWN", traffic.Availability)
	}
	if traffic.Reason.Code != core.ReasonVersionDetectionFailed || traffic.Reason.Message != detection {
		t.Fatalf("traffic reason = %+v, want VERSION_DETECTION_FAILED %q", traffic.Reason, detection)
	}

	monitor, err := svc.MonitorCapabilities(context.Background())
	if err != nil {
		t.Fatalf("MonitorCapabilities() error = %v", err)
	}
	if !monitor.Traffic {
		t.Fatal("supported traffic stream reported unavailable for subscription")
	}
	if monitor.TrafficStatus.Support != core.SupportSupported || monitor.TrafficStatus.Availability != core.AvailabilityUnknown {
		t.Fatalf("monitor traffic status = %+v", monitor.TrafficStatus)
	}
}

// A backend that genuinely does not support traffic must stay UNSUPPORTED even
// though the typed inventory is now the source of truth.
func TestSnapshotKeepsUnsupportedTrafficForUnsupportedBackend(t *testing.T) {
	coreImpl := fake.New(fake.Config{
		ID:      "fake",
		Version: "fake-1",
		Capabilities: core.Capabilities{
			Protocols: map[node.Protocol]core.ProtocolCapability{},
			Streams:   core.StreamCapabilities{Traffic: false, Logs: true, Lifecycle: true},
		},
		Supports: map[node.ID]core.SupportResult{},
	})
	svc := newTrafficCapabilityService(t, coreImpl)

	snapshot, err := svc.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	traffic := snapshot.Status.TrafficStream
	if traffic.Support != core.SupportUnsupported {
		t.Fatalf("traffic support = %q, want UNSUPPORTED", traffic.Support)
	}
	if traffic.Availability != core.AvailabilityBlocked {
		t.Fatalf("traffic availability = %q, want BLOCKED", traffic.Availability)
	}
	if traffic.Reason.Code != core.ReasonCapabilityUnsupported {
		t.Fatalf("traffic reason = %+v, want CAPABILITY_UNSUPPORTED", traffic.Reason)
	}
}
