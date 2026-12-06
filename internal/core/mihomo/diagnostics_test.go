package mihomo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/core"
)

func fakeMihomoBinary(t *testing.T, versionLine string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "mihomo-fake")
	script := "#!/bin/sh\nprintf '%s\\n' " + `"` + versionLine + `"` + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	return path
}

func capabilityByName(t *testing.T, capabilities []core.CapabilityStatus, name string) core.CapabilityStatus {
	t.Helper()
	for _, capability := range capabilities {
		if capability.Name == name {
			return capability
		}
	}
	t.Fatalf("capability %q not found in %+v", name, capabilities)
	return core.CapabilityStatus{}
}

func TestFactoryProvidesDiagnosticsProvider(t *testing.T) {
	binary := fakeMihomoBinary(t, "Mihomo Meta v1.19.3 linux amd64 with go1.26.11")
	instance, err := (Factory{}).New(context.Background(), core.FactoryConfig{BinaryPath: binary})
	if err != nil {
		t.Fatalf("Factory.New: %v", err)
	}
	provider, ok := instance.(core.DiagnosticsProvider)
	if !ok {
		t.Fatalf("Factory.New returned %T, which does not implement core.DiagnosticsProvider", instance)
	}
	diagnostics, err := provider.Diagnostics(context.Background())
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if diagnostics.BinaryPath != binary {
		t.Fatalf("BinaryPath = %q, want the configured %q", diagnostics.BinaryPath, binary)
	}
	if diagnostics.InstalledVersion != "1.19.3" {
		t.Fatalf("InstalledVersion = %q, want the actual detected 1.19.3", diagnostics.InstalledVersion)
	}
	if diagnostics.VersionCheck.Availability != core.AvailabilityBlocked {
		t.Fatalf("VersionCheck.Availability = %q, want BLOCKED", diagnostics.VersionCheck.Availability)
	}
}

func TestDiagnosticsReportsActualVersionWhenPinnedGateBlocks(t *testing.T) {
	coreImpl, err := New(Config{
		BinaryPath: fakeMihomoBinary(t, "Mihomo Meta v1.19.3 linux amd64 with go1.26.11"),
		RuntimeDir: filepath.Join(t.TempDir(), "core"),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	diagnostics, err := coreImpl.Diagnostics(context.Background())
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if diagnostics.InstalledVersion != "1.19.3" {
		t.Fatalf("InstalledVersion = %q, want actual 1.19.3", diagnostics.InstalledVersion)
	}
	if diagnostics.RequiredVersion != "1.19.34" {
		t.Fatalf("RequiredVersion = %q", diagnostics.RequiredVersion)
	}
	if diagnostics.VersionDetectionError != "" {
		t.Fatalf("VersionDetectionError = %q", diagnostics.VersionDetectionError)
	}
	if diagnostics.VersionCheck.Support != core.SupportSupported {
		t.Fatalf("VersionCheck.Support = %q, want SUPPORTED (the check itself works)", diagnostics.VersionCheck.Support)
	}
	if diagnostics.VersionCheck.Availability != core.AvailabilityBlocked {
		t.Fatalf("VersionCheck.Availability = %q, want BLOCKED", diagnostics.VersionCheck.Availability)
	}
	if diagnostics.VersionCheck.Reason.Code != core.ReasonVersionMismatch {
		t.Fatalf("VersionCheck.Reason = %+v, want VERSION_MISMATCH", diagnostics.VersionCheck.Reason)
	}
	if diagnostics.ProcessState != core.StateStopped {
		t.Fatalf("ProcessState = %q, want stopped", diagnostics.ProcessState)
	}

	// A version mismatch blocks availability, but the adapter still statically
	// supports VLESS/XHTTP; it must not be reported as an unsupported protocol.
	vless := capabilityByName(t, diagnostics.Capabilities, "protocol:vless")
	if vless.Support != core.SupportSupported {
		t.Fatalf("vless support = %q, want SUPPORTED", vless.Support)
	}
	if vless.Availability != core.AvailabilityBlocked {
		t.Fatalf("vless availability = %q, want BLOCKED", vless.Availability)
	}
	if vless.Reason.Code != core.ReasonVersionMismatch {
		t.Fatalf("vless reason = %+v, want VERSION_MISMATCH", vless.Reason)
	}
}

func TestDiagnosticsDetectionFailureIsTyped(t *testing.T) {
	coreImpl, err := New(Config{
		BinaryPath: filepath.Join(t.TempDir(), "missing-mihomo"),
		RuntimeDir: filepath.Join(t.TempDir(), "core"),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	diagnostics, err := coreImpl.Diagnostics(context.Background())
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if diagnostics.InstalledVersion != "" {
		t.Fatalf("InstalledVersion = %q, want empty on detection failure", diagnostics.InstalledVersion)
	}
	if diagnostics.VersionDetectionError == "" {
		t.Fatalf("VersionDetectionError is empty")
	}
	if diagnostics.VersionCheck.Availability != core.AvailabilityError {
		t.Fatalf("VersionCheck.Availability = %q, want ERROR", diagnostics.VersionCheck.Availability)
	}
	if diagnostics.VersionCheck.Reason.Code != core.ReasonVersionDetectionFailed {
		t.Fatalf("VersionCheck.Reason = %+v, want VERSION_DETECTION_FAILED", diagnostics.VersionCheck.Reason)
	}
}

func TestDiagnosticsDoesNotClaimReadyWhenStopped(t *testing.T) {
	coreImpl, err := New(Config{
		BinaryPath: fakeMihomoBinary(t, "Mihomo Meta v1.19.34 linux amd64"),
		RuntimeDir: filepath.Join(t.TempDir(), "core"),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	diagnostics, err := coreImpl.Diagnostics(context.Background())
	if err != nil {
		t.Fatalf("Diagnostics: %v", err)
	}
	if diagnostics.VersionCheck.Availability != core.AvailabilityReady {
		t.Fatalf("VersionCheck.Availability = %q, want READY", diagnostics.VersionCheck.Availability)
	}
	vless := capabilityByName(t, diagnostics.Capabilities, "protocol:vless")
	if vless.Support != core.SupportSupported {
		t.Fatalf("vless support = %q", vless.Support)
	}
	if vless.Availability != core.AvailabilityStopped {
		t.Fatalf("vless availability = %q, want STOPPED while the process is stopped", vless.Availability)
	}
	if vless.Reason.Code != core.ReasonCoreStopped {
		t.Fatalf("vless reason = %+v, want CORE_STOPPED", vless.Reason)
	}
	if strings.Contains(strings.ToLower(vless.Reason.Message), "unsupported") {
		t.Fatalf("stopped process must not be described as unsupported: %q", vless.Reason.Message)
	}
}
