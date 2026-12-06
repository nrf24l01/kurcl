package rpc_test

import (
	"context"
	"testing"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/rpc/rpctest"
)

// P1-2: GetDiagnostics, GetSnapshot.CoreCapabilities and CoreService.Capabilities
// must agree, and a version-gated supported capability must never be projected
// as UNSUPPORTED/CAPABILITY_UNSUPPORTED.
func TestCapabilityStatusIsConsistentAcrossDiagnosticsAndSnapshot(t *testing.T) {
	fake := rpctest.New()
	fake.CoreStatusValue = core.Status{CoreID: "mihomo", Version: "1.19.3", State: core.StateStopped}
	fake.CapabilitiesValue = core.Capabilities{
		Protocols: map[node.Protocol]core.ProtocolCapability{
			node.ProtocolVLESS: {Supported: false, Reason: "version gate blocks capabilities"},
		},
		Streams:  core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
		Select:   true,
		MaxNodes: 10,
	}
	diagnostics := core.Diagnostics{
		CoreID: "mihomo", InstalledVersion: "1.19.3", RequiredVersion: "1.19.34",
		ProcessState: core.StateStopped,
		VersionCheck: core.CapabilityStatus{
			Name: "version_check", Support: core.SupportSupported, Availability: core.AvailabilityBlocked,
			Reason: core.Reason{Code: core.ReasonVersionMismatch, Message: "requires v1.19.34; detected v1.19.3"},
		},
		Capabilities: []core.CapabilityStatus{
			{Name: "select", Support: core.SupportSupported, Availability: core.AvailabilityStopped, Reason: core.Reason{Code: core.ReasonCoreStopped}},
			{Name: "protocol:vless", Support: core.SupportSupported, Availability: core.AvailabilityBlocked, Reason: core.Reason{Code: core.ReasonVersionMismatch}},
			{Name: "udp_associate", Support: core.SupportUnsupported, Availability: core.AvailabilityBlocked, Reason: core.Reason{Code: core.ReasonCapabilityUnsupported}},
		},
	}
	fake.DiagnosticsValue = &diagnostics
	fake.SnapshotValue = &contract.Snapshot{
		Status:           testStatus(),
		CoreCapabilities: fake.CapabilitiesValue,
		CoreDiagnostics:  diagnostics,
		Cursor:           contract.EventCursor{Sequence: 1, SnapshotID: "snap"},
	}
	cl, _ := setup(t, fake)
	ctx := context.Background()

	diagResp, err := cl.CoreDiagnostics(ctx)
	if err != nil {
		t.Fatalf("CoreDiagnostics() error = %v", err)
	}
	if got := diagResp.GetDiagnostics().GetVersionCheck(); got.GetAvailability() != kurclv1.AvailabilityState_AVAILABILITY_STATE_BLOCKED {
		t.Fatalf("diagnostics version check = %v", got.GetAvailability())
	}
	assertDiagnosticsProtocol(t, diagResp.GetDiagnostics())

	snapshot, err := cl.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	assertVersionGatedVLESS(t, snapshot.GetCoreCapabilities(), "snapshot")
	assertSameVersionCheck(t, snapshot.GetCoreDiagnostics(), "snapshot")

	capsResp, err := cl.CoreCapabilities(ctx)
	if err != nil {
		t.Fatalf("CoreCapabilities() error = %v", err)
	}
	assertVersionGatedVLESS(t, capsResp.GetCapabilities(), "CoreService.Capabilities")
}

func assertVersionGatedVLESS(t *testing.T, caps *kurclv1.CoreCapabilities, where string) {
	t.Helper()
	if caps == nil {
		t.Fatalf("%s: no capabilities", where)
	}
	for _, protocol := range caps.GetProtocols() {
		if protocol.GetProtocol() != kurclv1.Protocol_PROTOCOL_VLESS {
			continue
		}
		if !protocol.GetSupported() {
			t.Fatalf("%s: VLESS bool supported=false contradicts typed SUPPORTED", where)
		}
		status := protocol.GetStatus()
		if status == nil {
			t.Fatalf("%s: VLESS has no typed status", where)
		}
		if status.GetSupport() != kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED {
			t.Fatalf("%s: VLESS support = %v", where, status.GetSupport())
		}
		if status.GetAvailability() != kurclv1.AvailabilityState_AVAILABILITY_STATE_BLOCKED {
			t.Fatalf("%s: VLESS availability = %v", where, status.GetAvailability())
		}
		if status.GetReason().GetCode() != kurclv1.ReasonCode_REASON_CODE_VERSION_MISMATCH {
			t.Fatalf("%s: VLESS reason = %v, want VERSION_MISMATCH", where, status.GetReason().GetCode())
		}
		return
	}
	t.Fatalf("%s: VLESS protocol capability missing", where)
}

func assertDiagnosticsProtocol(t *testing.T, diag *kurclv1.CoreDiagnostics) {
	t.Helper()
	for _, capability := range diag.GetCapabilities() {
		if capability.GetName() != "protocol:vless" {
			continue
		}
		if capability.GetSupport() != kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED {
			t.Fatalf("diagnostics VLESS support = %v", capability.GetSupport())
		}
		if capability.GetAvailability() != kurclv1.AvailabilityState_AVAILABILITY_STATE_BLOCKED {
			t.Fatalf("diagnostics VLESS availability = %v", capability.GetAvailability())
		}
		if capability.GetReason().GetCode() != kurclv1.ReasonCode_REASON_CODE_VERSION_MISMATCH {
			t.Fatalf("diagnostics VLESS reason = %v", capability.GetReason().GetCode())
		}
		return
	}
	t.Fatal("diagnostics protocol:vless capability missing")
}

func assertSameVersionCheck(t *testing.T, diag *kurclv1.CoreDiagnostics, where string) {
	t.Helper()
	if diag == nil || diag.GetVersionCheck() == nil {
		t.Fatalf("%s: no version check", where)
	}
	check := diag.GetVersionCheck()
	if check.GetSupport() != kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED {
		t.Fatalf("%s: version check support = %v", where, check.GetSupport())
	}
	if check.GetAvailability() != kurclv1.AvailabilityState_AVAILABILITY_STATE_BLOCKED {
		t.Fatalf("%s: version check availability = %v", where, check.GetAvailability())
	}
	if check.GetReason().GetCode() != kurclv1.ReasonCode_REASON_CODE_VERSION_MISMATCH {
		t.Fatalf("%s: version check reason = %v", where, check.GetReason().GetCode())
	}
}

// P1-2: a supported capability while the process is starting must not be
// projected as CAPABILITY_UNSUPPORTED.
func TestStartingSupportedCapabilityIsNotUnsupported(t *testing.T) {
	fake := rpctest.New()
	fake.CoreStatusValue = core.Status{CoreID: "fake", Version: "fake-1", State: core.StateStarting}
	fake.CapabilitiesValue = core.Capabilities{
		Protocols: map[node.Protocol]core.ProtocolCapability{node.ProtocolVLESS: {Supported: true}},
		Select:    true,
		MaxNodes:  10,
	}
	fake.DiagnosticsValue = &core.Diagnostics{
		CoreID: "fake", InstalledVersion: "fake-1", ProcessState: core.StateStarting,
		VersionCheck: core.CapabilityStatus{
			Name: "version_check", Support: core.SupportSupported, Availability: core.AvailabilityReady,
		},
		Capabilities: []core.CapabilityStatus{{
			Name: "select", Support: core.SupportSupported, Availability: core.AvailabilityUnknown,
			Reason: core.Reason{Code: core.ReasonCoreStarting},
		}},
	}
	cl, _ := setup(t, fake)
	capsResp, err := cl.CoreCapabilities(context.Background())
	if err != nil {
		t.Fatalf("CoreCapabilities() error = %v", err)
	}
	status := capsResp.GetCapabilities().GetSelectStatus()
	if status == nil {
		t.Fatal("select status missing")
	}
	if status.GetSupport() != kurclv1.CapabilitySupport_CAPABILITY_SUPPORT_SUPPORTED {
		t.Fatalf("select support = %v", status.GetSupport())
	}
	if status.GetReason().GetCode() == kurclv1.ReasonCode_REASON_CODE_CAPABILITY_UNSUPPORTED {
		t.Fatal("starting capability mislabeled CAPABILITY_UNSUPPORTED")
	}
	if status.GetReason().GetCode() != kurclv1.ReasonCode_REASON_CODE_CORE_STARTING {
		t.Fatalf("select reason = %v, want CORE_STARTING", status.GetReason().GetCode())
	}
}
