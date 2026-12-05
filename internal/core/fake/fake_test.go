package fake_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/node"
)

var _ core.Core = (*fake.Core)(nil)

func testNode(t *testing.T, name, server string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol:  node.ProtocolVLESS,
		Server:    server,
		Port:      443,
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityNone},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func TestFakeCoreLifecycleAndReadiness(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake", Version: "1.2.3"})
	ctx := context.Background()

	if status, err := coreImpl.Status(ctx); err != nil || status.State != core.StateStopped {
		t.Fatalf("initial Status() = %+v, %v", status, err)
	}
	n := testNode(t, "A", "a.example")
	cfg := core.RuntimeConfig{
		Generation: 1,
		Nodes:      []node.Node{n},
		Listener:   core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	}
	if err := coreImpl.Start(ctx, cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	status, err := coreImpl.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.State != core.StateReady || !status.State.Ready() {
		t.Fatalf("State = %q, want ready", status.State)
	}
	if status.CoreID != "fake" || status.Version != "1.2.3" {
		t.Fatalf("Status identity = %+v", status)
	}
	if len(status.Listeners) != 1 || status.Listeners[0].Address != "127.0.0.1:1080" {
		t.Fatalf("Status listeners = %+v", status.Listeners)
	}

	cfg2 := cfg.Clone()
	cfg2.Generation = 2
	cfg2.Listener.Socks5Address = "127.0.0.1:1081"
	if err := coreImpl.Reload(ctx, cfg2); err != nil {
		t.Fatalf("Reload() error = %v", err)
	}
	got := coreImpl.LastConfig()
	if got.Generation != 2 || got.Listener.Socks5Address != "127.0.0.1:1081" {
		t.Fatalf("LastConfig() = %+v", got)
	}

	if err := coreImpl.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if err := coreImpl.Stop(ctx); err != nil {
		t.Fatalf("second Stop() error = %v, want idempotent", err)
	}
}

func TestFakeCoreReloadFailurePreservesConfig(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake"})
	ctx := context.Background()
	n := testNode(t, "A", "a.example")
	cfg := core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}
	if err := coreImpl.Start(ctx, cfg); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	coreImpl.SetReloadError(core.NewError(core.ErrorKindInvalidConfig, "Reload", nil, "bad"))
	bad := cfg.Clone()
	bad.Generation = 99
	if err := coreImpl.Reload(ctx, bad); !errors.Is(err, core.ErrInvalidConfig) {
		t.Fatalf("Reload() error = %v, want ErrInvalidConfig", err)
	}
	if got := coreImpl.LastConfig(); got.Generation != 1 {
		t.Fatalf("failed reload changed config generation to %d", got.Generation)
	}
}

func TestFakeCoreSelectionAndFailClosedReject(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake"})
	ctx := context.Background()
	a := testNode(t, "A", "a.example")
	b := testNode(t, "B", "b.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{a, b}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() before select error = %v, want ErrNoSelection", err)
	}
	if err := coreImpl.Select(ctx, node.ID("missing")); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("Select(missing) error = %v, want ErrNotFound", err)
	}
	if err := coreImpl.Select(ctx, a.ID); err != nil {
		t.Fatalf("Select(A) error = %v", err)
	}
	selection, err := coreImpl.Selected(ctx)
	if err != nil || selection.NodeID != a.ID {
		t.Fatalf("Selected() = %+v, %v", selection, err)
	}
	if err := coreImpl.Reject(ctx); err != nil {
		t.Fatalf("Reject() error = %v", err)
	}
	if _, err := coreImpl.Selected(ctx); !errors.Is(err, core.ErrNoSelection) {
		t.Fatalf("Selected() after reject error = %v, want ErrNoSelection", err)
	}
	if coreImpl.RejectCount() != 1 {
		t.Fatalf("RejectCount() = %d", coreImpl.RejectCount())
	}
	if calls := coreImpl.SelectCalls(); len(calls) != 1 || calls[0] != a.ID {
		t.Fatalf("SelectCalls() = %v", calls)
	}
}

func TestFakeCoreSelectErrorIsControllable(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake"})
	ctx := context.Background()
	a := testNode(t, "A", "a.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{a}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	coreImpl.SetSelectError(a.ID, core.NewError(core.ErrorKindUnavailable, "Select", nil, "nope"))
	if err := coreImpl.Select(ctx, a.ID); !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("Select() error = %v, want ErrUnavailable", err)
	}
}

func TestFakeCoreProbeRecordsRequestsAndReturnsCallback(t *testing.T) {
	var mu sync.Mutex
	var seen []core.ProbeRequest
	coreImpl := fake.New(fake.Config{
		ID: "fake",
		Probe: func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
			mu.Lock()
			seen = append(seen, req)
			mu.Unlock()
			return core.ProbeResult{
				NodeID: req.NodeID, Kind: req.Kind, Target: req.URL,
				StatusCode: 204, Latency: 15 * time.Millisecond, HasLatency: true,
			}, nil
		},
	})
	ctx := context.Background()
	n := testNode(t, "A", "a.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	req := core.ProbeRequest{NodeID: n.ID, Kind: core.ProbePing, URL: "https://example.com", ExpectedStatus: 204, Timeout: time.Second, Samples: 3, Aggregate: core.AggregateMedian}
	result, err := coreImpl.Probe(ctx, req)
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	if !result.HasLatency || result.Latency != 15*time.Millisecond {
		t.Fatalf("Probe() result = %+v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != req {
		t.Fatalf("probe callbacks = %+v", seen)
	}
	if calls := coreImpl.ProbeCalls(); len(calls) != 1 {
		t.Fatalf("ProbeCalls() = %+v", calls)
	}
}

func TestFakeCoreProbeHonorsCancellation(t *testing.T) {
	started := make(chan struct{})
	coreImpl := fake.New(fake.Config{
		ID: "fake",
		Probe: func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
			close(started)
			<-ctx.Done()
			return core.ProbeResult{}, core.NewError(core.ErrorKindCanceled, "Probe", ctx.Err(), "")
		},
	})
	ctx := context.Background()
	n := testNode(t, "A", "a.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	probeCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := coreImpl.Probe(probeCtx, core.ProbeRequest{NodeID: n.ID, Kind: core.ProbePing, URL: "https://example.com", ExpectedStatus: 204, Timeout: time.Second, Samples: 1, Aggregate: core.AggregateMedian})
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, core.ErrCanceled) || !core.IsCanceled(err) {
			t.Fatalf("Probe() error = %v, want canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatalf("Probe() did not return after cancellation")
	}
}

func TestFakeCoreLifecycleStreams(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake"})
	ctx := context.Background()
	n := testNode(t, "A", "a.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	events, err := coreImpl.WatchLifecycle(ctx)
	if err != nil {
		t.Fatalf("WatchLifecycle() error = %v", err)
	}
	coreImpl.EmitLifecycle(core.LifecycleEvent{Type: core.LifecycleExited, Message: "exit"})
	deadline := time.After(time.Second)
	for {
		select {
		case event := <-events:
			if event.Type == core.LifecycleExited {
				return
			}
		case <-deadline:
			t.Fatalf("no lifecycle exit event")
		}
	}
}

func TestFakeWatchStreamsArePerSubscriberAndCancelable(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake"})
	ctx := context.Background()
	n := testNode(t, "A", "a.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	firstCtx, cancelFirst := context.WithCancel(ctx)
	first, err := coreImpl.WatchLogs(firstCtx)
	if err != nil {
		t.Fatalf("WatchLogs(first) error = %v", err)
	}
	second, err := coreImpl.WatchLogs(ctx)
	if err != nil {
		t.Fatalf("WatchLogs(second) error = %v", err)
	}
	if got := coreImpl.WatcherCount(); got != 2 {
		t.Fatalf("WatcherCount() = %d, want 2", got)
	}

	coreImpl.EmitLog(core.LogEntry{Message: "broadcast"})
	for i, stream := range []<-chan core.LogEntry{first, second} {
		select {
		case entry := <-stream:
			if entry.Message != "broadcast" {
				t.Fatalf("watcher %d got %+v", i, entry)
			}
		case <-time.After(time.Second):
			t.Fatalf("watcher %d did not receive broadcast", i)
		}
	}

	cancelFirst()
	deadline := time.After(time.Second)
	for {
		select {
		case _, ok := <-first:
			if !ok {
				goto canceled
			}
		case <-deadline:
			t.Fatalf("first watcher channel was not closed after cancellation")
		}
	}
canceled:
	if got := coreImpl.WatcherCount(); got != 1 {
		t.Fatalf("WatcherCount() after cancel = %d, want 1", got)
	}
}

func TestFakeWatchStreamsCloseOnStopAndRestart(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake"})
	ctx := context.Background()
	n := testNode(t, "A", "a.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	logs, err := coreImpl.WatchLogs(ctx)
	if err != nil {
		t.Fatalf("WatchLogs() error = %v", err)
	}
	if err := coreImpl.Stop(ctx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	select {
	case _, ok := <-logs:
		if ok {
			t.Fatalf("log stream still open after Stop")
		}
	case <-time.After(time.Second):
		t.Fatalf("log stream did not close after Stop")
	}
	if got := coreImpl.WatcherCount(); got != 0 {
		t.Fatalf("WatcherCount() after Stop = %d", got)
	}

	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 2, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("restart Start() error = %v", err)
	}
	restarted, err := coreImpl.WatchLogs(ctx)
	if err != nil {
		t.Fatalf("WatchLogs() after restart error = %v", err)
	}
	coreImpl.EmitLog(core.LogEntry{Message: "after restart"})
	select {
	case entry, ok := <-restarted:
		if !ok || entry.Message != "after restart" {
			t.Fatalf("restarted watcher got %+v, ok=%v", entry, ok)
		}
	case <-time.After(time.Second):
		t.Fatalf("restarted watcher did not receive event")
	}
}

func TestFakeProbeRejectsUnknownNode(t *testing.T) {
	coreImpl := fake.New(fake.Config{
		ID: "fake",
		Probe: func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
			return core.ProbeResult{StatusCode: 204}, nil
		},
	})
	ctx := context.Background()
	n := testNode(t, "A", "a.example")
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	_, err := coreImpl.Probe(ctx, core.ProbeRequest{
		NodeID: "missing", Kind: core.ProbePing, URL: "https://example.com",
		ExpectedStatus: 204, Timeout: time.Second, Samples: 1, Aggregate: core.AggregateMedian,
	})
	if !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("Probe(unknown) error = %v, want ErrNotFound", err)
	}
}

func TestFakeSelectRejectsUnsupportedNode(t *testing.T) {
	n := testNode(t, "A", "a.example")
	coreImpl := fake.New(fake.Config{
		ID: "fake",
		Supports: map[node.ID]core.SupportResult{
			n.ID: {Supported: false, Reason: "unsupported transport"},
		},
	})
	ctx := context.Background()
	if err := coreImpl.Start(ctx, core.RuntimeConfig{Generation: 1, Nodes: []node.Node{n}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := coreImpl.Select(ctx, n.ID); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Select(unsupported) error = %v, want ErrUnsupported", err)
	}
}

func TestFakeDefaultCapabilitiesAreTestOnly(t *testing.T) {
	withoutProbe, err := fake.New(fake.Config{ID: "fake"}).Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities() error = %v", err)
	}
	if withoutProbe.Probe.Supported {
		t.Fatalf("fake without probe callback advertised probe support")
	}
	if withoutProbe.Probe.ExactHTTPStatus || withoutProbe.Probe.Latency {
		t.Fatalf("fake advertised unverifiable probe guarantees: %+v", withoutProbe.Probe)
	}
	if withoutProbe.UDPAssociate {
		t.Fatalf("fake advertised UDP ASSOCIATE")
	}

	withProbe, err := fake.New(fake.Config{
		ID: "fake",
		Probe: func(ctx context.Context, req core.ProbeRequest) (core.ProbeResult, error) {
			return core.ProbeResult{}, nil
		},
	}).Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities() error = %v", err)
	}
	if !withProbe.Probe.Supported {
		t.Fatalf("fake with probe callback did not advertise probe support")
	}
	if withProbe.Probe.ExactHTTPStatus || withProbe.Probe.Latency {
		t.Fatalf("fake advertised unverifiable probe guarantees: %+v", withProbe.Probe)
	}
}

func TestFakeStopClosesWatchersRegisteredBeforeStart(t *testing.T) {
	coreImpl := fake.New(fake.Config{ID: "fake"})
	ctx := context.Background()
	logs, err := coreImpl.WatchLogs(ctx)
	if err != nil {
		t.Fatalf("WatchLogs() error = %v", err)
	}
	if got := coreImpl.WatcherCount(); got != 1 {
		t.Fatalf("WatcherCount() = %d, want 1", got)
	}
	if err := coreImpl.Stop(ctx); err != nil {
		t.Fatalf("Stop() on never-started core error = %v", err)
	}
	select {
	case _, ok := <-logs:
		if ok {
			t.Fatalf("watcher channel still open after Stop on never-started core")
		}
	case <-time.After(time.Second):
		t.Fatalf("watcher channel did not close after Stop on never-started core")
	}
	if got := coreImpl.WatcherCount(); got != 0 {
		t.Fatalf("WatcherCount() after Stop = %d, want 0", got)
	}
}
