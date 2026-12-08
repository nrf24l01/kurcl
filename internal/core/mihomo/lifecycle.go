package mihomo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/node"
	"github.com/nrf24l01/kurcl/internal/supervisor"
)

const maxBinaryOutput = 8 * 1024

func (c *Core) runtimePath() string { return filepath.Join(c.cfg.RuntimeDir, "runtime.yaml") }
func (c *Core) nextPath() string    { return filepath.Join(c.cfg.RuntimeDir, "runtime.next.yaml") }
func (c *Core) socketPath() string  { return filepath.Join(c.cfg.RuntimeDir, "core.sock") }
func (c *Core) lockPath() string    { return filepath.Join(c.cfg.RuntimeDir, "core.lock") }

// Start implements core.Core. It validates the config, launches the supervised
// Mihomo process, waits for controller and SOCKS readiness, and then forces the
// production route to REJECT so startup is always fail closed.
func (c *Core) Start(ctx context.Context, cfg core.RuntimeConfig) error {
	if err := c.Validate(ctx, cfg); err != nil {
		return err
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()

	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Start", nil, "core is already started")
	}
	c.mu.Unlock()

	if err := ensurePrivateDir(c.cfg.RuntimeDir); err != nil {
		return c.failStart(nil, nil, core.NewError(core.ErrorKindUnavailable, "mihomo.Start", err, "prepare runtime directory"))
	}
	if err := c.ensureVersion(ctx); err != nil {
		return c.failStart(nil, nil, err)
	}
	lockFile, err := acquireLock(c.lockPath())
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.lockFile = lockFile
	c.lockRetained = false
	c.mu.Unlock()
	lockHeld := true
	defer func() {
		if lockHeld && !c.lockWasRetained() {
			releaseLock(lockFile)
		}
	}()

	if err := c.checkStaleControllerSocket(); err != nil {
		return err
	}
	// Defense in depth: a cache.db from a prior run (possibly written when
	// store-selected was enabled) is removed before the new core starts. The
	// rendered config already sets store-selected:false, so pinned v1.19.34
	// ignores cached selections; removing the file also avoids stale state and
	// the backend's 0666 creation mode lingering.
	if err := removeIfExists(filepath.Join(c.cfg.RuntimeDir, "cache.db")); err != nil {
		c.log.Warn("could not remove stale core cache; store-selected is disabled so it is ignored", "error", err)
	}

	_, productionPort, err := loopbackAddress(cfg.Listener.Socks5Address)
	if err != nil {
		return c.failStart(nil, nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.Start", err, "invalid SOCKS listener"))
	}
	listeners, err := c.allocateProbeListeners(cfg.Nodes, productionPort)
	if err != nil {
		return c.failStart(nil, nil, err)
	}
	routing := !cfg.Route.IsZero()
	balanceFile := ""
	providerCommitted := false
	if routing {
		balanceFile = c.nextBalanceProviderPath(cfg.Generation)
		members, memberErr := routeMemberNodes(cfg.Route, cfg.Nodes)
		if memberErr != nil {
			return c.failStart(nil, nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.Start", memberErr, "prepare balance provider"))
		}
		if writeErr := writeBalanceProvider(balanceFile, members); writeErr != nil {
			return c.failStart(nil, nil, core.NewError(core.ErrorKindUnavailable, "mihomo.Start", writeErr, "write balance provider"))
		}
	}
	defer func() {
		if balanceFile != "" && !providerCommitted {
			_ = removeIfExists(balanceFile)
		}
	}()
	data, err := renderRuntime(cfg, c.renderOptions(listeners, balanceFile))
	if err != nil {
		return c.failStart(nil, nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.Start", err, "render runtime config"))
	}
	if err := writePrivateFile(c.nextPath(), data); err != nil {
		return c.failStart(nil, nil, core.NewError(core.ErrorKindUnavailable, "mihomo.Start", err, "write candidate config"))
	}
	c.setRedactorFor(cfg.Nodes)
	if err := c.validateBinary(ctx, c.nextPath()); err != nil {
		return c.failStart(nil, nil, err)
	}
	if err := os.Rename(c.nextPath(), c.runtimePath()); err != nil {
		return c.failStart(nil, nil, core.NewError(core.ErrorKindUnavailable, "mihomo.Start", err, "activate runtime config"))
	}

	api := newAPIClient(c.socketPath(), c.cfg.ControllerSecret, c.cfg.APITimeout)
	c.mu.Lock()
	c.api = api
	c.listeners = listeners
	c.current = cfg.Clone()
	c.mu.Unlock()

	sup, err := supervisor.New(supervisor.Config{
		Name:             "mihomo",
		Path:             c.cfg.BinaryPath,
		Args:             []string{"-d", c.cfg.RuntimeDir, "-f", c.runtimePath()},
		Dir:              c.cfg.RuntimeDir,
		InitialBackoff:   c.cfg.InitialBackoff,
		MaxBackoff:       c.cfg.MaxBackoff,
		BackoffFactor:    c.cfg.BackoffFactor,
		ResetAfter:       c.cfg.ResetAfter,
		StopTimeout:      c.cfg.StopTimeout,
		ReadinessTimeout: minDuration(c.cfg.StartTimeout, 15*time.Second),
		Ready: func(readyCtx context.Context, pid int) error {
			return c.readiness(readyCtx)
		},
		Output: func(line supervisor.OutputLine) {
			if c.log != nil {
				c.log.Debug("mihomo output", "stream", string(line.Stream), "line", line.Line)
			}
		},
		Redact: c.redact,
		Logger: c.log,
	})
	if err != nil {
		return c.failStart(nil, api, core.NewError(core.ErrorKindInvalidConfig, "mihomo.Start", err, "construct supervisor"))
	}

	startCtx, cancel := context.WithTimeout(ctx, c.cfg.StartTimeout)
	defer cancel()
	if err := sup.Start(startCtx); err != nil {
		return c.failStart(sup, api, asCoreError("mihomo.Start", err))
	}

	version, err := api.version(startCtx)
	if err != nil {
		return c.failStart(sup, api, err)
	}
	if err := c.verifyVersion(version); err != nil {
		return c.failStart(sup, api, err)
	}
	if err := verifySOCKSListener(startCtx, cfg.Listener.Socks5Address); err != nil {
		return c.failStart(sup, api, err)
	}
	// The mixed listener also serves an HTTP proxy on the same address; verify
	// that protocol instead of only advertising it.
	if err := verifyHTTPProxyListener(startCtx, cfg.Listener.Socks5Address); err != nil {
		return c.failStart(sup, api, err)
	}
	if err := verifyProbeListeners(startCtx, listeners); err != nil {
		return c.failStart(sup, api, err)
	}
	if err := secureRuntimeFiles(c.socketPath(), c.cfg.RuntimeDir); err != nil {
		return c.failStart(sup, api, core.NewError(core.ErrorKindUnavailable, "mihomo.Start", err, "secure runtime files"))
	}
	if err := confirmReject(startCtx, api); err != nil {
		return c.failStart(sup, api, err)
	}

	now := time.Now()
	c.mu.Lock()
	c.started = true
	c.state = core.StateReady
	c.generation = cfg.Generation
	c.current = cfg.Clone()
	c.listeners = listeners
	c.selected = ""
	c.routingPrepared = routing
	c.route = core.RoutePolicy{}
	c.routeApplied = false
	c.balanceMembers = nil
	c.balanceFile = balanceFile
	c.version = version
	c.since = now
	c.watchFrom = now
	c.lastError = ""
	c.socksVerifiedAt = now
	c.sup = sup
	c.watchCtx, c.watchCancel = context.WithCancel(context.Background())
	watchCtx := c.watchCtx
	c.mu.Unlock()
	lockHeld = false

	go c.consumeSupervisor(watchCtx, sup.Events())
	if routing {
		if err := c.applyRoutePolicyLocked(startCtx, api, cfg.Route); err != nil {
			stopErr := c.failClosedAndStop("initial routing policy apply failed")
			return core.NewError(core.ErrorKindUnavailable, "mihomo.Start",
				errors.Join(err, stopErr),
				"initial routing policy could not be applied; core stopped to guarantee fail-closed behavior")
		}
	}
	providerCommitted = true
	c.emit(core.LifecycleEvent{At: now, Type: core.LifecycleReady, Generation: cfg.Generation})
	c.log.Info("mihomo core ready", "version", version, "pid", sup.PID())
	return nil
}

func (c *Core) failStart(sup *supervisor.Supervisor, api *apiClient, err error) error {
	var stopErr error
	if sup != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), c.cfg.StopTimeout+2*time.Second)
		stopErr = sup.Stop(stopCtx)
		cancel()
	}
	if api != nil {
		api.closeIdle()
	}
	return c.finishFailedStart(sup, api, stopErr, err)
}

// finishFailedStart records a failed start. When child termination was not
// confirmed it keeps the runtime lock and controller socket so a second core
// cannot take over a still-live child.
func (c *Core) finishFailedStart(sup *supervisor.Supervisor, api *apiClient, stopErr, cause error) error {
	c.mu.Lock()
	c.sup = nil
	c.api = nil
	c.listeners = nil
	c.current = core.RuntimeConfig{}
	c.routingPrepared = false
	c.route = core.RoutePolicy{}
	c.routeApplied = false
	c.balanceMembers = nil
	c.version = ""
	c.started = false
	c.state = core.StateError
	if stopErr != nil {
		c.sup = sup
		c.api = api
		c.lockRetained = true
		c.lastError = c.redactLocked("start failed and child termination was not confirmed: " + stopErr.Error())
	} else {
		c.lockFile = nil
		c.lockRetained = false
		if cause != nil {
			c.lastError = c.redactLocked(cause.Error())
		} else {
			c.lastError = ""
		}
	}
	c.mu.Unlock()
	if stopErr == nil && (sup != nil || api != nil) {
		_ = removeIfExists(c.socketPath())
	}
	if stopErr != nil {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Start",
			errors.Join(cause, stopErr), "start failed and child termination was not confirmed; runtime lock retained")
	}
	return cause
}

func (c *Core) lockWasRetained() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lockRetained
}

// Stop implements core.Core. It is idempotent.
func (c *Core) Stop(ctx context.Context) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()

	c.mu.Lock()
	if !c.started {
		sup := c.sup
		api := c.api
		lockFile := c.lockFile
		retained := c.lockRetained
		c.mu.Unlock()
		if sup == nil && api == nil && lockFile == nil && !retained {
			return nil
		}
		// A failed Start may have retained the runtime lock/socket because the
		// child was not confirmed dead. Stop must still attempt to confirm
		// termination and only release ownership once it is proven, rather than
		// leaving the lock permanently held for the process lifetime.
		var stopErr error
		if sup != nil {
			stopCtx, cancelStop := context.WithTimeout(context.Background(), c.cfg.StopTimeout+3*time.Second)
			stopErr = sup.Stop(stopCtx)
			cancelStop()
		}
		if api != nil {
			api.closeIdle()
		}
		if stopErr != nil {
			c.mu.Lock()
			c.state = core.StateError
			c.lastError = c.redactLocked("retained start failure: child termination still unconfirmed: " + stopErr.Error())
			c.mu.Unlock()
			return asCoreError("mihomo.Stop", stopErr)
		}
		releaseLock(lockFile)
		_ = removeIfExists(c.socketPath())
		c.mu.Lock()
		c.sup = nil
		c.api = nil
		c.lockFile = nil
		c.lockRetained = false
		c.state = core.StateStopped
		c.selected = ""
		c.lastError = ""
		c.current = core.RuntimeConfig{}
		c.listeners = nil
		c.routingPrepared = false
		c.route = core.RoutePolicy{}
		c.routeApplied = false
		c.balanceMembers = nil
		balanceFile := c.balanceFile
		c.balanceFile = ""
		c.version = ""
		c.since = time.Now()
		watchers := c.takeWatchersLocked()
		c.mu.Unlock()
		_ = removeIfExists(balanceFile)
		for channel := range watchers {
			close(channel)
		}
		c.log.Info("mihomo retained runtime released after confirmed child exit")
		return nil
	}
	c.state = core.StateStopping
	sup := c.sup
	cancel := c.watchCancel
	api := c.api
	lockFile := c.lockFile
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var stopErr error
	if sup != nil {
		stopCtx, cancelStop := context.WithTimeout(context.Background(), c.cfg.StopTimeout+3*time.Second)
		stopErr = sup.Stop(stopCtx)
		cancelStop()
	}
	if api != nil {
		api.closeIdle()
	}
	if stopErr != nil {
		c.mu.Lock()
		c.state = core.StateError
		c.selected = ""
		c.lastError = c.redactLocked("stop did not confirm child termination: " + stopErr.Error())
		generation := c.generation
		c.mu.Unlock()
		c.emit(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleError, Generation: generation,
			Message: "stop failed; runtime lock retained"})
		return asCoreError("mihomo.Stop", stopErr)
	}
	releaseLock(lockFile)
	_ = removeIfExists(c.socketPath())

	c.mu.Lock()
	c.started = false
	c.state = core.StateStopped
	c.selected = ""
	c.sup = nil
	c.api = nil
	c.lockFile = nil
	c.current = core.RuntimeConfig{}
	c.listeners = nil
	c.routingPrepared = false
	c.route = core.RoutePolicy{}
	c.routeApplied = false
	c.balanceMembers = nil
	balanceFile := c.balanceFile
	c.balanceFile = ""
	c.version = ""
	c.since = time.Now()
	c.lastError = ""
	watchers := c.takeWatchersLocked()
	c.mu.Unlock()
	_ = removeIfExists(balanceFile)
	for ch := range watchers {
		close(ch)
	}
	c.log.Info("mihomo core stopped")
	return nil
}

// Reload implements core.Core. It validates a candidate, applies it with
// force=false for node-only changes, verifies the controller, listener and
// selected proxy, and rolls back best-effort on failure.
func (c *Core) Reload(ctx context.Context, cfg core.RuntimeConfig) error {
	if err := c.Validate(ctx, cfg); err != nil {
		return err
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()

	c.mu.Lock()
	if !c.started || !c.state.Ready() {
		c.mu.Unlock()
		return core.NewError(core.ErrorKindNotReady, "mihomo.Reload", nil, "core is not ready")
	}
	api := c.api
	prev := c.current.Clone()
	prevListeners := cloneListeners(c.listeners)
	prevSelected := c.selected
	currentGeneration := c.generation
	prevBalanceFile := c.balanceFile
	prevRoute := c.route.Clone()
	prevRouteApplied := c.routeApplied
	prevPrepared := c.routingPrepared
	prevMembers := append([]node.ID(nil), c.balanceMembers...)
	c.mu.Unlock()

	if cfg.Generation < currentGeneration {
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Reload", nil,
			fmt.Sprintf("stale generation %d is older than active generation %d", cfg.Generation, currentGeneration))
	}
	// Routing generations are monotonic only when both sides carry a
	// generation. A zero generation means "unversioned" (for example an
	// explicit sticky policy) and is intentionally not compared; callers that
	// version policies must always supply a nonzero generation.
	if !cfg.Route.IsZero() && prevRouteApplied && prevRoute.Generation != 0 && cfg.Route.Generation != 0 {
		next := cfg.Route.Normalized()
		prevPolicy := prevRoute.Normalized()
		if next.Generation < prevPolicy.Generation {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Reload", nil,
				fmt.Sprintf("stale routing policy generation %d is older than applied generation %d",
					next.Generation, prevPolicy.Generation))
		}
		if next.Generation == prevPolicy.Generation && !sameRoutePolicy(next, prevPolicy) {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Reload", nil,
				fmt.Sprintf("conflicting routing policy for generation %d", next.Generation))
		}
	}
	// Keep both the active and candidate credentials redacted through
	// validation, apply and any rollback.
	c.setRedactorFor(prev.Nodes, cfg.Nodes)

	_, productionPort, err := loopbackAddress(cfg.Listener.Socks5Address)
	if err != nil {
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Reload", err, "invalid SOCKS listener")
	}
	listeners, err := c.allocateProbeListeners(cfg.Nodes, productionPort)
	if err != nil {
		return err
	}
	routing := !cfg.Route.IsZero()
	balanceFile := ""
	keepBalanceFile := false
	if routing {
		balanceFile = c.nextBalanceProviderPath(cfg.Generation)
		members, memberErr := routeMemberNodes(cfg.Route, cfg.Nodes)
		if memberErr != nil {
			return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Reload", memberErr, "prepare balance provider")
		}
		if writeErr := writeBalanceProvider(balanceFile, members); writeErr != nil {
			return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload", writeErr, "write balance provider")
		}
	}
	defer func() {
		if balanceFile != "" && balanceFile != prevBalanceFile && !keepBalanceFile {
			_ = removeIfExists(balanceFile)
		}
	}()
	data, err := renderRuntime(cfg, c.renderOptions(listeners, balanceFile))
	if err != nil {
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Reload", err, "render candidate config")
	}
	if err := writePrivateFile(c.nextPath(), data); err != nil {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload", err, "write candidate config")
	}
	if err := c.validateBinary(ctx, c.nextPath()); err != nil {
		return err
	}

	selectedValid := !routing && prevSelected != "" && containsNode(cfg.Nodes, prevSelected)
	if !selectedValid {
		if err := confirmReject(ctx, api); err != nil {
			stopErr := c.failClosedAndStop("reload pre-apply reject failed")
			return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload",
				errors.Join(err, stopErr),
				"reload pre-apply reject failed; core stopped")
		}
	}
	force := cfg.Listener.Socks5Address != prev.Listener.Socks5Address
	if err := api.reloadConfig(ctx, c.nextPath(), force); err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected,
			prevBalanceFile, prevRoute, prevRouteApplied, prevPrepared, prevMembers, err)
	}
	// The candidate runtime config is now live, but the previous runtime file
	// is intentionally left untouched until every verification, including the
	// routing policy, succeeds. A later failure can therefore reload the exact
	// previous bytes instead of committing a config the caller was told failed.
	rollbackCandidate := func(cause error) error {
		rollbackErr := c.rollback(ctx, api, prev, prevListeners, prevSelected,
			prevBalanceFile, prevRoute, prevRouteApplied, prevPrepared, prevMembers, cause)
		c.mu.Lock()
		restored := c.state.Ready()
		c.mu.Unlock()
		if !restored {
			// The previous config could not be restored. Keep the candidate
			// provider file because the running process may still reference it.
			keepBalanceFile = balanceFile != ""
		}
		return rollbackErr
	}

	version, err := api.version(ctx)
	if err != nil {
		return rollbackCandidate(err)
	}
	if err := c.verifyVersion(version); err != nil {
		stopErr := c.failClosedAndStop("reload detected an unsupported Mihomo version")
		return core.NewError(core.ErrorKindUnsupported, "mihomo.Reload",
			errors.Join(err, stopErr),
			"reload detected an unsupported Mihomo version; core stopped")
	}
	if err := verifySOCKSListenerHandshake(ctx, cfg.Listener.Socks5Address); err != nil {
		return rollbackCandidate(err)
	}
	if err := verifyProbeListeners(ctx, listeners); err != nil {
		return rollbackCandidate(err)
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		return rollbackCandidate(err)
	}
	if info.Now != RejectProxy && !containsProxyName(cfg.Nodes, info.Now) {
		if err := confirmReject(ctx, api); err != nil {
			return rollbackCandidate(err)
		}
	}
	if selectedValid {
		want := proxyName(prevSelected)
		if info.Now != want {
			if err := api.selectProxy(ctx, SelectGroup, want); err != nil {
				return rollbackCandidate(err)
			}
			confirmed, confirmErr := api.group(ctx, SelectGroup)
			if confirmErr != nil || confirmed.Now != want {
				if confirmErr == nil {
					confirmErr = fmt.Errorf("reload selection confirmation mismatch: got %q, want %q", confirmed.Now, want)
				}
				return rollbackCandidate(confirmErr)
			}
		}
	} else if err := confirmReject(ctx, api); err != nil {
		return rollbackCandidate(err)
	}

	// Apply and verify the routing policy while the previous runtime file is
	// still intact. Nothing is committed until the live policy is confirmed.
	if routing {
		if err := c.rejectForApply(ctx, api, "mihomo.Reload"); err != nil {
			c.mu.Lock()
			running := c.started && c.state.Ready()
			c.mu.Unlock()
			if !running {
				// rejectForApply already stopped the core to stay fail-closed.
				return err
			}
			return rollbackCandidate(err)
		}
		if err := c.applyPolicyLive(ctx, api, cfg.Route.Normalized(), cfg.Nodes, balanceFile); err != nil {
			return rollbackCandidate(err)
		}
	}

	if err := os.Rename(c.nextPath(), c.runtimePath()); err != nil {
		return rollbackCandidate(err)
	}

	now := time.Now()
	c.mu.Lock()
	c.current = cfg.Clone()
	c.listeners = listeners
	c.generation = cfg.Generation
	c.routingPrepared = routing
	if routing {
		policy := cfg.Route.Normalized()
		c.route = policy.Clone()
		c.routeApplied = true
		if policy.Mode == core.RouteModeRoundRobin {
			c.balanceMembers = append([]node.ID(nil), policy.Members...)
		} else {
			c.balanceMembers = nil
		}
		if policy.Mode == core.RouteModeSingle {
			c.selected = policy.PinnedID
		} else {
			c.selected = ""
		}
	} else {
		c.route = core.RoutePolicy{}
		c.routeApplied = false
		c.balanceMembers = nil
		if selectedValid {
			c.selected = prevSelected
		} else {
			c.selected = ""
		}
	}
	c.balanceFile = balanceFile
	c.version = version
	c.state = core.StateReady
	c.since = now
	c.lastError = ""
	c.socksVerifiedAt = now
	c.mu.Unlock()
	c.setRedactorFor(cfg.Nodes)
	keepBalanceFile = balanceFile != ""
	if prevBalanceFile != "" && prevBalanceFile != balanceFile {
		_ = removeIfExists(prevBalanceFile)
	}
	c.emit(core.LifecycleEvent{At: now, Type: core.LifecycleReloaded, Generation: cfg.Generation})
	c.log.Info("mihomo config reloaded", "generation", cfg.Generation)
	return nil
}

func (c *Core) rollback(
	ctx context.Context,
	api *apiClient,
	prev core.RuntimeConfig,
	prevListeners map[node.ID]probeListener,
	prevSelected node.ID,
	prevBalanceFile string,
	prevRoute core.RoutePolicy,
	prevRouteApplied, prevPrepared bool,
	prevMembers []node.ID,
	cause error,
) error {
	rollbackCtx, cancel := context.WithTimeout(context.Background(), c.cfg.StartTimeout)
	defer cancel()
	_ = ctx
	restored := false
	if fileExists(c.runtimePath()) {
		if err := api.reloadConfig(rollbackCtx, c.runtimePath(), true); err == nil {
			if version, err := api.version(rollbackCtx); err == nil && c.verifyVersion(version) == nil {
				if err := verifySOCKSListenerHandshake(rollbackCtx, prev.Listener.Socks5Address); err == nil {
					restored = true
				}
			}
		}
	}
	if restored {
		restored = restorePreviousRoute(rollbackCtx, api, prevSelected, prevRoute, prevRouteApplied, prevMembers)
	}
	if restored {
		selected := prevSelected
		if prevRouteApplied {
			switch prevRoute.Mode {
			case core.RouteModeSingle:
				selected = prevRoute.PinnedID
			default:
				selected = ""
			}
		}
		c.mu.Lock()
		c.current = prev
		c.listeners = prevListeners
		c.selected = selected
		c.routingPrepared = prevPrepared
		c.route = prevRoute.Clone()
		c.routeApplied = prevRouteApplied
		c.balanceMembers = append([]node.ID(nil), prevMembers...)
		c.balanceFile = prevBalanceFile
		c.state = core.StateReady
		c.lastError = c.redactLocked("reload failed and was rolled back: " + cause.Error())
		c.since = time.Now()
		c.mu.Unlock()
		c.setRedactorFor(prev.Nodes)
		c.emit(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleDegraded, Message: "reload rolled back"})
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload", cause, "reload failed; previous config restored")
	}

	if err := confirmReject(rollbackCtx, api); err != nil {
		stopErr := c.failClosedAndStop("reload rollback final reject failed")
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload",
			errors.Join(cause, err, stopErr),
			"reload and rollback failed; final reject failed and the core was stopped")
	}
	c.mu.Lock()
	c.selected = ""
	c.route = core.RoutePolicy{}
	c.routeApplied = false
	c.balanceMembers = nil
	c.state = core.StateError
	c.lastError = c.redactLocked("reload failed and rollback failed: " + cause.Error())
	c.since = time.Now()
	c.mu.Unlock()
	c.emit(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleError, Message: "reload and rollback failed"})
	return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload", cause, "reload failed and rollback failed; production rejected")
}

// failClosedAndStop stops the supervised core and only releases the runtime
// lock after the child is confirmed stopped. It is called while opMu is held.
func (c *Core) failClosedAndStop(reason string) error {
	c.mu.Lock()
	sup := c.sup
	api := c.api
	lockFile := c.lockFile
	cancel := c.watchCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	var stopErr error
	if sup != nil {
		stopCtx, cancelStop := context.WithTimeout(context.Background(), c.cfg.StopTimeout+3*time.Second)
		stopErr = sup.Stop(stopCtx)
		cancelStop()
	}
	if api != nil {
		api.closeIdle()
	}
	if stopErr == nil {
		releaseLock(lockFile)
		_ = removeIfExists(c.socketPath())
	}
	c.mu.Lock()
	c.state = core.StateError
	c.selected = ""
	c.lastError = c.redactLocked("fail-closed stop: " + reason)
	balanceFile := ""
	if stopErr == nil {
		c.started = false
		c.sup = nil
		c.api = nil
		c.lockFile = nil
		c.version = ""
		c.current = core.RuntimeConfig{}
		c.listeners = nil
		c.routingPrepared = false
		c.route = core.RoutePolicy{}
		c.routeApplied = false
		c.balanceMembers = nil
		balanceFile = c.balanceFile
		c.balanceFile = ""
	}
	watchers := c.takeWatchersLocked()
	c.mu.Unlock()
	_ = removeIfExists(balanceFile)
	for channel := range watchers {
		close(channel)
	}
	if stopErr != nil {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.failClosed", stopErr,
			"core termination was not confirmed; runtime lock retained")
	}
	return nil
}

func (c *Core) checkStaleControllerSocket() error {
	socket := c.socketPath()
	if !fileExists(socket) {
		return nil
	}
	conn, err := net.DialTimeout("unix", socket, 500*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Start", nil,
			"controller socket is live (possibly another Mihomo); refusing to unlink it")
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		if removeErr := removeIfExists(socket); removeErr != nil {
			return core.NewError(core.ErrorKindUnavailable, "mihomo.Start", removeErr, "remove stale controller socket")
		}
		return nil
	}
	return core.NewError(core.ErrorKindUnavailable, "mihomo.Start", err,
		"controller socket state is unknown; refusing to unlink it")
}

func (c *Core) renderOptions(listeners map[node.ID]probeListener, balanceProviderPath string) renderOptions {
	return renderOptions{
		ControllerSocket:    c.socketPath(),
		Secret:              c.cfg.ControllerSecret,
		ProbeListeners:      listeners,
		BalanceProviderPath: balanceProviderPath,
		LogLevel:            c.cfg.LogLevel,
	}
}

func (c *Core) readiness(ctx context.Context) error {
	c.mu.Lock()
	api := c.api
	listeners := cloneListeners(c.listeners)
	socksAddress := c.current.Listener.Socks5Address
	c.mu.Unlock()
	if api == nil {
		return errors.New("controller client is not initialized")
	}
	if socksAddress == "" {
		return errors.New("current runtime has no SOCKS listener")
	}
	var lastErr error
	for {
		lastErr = c.readinessOnce(ctx, api, socksAddress, listeners)
		if lastErr == nil {
			return nil
		}
		c.log.Debug("mihomo readiness attempt failed", "error", lastErr)
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *Core) readinessOnce(ctx context.Context, api *apiClient, socksAddress string, listeners map[node.ID]probeListener) error {
	version, err := api.version(ctx)
	if err != nil {
		return err
	}
	if err := c.verifyVersion(version); err != nil {
		return err
	}
	// Mihomo recreates the Unix socket with 0666 on every spawn. Re-tighten it
	// before any readiness success is reported.
	if err := secureRuntimeFiles(c.socketPath(), c.cfg.RuntimeDir); err != nil {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.readiness", err, "secure runtime files")
	}
	// A restarted process may restore a cached selection from cache.db. Force
	// the fail-closed route before probing listeners or reporting readiness.
	if err := confirmReject(ctx, api); err != nil {
		return err
	}
	if err := verifySOCKSListener(ctx, socksAddress); err != nil {
		return err
	}
	return verifyProbeListeners(ctx, listeners)
}

func (c *Core) validateBinary(ctx context.Context, path string) error {
	validateCtx, cancel := context.WithTimeout(ctx, minDuration(c.cfg.StartTimeout, 20*time.Second))
	defer cancel()
	command := exec.CommandContext(validateCtx, c.cfg.BinaryPath, "-t", "-d", c.cfg.RuntimeDir, "-f", path)
	command.Dir = c.cfg.RuntimeDir
	output, err := command.CombinedOutput()
	if validateCtx.Err() != nil {
		return core.NewError(core.ErrorKindTimeout, "mihomo.ValidateBinary", validateCtx.Err(), "config validation timed out")
	}
	if err != nil {
		message := strings.TrimSpace(c.redact(string(output)))
		if len(message) > maxBinaryOutput {
			message = message[:maxBinaryOutput]
		}
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.ValidateBinary", err,
			fmt.Sprintf("mihomo -t rejected the config: %s", message))
	}
	return nil
}

func confirmReject(ctx context.Context, api *apiClient) error {
	if err := api.selectProxy(ctx, SelectGroup, RejectProxy); err != nil {
		return err
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		return err
	}
	if info.Now != RejectProxy {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Reject", nil,
			fmt.Sprintf("reject confirmation mismatch: got %q", info.Now))
	}
	return nil
}

func acquireLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, core.NewError(core.ErrorKindUnavailable, "mihomo.lock", err, "open lock file")
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, core.NewError(core.ErrorKindUnavailable, "mihomo.lock", err,
			"another core instance holds the runtime lock")
	}
	_ = file.Truncate(0)
	_, _ = fmt.Fprintf(file, "%d\n", os.Getpid())
	return file, nil
}

func releaseLock(file *os.File) {
	if file == nil {
		return
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	_ = file.Close()
}

func cloneListeners(input map[node.ID]probeListener) map[node.ID]probeListener {
	if input == nil {
		return nil
	}
	clone := make(map[node.ID]probeListener, len(input))
	for id, listener := range input {
		clone[id] = listener
	}
	return clone
}

func minDuration(a, b time.Duration) time.Duration {
	if a <= 0 {
		return b
	}
	if b <= 0 || a < b {
		return a
	}
	return b
}

func (c *Core) redact(line string) string {
	c.mu.Lock()
	redactor := c.redactor
	c.mu.Unlock()
	if redactor == nil {
		return line
	}
	return redactor(line)
}

func (c *Core) redactLocked(line string) string {
	if c.redactor == nil {
		return line
	}
	return c.redactor(line)
}
