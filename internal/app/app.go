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
	"sync"
	"time"

	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/rpc"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/storage/sqlite"
	"github.com/Technik12345/kurcl/internal/subscription"
)

// Options configures the daemon composition.
type Options struct {
	Config  config.Config
	Paths   config.Paths
	Version string
	Logger  *slog.Logger

	// Registry selects the core backend by config.Core.Type. cmd/kurcld
	// registers the real Mihomo factory; tests register a fake backend instead.
	Registry *core.Registry

	// Store is optional. When nil the runtime opens SQLite at Paths.DatabaseFile.
	Store storage.Store

	// Fetcher is optional. When nil a bounded direct HTTP fetcher is built.
	Fetcher subscription.Fetcher

	// SocketPath overrides Paths.DaemonSocket when non-empty.
	SocketPath string
}

// Runtime is the runnable daemon. It adapts the neutral daemon service to the
// frozen RPC contract and owns the RPC server, storage and core lifecycle.
type Runtime struct {
	cfg    config.Config
	paths  config.Paths
	logger *slog.Logger
	ver    string

	store    storage.Store
	ownStore bool
	core     core.Core
	manager  *subscription.Manager
	service  *daemon.Service
	rpc      *rpc.Server

	mu     sync.Mutex
	cfgNow config.Config

	startOnce sync.Once
	stopOnce  sync.Once
	started   bool
	stopped   bool
}

var (
	_ contract.Daemon         = (*Runtime)(nil)
	_ contract.Nodes          = (*Runtime)(nil)
	_ contract.Subscriptions  = (*Runtime)(nil)
	_ contract.Core           = (*Runtime)(nil)
	_ contract.Config         = (*Runtime)(nil)
	_ contract.Monitor        = (*Runtime)(nil)
	_ daemon.ConfigController = (*Runtime)(nil)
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

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	for _, dir := range []string{opts.Paths.DataDir, opts.Paths.StateDir, opts.Paths.RuntimeDir} {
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
	if fetcher == nil {
		fetcher = subscription.NewHTTPFetcher(subscription.HTTPOptions{
			Timeout:      opts.Config.Subscriptions.FetchTimeout.Duration(),
			MaxBytes:     opts.Config.Subscriptions.MaxResponseBytes,
			MaxAttempts:  opts.Config.Subscriptions.MaxAttempts,
			ProxyURL:     fetchProxy(opts.Config),
			RetryBackoff: 500 * time.Millisecond,
		})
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
		Logger:               logger,
	})
	if err != nil {
		cleanupStore()
		return nil, fmt.Errorf("app: configure subscriptions: %w", err)
	}

	service, err := daemon.New(daemonConfig(opts.Config, opts.Paths, opts.Version), daemon.Deps{
		Core:          coreImpl,
		Store:         store,
		Subscriptions: manager,
		Logger:        logger,
		AutoConnect:   opts.Config.Daemon.AutoConnect,
	})
	if err != nil {
		cleanupStore()
		return nil, fmt.Errorf("app: construct daemon service: %w", err)
	}

	rt := &Runtime{
		cfg:      opts.Config,
		cfgNow:   opts.Config,
		paths:    opts.Paths,
		logger:   logger,
		ver:      opts.Version,
		store:    store,
		ownStore: ownStore,
		core:     coreImpl,
		manager:  manager,
		service:  service,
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
		Daemon:        r,
		Nodes:         r,
		Subscriptions: r,
		Core:          r,
		Config:        r,
		Monitor:       r,
	}
}

// Start starts the neutral daemon service and opens the RPC Unix socket. It
// returns after the socket accepts clients. A missing core binary, unreachable
// network or empty pool does not prevent the control plane from starting.
func (r *Runtime) Start(ctx context.Context) error {
	var startErr error
	r.startOnce.Do(func() {
		if err := r.service.Start(ctx); err != nil {
			startErr = fmt.Errorf("app: start daemon service: %w", err)
			return
		}
		if err := r.rpc.Start(); err != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = r.service.Stop(stopCtx)
			cancel()
			startErr = fmt.Errorf("app: start rpc server: %w", err)
			return
		}
		r.mu.Lock()
		r.started = true
		r.mu.Unlock()
		r.logger.Info("kurcl daemon started", "socket", r.paths.DaemonSocket, "config", r.paths.ConfigFile)
	})
	return startErr
}

// Run starts the daemon and blocks until ctx is canceled.
func (r *Runtime) Run(ctx context.Context) error {
	if err := r.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return r.Stop(context.Background())
}

// Stop shuts the daemon down. It stops accepting RPC first, then stops the
// daemon service (which fails production closed and terminates the core), and
// finally closes storage. It is idempotent.
func (r *Runtime) Stop(ctx context.Context) error {
	var stopErr error
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.stopped = true
		started := r.started
		r.mu.Unlock()

		if started {
			rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := r.rpc.Stop(rpcCtx); err != nil {
				r.logger.Error("rpc server did not stop cleanly", "error", err)
			}
			rpcCancel()
		}

		if err := r.service.Stop(ctx); err != nil {
			stopErr = err
			r.logger.Error("daemon service did not stop cleanly", "error", err)
		}
		if r.ownStore {
			if err := r.store.Close(); err != nil {
				r.logger.Error("close state database", "error", err)
				if stopErr == nil {
					stopErr = err
				}
			}
		}
		r.logger.Info("kurcl daemon stopped")
	})
	return stopErr
}

// SocketPath returns the daemon Unix socket path.
func (r *Runtime) SocketPath() string { return r.paths.DaemonSocket }

// Core exposes the selected backend for diagnostics and tests.
func (r *Runtime) Core() core.Core { return r.core }

func ensurePrivateDir(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("app: create private directory %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("app: secure private directory %s: %w", dir, err)
	}
	return nil
}

func fetchProxy(cfg config.Config) string {
	if cfg.Subscriptions.FetchMode == "proxy" {
		return cfg.Subscriptions.ProxyURL
	}
	return ""
}
