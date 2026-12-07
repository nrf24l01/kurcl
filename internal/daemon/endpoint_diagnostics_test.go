package daemon

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/endpointdiag"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

type endpointRunnerFunc func(context.Context, node.Node, func(endpointdiag.Event) error) (endpointdiag.Result, error)

func (f endpointRunnerFunc) Run(ctx context.Context, n node.Node, emit func(endpointdiag.Event) error) (endpointdiag.Result, error) {
	return f(ctx, n, emit)
}

func newEndpointDiagnosticService(t *testing.T, nodes []node.Node, runner EndpointDiagnosticRunner) (*Service, *fake.Core, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	for _, n := range nodes {
		store.addNode(n)
	}
	coreImpl := fake.New(fake.Config{ID: "fake", Version: "fake-1"})
	cfg := DefaultConfig()
	cfg.SubscriptionTick = time.Hour
	cfg.RetryInitial = time.Second
	cfg.RetryMax = time.Second
	svc, err := New(cfg, Deps{
		Core:                coreImpl,
		Store:               store,
		Subscriptions:       &fakeSubs{store: store},
		Clock:               newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:         false,
		EndpointDiagnostics: runner,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = svc.Stop(stopCtx)
	})
	return svc, coreImpl, store
}

func TestDiagnoseEndpointInspectsDisabledNodeAndBindsOriginalIdentity(t *testing.T) {
	n := testNode(t, "disabled diagnostic")
	n.Enabled = false
	var seen node.Node
	runner := endpointRunnerFunc(func(_ context.Context, got node.Node, emit func(endpointdiag.Event) error) (endpointdiag.Result, error) {
		seen = got
		status := 403
		if err := emit(endpointdiag.Event{
			NodeID: "wrong-node", Scheme: endpointdiag.SchemeHTTPS, Stage: endpointdiag.StageResponse,
			Address: "127.0.0.1", Port: 443, Text: "* HTTP/1.1 403", Status: &status,
		}); err != nil {
			return endpointdiag.Result{}, err
		}
		return endpointdiag.Result{
			NodeID:    "wrong-node",
			Name:      "disabled diagnostic",
			Addresses: []string{"127.0.0.1"},
			Attempts: []endpointdiag.Attempt{{
				Scheme: endpointdiag.SchemeHTTPS, Address: "127.0.0.1", Port: 443,
				Outcome: endpointdiag.StageComplete, Status: &status, ExitCode: 0,
			}},
		}, nil
	})
	svc, coreImpl, store := newEndpointDiagnosticService(t, []node.Node{n}, runner)

	beforeStatus, err := svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() before error = %v", err)
	}
	beforeHealth, _ := store.ListHealth(context.Background(), n.ID)
	beforeSelect := len(coreImpl.SelectCalls())
	beforeProbe := len(coreImpl.ProbeCalls())
	beforeRoute := coreImpl.RoutePolicyCalls()
	beforeReject := coreImpl.RejectCount()

	var events []EndpointDiagnosticEvent
	err = svc.DiagnoseEndpoint(context.Background(), string(n.ID), func(event EndpointDiagnosticEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatalf("DiagnoseEndpoint() error = %v", err)
	}
	if seen.ID != n.ID {
		t.Fatalf("runner node ID = %q, want %q", seen.ID, n.ID)
	}
	if seen.Enabled {
		t.Fatalf("runner node should stay disabled")
	}
	if len(events) != 2 {
		t.Fatalf("events = %+v, want transcript and final", events)
	}
	if events[0].NodeID != n.ID || events[0].Scheme != EndpointSchemeHTTPS || events[0].Stage != EndpointStageResponse {
		t.Fatalf("transcript event = %+v", events[0])
	}
	if events[0].Status == nil || *events[0].Status != 403 {
		t.Fatalf("transcript status = %+v", events[0].Status)
	}
	final := events[1].Final
	if final == nil {
		t.Fatalf("missing final event: %+v", events[1])
	}
	if final.NodeID != n.ID {
		t.Fatalf("final node ID = %q, want original %q", final.NodeID, n.ID)
	}
	if len(final.Attempts) != 1 || final.Attempts[0].Status == nil || *final.Attempts[0].Status != 403 {
		t.Fatalf("final attempts = %+v", final.Attempts)
	}
	if len(coreImpl.SelectCalls()) != beforeSelect || len(coreImpl.ProbeCalls()) != beforeProbe ||
		coreImpl.RoutePolicyCalls() != beforeRoute || coreImpl.RejectCount() != beforeReject {
		t.Fatalf("diagnostic mutated core selection/probe/route/reject state")
	}
	afterStatus, err := svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() after error = %v", err)
	}
	if afterStatus.State != beforeStatus.State || afterStatus.Desired != beforeStatus.Desired ||
		(afterStatus.Selection == nil) != (beforeStatus.Selection == nil) {
		t.Fatalf("diagnostic mutated daemon state/desire/selection: before=%+v after=%+v", beforeStatus, afterStatus)
	}
	afterHealth, _ := store.ListHealth(context.Background(), n.ID)
	if len(afterHealth) != len(beforeHealth) {
		t.Fatalf("diagnostic recorded health results: before=%d after=%d", len(beforeHealth), len(afterHealth))
	}
}

func TestDiagnoseEndpointCapsConcurrentRunsAndCancelsQueuedWait(t *testing.T) {
	n := testNode(t, "cap")
	started := make(chan node.ID, 3)
	release := make(chan struct{})
	var active int32
	var maximum int32
	runner := endpointRunnerFunc(func(ctx context.Context, got node.Node, _ func(endpointdiag.Event) error) (endpointdiag.Result, error) {
		current := atomic.AddInt32(&active, 1)
		for {
			old := atomic.LoadInt32(&maximum)
			if current <= old || atomic.CompareAndSwapInt32(&maximum, old, current) {
				break
			}
		}
		started <- got.ID
		defer atomic.AddInt32(&active, -1)
		select {
		case <-release:
			return endpointdiag.Result{NodeID: got.ID}, nil
		case <-ctx.Done():
			return endpointdiag.Result{NodeID: got.ID, Canceled: true}, ctx.Err()
		}
	})
	svc, _, _ := newEndpointDiagnosticService(t, []node.Node{n}, runner)

	results := make(chan error, 3)
	go func() {
		results <- svc.DiagnoseEndpoint(context.Background(), string(n.ID), func(EndpointDiagnosticEvent) error { return nil })
	}()
	go func() {
		results <- svc.DiagnoseEndpoint(context.Background(), string(n.ID), func(EndpointDiagnosticEvent) error { return nil })
	}()
	waitStarted := func() {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for a diagnostic to start")
		}
	}
	waitStarted()
	waitStarted()
	select {
	case <-started:
		t.Fatal("third diagnostic started while two were already active")
	case <-time.After(100 * time.Millisecond):
	}

	queuedCtx, cancelQueued := context.WithCancel(context.Background())
	queued := make(chan error, 1)
	go func() {
		queued <- svc.DiagnoseEndpoint(queuedCtx, string(n.ID), func(EndpointDiagnosticEvent) error { return nil })
	}()
	time.Sleep(50 * time.Millisecond)
	cancelQueued()
	select {
	case err := <-queued:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("queued cancellation error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued diagnostic did not return after cancellation")
	}

	close(release)
	for i := 0; i < 2; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("active diagnostic error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("active diagnostic did not finish")
		}
	}
	if got := atomic.LoadInt32(&maximum); got > 2 {
		t.Fatalf("maximum concurrent diagnostics = %d, want <= 2", got)
	}
}

func TestDiagnoseEndpointDoesNotBlockMutations(t *testing.T) {
	n := testNode(t, "mutation")
	started := make(chan struct{})
	release := make(chan struct{})
	runner := endpointRunnerFunc(func(ctx context.Context, got node.Node, _ func(endpointdiag.Event) error) (endpointdiag.Result, error) {
		close(started)
		select {
		case <-release:
			return endpointdiag.Result{NodeID: got.ID}, nil
		case <-ctx.Done():
			return endpointdiag.Result{NodeID: got.ID, Canceled: true}, ctx.Err()
		}
	})
	svc, _, _ := newEndpointDiagnosticService(t, []node.Node{n}, runner)

	diagnoseDone := make(chan error, 1)
	go func() {
		diagnoseDone <- svc.DiagnoseEndpoint(context.Background(), string(n.ID), func(EndpointDiagnosticEvent) error { return nil })
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not start")
	}

	mutationCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := svc.Connect(mutationCtx); err != nil {
		t.Fatalf("Connect() while diagnostic active error = %v", err)
	}
	close(release)
	select {
	case err := <-diagnoseDone:
		if err != nil {
			t.Fatalf("diagnostic error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not finish")
	}
}

func TestDiagnoseEndpointClientCancellationStopsRunner(t *testing.T) {
	n := testNode(t, "cancel")
	started := make(chan struct{})
	runner := endpointRunnerFunc(func(ctx context.Context, got node.Node, _ func(endpointdiag.Event) error) (endpointdiag.Result, error) {
		close(started)
		<-ctx.Done()
		return endpointdiag.Result{NodeID: got.ID, Canceled: true}, ctx.Err()
	})
	svc, _, _ := newEndpointDiagnosticService(t, []node.Node{n}, runner)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.DiagnoseEndpoint(ctx, string(n.ID), func(EndpointDiagnosticEvent) error { return nil })
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DiagnoseEndpoint() error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not stop after client cancellation")
	}
}

func TestStopCancelsAndWaitsForOwnedDiagnostics(t *testing.T) {
	n := testNode(t, "stop")
	started := make(chan struct{})
	runnerSawCancel := make(chan struct{})
	runner := endpointRunnerFunc(func(ctx context.Context, got node.Node, _ func(endpointdiag.Event) error) (endpointdiag.Result, error) {
		close(started)
		<-ctx.Done()
		close(runnerSawCancel)
		return endpointdiag.Result{NodeID: got.ID, Canceled: true}, ctx.Err()
	})
	store := newFakeStore()
	store.addNode(n)
	coreImpl := fake.New(fake.Config{ID: "fake", Version: "fake-1"})
	cfg := DefaultConfig()
	cfg.SubscriptionTick = time.Hour
	svc, err := New(cfg, Deps{
		Core:                coreImpl,
		Store:               store,
		Subscriptions:       &fakeSubs{store: store},
		Clock:               newFakeClock(time.Unix(1_700_000_000, 0)),
		AutoConnect:         false,
		EndpointDiagnostics: runner,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- svc.DiagnoseEndpoint(context.Background(), string(n.ID), func(EndpointDiagnosticEvent) error { return nil })
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not start")
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.Stop(stopCtx); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	select {
	case <-runnerSawCancel:
	default:
		t.Fatal("Stop() returned before the runner observed cancellation")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DiagnoseEndpoint() error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("diagnostic did not finish after Stop")
	}
}

func TestDiagnoseEndpointFinalSummaryIsAlwaysStreamed(t *testing.T) {
	n := testNode(t, "final")
	cases := []struct {
		name   string
		result endpointdiag.Result
		check  func(*testing.T, EndpointDiagnosticResult)
	}{
		{
			name:   "unavailable curl",
			result: endpointdiag.Result{NodeID: n.ID, Unavailable: true, UnavailableReason: "curl executable not found", Elapsed: time.Millisecond},
			check: func(t *testing.T, final EndpointDiagnosticResult) {
				if !final.Unavailable || final.UnavailableReason == "" {
					t.Fatalf("final = %+v", final)
				}
			},
		},
		{
			name:   "dns error",
			result: endpointdiag.Result{NodeID: n.ID, ResolveErr: "no such host", Elapsed: time.Millisecond},
			check: func(t *testing.T, final EndpointDiagnosticResult) {
				if final.ResolveError != "no such host" {
					t.Fatalf("final = %+v", final)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := endpointRunnerFunc(func(context.Context, node.Node, func(endpointdiag.Event) error) (endpointdiag.Result, error) {
				return tc.result, nil
			})
			svc, _, _ := newEndpointDiagnosticService(t, []node.Node{n}, runner)
			var events []EndpointDiagnosticEvent
			if err := svc.DiagnoseEndpoint(context.Background(), string(n.ID), func(event EndpointDiagnosticEvent) error {
				events = append(events, event)
				return nil
			}); err != nil {
				t.Fatalf("DiagnoseEndpoint() error = %v", err)
			}
			if len(events) != 1 || events[0].Final == nil {
				t.Fatalf("events = %+v, want one final event", events)
			}
			if events[0].NodeID != n.ID || events[0].Final.NodeID != n.ID {
				t.Fatalf("final identity = %+v", events[0])
			}
			tc.check(t, *events[0].Final)
		})
	}
}

func TestDiagnoseEndpointRejectsMissingAndUnknownIDs(t *testing.T) {
	n := testNode(t, "ids")
	var calls int32
	runner := endpointRunnerFunc(func(context.Context, node.Node, func(endpointdiag.Event) error) (endpointdiag.Result, error) {
		atomic.AddInt32(&calls, 1)
		return endpointdiag.Result{}, nil
	})
	svc, _, _ := newEndpointDiagnosticService(t, []node.Node{n}, runner)
	if err := svc.DiagnoseEndpoint(context.Background(), "", func(EndpointDiagnosticEvent) error { return nil }); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("empty id error = %v, want storage.ErrInvalid", err)
	}
	if err := svc.DiagnoseEndpoint(context.Background(), "missing", func(EndpointDiagnosticEvent) error { return nil }); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("unknown id error = %v, want storage.ErrNotFound", err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("runner called %d times for invalid IDs", got)
	}
}

func TestDiagnoseEndpointStaleNodeIdentityStaysBoundToSnapshot(t *testing.T) {
	n := testNode(t, "original")
	replacement := testNode(t, "replacement")
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	runner := endpointRunnerFunc(func(ctx context.Context, got node.Node, emit func(endpointdiag.Event) error) (endpointdiag.Result, error) {
		once.Do(func() { close(started) })
		if err := emit(endpointdiag.Event{NodeID: got.ID, Scheme: endpointdiag.SchemeHTTPS, Stage: endpointdiag.StageTLS, Text: "* TLS handshake"}); err != nil {
			return endpointdiag.Result{}, err
		}
		select {
		case <-release:
			return endpointdiag.Result{NodeID: got.ID, Name: got.Name}, nil
		case <-ctx.Done():
			return endpointdiag.Result{NodeID: got.ID, Name: got.Name, Canceled: true}, ctx.Err()
		}
	})
	svc, _, store := newEndpointDiagnosticService(t, []node.Node{n}, runner)

	var events []EndpointDiagnosticEvent
	done := make(chan error, 1)
	go func() {
		done <- svc.DiagnoseEndpoint(context.Background(), string(n.ID), func(event EndpointDiagnosticEvent) error {
			events = append(events, event)
			return nil
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not start")
	}
	_, _ = store.DeleteNode(context.Background(), n.ID)
	store.addNode(replacement)
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("DiagnoseEndpoint() error = %v", err)
	}
	if len(events) < 2 {
		t.Fatalf("events = %+v", events)
	}
	for _, event := range events {
		if event.NodeID != n.ID {
			t.Fatalf("event bound to %q, want original %q", event.NodeID, n.ID)
		}
		if event.Final != nil && event.Final.NodeID != n.ID {
			t.Fatalf("final bound to %q, want original %q", event.Final.NodeID, n.ID)
		}
	}
	if events[len(events)-1].Final.Name != n.Name {
		t.Fatalf("final name = %q, want %q", events[len(events)-1].Final.Name, n.Name)
	}
}
