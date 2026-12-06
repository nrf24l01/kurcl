package daemon

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/internal/storage"
)

// stateCore overrides Status/Reject/Stop of the fake core so disconnect
// fail-closed behavior can be exercised across every defined core state. The
// override is inert until arm() is called, so the service can connect normally
// first.
type stateCore struct {
	*fake.Core
	state     core.State
	statusErr error
	rejectErr error
	stopErr   error

	armed       atomic.Bool
	rejectCalls atomic.Int32
	stopCalls   atomic.Int32
}

func (c *stateCore) arm() { c.armed.Store(true) }

func (c *stateCore) Status(ctx context.Context) (core.Status, error) {
	if !c.armed.Load() {
		return c.Core.Status(ctx)
	}
	if c.statusErr != nil {
		return core.Status{}, c.statusErr
	}
	status, err := c.Core.Status(ctx)
	if err != nil {
		return status, err
	}
	status.State = c.state
	return status, nil
}

func (c *stateCore) Reject(ctx context.Context) error {
	c.rejectCalls.Add(1)
	if c.armed.Load() && c.rejectErr != nil {
		return c.rejectErr
	}
	return c.Core.Reject(ctx)
}

func (c *stateCore) Stop(ctx context.Context) error {
	c.stopCalls.Add(1)
	if c.armed.Load() && c.stopErr != nil {
		return c.stopErr
	}
	return c.Core.Stop(ctx)
}

func TestDisconnectFailClosedAcrossCoreStates(t *testing.T) {
	errUnavailable := core.NewError(core.ErrorKindUnavailable, "reject", nil, "reject unavailable")
	errStop := core.NewError(core.ErrorKindUnavailable, "stop", nil, "stop unavailable")

	type row struct {
		name string
		// statusState is the core.State reported by Status; statusErr overrides.
		statusState core.State
		statusErr   error
		// liveSelection controls whether core.Selected succeeds before Disconnect.
		liveSelection bool
		rejectErr     error
		stopErr       error
		// wantIdle is the expected daemon state after Disconnect (when no error).
		wantIdle    bool
		wantReject  bool
		wantStop    bool
		wantErr     bool
		description string
	}

	rows := []row{
		{
			name: "stopped_is_definitive_no_reject", statusState: core.StateStopped,
			liveSelection: false, wantIdle: true, wantReject: false,
			description: "a genuinely stopped core needs no reject",
		},
		{
			name: "error_with_live_selection_rejects", statusState: core.StateError,
			liveSelection: true, wantIdle: true, wantReject: true,
			description: "StateError does not prove the child stopped; must reject",
		},
		{
			name: "error_reject_fails_stops_core", statusState: core.StateError,
			liveSelection: true, rejectErr: errUnavailable,
			wantIdle: false, wantReject: true, wantStop: true, wantErr: true,
			description: "unverifiable fail-closed must stop the core, not report IDLE",
		},
		{
			name: "error_reject_and_stop_fail_keeps_core_error", statusState: core.StateError,
			liveSelection: true, rejectErr: errUnavailable, stopErr: errStop,
			wantIdle: false, wantReject: true, wantStop: true, wantErr: true,
			description: "reject and stop both failing must never report IDLE",
		},
		{
			name: "starting_with_live_selection_rejects", statusState: core.StateStarting,
			liveSelection: true, wantIdle: true, wantReject: true,
			description: "a starting core may be routing; must reject",
		},
		{
			name: "stopping_with_live_selection_rejects", statusState: core.StateStopping,
			liveSelection: true, wantIdle: true, wantReject: true,
			description: "a stopping core may still route; must reject",
		},
		{
			name: "degraded_with_live_selection_rejects", statusState: core.StateDegraded,
			liveSelection: true, wantIdle: true, wantReject: true,
			description: "a degraded core is routing; must reject",
		},
		{
			name: "status_error_with_live_selection_rejects", statusErr: core.NewError(core.ErrorKindUnavailable, "status", nil, "status unavailable"),
			liveSelection: true, wantIdle: true, wantReject: true,
			description: "unknown status must attempt reject",
		},
		{
			name: "status_error_reject_fails_stops_core", statusErr: core.NewError(core.ErrorKindUnavailable, "status", nil, "status unavailable"),
			liveSelection: true, rejectErr: errUnavailable,
			wantIdle: false, wantReject: true, wantStop: true, wantErr: true,
			description: "unknown status and failed reject must stop the core",
		},
	}

	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			a := testNode(t, "A")
			script := &probeScript{}
			script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
			base := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
			sc := &stateCore{Core: base, state: tc.statusState, statusErr: tc.statusErr,
				rejectErr: tc.rejectErr, stopErr: tc.stopErr}
			store := newFakeStore()
			store.addNode(a)
			subs := &fakeSubs{store: store}
			clock := newFakeClock(time.Unix(1_700_000_000, 0))
			cfg := DefaultConfig()
			cfg.SubscriptionTick = time.Hour
			svc, err := New(cfg, Deps{Core: sc, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: true})
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := svc.Start(ctx); err != nil {
				t.Fatalf("Start() error = %v", err)
			}
			defer svc.Stop(context.Background())
			waitForState(t, svc, StateConnected, 3*time.Second)
			sc.arm()

			// Establish the requested pre-Disconnect selection state. The service
			// connected normally (fake selected == A); for the "not live" case
			// clear the core selection so Selected reports no route.
			if !tc.liveSelection {
				if err := base.Reject(context.Background()); err != nil {
					t.Fatalf("setup Reject() error = %v", err)
				}
			}
			if tc.liveSelection {
				if _, selErr := sc.Selected(context.Background()); selErr != nil {
					t.Fatalf("setup: expected a live selection, got %v", selErr)
				}
			}

			before := sc.rejectCalls.Load()
			status, disconnectErr := svc.Disconnect(context.Background())
			rejects := sc.rejectCalls.Load() - before

			// Invariant (the R-3b counterexample): never report IDLE while the
			// core still has a live production selection.
			if _, selErr := sc.Selected(context.Background()); selErr == nil {
				if status.State == StateIdle {
					t.Fatalf("Disconnect reported IDLE while core.Selected is still live")
				}
			}

			if tc.wantReject && rejects == 0 {
				t.Fatalf("expected a Reject attempt for state %v, got 0", tc.statusState)
			}
			if !tc.wantReject && rejects != 0 {
				t.Fatalf("expected no Reject for a definitively stopped core, got %d", rejects)
			}
			if tc.wantStop && sc.stopCalls.Load() == 0 {
				t.Fatalf("expected a Stop attempt after failed fail-closed")
			}
			if !tc.wantStop && sc.stopCalls.Load() != 0 {
				t.Fatalf("unexpected Stop attempt (%d)", sc.stopCalls.Load())
			}
			if tc.wantIdle {
				if status.State != StateIdle {
					t.Fatalf("state = %s, want IDLE", status.State)
				}
				if disconnectErr != nil {
					t.Fatalf("Disconnect() error = %v, want nil", disconnectErr)
				}
			} else {
				if status.State == StateIdle {
					t.Fatalf("state = IDLE, must not pretend fail-closed")
				}
				if status.State != StateCoreError {
					t.Fatalf("state = %s, want CORE_ERROR", status.State)
				}
				if disconnectErr == nil {
					t.Fatalf("Disconnect() error = nil, want fail-closed error")
				}
			}
			if tc.wantErr && disconnectErr == nil {
				t.Fatalf("expected an error, got nil")
			}
			if !tc.wantErr && disconnectErr != nil {
				t.Fatalf("unexpected error: %v", disconnectErr)
			}

			// Desired disconnect is always persisted, regardless of the outcome.
			persisted, persistErr := store.DesiredConnectivity(context.Background())
			if persistErr != nil {
				t.Fatalf("DesiredConnectivity() error = %v", persistErr)
			}
			if persisted != storage.DesiredDisconnected {
				t.Fatalf("persisted = %q, want disconnected", persisted)
			}
			// The daemon must always clear its own reported selection.
			if status.Selection != nil {
				t.Fatalf("status selection = %+v, want cleared", status.Selection)
			}
		})
	}
}

// Ensure the error type wraps the reject/stop failure so callers can inspect it.
func TestDisconnectFailClosedErrorChain(t *testing.T) {
	a := testNode(t, "A")
	script := &probeScript{}
	script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
	base := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
	rejectErr := core.NewError(core.ErrorKindUnavailable, "reject", nil, "reject unavailable")
	sc := &stateCore{Core: base, state: core.StateError, rejectErr: rejectErr}
	store := newFakeStore()
	store.addNode(a)
	subs := &fakeSubs{store: store}
	clock := newFakeClock(time.Unix(1_700_000_000, 0))
	svc, err := New(DefaultConfig(), Deps{Core: sc, Store: store, Subscriptions: subs, Clock: clock, AutoConnect: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer svc.Stop(context.Background())
	waitForState(t, svc, StateConnected, 3*time.Second)
	sc.arm()

	_, err = svc.Disconnect(context.Background())
	if err == nil {
		t.Fatal("Disconnect() error = nil, want fail-closed error")
	}
	if !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("Disconnect() error = %v, want it to wrap ErrUnavailable", err)
	}
}
