package mihomo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

func writeVersionScript(t *testing.T, output string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-mihomo")
	script := "#!/bin/sh\necho '" + output + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return path
}

func TestNormalizeVersion(t *testing.T) {
	tests := map[string]string{
		"Mihomo Meta v1.19.34 linux amd64": "1.19.34",
		"v1.19.34":                         "1.19.34",
		"1.19.34":                          "1.19.34",
		"Meta v1.19.34-extra":              "1.19.34",
	}
	for input, want := range tests {
		got, ok := normalizeVersion(input)
		if !ok || got != want {
			t.Fatalf("normalizeVersion(%q) = %q, %v; want %q", input, got, ok, want)
		}
	}
	if _, ok := normalizeVersion("no version here"); ok {
		t.Fatalf("normalizeVersion(no version) = ok")
	}
}

func TestPinnedVersionRequired(t *testing.T) {
	goodBinary := writeVersionScript(t, "Mihomo Meta v1.19.34 linux amd64")
	good, err := New(Config{BinaryPath: goodBinary, RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New(good) error = %v", err)
	}
	if err := good.ensureVersion(context.Background()); err != nil {
		t.Fatalf("ensureVersion(good) error = %v", err)
	}
	caps, err := good.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities(good) error = %v", err)
	}
	if !caps.Protocols[node.ProtocolShadowsocks].Supported {
		t.Fatalf("Shadowsocks capability = false for pinned version")
	}

	oldBinary := writeVersionScript(t, "Mihomo Meta v1.18.0 linux amd64")
	old, err := New(Config{BinaryPath: oldBinary, RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New(old) error = %v", err)
	}
	if err := old.ensureVersion(context.Background()); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("ensureVersion(old) error = %v, want ErrUnsupported", err)
	}
	caps, err = old.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities(old) error = %v", err)
	}
	if caps.Protocols[node.ProtocolVLESS].Supported {
		t.Fatalf("VLESS advertised supported for an old binary")
	}
	if caps.Select || caps.Reject.Supported || caps.Reload.Supported {
		t.Fatalf("old binary capabilities = %+v, want all unsupported", caps)
	}
	if result := old.Supports(baseVLESS(t, "A", "203.0.113.10", "/x")); result.Supported {
		t.Fatalf("Supports(old) = supported, want false")
	}
}

func TestStartRejectsOldBinaryBeforeRendering(t *testing.T) {
	oldBinary := writeVersionScript(t, "Mihomo Meta v1.18.0 linux amd64")
	dir := t.TempDir()
	coreImpl, err := New(Config{BinaryPath: oldBinary, RuntimeDir: dir})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	n := baseVLESS(t, "A", "203.0.113.10", "/x")
	err = coreImpl.Start(context.Background(), core.RuntimeConfig{
		Nodes:    []node.Node{n},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	})
	if !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Start(old binary) error = %v, want ErrUnsupported", err)
	}
	if fileExists(filepath.Join(dir, "runtime.yaml")) {
		t.Fatalf("old binary rendered a runtime config before version rejection")
	}
}
func TestBeforeVersionVerificationSupportsIsFalse(t *testing.T) {
	binary := writeVersionScript(t, "Mihomo Meta v1.19.34 linux amd64")
	coreImpl, err := New(Config{BinaryPath: binary, RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	result := coreImpl.Supports(baseVLESS(t, "A", "203.0.113.10", "/x"))
	if result.Supported || !strings.Contains(strings.ToLower(result.Reason), "not been verified") {
		t.Fatalf("Supports() before verification = %+v", result)
	}
}
