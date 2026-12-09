// Package app is Kurcl's composition root. It wires the neutral daemon service
// (internal/daemon), real storage, the subscription manager, the selected core
// adapter (via the generic core.Registry) and the gRPC server into one runnable
// daemon.
//
// The package is allowed to import concrete adapters and storage drivers. It
// owns no reconciliation or selection policy: that lives in internal/daemon.
// Here it only constructs collaborators, converts daemon DTOs to the frozen RPC
// contract, and manages process/socket/database lifecycle.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/nrf24l01/kurcl/internal/config"
	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/daemon"
	"github.com/nrf24l01/kurcl/internal/rpc"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
	"github.com/nrf24l01/kurcl/internal/storage"
	"github.com/nrf24l01/kurcl/internal/storage/sqlite"
	"github.com/nrf24l01/kurcl/internal/subscription"
)

const (
	// rpcStopTimeout bounds graceful gRPC drain during shutdown.
	rpcStopTimeout = 4 * time.Second
	// defaultStopTimeout bounds the whole shutdown when the caller supplies no
	// deadline. It must stay below the systemd unit's TimeoutStopSec (15s):
	// rpcStopTimeout + daemon CoreStopTimeout + database close all fit.
	defaultStopTimeout = 13 * time.Second
)

// Options configures the daemon composition.
type Options struct {
	Config  config.Config
	Paths   config.Paths
	Version string
	Logger  *slog.Logger
	// LoggerLevel, when set, is the live level behind Logger. A reload updates
	// it so logging.level applies without a restart.
	LoggerLevel *slog.LevelVar

	// Registry selects the core backend by config.Core.Type. cmd/kurcld
	// registers the real Mihomo factory; tests register a fake backend instead.
	Registry *core.Registry

	// Store is optional. When nil the runtime opens SQLite at Paths.DatabaseFile.
	Store storage.Store

	// Fetcher is optional. When nil a bounded direct HTTP fetcher is built.
	Fetcher subscription.Fetcher

	// SocketPath overrides Paths.DaemonSocket when non-empty.
	SocketPath string

	// EndpointDiagnosticRunner is an optional trusted construction-time runner
	// injection for local tests. Production leaves it nil so the daemon uses
	// endpointdiag.New(). It is never exposed through RPC or configuration.
	EndpointDiagnosticRunner daemon.EndpointDiagnosticRunner
}

// Runtime is the runnable daemon. It adapts the neutral daemon service to the
// frozen RPC contract and owns the RPC server, storage and core lifecycle.
type Runtime struct {
	paths    config.Paths
	logger   *slog.Logger
	registry *core.Registry

	store    storage.Store
	ownStore bool
	core     core.Core
	manager  *subscription.Manager
	service  *daemon.Service
	rpc      *rpc.Server

	// logLevel is the live logger level, when the caller supplied one. It lets
	// a reload change logging.level without recreating the logger.
	logLevel *slog.LevelVar
	version  string

	mu sync.Mutex
	// cfgMu serializes configuration edits so two concurrent saves cannot
	// interleave read-modify-write on the file.
	cfgMu                 sync.Mutex
	cfgNow                config.Config
	configRevision        uint64
	configApplyState      daemon.ConfigApplyState
	configRestartRequired []string

	opMu           sync.Mutex
	operations     map[string]daemon.Operation
	operationOrder []string

	// lifecycleMu serializes Start and Stop so the exported API is safe if a
	// caller races them. startErr preserves the first failure across repeated
	// Start calls (sync.Once alone would return nil on a second call).
	lifecycleMu sync.Mutex
	startOnce   sync.Once
	stopOnce    sync.Once
	started     bool
	startErr    error
}

var (
	_ contract.Daemon              = (*Runtime)(nil)
	_ contract.Nodes               = (*Runtime)(nil)
	_ contract.Subscriptions       = (*Runtime)(nil)
	_ contract.Core                = (*Runtime)(nil)
	_ contract.Config              = (*Runtime)(nil)
	_ contract.Monitor             = (*Runtime)(nil)
	_ contract.EndpointDiagnostics = (*Runtime)(nil)
	_ contract.Routing             = (*Runtime)(nil)
	_ daemon.ConfigController      = (*Runtime)(nil)
)

// New constructs the daemon but starts no listeners or background work.
func New(ctx context.Context, opts Options) (*Runtime, error) {
	if opts.Registry == nil {
		return nil, errors.New("app: core registry is required")
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, fmt.Errorf("app: invalid configuration: %w", err)
	}
	if opts.Paths.ConfigFile == "" || opts.Paths.DatabaseFile == "" || opts.Paths.DaemonSocket == "" {
		return nil, errors.New("app: config, database and daemon socket paths are required")
	}
	if opts.SocketPath != "" {
		opts.Paths.DaemonSocket = opts.SocketPath
	}
	// Validate the configured backend before any filesystem side effect so an
	// unknown core ID fails fast without creating partial state.
	if _, ok := opts.Registry.Lookup(opts.Config.Core.Type); !ok {
		return nil, fmt.Errorf("app: unknown core backend %q (registered: %v)",
			opts.Config.Core.Type, opts.Registry.IDs())
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	// The config parent is required for reload/atomic writes even for library
	// callers that do not run cmd/kurcld.
	for _, dir := range []string{
		filepath.Dir(opts.Paths.ConfigFile),
		opts.Paths.DataDir,
		opts.Paths.StateDir,
		opts.Paths.RuntimeDir,
	} {
		if err := ensurePrivateDir(dir); err != nil {
			return nil, err
		}
	}

	store := opts.Store
	ownStore := false
	if store == nil {
		var err error
		store, err = sqlite.Open(ctx, opts.Paths.DatabaseFile, sqlite.Options{})
		if err != nil {
			return nil, fmt.Errorf("app: open state database: %w", err)
		}
		ownStore = true
	}
	cleanupStore := func() {
		if ownStore {
			_ = store.Close()
		}
	}

	coreImpl, err := opts.Registry.Open(ctx, opts.Config.Core.Type, core.FactoryConfig{
		BinaryPath: opts.Config.Core.Binary,
		Logger:     logger,
		MaxNodes:   opts.Config.Core.MaxNodes,
	})
	if err != nil {
		cleanupStore()
		return nil, fmt.Errorf("app: open core %q: %w", opts.Config.Core.Type, err)
	}

	fetcher := opts.Fetcher
	var proxyFetcher subscription.Fetcher
	if fetcher == nil {
		fetcher = subscription.NewHTTPFetcher(subscription.HTTPOptions{
			Timeout:      opts.Config.Subscriptions.FetchTimeout.Duration(),
			MaxBytes:     opts.Config.Subscriptions.MaxResponseBytes,
			MaxAttempts:  opts.Config.Subscriptions.MaxAttempts,
			RetryBackoff: 500 * time.Millisecond,
		})
		if proxyURL := fetchProxyURL(opts.Config); proxyURL != "" {
			checked, proxyErr := subscription.NewHTTPFetcherChecked(subscription.HTTPOptions{
				Timeout:      opts.Config.Subscriptions.FetchTimeout.Duration(),
				MaxBytes:     opts.Config.Subscriptions.MaxResponseBytes,
				MaxAttempts:  opts.Config.Subscriptions.MaxAttempts,
				ProxyURL:     proxyURL,
				RetryBackoff: 500 * time.Millisecond,
			})
			if proxyErr != nil {
				if opts.Config.Subscriptions.FetchMode == "proxy" {
					cleanupStore()
					return nil, fmt.Errorf("app: invalid subscription fetch proxy: %w", proxyErr)
				}
				logger.Warn("subscription proxy fetch disabled by invalid proxy configuration", "error", proxyErr)
			} else {
				proxyFetcher = checked
			}
		}
	} else {
		// Tests and embedders may inject one deterministic fetcher; it serves
		// both modes so the manager does not silently fall back.
		proxyFetcher = fetcher
	}
	manager, err := subscription.New(store, fetcher, subscription.Options{
		RefreshInterval:      opts.Config.Subscriptions.RefreshInterval.Duration(),
		FetchTimeout:         opts.Config.Subscriptions.FetchTimeout.Duration(),
		MaxAttempts:          opts.Config.Subscriptions.MaxAttempts,
		RetryBackoff:         500 * time.Millisecond,
		MaxResponseBytes:     opts.Config.Subscriptions.MaxResponseBytes,
		MaxNodes:             opts.Config.Subscriptions.MaxNodes,
		MaxLineBytes:         opts.Config.Subscriptions.MaxLineBytes,
		MaxConcurrentFetches: opts.Config.Subscriptions.MaxConcurrentFetches,
		DefaultFetchMode:     opts.Config.Subscriptions.FetchMode,
		ProxyFetcher:         proxyFetcher,
		Logger:               logger,
	})
	if err != nil {
		cleanupStore()
		return nil, fmt.Errorf("app: configure subscriptions: %w", err)
	}

	service, err := daemon.New(daemonConfig(opts.Config, opts.Paths, opts.Version), daemon.Deps{
		Core:                coreImpl,
		Store:               store,
		Subscriptions:       manager,
		Logger:              logger,
		AutoConnect:         opts.Config.Daemon.AutoConnect,
		EndpointDiagnostics: opts.EndpointDiagnosticRunner,
	})
	if err != nil {
		cleanupStore()
		return nil, fmt.Errorf("app: construct daemon service: %w", err)
	}

	rt := &Runtime{
		cfgNow:           opts.Config,
		paths:            opts.Paths,
		logger:           logger,
		registry:         opts.Registry,
		store:            store,
		ownStore:         ownStore,
		core:             coreImpl,
		manager:          manager,
		service:          service,
		configRevision:   1,
		configApplyState: daemon.ConfigApplied,
		logLevel:         opts.LoggerLevel,
		version:          opts.Version,
		operations:       make(map[string]daemon.Operation),
	}
	service.SetConfigController(rt)

	server, err := rpc.New(rpc.Config{
		SocketPath:   opts.Paths.DaemonSocket,
		Dependencies: rt.dependencies(),
		Logger:       logger,
	})
	if err != nil {
		cleanupStore()
		return nil, fmt.Errorf("app: configure rpc server: %w", err)
	}
	rt.rpc = server
	return rt, nil
}

func (r *Runtime) dependencies() contract.Dependencies {
	return contract.Dependencies{
		Daemon:              r,
		Nodes:               r,
		Subscriptions:       r,
		Core:                r,
		Config:              r,
		Monitor:             r,
		EndpointDiagnostics: r,
		Routing:             r,
	}
}

// Start acquires the RPC Unix socket first, then starts the neutral daemon
// service (which may start the core). Binding the socket before any core work
// means a duplicate daemon fails immediately and never briefly starts a second
// core. It returns after the socket accepts clients; a missing core binary,
// unreachable network or empty pool does not prevent the control plane from
// starting.
func (r *Runtime) Start(ctx context.Context) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	r.startOnce.Do(func() {
		if err := r.rpc.Start(); err != nil {
			r.startErr = fmt.Errorf("app: start rpc server: %w", err)
			r.closeStore()
			return
		}
		if err := r.service.Start(ctx); err != nil {
			rpcCtx, cancel := context.WithTimeout(context.Background(), rpcStopTimeout)
			_ = r.rpc.Stop(rpcCtx)
			cancel()
			r.closeStore()
			r.startErr = fmt.Errorf("app: start daemon service: %w", err)
			return
		}
		r.mu.Lock()
		r.started = true
		r.mu.Unlock()
		r.logger.Info("kurcl daemon started", "socket", r.paths.DaemonSocket, "config", r.paths.ConfigFile)
	})
	return r.startErr
}

// Run starts the daemon and blocks until ctx is canceled.
func (r *Runtime) Run(ctx context.Context) error {
	if err := r.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return r.Stop(context.Background())
}

// Stop shuts the daemon down within a single bounded deadline. Order: stop
// accepting RPC, stop the daemon service (fails production closed, terminates
// and reaps the core child), then close storage. Closing storage only after the
// service stops prevents the database being closed while children still run.
// It is idempotent.
func (r *Runtime) Stop(ctx context.Context) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	var stopErr error
	r.stopOnce.Do(func() {
		if ctx == nil {
			ctx = context.Background()
		}
		deadline := defaultStopTimeout
		if existing, ok := ctx.Deadline(); ok {
			if remaining := time.Until(existing); remaining < deadline {
				deadline = remaining
			}
		}
		stopCtx, cancel := context.WithTimeout(ctx, deadline)
		defer cancel()

		r.mu.Lock()
		started := r.started
		r.mu.Unlock()

		if started {
			rpcCtx, rpcCancel := context.WithTimeout(stopCtx, rpcStopTimeout)
			if err := r.rpc.Stop(rpcCtx); err != nil {
				r.logger.Error("rpc server did not stop cleanly", "error", err)
			}
			rpcCancel()
		}

		// service.Stop bounds its own core termination; the shared stopCtx caps
		// the wait for background goroutines. Storage is closed only afterwards.
		if err := r.service.Stop(stopCtx); err != nil {
			stopErr = err
			r.logger.Error("daemon service did not stop cleanly", "error", err)
		}
		if err := r.closeStore(); err != nil {
			if stopErr == nil {
				stopErr = err
			}
		}
		r.logger.Info("kurcl daemon stopped")
	})
	return stopErr
}

func (r *Runtime) closeStore() error {
	if !r.ownStore {
		return nil
	}
	if err := r.store.Close(); err != nil {
		r.logger.Error("close state database", "error", err)
		return err
	}
	r.ownStore = false
	return nil
}

// SocketPath returns the daemon Unix socket path.
func (r *Runtime) SocketPath() string { return r.paths.DaemonSocket }

// Core exposes the selected backend for diagnostics and tests.
func (r *Runtime) Core() core.Core { return r.core }

// ensurePrivateDir creates dir and enforces a 0700 directory owned by the
// current user, rejecting symlinks (which Chmod would follow).
func ensurePrivateDir(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("app: create private directory %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("app: inspect private directory %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("app: private directory %s must not be a symlink", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("app: private path %s is not a directory", dir)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("app: private directory %s is owned by uid %d, current uid %d", dir, stat.Uid, os.Getuid())
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("app: secure private directory %s: %w", dir, err)
		}
	}
	return nil
}

func fetchProxyURL(cfg config.Config) string {
	// A per-subscription fetch mode may select proxy even when the global
	// default is direct. A configured proxy URL is the daemon-validated working
	// SOCKS endpoint; without one, proxy mode is rejected by the manager.
	if cfg.Subscriptions.ProxyURL == "" {
		return ""
	}
	return cfg.Subscriptions.ProxyURL
}
