package integration

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core/fake"
	"github.com/Technik12345/kurcl/pkg/client"
)

func reloadStatus(t *testing.T, cl *client.Client) *kurclv1.DaemonStatus {
	t.Helper()
	status, err := cl.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	return status
}

func reloadYAML(t *testing.T, cfg config.Config) string {
	t.Helper()
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	return string(data)
}

// TestReloadNoOpIsNotAppliedAndDoesNotReloadCore proves that a reload matching
// the running configuration is a clean no-op: applied=false, no membership
// signal and no core reload.
func TestReloadNoOpIsNotAppliedAndDoesNotReloadCore(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	backend := &countingCore{Core: fake.New(fake.Config{ID: "fake", Probe: healthyProbe(nil)})}
	paths := tempPaths(t)
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	before, _, _ := backend.Counts()
	result, err := cl.ReloadConfig(context.Background(), reloadYAML(t, cfg))
	if err != nil {
		t.Fatalf("ReloadConfig(noop) error = %v", err)
	}
	if result.GetApplied() {
		t.Fatalf("no-op reload reported applied=true")
	}
	if !strings.Contains(result.GetWarnings(), "unchanged") {
		t.Fatalf("no-op warnings = %q, want 'unchanged'", result.GetWarnings())
	}
	time.Sleep(200 * time.Millisecond)
	after, _, reloads := backend.Counts()
	if reloads != 0 || after != before {
		t.Fatalf("no-op reload started/reloaded core: starts %d->%d reloads=%d", before, after, reloads)
	}
}

// TestReloadUnknownBackendIsRejectedWithoutPersisting proves an unknown backend
// cannot be written and brick the next daemon start.
func TestReloadUnknownBackendIsRejectedWithoutPersisting(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	backend := &countingCore{Core: fake.New(fake.Config{ID: "fake"})}
	paths := tempPaths(t)
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	unknown := cfg
	unknown.Core.Type = "does-not-exist"
	result, err := cl.ReloadConfig(context.Background(), reloadYAML(t, unknown))
	if err != nil {
		t.Fatalf("ReloadConfig(unknown) error = %v", err)
	}
	if result.GetApplied() {
		t.Fatalf("unknown backend reload reported applied=true")
	}
	if !strings.Contains(result.GetWarnings(), "unknown core backend") {
		t.Fatalf("warnings = %q, want unknown backend rejection", result.GetWarnings())
	}
	if data, readErr := os.ReadFile(paths.ConfigFile); readErr == nil && strings.Contains(string(data), "does-not-exist") {
		t.Fatalf("unknown backend was persisted to the config file")
	}
	if _, _, reloads := backend.Counts(); reloads != 0 {
		t.Fatalf("unknown backend reload reloaded the core %d times", reloads)
	}
}

// TestReloadRestartRequiredIsNotApplied proves a live-behavior change is
// reported as restart-required, the runtime is unchanged and the working file is
// not overwritten.
func TestReloadRestartRequiredIsNotApplied(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	backend := &countingCore{Core: fake.New(fake.Config{ID: "fake"})}
	paths := tempPaths(t)
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	next := cfg
	next.SOCKS5.Port = 2080
	result, err := cl.ReloadConfig(context.Background(), reloadYAML(t, next))
	if err != nil {
		t.Fatalf("ReloadConfig(restart) error = %v", err)
	}
	if result.GetApplied() {
		t.Fatalf("restart-required reload reported applied=true")
	}
	if !strings.Contains(result.GetWarnings(), "restart required: socks5") {
		t.Fatalf("warnings = %q, want socks5 restart notice", result.GetWarnings())
	}
	status := reloadStatus(t, cl)
	if status.GetSocks5Address() != cfg.SOCKS5.Address() {
		t.Fatalf("runtime listener changed to %q, want unchanged %q", status.GetSocks5Address(), cfg.SOCKS5.Address())
	}
	if data, readErr := os.ReadFile(paths.ConfigFile); readErr == nil && strings.Contains(string(data), "port: 2080") {
		t.Fatalf("restart-required replacement was written to disk")
	}
	if _, _, reloads := backend.Counts(); reloads != 0 {
		t.Fatalf("restart-required reload reloaded the core %d times", reloads)
	}
}

// TestReloadOnDiskDriftReportsRestartRequiredAndShowsActive proves GetConfig
// reports the active runtime (not a diverged file) and that reloading the file
// requires a restart without rewriting it.
func TestReloadOnDiskDriftReportsRestartRequiredAndShowsActive(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	backend := &countingCore{Core: fake.New(fake.Config{ID: "fake"})}
	paths := tempPaths(t)
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	diverged := cfg
	diverged.SOCKS5.Port = 2080
	if err := config.WriteFile(paths.ConfigFile, diverged); err != nil {
		t.Fatalf("WriteFile(diverged) error = %v", err)
	}

	view, err := cl.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig() error = %v", err)
	}
	if strings.Contains(view.GetYaml(), "port: 2080") {
		t.Fatalf("GetConfig reflected the diverged on-disk port instead of the active runtime")
	}
	if !strings.Contains(strings.Join(view.GetWarnings(), "; "), "differs from the running daemon") {
		t.Fatalf("GetConfig warnings = %v, want drift warning", view.GetWarnings())
	}

	result, err := cl.ReloadConfig(context.Background(), "")
	if err != nil {
		t.Fatalf("ReloadConfig(on-disk) error = %v", err)
	}
	if result.GetApplied() {
		t.Fatalf("on-disk restart-required reload reported applied=true")
	}
	if !strings.Contains(result.GetWarnings(), "restart required: socks5") {
		t.Fatalf("warnings = %q, want socks5 restart notice", result.GetWarnings())
	}
	// The working file is preserved for the next restart.
	if data, readErr := os.ReadFile(paths.ConfigFile); readErr != nil || !strings.Contains(string(data), "port: 2080") {
		t.Fatalf("on-disk configuration was not preserved")
	}
}

// TestReloadLoggingOnlyDoesNotReloadCore proves a logging-only change is
// rejected as restart-required without a spurious membership/core reload.
func TestReloadLoggingOnlyDoesNotReloadCore(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	backend := &countingCore{Core: fake.New(fake.Config{ID: "fake"})}
	paths := tempPaths(t)
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	next := cfg
	next.Logging.Level = "debug"
	result, err := cl.ReloadConfig(context.Background(), reloadYAML(t, next))
	if err != nil {
		t.Fatalf("ReloadConfig(logging) error = %v", err)
	}
	if result.GetApplied() {
		t.Fatalf("logging-only reload reported applied=true")
	}
	if !strings.Contains(result.GetWarnings(), "restart required: logging") {
		t.Fatalf("warnings = %q, want logging restart notice", result.GetWarnings())
	}
	time.Sleep(200 * time.Millisecond)
	if _, _, reloads := backend.Counts(); reloads != 0 {
		t.Fatalf("logging-only reload reloaded the core %d times", reloads)
	}
}

// TestReloadMissingFileIsRejected keeps a missing config file a clean rejection.
func TestReloadMissingFileIsRejected(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	backend := &countingCore{Core: fake.New(fake.Config{ID: "fake"})}
	paths := tempPaths(t)
	_, cl := startAt(t, cfg, paths, backend, staticFetcher{})

	result, err := cl.ReloadConfig(context.Background(), "")
	if err != nil {
		t.Fatalf("ReloadConfig(missing) error = %v", err)
	}
	if result.GetApplied() {
		t.Fatalf("missing-file reload reported applied=true")
	}
	if result.GetWarnings() == "" {
		t.Fatalf("missing-file reload gave no warning")
	}
}
