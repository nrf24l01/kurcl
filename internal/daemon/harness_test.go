package daemon

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
)

// fakeSubs is a deterministic SubscriptionManager for daemon tests.
type fakeSubs struct {
	mu        sync.Mutex
	store     *fakeStore
	refreshFn func(ctx context.Context, id string) (subscription.RefreshResult, error)
	views     []subscription.SubscriptionView
}

func (f *fakeSubs) ListSubscriptions(context.Context) ([]subscription.SubscriptionView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]subscription.SubscriptionView(nil), f.views...), nil
}

func (f *fakeSubs) Refresh(ctx context.Context, id string) (subscription.RefreshResult, error) {
	f.mu.Lock()
	fn := f.refreshFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, id)
	}
	return subscription.RefreshResult{}, nil
}

func (f *fakeSubs) AddManualNode(ctx context.Context, uri string) (storage.NodeRecord, bool, error) {
	n, err := node.New(uri, node.Connection{
		Protocol:  node.ProtocolVLESS,
		Server:    uri + ".example.net",
		Port:      443,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		return storage.NodeRecord{}, false, err
	}
	created, err := f.store.AddManualNode(ctx, n)
	if err != nil {
		return storage.NodeRecord{}, false, err
	}
	record, err := f.store.GetNode(ctx, n.ID)
	return record, created, err
}

func (f *fakeSubs) SetNodeEnabled(ctx context.Context, id node.ID, enabled bool) error {
	return f.store.SetNodeEnabled(ctx, id, enabled)
}

// probeScript is a controllable core.Probe callback.
type probeScript struct {
	mu    sync.Mutex
	fn    func(core.ProbeRequest) core.ProbeResult
	fnCtx func(context.Context, core.ProbeRequest) (core.ProbeResult, error)
	errFn func(core.ProbeRequest) error
	calls []core.ProbeRequest
}

func (p *probeScript) probe(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
	p.mu.Lock()
	p.calls = append(p.calls, req)
	fn := p.fn
	fnCtx := p.fnCtx
	errFn := p.errFn
	p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return core.ProbeResult{}, err
	}
	if errFn != nil {
		if err := errFn(req); err != nil {
			return core.ProbeResult{}, err
		}
	}
	if fnCtx != nil {
		return fnCtx(ctx, req)
	}
	if fn == nil {
		return core.ProbeResult{NodeID: req.NodeID, Kind: req.Kind, Target: req.URL, Failure: core.ProbeFailureNetwork}, nil
	}
	return fn(req), nil
}

func (p *probeScript) set(fn func(core.ProbeRequest) core.ProbeResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fn = fn
	p.fnCtx = nil
}

func (p *probeScript) setCtx(fn func(context.Context, core.ProbeRequest) (core.ProbeResult, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fnCtx = fn
}

func (p *probeScript) setError(fn func(core.ProbeRequest) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.errFn = fn
}

func (p *probeScript) callsCopy() []core.ProbeRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]core.ProbeRequest(nil), p.calls...)
}

func probeSuccess(req core.ProbeRequest, latency time.Duration) core.ProbeResult {
	samples := req.Samples
	if samples <= 0 {
		samples = 1
	}
	result := core.ProbeResult{
		NodeID:     req.NodeID,
		Kind:       req.Kind,
		Target:     req.URL,
		StartedAt:  time.Now(),
		FinishedAt: time.Now().Add(latency),
		StatusCode: req.ExpectedStatus,
		Latency:    latency,
		HasLatency: true,
	}
	for i := 0; i < samples; i++ {
		result.Samples = append(result.Samples, core.ProbeSample{Latency: latency, StatusCode: req.ExpectedStatus, OK: true})
	}
	return result
}

func probeFailure(req core.ProbeRequest, category core.ProbeFailureCategory) core.ProbeResult {
	return core.ProbeResult{
		NodeID:     req.NodeID,
		Kind:       req.Kind,
		Target:     req.URL,
		StartedAt:  time.Now(),
		FinishedAt: time.Now().Add(time.Millisecond),
		Failure:    category,
	}
}

func testNode(t *testing.T, name string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:  node.ProtocolVLESS,
		Server:    name + ".example.net",
		Port:      443,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New(%q) error = %v", name, err)
	}
	return n
}

// harness bundles a service with deterministic fakes.
type harness struct {
	svc    *Service
	core   *fake.Core
	store  *fakeStore
	subs   *fakeSubs
	script *probeScript
	clock  *fakeClock
	ctx    context.Context
	cancel context.CancelFunc
}

func newHarness(t *testing.T, nodes []node.Node, cfg func(*Config)) *harness {
	t.Helper()
	script := &probeScript{}
	fakeCore := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
	store := newFakeStore()
	for _, n := range nodes {
		store.addNode(n)
	}
	subs := &fakeSubs{store: store}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))

	dcfg := DefaultConfig()
	dcfg.RetryInitial = time.Second
	dcfg.RetryMax = 8 * time.Second
	dcfg.SubscriptionTick = time.Hour
	if cfg != nil {
		cfg(&dcfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	svc, err := New(dcfg, Deps{
		Core:          fakeCore,
		Store:         store,
		Subscriptions: subs,
		Clock:         clock,
		AutoConnect:   true,
	})
	if err != nil {
		cancel()
		t.Fatalf("New() error = %v", err)
	}
	return &harness{svc: svc, core: fakeCore, store: store, subs: subs, script: script, clock: clock, ctx: ctx, cancel: cancel}
}

func (h *harness) start(t *testing.T) {
	t.Helper()
	if err := h.svc.Start(h.ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		h.cancel()
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.svc.Stop(stopCtx)
	})
}

// waitState polls until the service reaches want or the deadline expires.
func (h *harness) waitState(t *testing.T, want State) Status {
	t.Helper()
	return waitForState(t, h.svc, want, 3*time.Second)
}

// waitForState polls the service until it reaches want or the deadline expires.
func waitForState(t *testing.T, svc *Service, want State, timeout time.Duration) Status {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		status, err := svc.Status(context.Background())
		if err == nil && status.State == want {
			return status
		}
		if time.Now().After(deadline) {
			got := "?"
			if err == nil {
				got = string(status.State) + " err=" + status.LastError
			}
			t.Fatalf("timed out waiting for state %s (got %s)", want, got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitSelection polls until the given node is the confirmed selection.
func (h *harness) waitSelection(t *testing.T, want node.ID) Status {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, _ := h.svc.Status(context.Background())
		if status.Selection != nil && status.Selection.NodeID == want {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for selection %s (state=%s selection=%+v)", want, status.State, status.Selection)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// newFakeCore builds a started fake core with a probe script and node set.
func newFakeCore(t *testing.T, script *probeScript, nodes []node.Node) *fake.Core {
	t.Helper()
	c := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
	if err := c.Start(context.Background(), core.RuntimeConfig{
		Generation: 1,
		Nodes:      nodes,
		Listener:   core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}); err != nil {
		t.Fatalf("fake Start() error = %v", err)
	}
	return c
}
