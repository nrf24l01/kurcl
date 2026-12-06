// Package integration exercises the real composition root (internal/app) over
// the real gRPC server and shared client. It replaces only the core backend
// with the neutral test fake, proving the daemon, selector, health checks,
// storage and RPC layers do not depend on Mihomo.
package integration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/app"
	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/subscription"
	"github.com/Technik12345/kurcl/internal/subscription/parser"
	"github.com/Technik12345/kurcl/pkg/client"
)

// factory registers the neutral fake under a stable ID. It is the same
// composition path used by cmd/kurcld for the real adapter.
type factory struct{ backend core.Core }

func (f factory) ID() string { return "fake" }

func (f factory) New(context.Context, core.FactoryConfig) (core.Core, error) {
	return f.backend, nil
}

type staticFetcher struct{ bodies map[string][]byte }

func (f staticFetcher) Fetch(_ context.Context, rawURL string, _ subscription.FetchOptions) (subscription.FetchResult, error) {
	body, ok := f.bodies[rawURL]
	if !ok {
		return subscription.FetchResult{}, errors.New("unknown subscription URL")
	}
	return subscription.FetchResult{Body: body, StatusCode: 200, FetchedAt: time.Now()}, nil
}

const (
	uriA = "vless://11111111-2222-3333-4444-777777777777@198.51.100.10:443?encryption=none&security=tls&type=ws&path=%2Fws&host=example.net&sni=example.net#A"
	uriB = "vless://11111111-2222-3333-4444-888888888888@198.51.100.11:443?encryption=none&security=tls&type=ws&path=%2Fws&host=example.net&sni=example.net#B"
)

func mustNode(t *testing.T, uri string) node.Node {
	t.Helper()
	n, err := parser.ParseURI(uri, parser.DefaultOptions())
	if err != nil {
		t.Fatalf("ParseURI(%q) error = %v", uri, err)
	}
	return n
}

// healthyProbe returns a successful exact-status probe with a node-specific
// latency, so the selector has a deterministic ranking.
func healthyProbe(latency map[node.ID]time.Duration) fake.ProbeFunc {
	return func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
		if err := ctx.Err(); err != nil {
			return core.ProbeResult{}, core.NewError(core.ErrorKindCanceled, "fake.Probe", err, "")
		}
		delay, ok := latency[req.NodeID]
		if !ok {
			delay = 20 * time.Millisecond
		}
		now := time.Now()
		return core.ProbeResult{
			NodeID:     req.NodeID,
			Kind:       req.Kind,
			Target:     req.URL,
			StartedAt:  now.Add(-delay),
			FinishedAt: now,
			StatusCode: req.ExpectedStatus,
			Samples: []core.ProbeSample{{
				Latency: delay, StatusCode: req.ExpectedStatus, OK: true,
			}},
			Latency:    delay,
			HasLatency: true,
		}, nil
	}
}

type harness struct {
	runtime *app.Runtime
	client  *client.Client
	paths   config.Paths
	cfg     config.Config
	dir     string
	cancel  context.CancelFunc
}

func newHarness(t *testing.T, cfg config.Config, backend core.Core, fetcher subscription.Fetcher) *harness {
	t.Helper()
	// A short base directory keeps the Unix socket path under the 108-byte
	// platform limit.
	dir, err := os.MkdirTemp("", "kurcl-it-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	paths := config.Paths{
		ConfigFile:   filepath.Join(dir, "config.yaml"),
		DataDir:      filepath.Join(dir, "data"),
		DatabaseFile: filepath.Join(dir, "data", "state.db"),
		StateDir:     filepath.Join(dir, "state"),
		RuntimeDir:   filepath.Join(dir, "run"),
		DaemonSocket: filepath.Join(dir, "run", "daemon.sock"),
		CoreSocket:   filepath.Join(dir, "run", "core.sock"),
	}
	cfg.Core.Type = "fake"
	registry := core.NewRegistry()
	if err := registry.Register(factory{backend: backend}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	runtime, err := app.New(ctx, app.Options{
		Config:   cfg,
		Paths:    paths,
		Version:  "test",
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Registry: registry,
		Fetcher:  fetcher,
	})
	if err != nil {
		t.Fatalf("app.New() error = %v", err)
	}
	if err := runtime.Start(ctx); err != nil {
		t.Fatalf("runtime.Start() error = %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer stopCancel()
		_ = runtime.Stop(stopCtx)
	})
	cl, err := client.New(ctx, client.Config{SocketPath: paths.DaemonSocket, DialTimeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return &harness{runtime: runtime, client: cl, paths: paths, cfg: cfg, dir: dir, cancel: cancel}
}

func (h *harness) status(t *testing.T) *kurclv1.DaemonStatus {
	t.Helper()
	status, err := h.client.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	return status
}

func (h *harness) addSubscription(t *testing.T, url, name string) *kurclv1.AddSubscriptionResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	response, err := h.client.AddSubscription(ctx, &kurclv1.AddSubscriptionRequest{Url: url, Name: name})
	if err != nil {
		t.Fatalf("AddSubscription(%s) error = %v", url, err)
	}
	return response
}

// waitState polls the daemon until it reaches want, failing after timeout. The
// neutral daemon performs selection asynchronously, so Connect/AddSubscription
// return CONNECTING and completion is observed through status/events.
func (h *harness) waitState(t *testing.T, want kurclv1.DaemonState, timeout time.Duration) *kurclv1.DaemonStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last *kurclv1.DaemonStatus
	for time.Now().Before(deadline) {
		last = h.status(t)
		if last.GetState() == want {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("state did not reach %s within %s; last = %s", want, timeout, last.GetState())
	return last
}

func nodeIDFor(t *testing.T, uri string) node.ID {
	t.Helper()
	return mustNode(t, uri).ID
}

// TestCompositionAutoConnectMergeStickyDisconnectRestart covers the MVP
// workflow: adding the first subscription auto-connects, a second source merges
// its nodes without preempting the healthy active node, explicit disconnect
// persists across a daemon restart, and connect works again.
func TestCompositionAutoConnectMergeStickyDisconnectRestart(t *testing.T) {
	nodeA := mustNode(t, uriA)
	nodeB := mustNode(t, uriB)
	latency := map[node.ID]time.Duration{
		nodeA.ID: 30 * time.Millisecond,
		nodeB.ID: 5 * time.Millisecond,
	}
	backend := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: healthyProbe(latency)})
	fetcher := staticFetcher{bodies: map[string][]byte{
		"https://provider-a.example/sub": []byte(uriA),
		"https://provider-b.example/sub": []byte(uriB),
	}}

	cfg := config.Default()
	cfg.Daemon.AutoConnect = true
	h := newHarness(t, cfg, backend, fetcher)

	// First subscription auto-connects without a separate connect command.
	h.addSubscription(t, "https://provider-a.example/sub", "provider-a")
	status := h.waitState(t, kurclv1.DaemonState_DAEMON_STATE_CONNECTED, 10*time.Second)
	if status.GetSelection().GetNodeId() != string(nodeA.ID) {
		t.Fatalf("selection = %q, want node A %q", status.GetSelection().GetNodeId(), nodeA.ID)
	}

	// A second subscription merges nodes but must not preempt the healthy node.
	h.addSubscription(t, "https://provider-b.example/sub", "provider-b")
	time.Sleep(300 * time.Millisecond)
	status = h.status(t)
	if status.GetState() != kurclv1.DaemonState_DAEMON_STATE_CONNECTED {
		t.Fatalf("state after merge = %s, want CONNECTED", status.GetState())
	}
	if status.GetSelection().GetNodeId() != string(nodeA.ID) {
		t.Fatalf("faster standby preempted active node: selection = %q", status.GetSelection().GetNodeId())
	}

	snapshot, err := h.client.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if len(snapshot.GetNodes()) != 2 {
		t.Fatalf("merged node count = %d, want 2", len(snapshot.GetNodes()))
	}
	if len(snapshot.GetSubscriptions()) != 2 {
		t.Fatalf("subscriptions = %d, want 2", len(snapshot.GetSubscriptions()))
	}

	// Explicit disconnect fails production closed and persists.
	disconnected, err := h.client.Disconnect(context.Background())
	if err != nil {
		t.Fatalf("Disconnect() error = %v", err)
	}
	if disconnected.GetStatus().GetState() != kurclv1.DaemonState_DAEMON_STATE_IDLE {
		t.Fatalf("state after disconnect = %s, want IDLE", disconnected.GetStatus().GetState())
	}
	if disconnected.GetStatus().GetSelection() != nil {
		t.Fatalf("selection after disconnect = %+v, want nil", disconnected.GetStatus().GetSelection())
	}
	if backend.RejectCount() == 0 {
		t.Fatalf("disconnect did not fail production closed")
	}

	// Stop and restart with the same database and configuration.
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
	if err := h.runtime.Stop(stopCtx); err != nil {
		stopCancel()
		t.Fatalf("Stop() error = %v", err)
	}
	stopCancel()
	if _, err := os.Stat(h.paths.DaemonSocket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon socket still exists after Stop: %v", err)
	}

	restarted, err := app.New(context.Background(), app.Options{
		Config: h.cfg, Paths: h.paths, Version: "test",
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Registry: registryWith(t, backend), Fetcher: fetcher,
	})
	if err != nil {
		t.Fatalf("app.New(restart) error = %v", err)
	}
	if err := restarted.Start(context.Background()); err != nil {
		t.Fatalf("restarted.Start() error = %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = restarted.Stop(ctx)
	})
	cl, err := client.New(context.Background(), client.Config{SocketPath: h.paths.DaemonSocket, DialTimeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("client.New(restart) error = %v", err)
	}
	defer cl.Close()

	restartedStatus, err := cl.Status(context.Background())
	if err != nil {
		t.Fatalf("restarted Status() error = %v", err)
	}
	if restartedStatus.GetState() != kurclv1.DaemonState_DAEMON_STATE_IDLE {
		t.Fatalf("restarted state = %s, want persisted IDLE", restartedStatus.GetState())
	}
	if restartedStatus.GetDesiredConnectivity() != kurclv1.DesiredConnectivity_DESIRED_CONNECTIVITY_DISCONNECTED {
		t.Fatalf("restarted desired = %s, want DISCONNECTED", restartedStatus.GetDesiredConnectivity())
	}

	// Explicit connect starts a fresh round.
	connectCtx, connectCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer connectCancel()
	if _, err := cl.Connect(connectCtx); err != nil {
		t.Fatalf("Connect() after restart error = %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, statusErr := cl.Status(connectCtx)
		if statusErr != nil {
			t.Fatalf("Status() after reconnect error = %v", statusErr)
		}
		if st.GetState() == kurclv1.DaemonState_DAEMON_STATE_CONNECTED {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state after reconnect = %s, want CONNECTED", st.GetState())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestCompositionCapacityExcludesExcessNodesVisibly proves that a core node
// capacity below the pool size does not fail the whole pool. Excess nodes are
// excluded with an actionable warning, remain stored, and the daemon still
// connects using the nodes that fit.
func TestCompositionCapacityExcludesExcessNodesVisibly(t *testing.T) {
	nodeA := mustNode(t, uriA)
	nodeB := mustNode(t, uriB)
	backend := fake.New(fake.Config{
		ID:      "fake",
		Version: "fake-1",
		Probe:   healthyProbe(map[node.ID]time.Duration{nodeA.ID: 10 * time.Millisecond, nodeB.ID: 10 * time.Millisecond}),
		Capabilities: core.Capabilities{
			Protocols: map[node.Protocol]core.ProtocolCapability{
				node.ProtocolVLESS: {Supported: true},
			},
			Streams:  core.StreamCapabilities{Traffic: true, Logs: true, Lifecycle: true},
			Select:   true,
			Reject:   core.RejectCapability{Supported: true},
			MaxNodes: 1,
		},
	})
	fetcher := staticFetcher{bodies: map[string][]byte{
		"https://provider-a.example/sub": []byte(uriA),
		"https://provider-b.example/sub": []byte(uriB),
	}}
	cfg := config.Default()
	cfg.Daemon.AutoConnect = true
	h := newHarness(t, cfg, backend, fetcher)
	h.addSubscription(t, "https://provider-a.example/sub", "provider-a")
	h.addSubscription(t, "https://provider-b.example/sub", "provider-b")

	status := h.waitState(t, kurclv1.DaemonState_DAEMON_STATE_CONNECTED, 10*time.Second)
	_ = status
	// Membership reconciliation is asynchronous; wait until the over-capacity
	// node carries the exclusion warning.
	deadline := time.Now().Add(5 * time.Second)
	var excluded int
	for {
		response, err := h.client.ListNodes(context.Background(), &kurclv1.ListNodesRequest{IncludeDisabled: true})
		if err != nil {
			t.Fatalf("ListNodes() error = %v", err)
		}
		if len(response.GetNodes()) != 2 {
			t.Fatalf("stored nodes = %d, want both retained", len(response.GetNodes()))
		}
		excluded = 0
		for _, summary := range response.GetNodes() {
			for _, warning := range summary.GetWarnings() {
				if strings.HasPrefix(warning, "excluded") {
					excluded++
				}
			}
		}
		if excluded == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if excluded != 1 {
		t.Fatalf("nodes with capacity exclusion warning = %d, want 1", excluded)
	}
}

func TestCompositionMissingCoreKeepsControlPlane(t *testing.T) {
	nodeA := mustNode(t, uriA)
	backend := fake.New(fake.Config{ID: "fake", Probe: healthyProbe(map[node.ID]time.Duration{nodeA.ID: 10 * time.Millisecond})})
	backend.SetStartError(core.NewError(core.ErrorKindUnavailable, "fake.Start", nil, "core executable is missing"))

	fetcher := staticFetcher{bodies: map[string][]byte{
		"https://provider-a.example/sub": []byte(uriA),
	}}
	cfg := config.Default()
	cfg.Daemon.AutoConnect = true
	h := newHarness(t, cfg, backend, fetcher)

	h.addSubscription(t, "https://provider-a.example/sub", "provider-a")
	status := h.waitState(t, kurclv1.DaemonState_DAEMON_STATE_CORE_ERROR, 10*time.Second)
	if status.GetCore().GetLastError() == "" {
		t.Fatalf("CORE_ERROR status has no core error detail")
	}
	// The control plane still answers subscriptions and nodes.
	subs, err := h.client.ListSubscriptions(context.Background())
	if err != nil {
		t.Fatalf("ListSubscriptions() error = %v", err)
	}
	if len(subs.GetSubscriptions()) != 1 {
		t.Fatalf("subscriptions = %d, want 1", len(subs.GetSubscriptions()))
	}
	if _, err := h.client.CoreVersion(context.Background()); err != nil {
		t.Fatalf("GetCoreVersion() while core failed error = %v", err)
	}
}

// TestCompositionUnhealthyPoolFailsClosed proves that when every candidate
// fails, the daemon reports NO_AVAILABLE_NODES and the selector has issued a
// fail-closed reject rather than leaving production traffic routable.
func TestCompositionUnhealthyPoolFailsClosed(t *testing.T) {
	backend := fake.New(fake.Config{
		ID: "fake",
		Probe: func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
			now := time.Now()
			return core.ProbeResult{
				NodeID: req.NodeID, Kind: req.Kind, Target: req.URL,
				StartedAt: now.Add(-time.Second), FinishedAt: now,
				StatusCode: 503,
				Samples:    []core.ProbeSample{{StatusCode: 503, Failure: core.ProbeFailureHTTPStatus}},
				Failure:    core.ProbeFailureHTTPStatus,
			}, nil
		},
	})
	fetcher := staticFetcher{bodies: map[string][]byte{
		"https://provider-a.example/sub": []byte(uriA),
	}}
	cfg := config.Default()
	cfg.Daemon.AutoConnect = true
	h := newHarness(t, cfg, backend, fetcher)
	h.addSubscription(t, "https://provider-a.example/sub", "provider-a")

	status := h.waitState(t, kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES, 10*time.Second)
	if status.GetSelection() != nil {
		t.Fatalf("selection = %+v, want nil when no node is usable", status.GetSelection())
	}
	// The selector rejects production at the start of every round. Allow the
	// asynchronous round to issue it before asserting fail-closed.
	deadline := time.Now().Add(5 * time.Second)
	for backend.RejectCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if backend.RejectCount() == 0 {
		t.Fatalf("unhealthy pool did not fail production closed")
	}
}

// TestCompositionConfigRedactionAndInvalidReload proves config RPC redaction
// and that an invalid reload does not replace the working configuration.
func TestCompositionConfigRedactionAndInvalidReload(t *testing.T) {
	cfg := config.Default()
	cfg.Subscriptions.FetchMode = "proxy"
	cfg.Subscriptions.ProxyURL = "socks5h://user:secret@127.0.0.1:1080"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate() error = %v", err)
	}
	backend := fake.New(fake.Config{ID: "fake"})
	h := newHarness(t, cfg, backend, staticFetcher{bodies: map[string][]byte{}})

	view, err := h.client.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig() error = %v", err)
	}
	if strings.Contains(view.GetYaml(), "secret") || strings.Contains(view.GetYaml(), "proxy_url") {
		t.Fatalf("GetConfig leaked the fetch proxy credential:\n%s", view.GetYaml())
	}

	invalid := "core:\n  type: mihomo\n  binary: /usr/bin/mihomo\n  max_nodes: 0\n"
	result, err := h.client.ReloadConfig(context.Background(), invalid)
	if err != nil {
		t.Fatalf("ReloadConfig(invalid) error = %v", err)
	}
	if result.GetApplied() {
		t.Fatalf("invalid reload reported applied=true")
	}
	if result.GetWarnings() == "" {
		t.Fatalf("invalid reload did not report a warning")
	}
}

func TestCompositionBoundedShutdownNoOrphans(t *testing.T) {
	nodeA := mustNode(t, uriA)
	backend := fake.New(fake.Config{ID: "fake", Probe: healthyProbe(map[node.ID]time.Duration{nodeA.ID: 10 * time.Millisecond})})
	fetcher := staticFetcher{bodies: map[string][]byte{
		"https://provider-a.example/sub": []byte(uriA),
	}}
	cfg := config.Default()
	cfg.Daemon.AutoConnect = true
	h := newHarness(t, cfg, backend, fetcher)
	h.addSubscription(t, "https://provider-a.example/sub", "provider-a")
	h.waitState(t, kurclv1.DaemonState_DAEMON_STATE_CONNECTED, 10*time.Second)

	started := time.Now()
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := h.runtime.Stop(stopCtx)
	cancel()
	if err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("Stop() took %s, want bounded shutdown", elapsed)
	}

	// The core child/state must be stopped, not merely detached.
	coreStatus, err := backend.Status(context.Background())
	if err != nil {
		t.Fatalf("core Status() after shutdown error = %v", err)
	}
	if coreStatus.State != core.StateStopped {
		t.Fatalf("core state after shutdown = %s, want stopped", coreStatus.State)
	}

	// The daemon socket is gone and a new client cannot dial it.
	if _, err := os.Stat(h.paths.DaemonSocket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket still present after shutdown: %v", err)
	}
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer dialCancel()
	if _, err := client.New(dialCtx, client.Config{SocketPath: h.paths.DaemonSocket, DialTimeout: time.Second}); err == nil {
		t.Fatalf("client dialed a stopped daemon")
	}

	// Second Stop is idempotent and immediate.
	againCtx, againCancel := context.WithTimeout(context.Background(), time.Second)
	defer againCancel()
	if err := h.runtime.Stop(againCtx); err != nil {
		t.Fatalf("second Stop() error = %v", err)
	}
}

func registryWith(t *testing.T, backend core.Core) *core.Registry {
	t.Helper()
	registry := core.NewRegistry()
	if err := registry.Register(factory{backend: backend}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	return registry
}
