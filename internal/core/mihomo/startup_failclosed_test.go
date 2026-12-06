package mihomo

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"gopkg.in/yaml.v3"
)

// TestRenderDisablesPersistentCoreSelection guards the fail-closed startup
// contract: Kurcl owns the desired selection and always re-selects explicitly,
// so the core must not restore a cached selection on its own.
func TestRenderDisablesPersistentCoreSelection(t *testing.T) {
	n := baseVLESS(t, "A", "203.0.113.10", "/a")
	data, err := renderRuntime(core.RuntimeConfig{
		Nodes:    []node.Node{n},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}, renderOptions{
		ControllerSocket: "/tmp/core.sock",
		Secret:           "s",
		ProbeListeners: map[node.ID]probeListener{
			n.ID: {Address: "127.0.0.1:39001", Username: "u", Password: "p"},
		},
	})
	if err != nil {
		t.Fatalf("renderRuntime() error = %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	profile := doc["profile"].(map[string]any)
	if profile["store-selected"] != false {
		t.Fatalf("profile.store-selected = %v, want false", profile["store-selected"])
	}
	group := doc["proxy-groups"].([]any)[0].(map[string]any)
	if group["default-selected"] != RejectProxy {
		t.Fatalf("default-selected = %v, want REJECT", group["default-selected"])
	}
}

// writeLegacySelectedCache runs the real pinned binary with store-selected
// enabled, selects the node, and stops. It returns the home directory and the
// resulting cache.db path, simulating state persisted by an earlier Kurcl
// version.
func writeLegacySelectedCache(t *testing.T, binary string, n node.Node) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "legacy")
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	config := fmt.Sprintf(`mode: rule
log-level: error
allow-lan: false
bind-address: 127.0.0.1
port: 0
socks-port: 0
mixed-port: 0
redir-port: 0
tproxy-port: 0
external-controller: ""
external-controller-tls: ""
external-controller-pipe: ""
external-controller-unix: %s
external-ui: ""
external-doh-server: ""
secret: ""
profile:
  store-selected: true
  store-fake-ip: false
dns:
  enable: false
tun:
  enable: false
proxies:
  - name: %s
    type: ss
    server: %s
    port: %d
    cipher: %s
    password: %s
    udp: false
proxy-groups:
  - name: KURCL
    type: select
    default-selected: REJECT
    proxies: [REJECT, %s]
rules:
  - MATCH,KURCL
`, filepath.Join(dir, "core.sock"), proxyName(n.ID), n.Server, n.Port,
		strings.ToLower(n.Credential.Method), n.Credential.Password, proxyName(n.ID))

	configPath := filepath.Join(dir, "legacy.yaml")
	if err := writePrivateFile(configPath, []byte(config)); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}

	cmd := exec.Command(binary, "-d", dir, "-f", configPath)
	cmd.Dir = dir
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		t.Fatalf("start legacy mihomo error = %v", err)
	}
	stopped := false
	defer func() {
		if !stopped {
			_ = cmd.Process.Signal(syscall.SIGKILL)
			_, _ = cmd.Process.Wait()
		}
	}()

	socket := filepath.Join(dir, "core.sock")
	api := newAPIClient(socket, "", 2*time.Second)
	defer api.closeIdle()

	// Wait for the actual KURCL selector to be registered with the expected
	// members. `/version` answering does not guarantee the proxy groups are
	// queryable yet; selecting before then returns 404 Resource not found.
	waitForSelectorGroup(t, api, proxyName(n.ID))

	selectCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := api.selectProxy(selectCtx, SelectGroup, proxyName(n.ID)); err != nil {
		cancel()
		t.Fatalf("legacy selectProxy() error = %v", err)
	}
	cancel()
	waitForGroupSelection(t, api, proxyName(n.ID))

	// Confirm the selection is persisted to cache.db before stopping, so the
	// legacy cache is guaranteed to carry the selected node.
	cachePath := filepath.Join(dir, "cache.db")
	waitForCacheSelection(t, cachePath, proxyName(n.ID))

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("legacy SIGTERM error = %v", err)
	}
	waitDone := make(chan struct{})
	go func() {
		_, _ = cmd.Process.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Signal(syscall.SIGKILL)
		<-waitDone
	}
	stopped = true

	if info, err := os.Stat(cachePath); err != nil || info.Size() == 0 {
		t.Fatalf("legacy cache.db was not written: %v", err)
	}
	return dir, cachePath
}

// waitForSelectorGroup polls the controller until the KURCL selector exists and
// lists both REJECT and the expected node proxy. It is bounded and backs off; it
// does not assume a fixed readiness delay.
func waitForSelectorGroup(t *testing.T, api *apiClient, wantNode string) groupInfo {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	backoff := 5 * time.Millisecond
	var lastErr error
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		info, err := api.group(ctx, SelectGroup)
		cancel()
		if err == nil && info.Name == SelectGroup &&
			containsString(info.All, RejectProxy) && containsString(info.All, wantNode) {
			return info
		}
		lastErr = err
		if time.Now().After(deadline) {
			t.Fatalf("selector group %q with members [%s %s] did not become ready: %v",
				SelectGroup, RejectProxy, wantNode, lastErr)
		}
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff *= 2
		}
	}
}

// waitForGroupSelection polls until the group reports the expected selection.
func waitForGroupSelection(t *testing.T, api *apiClient, wantNode string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	backoff := 5 * time.Millisecond
	var last groupInfo
	var lastErr error
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		info, err := api.group(ctx, SelectGroup)
		cancel()
		if err == nil && info.Now == wantNode {
			return
		}
		last, lastErr = info, err
		if time.Now().After(deadline) {
			t.Fatalf("selector group did not report selection %q: now=%q err=%v", wantNode, last.Now, lastErr)
		}
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff *= 2
		}
	}
}

// waitForCacheSelection polls the bbolt cache file until it contains both the
// group and selected proxy name. bbolt stores small keys/values inline, so the
// raw bytes are a reliable persistence check without adding a driver dependency.
func waitForCacheSelection(t *testing.T, path, wantNode string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	backoff := 5 * time.Millisecond
	var lastSize int64
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			lastSize = int64(len(data))
			if bytes.Contains(data, []byte(SelectGroup)) && bytes.Contains(data, []byte(wantNode)) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("cache %s did not persist selection %q (size=%d): %v", path, wantNode, lastSize, err)
		}
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff *= 2
		}
	}
}

// waitForSOCKSListener polls the production listener with a SOCKS greeting
// handshake (no CONNECT, so it cannot route traffic) until it accepts.
func waitForSOCKSListener(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	backoff := 5 * time.Millisecond
	var lastErr error
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		lastErr = verifySOCKSListenerHandshake(ctx, addr)
		cancel()
		if lastErr == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("SOCKS listener %s did not become ready: %v", addr, lastErr)
		}
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff *= 2
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", src, err)
	}
	if err := writePrivateFile(dst, data); err != nil {
		t.Fatalf("writePrivateFile(%s) error = %v", dst, err)
	}
}

// productionPoller hammers the production SOCKS listener with real requests
// while a core starts/restarts, and records whether any request ever reached the
// SS node. This catches a pre-readiness routing window that reading
// Core.Selected after readiness would miss.
type productionPoller struct {
	addr     string
	target   string
	roots    *x509.CertPool
	ss       *shadowsocksTestServer
	baseline int64
	violated atomic.Bool
	attempts atomic.Int64

	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func startProductionPoller(t *testing.T, addr, target string, roots *x509.CertPool, ss *shadowsocksTestServer) *productionPoller {
	t.Helper()
	p := &productionPoller{
		addr:     addr,
		target:   target,
		roots:    roots,
		ss:       ss,
		baseline: ss.Connections(),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		for {
			select {
			case <-p.stop:
				return
			default:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			probeNode(ctx, core.ProbeRequest{
				NodeID: "poll", Kind: core.ProbeVPNConnect, URL: p.target,
				ExpectedStatus: 204, Timeout: 250 * time.Millisecond, Samples: 1, Aggregate: core.AggregateMedian,
			}, measureOptions{proxyAddress: p.addr, rootCAs: p.roots})
			cancel()
			p.attempts.Add(1)
			if p.ss.Connections() > p.baseline {
				p.violated.Store(true)
			}
		}
	}()
	return p
}

func (p *productionPoller) stopAndCheck(t *testing.T, stage string) {
	t.Helper()
	p.once.Do(func() { close(p.stop) })
	<-p.done
	if p.violated.Load() {
		t.Fatalf("%s: production traffic reached the SS node before an explicit Select (attempts=%d, baseline=%d, now=%d)",
			stage, p.attempts.Load(), p.baseline, p.ss.Connections())
	}
	if p.attempts.Load() == 0 {
		t.Fatalf("%s: poller made no attempts", stage)
	}
}

// TestStartupIgnoresLegacyCachedSelection proves a cache.db persisted by an
// earlier store-selected run cannot route traffic before an explicit Select,
// including while the process is still starting and after a crash restart.
func TestStartupIgnoresLegacyCachedSelection(t *testing.T) {
	binary := requirePinnedMihomo(t)
	const password = "ss-password-a"
	ss := startShadowsocksTestServer(t, password)
	n := realShadowsocksNode(t, "legacy", ss.Addr(), password)
	httpsA := newCountingHTTPS(t)

	_, legacyCache := writeLegacySelectedCache(t, binary, n)

	runtimeDir := filepath.Join(t.TempDir(), "core")
	if err := ensurePrivateDir(runtimeDir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	// Install the legacy cache exactly where the pinned backend looks.
	copyFile(t, legacyCache, filepath.Join(runtimeDir, "cache.db"))

	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     runtimeDir,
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

	listenerPort := freeTCPPort(t)
	productionAddr := fmt.Sprintf("127.0.0.1:%d", listenerPort)
	cfg := core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{n},
		Listener:   core.ListenerConfig{Socks5Address: productionAddr},
	}

	startDone := make(chan error, 1)
	go func() { startDone <- coreImpl.Start(ctx, cfg) }()

	// Poll production from before readiness until Start returns.
	poller := startProductionPoller(t, productionAddr, httpsA.URL("/generate_204"), httpsA.roots, ss)
	select {
	case err := <-startDone:
		if err != nil {
			poller.stopAndCheck(t, "start")
			t.Fatalf("Start() error = %v", err)
		}
	case <-time.After(60 * time.Second):
		poller.stopAndCheck(t, "start-timeout")
		t.Fatalf("Start() did not return")
	}
	poller.stopAndCheck(t, "startup")

	// Readiness must report REJECT, not the legacy cached node.
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after readiness error = %v, want ErrNoSelection", err)
	}
	if info, err := coreImpl.api.group(ctx, SelectGroup); err != nil || info.Now != RejectProxy {
		t.Fatalf("group after startup = %+v, %v; want REJECT", info, err)
	}
	if ss.Connections() != 0 {
		t.Fatalf("SS node saw %d connections before Select", ss.Connections())
	}

	// Explicit Select is the only thing that may route traffic.
	if err := coreImpl.Select(ctx, n.ID); err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	result := probeUntilSuccess(t, core.ProbeRequest{
		NodeID: n.ID, Kind: core.ProbeVPNConnect, URL: httpsA.URL("/generate_204"),
		ExpectedStatus: 204, Timeout: 6 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	}, measureOptions{proxyAddress: productionAddr, rootCAs: httpsA.roots})
	if result.Failure != core.ProbeFailureNone {
		t.Fatalf("production probe after Select = %+v", result)
	}
	if ss.Connections() == 0 {
		t.Fatalf("SS node saw no connection after Select")
	}

	// Re-install the legacy cache path before the crash so the supervisor's
	// restart (which does not run Start's cache cleanup) sees a persisted
	// selection. The running process keeps its own inode; the new path is what
	// the restarted process opens.
	copyFile(t, legacyCache, filepath.Join(runtimeDir, "cache.db"))
	if info, err := os.Stat(filepath.Join(runtimeDir, "cache.db")); err != nil || info.Size() == 0 {
		t.Fatalf("legacy cache not reinstalled before restart: %v", err)
	}

	// Crash and restart: the stale legacy cache must still not route.
	status, err := coreImpl.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	oldPID := status.PID
	if err := syscall.Kill(oldPID, syscall.SIGKILL); err != nil {
		t.Fatalf("Kill(%d) error = %v", oldPID, err)
	}
	baseline := ss.Connections()

	restartPoller := startProductionPoller(t, productionAddr, httpsA.URL("/generate_204"), httpsA.roots, ss)
	deadline := time.Now().Add(45 * time.Second)
	for {
		status, err := coreImpl.Status(ctx)
		if err == nil && status.PID != oldPID && status.State.Ready() {
			break
		}
		if time.Now().After(deadline) {
			restartPoller.stopAndCheck(t, "restart-timeout")
			t.Fatalf("core did not restart: status=%+v err=%v", status, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	restartPoller.stopAndCheck(t, "restart")

	if ss.Connections() != baseline {
		t.Fatalf("SS node saw %d new connections during restart before Select (baseline %d)",
			ss.Connections()-baseline, baseline)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after restart error = %v, want ErrNoSelection", err)
	}

	// Explicit Select after restart routes again.
	if err := coreImpl.Select(ctx, n.ID); err != nil {
		t.Fatalf("Select() after restart error = %v", err)
	}
	result = probeUntilSuccess(t, core.ProbeRequest{
		NodeID: n.ID, Kind: core.ProbeVPNConnect, URL: httpsA.URL("/generate_204"),
		ExpectedStatus: 204, Timeout: 6 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	}, measureOptions{proxyAddress: productionAddr, rootCAs: httpsA.roots})
	if result.Failure != core.ProbeFailureNone {
		t.Fatalf("production probe after restart Select = %+v", result)
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer stopCancel()
	if err := coreImpl.Stop(stopCtx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

// TestPinnedStoreSelectedRestoresLegacySelectionControl is a negative control:
// it proves the pinned v1.19.34 binary really does restore a persisted selection
// when store-selected is enabled, so the test instrument above is sensitive and
// the adapter's store-selected:false is what prevents the window.
func TestPinnedStoreSelectedRestoresLegacySelectionControl(t *testing.T) {
	binary := requirePinnedMihomo(t)
	const password = "ss-password-a"
	ss := startShadowsocksTestServer(t, password)
	n := realShadowsocksNode(t, "legacy", ss.Addr(), password)
	httpsA := newCountingHTTPS(t)
	dir, _ := writeLegacySelectedCache(t, binary, n)

	socksPort := freeTCPPort(t)
	config := fmt.Sprintf(`mode: rule
log-level: error
allow-lan: false
bind-address: 127.0.0.1
port: 0
socks-port: %d
external-controller: ""
external-controller-tls: ""
external-controller-pipe: ""
external-controller-unix: %s
external-ui: ""
external-doh-server: ""
secret: ""
profile:
  store-selected: true
  store-fake-ip: false
dns:
  enable: false
tun:
  enable: false
proxies:
  - name: %s
    type: ss
    server: %s
    port: %d
    cipher: %s
    password: %s
    udp: false
proxy-groups:
  - name: KURCL
    type: select
    default-selected: REJECT
    proxies: [REJECT, %s]
rules:
  - MATCH,KURCL
`, socksPort, filepath.Join(dir, "core.sock"), proxyName(n.ID), n.Server, n.Port,
		strings.ToLower(n.Credential.Method), n.Credential.Password, proxyName(n.ID))
	configPath := filepath.Join(dir, "control.yaml")
	if err := writePrivateFile(configPath, []byte(config)); err != nil {
		t.Fatalf("writePrivateFile() error = %v", err)
	}

	cmd := exec.Command(binary, "-d", dir, "-f", configPath)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatalf("start control mihomo error = %v", err)
	}
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	}()

	api := newAPIClient(filepath.Join(dir, "core.sock"), "", 2*time.Second)
	defer api.closeIdle()

	// Wait for the KURCL group to exist before reading the restored selection;
	// `/version` alone can answer before proxy groups are registered.
	waitForSelectorGroup(t, api, proxyName(n.ID))
	waitForGroupSelection(t, api, proxyName(n.ID))

	baseline := ss.Connections()
	controlAddr := fmt.Sprintf("127.0.0.1:%d", socksPort)
	waitForSOCKSListener(t, controlAddr)
	// The SOCKS listener may accept a greeting slightly before its CONNECT path
	// is warm; wait for an actual proxied request. This still proves the cached
	// selection routes because the harness never issues a PUT.
	probeUntilSuccess(t, core.ProbeRequest{
		NodeID: n.ID, Kind: core.ProbeVPNConnect, URL: httpsA.URL("/generate_204"),
		ExpectedStatus: 204, Timeout: 6 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	}, measureOptions{proxyAddress: controlAddr, rootCAs: httpsA.roots})
	if ss.Connections() <= baseline {
		t.Fatalf("control expected cached selection to route to SS without a new PUT")
	}
}

// probeUntilSuccess retries a real proxied request until it succeeds or the
// bounded deadline expires. It is a readiness helper: the caller must not issue
// any selection mutation between attempts.
func probeUntilSuccess(t *testing.T, req core.ProbeRequest, opts measureOptions) core.ProbeResult {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	backoff := 10 * time.Millisecond
	var last core.ProbeResult
	for {
		last = probeNode(context.Background(), req, opts)
		if last.Failure == core.ProbeFailureNone {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("production probe did not succeed: %+v", last)
		}
		time.Sleep(backoff)
		if backoff < 200*time.Millisecond {
			backoff *= 2
		}
	}
}
