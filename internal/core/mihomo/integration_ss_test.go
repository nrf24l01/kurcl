package mihomo

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
)

type countingHTTPS struct {
	server *httptest.Server
	roots  *x509.CertPool
	count  atomic.Int64
}

func newCountingHTTPS(t *testing.T) *countingHTTPS {
	t.Helper()
	target := &countingHTTPS{}
	target.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target.count.Add(1)
		switch r.URL.Path {
		case "/generate_204":
			w.WriteHeader(http.StatusNoContent)
		case "/ok":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(target.server.Close)
	target.roots = x509.NewCertPool()
	target.roots.AddCert(target.server.Certificate())
	return target
}

func (c *countingHTTPS) URL(path string) string { return c.server.URL + path }
func (c *countingHTTPS) Count() int64           { return c.count.Load() }

// Host returns the host:port of the test server so a raw proxy request can
// address it without parsing the URL.
func (c *countingHTTPS) Host() string {
	parsed, err := url.Parse(c.server.URL)
	if err != nil {
		return ""
	}
	return parsed.Host
}

func realShadowsocksNode(t *testing.T, name, address, password string) node.Node {
	t.Helper()
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatalf("SplitHostPort(%q) error = %v", address, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("Atoi(%q) error = %v", portText, err)
	}
	n, err := node.New(name, node.Connection{
		Protocol:   node.ProtocolShadowsocks,
		Server:     host,
		Port:       uint16(port),
		Credential: node.Credential{Method: "aes-256-gcm", Password: password},
		Transport:  node.TransportOptions{Type: node.TransportTCP},
		Security:   node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New(%s) error = %v", name, err)
	}
	return n
}

func requirePinnedMihomo(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("MIHOMO_BINARY")
	if binary == "" {
		t.Skip("MIHOMO_BINARY is not set; skipping real Mihomo Shadowsocks integration")
	}
	output, err := exec.Command(binary, "-v").CombinedOutput()
	if err != nil {
		t.Fatalf("mihomo -v error = %v", err)
	}
	if !strings.Contains(string(output), "v1.19.34") {
		t.Skipf("MIHOMO_BINARY is not the pinned v1.19.34: %s", strings.TrimSpace(string(output)))
	}
	return binary
}

// TestMihomoShadowsocksEndToEnd exercises a real Mihomo Shadowsocks outbound
// against a deterministic local Shadowsocks AEAD server and controlled TLS
// endpoints. It verifies successful production routing, exact status, standby
// isolation, no direct leak while rejected, listener-changing reload and
// restart after that reload.
func TestMihomoShadowsocksEndToEnd(t *testing.T) {
	binary := requirePinnedMihomo(t)
	passwordA := "ss-password-a"
	passwordB := "ss-password-b"
	ssA := startShadowsocksTestServer(t, passwordA)
	ssB := startShadowsocksTestServer(t, passwordB)
	httpsA := newCountingHTTPS(t)
	httpsB := newCountingHTTPS(t)

	nodeA := realShadowsocksNode(t, "ss-a", ssA.Addr(), passwordA)
	nodeB := realShadowsocksNode(t, "ss-b", ssB.Addr(), passwordB)

	listenerA := freeTCPPort(t)
	listenerB := freeTCPPort(t)
	for listenerB == listenerA {
		listenerB = freeTCPPort(t)
	}

	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     filepath.Join(t.TempDir(), "core"),
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout:   40 * time.Second,
		StopTimeout:    8 * time.Second,
		APITimeout:     4 * time.Second,
		ProbeTimeout:   6 * time.Second,
		ProbeRootCAs:   httpsA.roots,
		InitialBackoff: 100 * time.Millisecond,
		MaxBackoff:     time.Second,
		ResetAfter:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cfg := core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{nodeA},
		Listener:   core.ListenerConfig{Socks5Address: fmt.Sprintf("127.0.0.1:%d", listenerA)},
	}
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

	if err := coreImpl.Reject(ctx); err != nil {
		t.Fatalf("Reject() error = %v", err)
	}
	before := httpsA.Count()
	rejected := probeNode(ctx, core.ProbeRequest{
		NodeID: nodeA.ID, Kind: core.ProbeVPNConnect, URL: httpsA.URL("/generate_204"),
		ExpectedStatus: 204, Timeout: 3 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	}, measureOptions{proxyAddress: fmt.Sprintf("127.0.0.1:%d", listenerA), rootCAs: httpsA.roots})
	if rejected.Failure == core.ProbeFailureNone || rejected.HasLatency {
		t.Fatalf("rejected production path unexpectedly succeeded: %+v", rejected)
	}
	if httpsA.Count() != before {
		t.Fatalf("rejected production path leaked a direct request to the target")
	}

	if err := coreImpl.Select(ctx, nodeA.ID); err != nil {
		t.Fatalf("Select(A) error = %v", err)
	}
	probe := func(nodeID node.ID, target *countingHTTPS, verifyProduction bool) core.ProbeResult {
		t.Helper()
		result, err := coreImpl.Probe(ctx, core.ProbeRequest{
			NodeID: nodeID, Kind: core.ProbeVPNConnect, URL: target.URL("/generate_204"),
			ExpectedStatus: 204, Timeout: 6 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
			VerifyProductionPath: verifyProduction,
		})
		if err != nil {
			t.Fatalf("Probe(%s) error = %v", nodeID, err)
		}
		return result
	}
	success := probe(nodeA.ID, httpsA, true)
	if success.Failure != core.ProbeFailureNone || !success.HasLatency || success.StatusCode != 204 {
		t.Fatalf("successful production probe = %+v", success)
	}
	if httpsA.Count() == before {
		t.Fatalf("successful production probe did not reach the controlled endpoint")
	}

	// Add a standby node and prove probing it does not change production.
	reload := cfg.Clone()
	reload.Generation = 2
	reload.Nodes = []node.Node{nodeA, nodeB}
	if err := coreImpl.Reload(ctx, reload); err != nil {
		t.Fatalf("Reload(add B) error = %v", err)
	}
	for _, secret := range []string{passwordA, passwordB} {
		if got := coreImpl.redact(secret); strings.Contains(got, secret) {
			t.Fatalf("reloaded credential %q was not redacted: %q", secret, got)
		}
	}
	if selection, err := coreImpl.Selected(ctx); err != nil || selection.NodeID != nodeA.ID {
		t.Fatalf("reload changed selection: %+v, %v", selection, err)
	}
	beforeA := httpsA.Count()
	beforeB := httpsB.Count()
	standby := probe(nodeB.ID, httpsB, false)
	if standby.Failure != core.ProbeFailureNone {
		t.Fatalf("standby probe B failed: %+v", standby)
	}
	if selection, err := coreImpl.Selected(ctx); err != nil || selection.NodeID != nodeA.ID {
		t.Fatalf("standby probe changed production: %+v, %v", selection, err)
	}
	if httpsB.Count() != beforeB+1 {
		t.Fatalf("standby probe did not hit B endpoint: %d -> %d", beforeB, httpsB.Count())
	}
	production := probe(nodeA.ID, httpsA, true)
	if production.Failure != core.ProbeFailureNone || httpsA.Count() != beforeA+1 {
		t.Fatalf("production probe after standby: %+v, A count %d -> %d", production, beforeA, httpsA.Count())
	}
	if httpsB.Count() != beforeB+1 {
		t.Fatalf("production traffic hit standby endpoint: %d -> %d", beforeB, httpsB.Count())
	}

	// Change the production listener and verify the new endpoint.
	reloadB := reload.Clone()
	reloadB.Generation = 3
	reloadB.Listener.Socks5Address = fmt.Sprintf("127.0.0.1:%d", listenerB)
	if err := coreImpl.Reload(ctx, reloadB); err != nil {
		t.Fatalf("Reload(listener B) error = %v", err)
	}
	if selection, err := coreImpl.Selected(ctx); err != nil || selection.NodeID != nodeA.ID {
		t.Fatalf("listener reload changed selection: %+v, %v", selection, err)
	}
	if result := probe(nodeA.ID, httpsA, true); result.Failure != core.ProbeFailureNone {
		t.Fatalf("production probe through new listener failed: %+v", result)
	}

	// Kill the process; restart readiness must use the new listener and fail closed.
	status, err := coreImpl.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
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
			t.Fatalf("core did not restart on the new listener: status=%+v err=%v", status, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	info, err := os.Stat(filepath.Join(coreImpl.cfg.RuntimeDir, "core.sock"))
	if err != nil {
		t.Fatalf("Stat(core.sock) error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("controller socket mode after restart = %o, want 0600", info.Mode().Perm())
	}
	if err := coreImpl.Select(ctx, nodeA.ID); err != nil {
		t.Fatalf("Select(A) after restart error = %v", err)
	}
	if result := probe(nodeA.ID, httpsA, true); result.Failure != core.ProbeFailureNone {
		t.Fatalf("production probe after restart failed: %+v", result)
	}
}
