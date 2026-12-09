package daemon

import (
	"context"
	"fmt"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/healthcheck"
	"github.com/nrf24l01/kurcl/internal/selector"
)

// Reconfigure applies a new configuration to the running daemon.
//
// It runs on the control-loop goroutine, so it can never interleave with a
// reconcile round. New components are built before any live state is touched: a
// validation or construction failure returns with the daemon unchanged. The
// scheduler is stopped before the swap so no probe goroutine survives it, and
// the replacement core (when supplied) is installed together with the
// components that were built against it.
//
// Reconfigure never starts, stops or reloads the core by itself. Applying a new
// listener or capacity is the reconcile path's job, triggered by the membership
// signal at the end.
func (s *Service) Reconfigure(ctx context.Context, next Config, replacement core.Core) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	next = next.withDefaults()
	if err := next.Validate(); err != nil {
		return fmt.Errorf("daemon: reconfigure: %w", err)
	}

	// Build every replacement before touching live state.
	newCore := s.core
	if replacement != nil {
		newCore = replacement
	}
	checker, err := healthcheck.NewChecker(newCore, next.Health, s.clock)
	if err != nil {
		return fmt.Errorf("daemon: reconfigure health checker: %w", err)
	}
	sel, err := selector.New(next.Selector, selector.Deps{
		Core:     newCore,
		Prober:   checker,
		Verifier: checker,
		Clock:    s.clock,
	})
	if err != nil {
		return fmt.Errorf("daemon: reconfigure selector: %w", err)
	}
	sched, err := healthcheck.NewScheduler(next.Health, checker, healthcheck.ObserverFunc(s.observeCycle), s.clock)
	if err != nil {
		return fmt.Errorf("daemon: reconfigure health scheduler: %w", err)
	}

	return s.submit(ctx, func(runCtx context.Context) {
		// Stop the old scheduler before swapping so it cannot dispatch against
		// the retired checker.
		s.mu.Lock()
		oldSched := s.sched
		running := s.started && !s.stopped
		s.mu.Unlock()
		if oldSched != nil {
			oldSched.Stop()
		}

		s.mu.Lock()
		if replacement != nil {
			s.core = newCore
			s.deps.Core = newCore
		}
		s.checker = checker
		s.sel = sel
		s.sched = sched
		s.mu.Unlock()
		s.setConfig(next)

		if running {
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				if err := sched.Run(runCtx); err != nil && runCtx.Err() == nil {
					s.log.Error("health scheduler stopped", "error", err)
				}
			}()
		}

		// Seed the new scheduler with the current pool and active node, then let
		// the reconcile path apply any listener or capacity change.
		s.mu.Lock()
		eligible := cloneNodes(s.eligible)
		s.mu.Unlock()
		if active, ok := sel.Active(); ok {
			sched.Update(healthcheck.Update{Nodes: eligible, Active: active})
		} else {
			sched.Update(healthcheck.Update{Nodes: eligible})
		}
		s.appendLog(core.LogInfo, "daemon", "configuration reconfigured", map[string]string{
			"listener": next.SOCKS5Address,
		})
		s.signal(signal{kind: signalMembershipChanged})
		s.publishStatus()
	})
}

// CurrentConfig returns the active configuration. It is used by the composition
// layer to compute the next change set and by tests.
func (s *Service) CurrentConfig() Config { return s.config() }
