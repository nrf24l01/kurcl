package integration

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/app"
	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/subscription"
	"github.com/Technik12345/kurcl/pkg/client"
)

// countingCore wraps a neutral core and counts lifecycle calls. It lets tests
// prove that reloads and duplicate startups do not start or reload the core.
type countingCore struct {
	core.Core
	mu      sync.Mutex
	starts  int
	stops   int
	reloads int
}

var _ core.Core = (*countingCore)(nil)

func (c *countingCore) Start(ctx context.Context, cfg core.RuntimeConfig) error {
	c.mu.Lock()
	c.starts++
	c.mu.Unlock()
	return c.Core.Start(ctx, cfg)
}

func (c *countingCore) Stop(ctx context.Context) error {
	c.mu.Lock()
	c.stops++
	c.mu.Unlock()
	return c.Core.Stop(ctx)
}

func (c *countingCore) Reload(ctx context.Context, cfg core.RuntimeConfig) error {
	c.mu.Lock()
	c.reloads++
	c.mu.Unlock()
	return c.Core.Reload(ctx, cfg)
}

func (c *countingCore) Counts() (starts, stops, reloads int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.starts, c.stops, c.reloads
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// tempPaths returns XDG-style paths under a fresh short temp directory. The
// directory is not pre-populated, mirroring a first install.
func tempPaths(t *testing.T) config.Paths {
	t.Helper()
	dir, err := os.MkdirTemp("", "kurcl-it-")
	if err != nil {
		t.Fatalf("MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return config.Paths{
		ConfigFile:   filepath.Join(dir, "config", "config.yaml"),
		DataDir:      filepath.Join(dir, "data"),
		DatabaseFile: filepath.Join(dir, "data", "state.db"),
		StateDir:     filepath.Join(dir, "state"),
		RuntimeDir:   filepath.Join(dir, "run"),
		DaemonSocket: filepath.Join(dir, "run", "daemon.sock"),
		CoreSocket:   filepath.Join(dir, "run", "core.sock"),
	}
}

func registryFor(t *testing.T, backend core.Core) *core.Registry {
	t.Helper()
	registry := core.NewRegistry()
	if err := registry.Register(factory{backend: backend}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	return registry
}

// startAt constructs and starts a runtime at explicit paths. The caller owns
// cleanup through the returned runtime (t.Cleanup is also registered).
func startAt(t *testing.T, cfg config.Config, paths config.Paths, backend core.Core, fetcher subscription.Fetcher) (*app.Runtime, *client.Client) {
	t.Helper()
	cfg.Core.Type = "fake"
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	runtime, err := app.New(ctx, app.Options{
		Config:   cfg,
		Paths:    paths,
		Version:  "test",
		Logger:   discardLogger(),
		Registry: registryFor(t, backend),
		Fetcher:  fetcher,
	})
	if err != nil {
		t.Fatalf("app.New() error = %v", err)
	}
	if err := runtime.Start(ctx); err != nil {
		t.Fatalf("runtime.Start() error = %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer stopCancel()
		_ = runtime.Stop(stopCtx)
	})
	cl, err := client.New(ctx, client.Config{SocketPath: paths.DaemonSocket, DialTimeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return runtime, cl
}
