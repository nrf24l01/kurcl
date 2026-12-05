package mihomo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/supervisor"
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
	lockFile, err := acquireLock(c.lockPath())
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.lockFile = lockFile
	c.mu.Unlock()
	lockHeld := true
	defer func() {
		if lockHeld {
			releaseLock(lockFile)
		}
	}()

	if fileExists(c.socketPath()) {
		check := newAPIClient(c.socketPath(), c.cfg.ControllerSecret, 2*time.Second)
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, checkErr := check.version(checkCtx)
		cancel()
		check.closeIdle()
		if checkErr == nil {
			return core.NewError(core.ErrorKindUnavailable, "mihomo.Start", nil,
				"another core instance already owns the controller socket")
		}
		_ = removeIfExists(c.socketPath())
	}

	listeners, err := c.allocateProbeListeners(cfg.Nodes)
	if err != nil {
		return c.failStart(nil, nil, err)
	}
	data, err := renderRuntime(cfg, c.renderOptions(listeners))
	if err != nil {
		return c.failStart(nil, nil, core.NewError(core.ErrorKindInvalidConfig, "mihomo.Start", err, "render runtime config"))
	}
	if err := writePrivateFile(c.nextPath(), data); err != nil {
		return c.failStart(nil, nil, core.NewError(core.ErrorKindUnavailable, "mihomo.Start", err, "write candidate config"))
	}
	redactor := newRedactor(cfg.Nodes, c.cfg.ControllerSecret)
	c.mu.Lock()
	c.redactor = redactor
	c.mu.Unlock()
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
			return c.readiness(readyCtx, cfg.Listener.Socks5Address)
		},
		Output: func(line supervisor.OutputLine) {
			if c.log != nil {
				c.log.Debug("mihomo output", "stream", string(line.Stream), "line", line.Line)
			}
		},
		Redact: func(line string) string {
			if redactor == nil {
				return line
			}
			return redactor(line)
		},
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
	if err := verifySOCKSListener(startCtx, cfg.Listener.Socks5Address); err != nil {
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
	c.emit(core.LifecycleEvent{At: now, Type: core.LifecycleReady, Generation: cfg.Generation})
	c.log.Info("mihomo core ready", "version", version, "pid", sup.PID())
	return nil
}

func (c *Core) failStart(sup *supervisor.Supervisor, api *apiClient, err error) error {
	if sup != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), c.cfg.StopTimeout+2*time.Second)
		_ = sup.Stop(stopCtx)
		cancel()
	}
	if api != nil {
		api.closeIdle()
	}
	_ = removeIfExists(c.socketPath())
	c.mu.Lock()
	c.sup = nil
	c.api = nil
	c.lockFile = nil
	c.listeners = nil
	c.started = false
	c.state = core.StateError
	c.lastError = c.redactLocked(err.Error())
	c.mu.Unlock()
	return err
}

// Stop implements core.Core. It is idempotent.
func (c *Core) Stop(ctx context.Context) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()

	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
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
	c.version = ""
	c.since = time.Now()
	c.lastError = ""
	watchers := c.takeWatchersLocked()
	c.mu.Unlock()
	for ch := range watchers {
		close(ch)
	}
	c.log.Info("mihomo core stopped")
	if stopErr != nil && !errors.Is(stopErr, context.Canceled) {
		return asCoreError("mihomo.Stop", stopErr)
	}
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
	c.mu.Unlock()

	listeners, err := c.allocateProbeListeners(cfg.Nodes)
	if err != nil {
		return err
	}
	data, err := renderRuntime(cfg, c.renderOptions(listeners))
	if err != nil {
		return core.NewError(core.ErrorKindInvalidConfig, "mihomo.Reload", err, "render candidate config")
	}
	if err := writePrivateFile(c.nextPath(), data); err != nil {
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload", err, "write candidate config")
	}
	if err := c.validateBinary(ctx, c.nextPath()); err != nil {
		return err
	}

	selectedValid := prevSelected != "" && containsNode(cfg.Nodes, prevSelected)
	if !selectedValid {
		if err := confirmReject(ctx, api); err != nil {
			return err
		}
	}
	force := cfg.Listener.Socks5Address != prev.Listener.Socks5Address
	if err := api.reloadConfig(ctx, c.nextPath(), force); err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
	}

	version, err := api.version(ctx)
	if err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
	}
	if err := verifySOCKSListenerHandshake(ctx, cfg.Listener.Socks5Address); err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
	}
	if err := verifyProbeListeners(ctx, listeners); err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
	}
	info, err := api.group(ctx, SelectGroup)
	if err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
	}
	if info.Now != RejectProxy && !containsProxyName(cfg.Nodes, info.Now) {
		if err := confirmReject(ctx, api); err != nil {
			return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
		}
	}
	if selectedValid {
		want := proxyName(prevSelected)
		if info.Now != want {
			if err := api.selectProxy(ctx, SelectGroup, want); err != nil {
				return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
			}
			confirmed, confirmErr := api.group(ctx, SelectGroup)
			if confirmErr != nil || confirmed.Now != want {
				return c.rollback(ctx, api, prev, prevListeners, prevSelected, confirmErr)
			}
		}
	} else if err := confirmReject(ctx, api); err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
	}

	if err := os.Rename(c.nextPath(), c.runtimePath()); err != nil {
		return c.rollback(ctx, api, prev, prevListeners, prevSelected, err)
	}

	now := time.Now()
	c.mu.Lock()
	c.current = cfg.Clone()
	c.listeners = listeners
	c.generation = cfg.Generation
	if selectedValid {
		c.selected = prevSelected
	} else {
		c.selected = ""
	}
	c.version = version
	c.state = core.StateReady
	c.since = now
	c.lastError = ""
	c.socksVerifiedAt = now
	c.mu.Unlock()
	c.emit(core.LifecycleEvent{At: now, Type: core.LifecycleReloaded, Generation: cfg.Generation})
	c.log.Info("mihomo config reloaded", "generation", cfg.Generation)
	return nil
}

func (c *Core) rollback(ctx context.Context, api *apiClient, prev core.RuntimeConfig, prevListeners map[node.ID]probeListener, prevSelected node.ID, cause error) error {
	rollbackCtx, cancel := context.WithTimeout(context.Background(), c.cfg.StartTimeout)
	defer cancel()
	_ = ctx
	restored := false
	if fileExists(c.runtimePath()) {
		if err := api.reloadConfig(rollbackCtx, c.runtimePath(), true); err == nil {
			if _, err := api.version(rollbackCtx); err == nil {
				if err := verifySOCKSListenerHandshake(rollbackCtx, prev.Listener.Socks5Address); err == nil {
					restored = true
				}
			}
		}
	}
	if restored && prevSelected != "" {
		want := proxyName(prevSelected)
		if err := api.selectProxy(rollbackCtx, SelectGroup, want); err != nil {
			restored = false
		} else if info, err := api.group(rollbackCtx, SelectGroup); err != nil || info.Now != want {
			restored = false
		}
	}
	if restored && prevSelected == "" {
		if err := confirmReject(rollbackCtx, api); err != nil {
			restored = false
		}
	}
	if restored {
		c.mu.Lock()
		c.current = prev
		c.listeners = prevListeners
		c.selected = prevSelected
		c.state = core.StateReady
		c.lastError = c.redactLocked("reload failed and was rolled back: " + cause.Error())
		c.since = time.Now()
		c.mu.Unlock()
		c.emit(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleDegraded, Message: "reload rolled back"})
		return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload", cause, "reload failed; previous config restored")
	}

	_ = confirmReject(rollbackCtx, api)
	c.mu.Lock()
	c.selected = ""
	c.state = core.StateError
	c.lastError = c.redactLocked("reload failed and rollback failed: " + cause.Error())
	c.since = time.Now()
	c.mu.Unlock()
	c.emit(core.LifecycleEvent{At: time.Now(), Type: core.LifecycleError, Message: "reload and rollback failed"})
	return core.NewError(core.ErrorKindUnavailable, "mihomo.Reload", cause, "reload failed and rollback failed; production rejected")
}

func (c *Core) renderOptions(listeners map[node.ID]probeListener) renderOptions {
	return renderOptions{
		ControllerSocket: c.socketPath(),
		Secret:           c.cfg.ControllerSecret,
		ProbeListeners:   listeners,
		LogLevel:         c.cfg.LogLevel,
	}
}

func (c *Core) readiness(ctx context.Context, socksAddress string) error {
	c.mu.Lock()
	api := c.api
	listeners := cloneListeners(c.listeners)
	c.mu.Unlock()
	if api == nil {
		return errors.New("controller client is not initialized")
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
	if _, err := api.version(ctx); err != nil {
		return err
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
