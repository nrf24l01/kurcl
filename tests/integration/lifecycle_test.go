package integration

import (
	"context"
	"os"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/app"
	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/core/fake"
)

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%s) error = %v", path, err)
	}
	return info.Mode().Perm()
}

// TestFreshInstallCreatesPrivateState proves a first install with no pre-existing
// XDG directories creates config/data/state/runtime privately and serves RPC.
// This is the deterministic filesystem half of the fresh-home systemd regression.
func TestFreshInstallCreatesPrivateState(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	paths := tempPaths(t)
	for _, dir := range []string{paths.DataDir, paths.StateDir, paths.RuntimeDir} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("test precondition: %s already exists", dir)
		}
	}
	// Simulate cmd/kurcld first-run config creation (fake backend for the test).
	if err := config.WriteFile(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("WriteFile(config) error = %v", err)
	}

	backend := &countingCore{Core: fake.New(fake.Config{ID: "fake"})}
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	if _, err := cl.Status(context.Background()); err != nil {
		t.Fatalf("Status() on fresh install error = %v", err)
	}
	for _, dir := range []string{paths.DataDir, paths.StateDir, paths.RuntimeDir} {
		if got := modeOf(t, dir); got != 0o700 {
			t.Errorf("%s mode = %04o, want 0700", dir, got)
		}
	}
	if got := modeOf(t, paths.DatabaseFile); got != 0o600 {
		t.Errorf("database mode = %04o, want 0600", got)
	}
	if got := modeOf(t, paths.DaemonSocket); got != 0o600 {
		t.Errorf("socket mode = %04o, want 0600", got)
	}
}

// TestDuplicateStartDoesNotStartCore proves a second daemon on the same socket
// fails at socket acquisition and never starts its core, so a duplicate unit
// cannot briefly run two proxies.
func TestDuplicateStartDoesNotStartCore(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	paths := tempPaths(t)

	first := &countingCore{Core: fake.New(fake.Config{ID: "fake", Probe: healthyProbe(nil)})}
	_, firstClient := startAt(t, cfg, paths, first, staticFetcher{})

	// Give the first daemon a usable node so its core actually starts.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := firstClient.AddNode(ctx, uriA); err != nil {
		t.Fatalf("AddNode() error = %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, err := firstClient.Status(ctx)
		if err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		if status.GetState() == kurclv1.DaemonState_DAEMON_STATE_CONNECTED {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first daemon did not connect; state = %s", status.GetState())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if starts, _, _ := first.Counts(); starts == 0 {
		t.Fatalf("first daemon core was never started")
	}

	second := &countingCore{Core: fake.New(fake.Config{ID: "fake"})}
	secondRuntime, err := app.New(context.Background(), app.Options{
		Config:   cfg,
		Paths:    paths,
		Version:  "test",
		Logger:   discardLogger(),
		Registry: registryFor(t, second),
		Fetcher:  staticFetcher{},
	})
	if err != nil {
		t.Fatalf("app.New(second) error = %v", err)
	}
	if err := secondRuntime.Start(context.Background()); err == nil {
		secondRuntime.Stop(context.Background())
		t.Fatalf("duplicate daemon Start() succeeded, want socket-in-use error")
	}
	if starts, _, _ := second.Counts(); starts != 0 {
		t.Fatalf("duplicate daemon started its core %d times", starts)
	}
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = secondRuntime.Stop(stopCtx)
	stopCancel()

	// The first daemon is unaffected.
	if _, err := firstClient.Status(context.Background()); err != nil {
		t.Fatalf("first daemon Status() after duplicate attempt error = %v", err)
	}
}

var _ core.Core = (*countingCore)(nil)
