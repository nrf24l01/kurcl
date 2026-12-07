package mihomo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

// TestMihomoLiveRoutingPolicy proves the pinned adapter's round-robin policy is
// applied with live controller calls only: provider membership updates and
// selector changes. It asserts unchanged process identity and runtime config,
// empty-pool rejection, established-stream survival, live add/remove, readback
// and independent node-bound probes.
func TestMihomoLiveRoutingPolicy(t *testing.T) {
	binary := requirePinnedMihomo(t)
	passwordA := "routing-password-a"
	passwordB := "routing-password-b"
	ssA := startShadowsocksTestServer(t, passwordA)
	ssB := startShadowsocksTestServer(t, passwordB)
	nodeA := realShadowsocksNode(t, "routing-a", ssA.Addr(), passwordA)
	nodeB := realShadowsocksNode(t, "routing-b", ssB.Addr(), passwordB)
	echoAddr, echoAccepts := startRoutingEchoTarget(t)
	target := newCountingHTTPS(t)

	dir, err := os.MkdirTemp("/tmp/opencode/k", "routing-int-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     dir,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout:   40 * time.Second,
		StopTimeout:    8 * time.Second,
		APITimeout:     4 * time.Second,
		ProbeTimeout:   6 * time.Second,
		ProbeRootCAs:   target.roots,
		InitialBackoff: 100 * time.Millisecond,
		MaxBackoff:     time.Second,
		ResetAfter:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	socksPort := freeTCPPort(t)
	cfg := core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{nodeA, nodeB},
		Listener:   core.ListenerConfig{Socks5Address: fmt.Sprintf("127.0.0.1:%d", socksPort)},
		Route: core.RoutePolicy{
			Mode:       core.RouteModeSticky,
			Generation: 1,
		},
	}
	if err := coreImpl.Start(ctx, cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer stopCancel()
		if err := coreImpl.Stop(stopCtx); err != nil {
			t.Errorf("Stop() error = %v", err)
		}
	}()

	status, err := coreImpl.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	initialPID := status.PID
	runtimePath := filepath.Join(dir, "runtime.yaml")
	beforeRuntime, err := os.ReadFile(runtimePath)
	if err != nil {
		t.Fatalf("ReadFile(runtime) error = %v", err)
	}
	beforeRuntimeInfo, err := os.Stat(runtimePath)
	if err != nil {
		t.Fatalf("Stat(runtime) error = %v", err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() with explicit sticky route error = %v, want ErrNoSelection", err)
	}
	providerPath := coreImpl.balanceProviderPath()
	if providerPath == "" {
		t.Fatalf("routing machinery has no private provider path")
	}
	providerInfo, err := os.Stat(providerPath)
	if err != nil {
		t.Fatalf("Stat(provider) error = %v", err)
	}
	if providerInfo.Mode().Perm() != 0o600 {
		t.Fatalf("provider mode = %o, want 0600", providerInfo.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat(runtime dir) error = %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("runtime dir mode = %o, want 0700", dirInfo.Mode().Perm())
	}

	// Sticky mode starts rejected. Mihomo's SOCKS handshake may succeed
	// before the stream is rejected, so the authoritative check is that the
	// controlled target never accepts a connection.
	beforeAccepts := echoAccepts.Load()
	if conn, err := dialRoutingEcho(ctx, socksPort, echoAddr); err == nil {
		_ = conn.Close()
	}
	if echoAccepts.Load() != beforeAccepts {
		t.Fatalf("sticky route leaked a direct target connection")
	}

	// Apply round-robin live.
	roundRobin := core.RoutePolicy{Mode: core.RouteModeRoundRobin, Members: []node.ID{nodeA.ID, nodeB.ID}, Generation: 2}
	if err := coreImpl.SetRoutePolicy(ctx, roundRobin); err != nil {
		t.Fatalf("SetRoutePolicy(round-robin) error = %v", err)
	}
	got, err := coreImpl.RoutePolicy(ctx)
	if err != nil || got.Mode != core.RouteModeRoundRobin || got.Generation != 2 || !sameNodeIDs(got.Members, roundRobin.Members) {
		t.Fatalf("RoutePolicy() = %+v, %v", got, err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() while balanced error = %v, want ErrNoSelection", err)
	}
	if err := coreImpl.Select(ctx, nodeA.ID); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Select() while balanced error = %v, want ErrUnsupported", err)
	}

	// Independent node-bound probes must still work for both members. They do
	// not infer the production path from a random balanced connection.
	probeTargets := []node.ID{nodeA.ID, nodeB.ID}
	for _, id := range probeTargets {
		result, err := coreImpl.Probe(ctx, core.ProbeRequest{
			NodeID: id, Kind: core.ProbeVPNConnect, URL: target.URL("/generate_204"),
			ExpectedStatus: 204, Timeout: 6 * time.Second, Samples: 1, Aggregate: core.AggregateMedian,
		})
		if err != nil {
			t.Fatalf("Probe(%s) error = %v", id, err)
		}
		if result.Failure != core.ProbeFailureNone || result.StatusCode != 204 || !result.HasLatency {
			t.Fatalf("Probe(%s) = %+v", id, result)
		}
	}

	// Two-node round-robin across new connections.
	beforeA, beforeB := ssA.Connections(), ssB.Connections()
	beforeAccepts = echoAccepts.Load()
	for i := 0; i < 6; i++ {
		conn, err := dialRoutingEcho(ctx, socksPort, echoAddr)
		if err != nil {
			t.Fatalf("round-robin dial %d error = %v", i, err)
		}
		assertRoutingEcho(t, conn, fmt.Sprintf("rr-%d", i))
		_ = conn.Close()
	}
	usedA := ssA.Connections() - beforeA
	usedB := ssB.Connections() - beforeB
	if usedA == 0 || usedB == 0 {
		t.Fatalf("round-robin did not use both members: A=%d B=%d", usedA, usedB)
	}
	if echoAccepts.Load() != beforeAccepts+6 {
		t.Fatalf("round-robin target accepts = %d, want %d", echoAccepts.Load(), beforeAccepts+6)
	}

	// An established stream bound to the member that will be removed must
	// survive live membership removal. Round-robin is deterministic, but probe
	// connections to identify the B-bound stream instead of assuming an order.
	var removedStream net.Conn
	for attempt := 0; attempt < 6 && removedStream == nil; attempt++ {
		beforeB := ssB.Connections()
		conn, err := dialRoutingEcho(ctx, socksPort, echoAddr)
		if err != nil {
			t.Fatalf("established stream dial error = %v", err)
		}
		assertRoutingEcho(t, conn, "before-remove")
		if ssB.Connections() > beforeB {
			removedStream = conn
			break
		}
		_ = conn.Close()
	}
	if removedStream == nil {
		t.Fatalf("could not establish a stream bound to the member that will be removed")
	}
	defer removedStream.Close()
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{nodeA.ID}, Generation: 3,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(remove B) error = %v", err)
	}
	assertRoutingEcho(t, removedStream, "after-remove")
	beforeA, beforeB = ssA.Connections(), ssB.Connections()
	for i := 0; i < 4; i++ {
		conn, err := dialRoutingEcho(ctx, socksPort, echoAddr)
		if err != nil {
			t.Fatalf("post-removal dial %d error = %v", i, err)
		}
		assertRoutingEcho(t, conn, fmt.Sprintf("only-a-%d", i))
		_ = conn.Close()
	}
	if ssB.Connections() != beforeB {
		t.Fatalf("removed member B still received new connections: %d -> %d", beforeB, ssB.Connections())
	}
	if ssA.Connections() == beforeA {
		t.Fatalf("member A did not receive new connections")
	}

	// Live add-back.
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{nodeA.ID, nodeB.ID}, Generation: 4,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(add B) error = %v", err)
	}
	beforeA, beforeB = ssA.Connections(), ssB.Connections()
	for i := 0; i < 4; i++ {
		conn, err := dialRoutingEcho(ctx, socksPort, echoAddr)
		if err != nil {
			t.Fatalf("re-added dial %d error = %v", i, err)
		}
		assertRoutingEcho(t, conn, fmt.Sprintf("readd-%d", i))
		_ = conn.Close()
	}
	if ssA.Connections() == beforeA || ssB.Connections() == beforeB {
		t.Fatalf("re-added membership not used: A %d->%d B %d->%d", beforeA, ssA.Connections(), beforeB, ssB.Connections())
	}
	assertRoutingEcho(t, removedStream, "after-readd")

	// Empty membership rejects and never leaks directly.
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Generation: 5,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(empty) error = %v", err)
	}
	got, err = coreImpl.RoutePolicy(ctx)
	if err != nil || got.Mode != core.RouteModeRoundRobin || len(got.Members) != 0 || got.Generation != 5 {
		t.Fatalf("RoutePolicy(empty) = %+v, %v", got, err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after empty policy error = %v, want ErrNoSelection", err)
	}
	beforeAccepts = echoAccepts.Load()
	if conn, err := dialRoutingEcho(ctx, socksPort, echoAddr); err == nil {
		_ = conn.Close()
	}
	if echoAccepts.Load() != beforeAccepts {
		t.Fatalf("empty policy leaked a direct target connection")
	}

	// Recover from empty membership live.
	if err := coreImpl.SetRoutePolicy(ctx, core.RoutePolicy{
		Mode: core.RouteModeRoundRobin, Members: []node.ID{nodeB.ID}, Generation: 6,
	}); err != nil {
		t.Fatalf("SetRoutePolicy(recover) error = %v", err)
	}
	conn, err := dialRoutingEcho(ctx, socksPort, echoAddr)
	if err != nil {
		t.Fatalf("recovered routing dial error = %v", err)
	}
	assertRoutingEcho(t, conn, "recovered")
	_ = conn.Close()

	// No reload/restart happened: process identity, runtime config bytes and
	// mtime are unchanged while the private provider file changed.
	status, err = coreImpl.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.PID != initialPID {
		t.Fatalf("process identity changed: %d -> %d", initialPID, status.PID)
	}
	if err := syscall.Kill(initialPID, 0); err != nil {
		t.Fatalf("process %d is not alive: %v", initialPID, err)
	}
	afterRuntime, err := os.ReadFile(runtimePath)
	if err != nil {
		t.Fatalf("ReadFile(runtime after) error = %v", err)
	}
	if string(afterRuntime) != string(beforeRuntime) {
		t.Fatalf("runtime config changed during live routing")
	}
	afterRuntimeInfo, err := os.Stat(runtimePath)
	if err != nil {
		t.Fatalf("Stat(runtime after) error = %v", err)
	}
	if !afterRuntimeInfo.ModTime().Equal(beforeRuntimeInfo.ModTime()) {
		t.Fatalf("runtime config mtime changed: %v -> %v", beforeRuntimeInfo.ModTime(), afterRuntimeInfo.ModTime())
	}
	if info, err := os.Stat(providerPath); err != nil || !info.ModTime().After(providerInfo.ModTime()) {
		t.Fatalf("private provider file did not change: %+v, %v", info, err)
	}

	// Reject remains coherent and does not pretend a node is active.
	if err := coreImpl.Reject(ctx); err != nil {
		t.Fatalf("Reject() error = %v", err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after Reject error = %v, want ErrNoSelection", err)
	}
	if got, err := coreImpl.RoutePolicy(ctx); err != nil || got.Mode != core.RouteModeRoundRobin || got.Generation != 6 {
		t.Fatalf("RoutePolicy() after Reject = %+v, %v", got, err)
	}
}

func startRoutingEchoTarget(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen(echo) error = %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var accepts atomic.Int64
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return listener.Addr().String(), &accepts
}

func dialRoutingEcho(ctx context.Context, socksPort int, echoAddr string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(echoAddr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	conn, err := dialSOCKS5(dialCtx, fmt.Sprintf("127.0.0.1:%d", socksPort), nil, host, port)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func assertRoutingEcho(t *testing.T, conn net.Conn, payload string) {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, payload); err != nil {
		t.Fatalf("echo write error = %v", err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("echo read error = %v", err)
	}
	if string(buf) != payload {
		t.Fatalf("echo = %q, want %q", buf, payload)
	}
	_ = conn.SetDeadline(time.Time{})
}

func sameNodeIDs(got, want []node.ID) bool {
	if len(got) != len(want) {
		return false
	}
	seen := make(map[node.ID]int, len(got))
	for _, id := range got {
		seen[id]++
	}
	for _, id := range want {
		seen[id]--
		if seen[id] < 0 {
			return false
		}
	}
	for _, count := range seen {
		if count != 0 {
			return false
		}
	}
	return true
}

// TestMihomoReloadAppliesRoutingPolicy proves an explicit Reload that introduces
// routing machinery is transactional: the candidate is reloaded, the policy is
// applied live, the process identity is unchanged and both members receive new
// connections only after the reload reports success.
func TestMihomoReloadAppliesRoutingPolicy(t *testing.T) {
	binary := requirePinnedMihomo(t)
	passwordA := "reload-routing-password-a"
	passwordB := "reload-routing-password-b"
	ssA := startShadowsocksTestServer(t, passwordA)
	ssB := startShadowsocksTestServer(t, passwordB)
	nodeA := realShadowsocksNode(t, "reload-a", ssA.Addr(), passwordA)
	nodeB := realShadowsocksNode(t, "reload-b", ssB.Addr(), passwordB)
	echoAddr, echoAccepts := startRoutingEchoTarget(t)

	dir, err := os.MkdirTemp("/tmp/opencode/k", "reload-routing-int-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	coreImpl, err := New(Config{
		BinaryPath:     binary,
		RuntimeDir:     dir,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout:   40 * time.Second,
		StopTimeout:    8 * time.Second,
		APITimeout:     4 * time.Second,
		ProbeTimeout:   6 * time.Second,
		InitialBackoff: 100 * time.Millisecond,
		MaxBackoff:     time.Second,
		ResetAfter:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	socksPort := freeTCPPort(t)
	start := core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{nodeA, nodeB},
		Listener:   core.ListenerConfig{Socks5Address: fmt.Sprintf("127.0.0.1:%d", socksPort)},
	}
	if err := coreImpl.Start(ctx, start); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer stopCancel()
		if err := coreImpl.Stop(stopCtx); err != nil {
			t.Errorf("Stop() error = %v", err)
		}
	}()

	status, err := coreImpl.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	initialPID := status.PID
	caps, err := coreImpl.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Capabilities() error = %v", err)
	}
	if caps.Routing.LiveMembership {
		t.Fatalf("zero-route start reported live routing membership")
	}

	reload := start.Clone()
	reload.Generation = 2
	reload.Route = core.RoutePolicy{
		Mode:       core.RouteModeRoundRobin,
		Members:    []node.ID{nodeA.ID, nodeB.ID},
		Generation: 1,
	}
	if err := coreImpl.Reload(ctx, reload); err != nil {
		t.Fatalf("Reload(routing) error = %v", err)
	}
	got, err := coreImpl.RoutePolicy(ctx)
	if err != nil || got.Mode != core.RouteModeRoundRobin || got.Generation != 1 ||
		!sameNodeIDs(got.Members, []node.ID{nodeA.ID, nodeB.ID}) {
		t.Fatalf("RoutePolicy() = %+v, %v", got, err)
	}
	caps, err = coreImpl.Capabilities(ctx)
	if err != nil || !caps.Routing.LiveMembership {
		t.Fatalf("Capabilities().Routing = %+v, %v", caps.Routing, err)
	}
	status, err = coreImpl.Status(ctx)
	if err != nil || status.PID != initialPID {
		t.Fatalf("reload changed process identity: %d -> %d, %v", initialPID, status.PID, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "runtime.yaml"))
	if err != nil || !strings.Contains(string(data), "proxy-providers") {
		t.Fatalf("reloaded runtime config lacks routing machinery: %v", err)
	}

	beforeA, beforeB := ssA.Connections(), ssB.Connections()
	beforeAccepts := echoAccepts.Load()
	for i := 0; i < 6; i++ {
		conn, err := dialRoutingEcho(ctx, socksPort, echoAddr)
		if err != nil {
			t.Fatalf("post-reload dial %d error = %v", i, err)
		}
		assertRoutingEcho(t, conn, fmt.Sprintf("reload-%d", i))
		_ = conn.Close()
	}
	if ssA.Connections() == beforeA || ssB.Connections() == beforeB {
		t.Fatalf("reloaded round-robin did not use both members: A %d->%d B %d->%d",
			beforeA, ssA.Connections(), beforeB, ssB.Connections())
	}
	if echoAccepts.Load() != beforeAccepts+6 {
		t.Fatalf("post-reload target accepts = %d, want %d", echoAccepts.Load(), beforeAccepts+6)
	}
}
