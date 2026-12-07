package mihomoinstall

import (
	"context"
	"os"
	"testing"
)

// TestInstallRealPinnedBinary is an opt-in end-to-end test: it downloads the
// real pinned archive, verifies its SHA-256 and version, and installs it. It is
// skipped unless KURCL_MIHOMO_DOWNLOAD=1 so the default suite stays offline.
func TestInstallRealPinnedBinary(t *testing.T) {
	if os.Getenv("KURCL_MIHOMO_DOWNLOAD") != "1" {
		t.Skip("set KURCL_MIHOMO_DOWNLOAD=1 to exercise a real download")
	}
	dir := t.TempDir()
	result, err := Install(context.Background(), Options{Dir: dir})
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if result.Version != Version {
		t.Fatalf("version = %q, want %q", result.Version, Version)
	}
	info, err := os.Stat(result.Path)
	if err != nil {
		t.Fatalf("stat installed binary: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %v, want 0755", info.Mode().Perm())
	}
}
