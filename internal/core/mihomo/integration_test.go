package mihomo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// TestMihomoIntegrationLifecycle exercises the real pinned Mihomo executable.
// It is opt-in: set MIHOMO_BINARY to a verified v1.19.34 binary. No remote
// proxy credentials are required; nodes are intentionally unreachable so the
// test can assert fail-closed and selection behavior deterministically.
func TestMihomoIntegrationLifecycle(t *testing.T) {
	binary := os.Getenv("MIHOMO_BINARY")
	if binary == "" {
		t.Skip("MIHOMO_BINARY is not set; skipping real Mihomo integration")
	}
	versionOutput, err := exec.Command(binary, "-v").CombinedOutput()
	if err != nil {
		t.Fatalf("mihomo -v error = %v", err)
	}
	if !strings.Contains(string(versionOutput), "v1.19.34") {
		t.Skipf("MIHOMO_BINARY is not the pinned v1.19.34: %s", strings.TrimSpace(string(versionOutput)))
	}

	dir := filepath.Join(t.TempDir(), "core")
	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     dir,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout:   40 * time.Second,
		StopTimeout:    8 * time.Second,
		APITimeout:     4 * time.Second,
		ProbeTimeout:   3 * time.Second,
		InitialBackoff: 100 * time.Millisecond,
		MaxBackoff:     time.Second,
		ResetAfter:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	n1 := unreachableVLESS(t, "first", "127.0.0.1", 1)
	n2 := unreachableVLESS(t, "second", "127.0.0.1", 2)
	socksPort := freeTCPPort(t)
	cfg := core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{n1},
		Listener:   core.ListenerConfig{Socks5Address: fmt.Sprintf("127.0.0.1:%d", socksPort)},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := coreImpl.Start(ctx, cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer stopCancel()
		if err := coreImpl.Stop(stopCtx); err != nil {
			t.Errorf("Stop() error = %v", err)
		}
	}()

	status, err := coreImpl.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if !status.State.Ready() || status.Version == "" || status.PID <= 0 {
		t.Fatalf("Status() = %+v", status)
	}
	if status.Selected != "" {
		t.Fatalf("Status().Selected = %q, want empty after fail-closed start", status.Selected)
	}

	assertPrivateMode(t, dir, 0o700)
	assertPrivateMode(t, filepath.Join(dir, "core.sock"), 0o600)
	if fileExists(filepath.Join(dir, "cache.db")) {
		assertPrivateMode(t, filepath.Join(dir, "cache.db"), 0o600)
	}

	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() before selection error = %v, want ErrNoSelection", err)
	}

	watchCtx, watchCancel := context.WithCancel(ctx)
	defer watchCancel()
	if _, err := coreImpl.WatchLogs(watchCtx); err != nil {
		t.Fatalf("WatchLogs() error = %v", err)
	}
	if _, err := coreImpl.WatchTraffic(watchCtx); err != nil {
		t.Fatalf("WatchTraffic() error = %v", err)
	}
	if _, err := coreImpl.WatchLifecycle(watchCtx); err != nil {
		t.Fatalf("WatchLifecycle() error = %v", err)
	}
	rejected, err := coreImpl.Probe(ctx, core.ProbeRequest{
		NodeID: n1.ID, Kind: core.ProbeVPNConnect, URL: "https://example.com/generate_204",
		ExpectedStatus: 204, Timeout: 2 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
		VerifyProductionPath: true,
	})
	if err != nil {
		t.Fatalf("Probe(production, rejected) error = %v", err)
	}
	if rejected.Failure != core.ProbeFailureRejected {
		t.Fatalf("production probe failure = %q, want rejected", rejected.Failure)
	}

	if err := coreImpl.Select(ctx, n1.ID); err != nil {
		t.Fatalf("Select(n1) error = %v", err)
	}
	selection, err := coreImpl.Selected(ctx)
	if err != nil || selection.NodeID != n1.ID {
		t.Fatalf("Selected() = %+v, %v", selection, err)
	}

	standby, err := coreImpl.Probe(ctx, core.ProbeRequest{
		NodeID: n1.ID, Kind: core.ProbePing, URL: "https://example.com/generate_204",
		ExpectedStatus: 204, Timeout: time.Second, Samples: 3, Aggregate: core.AggregateMedian,
	})
	if err != nil {
		t.Fatalf("Probe(node-bound) error = %v", err)
	}
	if standby.Failure == core.ProbeFailureNone || standby.HasLatency {
		t.Fatalf("unreachable node probe = %+v, want a recorded failure", standby)
	}
	if selection, err := coreImpl.Selected(ctx); err != nil || selection.NodeID != n1.ID {
		t.Fatalf("standby probe changed production selection: %+v, %v", selection, err)
	}

	if err := coreImpl.Reject(ctx); err != nil {
		t.Fatalf("Reject() error = %v", err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after Reject error = %v", err)
	}

	// Membership reload preserves a healthy active selection.
	if err := coreImpl.Select(ctx, n1.ID); err != nil {
		t.Fatalf("Select(n1) error = %v", err)
	}
	reload := cfg.Clone()
	reload.Generation = 2
	reload.Nodes = []node.Node{n1, n2}
	if err := coreImpl.Reload(ctx, reload); err != nil {
		t.Fatalf("Reload(add n2) error = %v", err)
	}
	if selection, err := coreImpl.Selected(ctx); err != nil || selection.NodeID != n1.ID {
		t.Fatalf("Reload changed active selection: %+v, %v", selection, err)
	}

	// Removing the selected node must fail closed.
	remove := reload.Clone()
	remove.Generation = 3
	remove.Nodes = []node.Node{n2}
	if err := coreImpl.Reload(ctx, remove); err != nil {
		t.Fatalf("Reload(remove n1) error = %v", err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after removing active node error = %v", err)
	}

	// Invalid candidates are rejected before apply and leave the core running.
	bad := unreachableVLESS(t, "bad", "127.0.0.1", 3)
	bad.Extensions = node.Extensions{Format: "raw", Data: []byte("unsupported")}
	invalid := remove.Clone()
	invalid.Generation = 4
	invalid.Nodes = []node.Node{bad}
	if err := coreImpl.Reload(ctx, invalid); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("Reload(invalid) error = %v, want ErrInvalidConfig", err)
	}
	if status, err := coreImpl.Status(ctx); err != nil || !status.State.Ready() {
		t.Fatalf("core not ready after rejected reload: %+v, %v", status, err)
	}
	stale := remove.Clone()
	stale.Generation = 2
	if err := coreImpl.Reload(ctx, stale); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("Reload(stale generation) error = %v, want ErrInvalidConfig", err)
	}

	// A reload that applies but breaks the production listener must roll back.
	if err := coreImpl.Select(ctx, n2.ID); err != nil {
		t.Fatalf("Select(n2) error = %v", err)
	}
	occupied := occupyPortWithGarbage(t)
	broken := remove.Clone()
	broken.Generation = 5
	broken.Listener.Socks5Address = occupied
	if err := coreImpl.Reload(ctx, broken); err == nil {
		t.Fatalf("Reload(broken listener) error = nil, want rollback error")
	}
	if selection, err := coreImpl.Selected(ctx); err != nil || selection.NodeID != n2.ID {
		t.Fatalf("rollback did not restore selection: %+v, %v", selection, err)
	}
	if err := verifySOCKSListener(ctx, cfg.Listener.Socks5Address); err != nil {
		t.Fatalf("rollback did not restore production listener: %v", err)
	}

	// Unexpected exit must restart under supervision and fail production closed.
	status, _ = coreImpl.Status(ctx)
	oldPID := status.PID
	if err := syscall.Kill(oldPID, syscall.SIGKILL); err != nil {
		t.Fatalf("Kill(%d) error = %v", oldPID, err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for {
		status, err = coreImpl.Status(ctx)
		if err == nil && status.PID != oldPID && status.State.Ready() {
			if _, selectedErr := coreImpl.Selected(ctx); errors.Is(selectedErr, core.ErrNoSelection) {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("core did not restart fail-closed: status=%+v err=%v", status, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestMihomoIntegrationValidation(t *testing.T) {
	binary := os.Getenv("MIHOMO_BINARY")
	if binary == "" {
		t.Skip("MIHOMO_BINARY is not set; skipping real Mihomo validation")
	}
	dir := filepath.Join(t.TempDir(), "core")
	coreImpl, err := New(Config{BinaryPath: binary, RuntimeDir: dir, StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	badPath := filepath.Join(dir, "bad.yaml")
	if err := writePrivateFile(badPath, []byte("proxies: [\n")); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}
	if err := coreImpl.validateBinary(context.Background(), badPath); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("validateBinary(malformed) error = %v, want ErrInvalidConfig", err)
	}
}

func unreachableVLESS(t *testing.T, name, server string, port uint16) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:   node.ProtocolVLESS,
		Server:     server,
		Port:       port,
		Credential: node.Credential{UUID: "11111111-2222-3333-4444-555555555555"},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func occupyPortWithGarbage(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("this is not socks5"))
			_ = conn.Close()
		}
	}()
	return listener.Addr().String()
}

func assertPrivateMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%s) error = %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %o, want %o", filepath.Base(path), got, want)
	}
}
