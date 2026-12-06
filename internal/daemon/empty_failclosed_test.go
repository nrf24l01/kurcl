package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
)

// R-7b: failClosedEmpty (the empty-pool / all-incompatible path) must fail
// production closed for every core state except a definitively stopped core. The
// old code gated Invalidate on status.State.Ready(), so a Status error or
// Error/Starting/Stopping state skipped Reject and reported NO_AVAILABLE_NODES
// while the core kept routing to the last (now disabled) node.
func TestFailClosedEmptyAcrossCoreStates(t *testing.T) {
	errUnavailable := core.NewError(core.ErrorKindUnavailable, "op", nil, "unavailable")

	type row struct {
		name        string
		state       core.State
		statusErr   error
		live        bool // core has a live production selection before the event
		rejectErr   error
		stopErr     error
		wantReject  bool
		wantStop    bool
		wantState   State
		wantErr     bool
		description string
	}

	rows := []row{
		{
			name: "stopped_definitive_no_reject", state: core.StateStopped, live: false,
			wantReject: false, wantState: StateNoAvailableNodes,
			description: "a genuinely stopped core reports NO_AVAILABLE without reject",
		},
		{
			name: "ready_rejects", state: core.StateReady, live: true,
			wantReject: true, wantState: StateNoAvailableNodes,
		},
		{
			name: "error_rejects", state: core.StateError, live: true,
			wantReject: true, wantState: StateNoAvailableNodes,
			description: "StateError is not proof of a stopped core; must reject",
		},
		{
			name: "starting_rejects", state: core.StateStarting, live: true,
			wantReject: true, wantState: StateNoAvailableNodes,
		},
		{
			name: "stopping_rejects", state: core.StateStopping, live: true,
			wantReject: true, wantState: StateNoAvailableNodes,
		},
		{
			name: "degraded_rejects", state: core.StateDegraded, live: true,
			wantReject: true, wantState: StateNoAvailableNodes,
		},
		{
			name: "status_error_rejects", statusErr: errUnavailable, live: true,
			wantReject: true, wantState: StateNoAvailableNodes,
		},
		{
			name: "error_reject_fails_stops_core", state: core.StateError, live: true,
			rejectErr: errUnavailable, wantReject: true, wantStop: true,
			wantState: StateCoreError, wantErr: true,
			description: "unverifiable fail-closed must be CORE_ERROR, never NO_AVAILABLE",
		},
		{
			name: "status_error_reject_fails_stops_core", statusErr: errUnavailable, live: true,
			rejectErr: errUnavailable, wantReject: true, wantStop: true,
			wantState: StateCoreError, wantErr: true,
		},
		{
			name: "error_reject_and_stop_fail_keeps_core_error", state: core.StateError, live: true,
			rejectErr: errUnavailable, stopErr: errUnavailable, wantReject: true, wantStop: true,
			wantState: StateCoreError, wantErr: true,
			description: "reject and stop both failing must never report NO_AVAILABLE",
		},
	}

	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			a := testNode(t, "A")
			script := &probeScript{}
			script.set(func(req core.ProbeRequest) core.ProbeResult { return probeSuccess(req, 5*time.Millisecond) })
			base := fake.New(fake.Config{ID: "fake", Version: "fake-1", Probe: script.probe})
			sc := &stateCore{Core: base, state: tc.state, statusErr: tc.statusErr,
				rejectErr: tc.rejectErr, stopErr: tc.stopErr}
			store := newFakeStore()
			store.addNode(a)
			subs := &fakeSubs{store: store}
			clock := newFakeClock(time.Unix(1_700_000_000, 0))
			cfg := DefaultConfig()
			cfg.SubscriptionTick = time.Hour
			cfg.Selector.SelectionTimeout = 200 * time.Millisecond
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

			// Prepare the pre-event selection: dead for the definitive-stop row,
			// live otherwise.
			if !tc.live {
				if err := base.Reject(context.Background()); err != nil {
					t.Fatalf("setup Reject() error = %v", err)
				}
			}
			sc.arm()
			beforeReject := sc.rejectCalls.Load()
			beforeStop := sc.stopCalls.Load()

			// Disable the last node and trigger membership reconciliation: the
			// effective pool is now empty, reaching failClosedEmpty.
			if err := store.SetNodeEnabled(context.Background(), a.ID, false); err != nil {
				t.Fatalf("SetNodeEnabled() error = %v", err)
			}
			svc.NotifyPoolChanged()

			// Wait for the reconcile to settle.
			waitUntil(t, 3*time.Second, func() bool {
				st, _ := svc.Status(context.Background())
				if tc.wantErr {
					return st.State == StateCoreError
				}
				return st.State == StateNoAvailableNodes
			})

			status, _ := svc.Status(context.Background())
			rejects := sc.rejectCalls.Load() - beforeReject
			stops := sc.stopCalls.Load() - beforeStop

			if tc.wantReject && rejects == 0 {
				t.Fatalf("expected a Reject attempt for state %v (statusErr=%v), got 0", tc.state, tc.statusErr)
			}
			if !tc.wantReject && rejects != 0 {
				t.Fatalf("expected no Reject for a definitively stopped core, got %d", rejects)
			}
			if tc.wantStop && stops == 0 {
				t.Fatalf("expected a Stop attempt after failed fail-closed")
			}
			if status.State != tc.wantState {
				t.Fatalf("state = %s, want %s (err=%s)", status.State, tc.wantState, status.LastError)
			}
			if tc.wantErr && status.State == StateNoAvailableNodes {
				t.Fatalf("unverifiable fail-closed reported NO_AVAILABLE_NODES")
			}
			// Invariant: never NO_AVAILABLE/IDLE while a live route remains, unless
			// the state is a definitively stopped core (which is treated as closed).
			if _, selErr := sc.Selected(context.Background()); selErr == nil {
				if status.State == StateNoAvailableNodes || status.State == StateIdle {
					if !(tc.statusErr == nil && tc.state == core.StateStopped) {
						t.Fatalf("reported %s while core.Selected is still live", status.State)
					}
				}
			}
			if status.Selection != nil {
				t.Fatalf("status selection = %+v, want cleared", status.Selection)
			}
		})
	}
}
