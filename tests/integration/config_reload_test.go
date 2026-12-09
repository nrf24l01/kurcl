package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/config"
	"github.com/nrf24l01/kurcl/internal/core/fake"
)

// reloadYAML renders a configuration as the replacement YAML for ReloadConfig.
func reloadYAMLForTest(t *testing.T, cfg config.Config) string {
	t.Helper()
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	return string(data)
}

// TestReloadAppliesHealthIntervalLive proves an in-memory change reaches the
// running daemon without a restart and is persisted.
func TestReloadAppliesHealthIntervalLive(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	cfg.Daemon.AutoConnect = false
	paths := tempPaths(t)
	if err := config.WriteFile(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	_, cl := startAt(t, cfg, paths, fake.New(fake.Config{ID: "fake", Version: "fake-1"}), nil)
	ctx := context.Background()

	next := cfg
	next.Healthcheck.ActiveInterval = config.Duration(7 * time.Second)
	resp, err := cl.ReloadConfig(ctx, reloadYAMLForTest(t, next), false)
	if err != nil {
		t.Fatalf("ReloadConfig() error = %v", err)
	}
	if !resp.GetApplied() {
		t.Fatalf("applied = false: %s", resp.GetWarnings())
	}
	if resp.GetRequiresConfirmation() {
		t.Fatal("in-memory change asked for confirmation")
	}
	if resp.GetApplyState() != kurclConfigApplied {
		t.Fatalf("apply state = %v", resp.GetApplyState())
	}

	// The running daemon must report the new interval through GetConfig.
	view, err := cl.GetConfig(ctx)
	if err != nil {
		t.Fatalf("GetConfig() error = %v", err)
	}
	if !containsFieldValue(view, "healthcheck.active_interval", "7s") {
		t.Fatalf("running config does not show 7s: %s", view.GetYaml())
	}
	// And the file must match.
	onDisk, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if onDisk.Healthcheck.ActiveInterval != config.Duration(7*time.Second) {
		t.Fatalf("on-disk interval = %v", onDisk.Healthcheck.ActiveInterval)
	}
}

// TestReloadDisruptiveRequiresConfirmation proves a listener change is described
// but not applied until confirmed, and that nothing is written.
func TestReloadDisruptiveRequiresConfirmation(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	cfg.Daemon.AutoConnect = false
	paths := tempPaths(t)
	if err := config.WriteFile(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	_, cl := startAt(t, cfg, paths, fake.New(fake.Config{ID: "fake", Version: "fake-1"}), nil)
	ctx := context.Background()

	next := cfg
	next.SOCKS5.Port = 11081
	resp, err := cl.ReloadConfig(ctx, reloadYAMLForTest(t, next), false)
	if err != nil {
		t.Fatalf("ReloadConfig() error = %v", err)
	}
	if resp.GetApplied() {
		t.Fatal("unconfirmed disruptive change was applied")
	}
	if !resp.GetRequiresConfirmation() {
		t.Fatal("expected requires_confirmation")
	}
	if len(resp.GetDisruptive()) == 0 {
		t.Fatal("no disruptive item listed")
	}
	// The listener must not have moved.
	status, err := cl.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if got := status.GetStatus().GetSocks5Address(); got != cfg.SOCKS5.Address() {
		t.Fatalf("listener moved without confirmation: %q", got)
	}
	// And the file must be untouched.
	onDisk, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if onDisk.SOCKS5.Port != cfg.SOCKS5.Port {
		t.Fatalf("file changed without confirmation: port %d", onDisk.SOCKS5.Port)
	}
}

// TestReloadInvalidCandidateLeavesDaemonUntouched proves a bad candidate is
// rejected without side effects.
func TestReloadInvalidCandidateLeavesDaemonUntouched(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	cfg.Daemon.AutoConnect = false
	paths := tempPaths(t)
	if err := config.WriteFile(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	_, cl := startAt(t, cfg, paths, fake.New(fake.Config{ID: "fake", Version: "fake-1"}), nil)
	ctx := context.Background()

	// Send raw YAML: a typed round-trip would fail validation before the RPC.
	bad := "healthcheck:\n  vpn_connect:\n    url: not-a-url\n    expected_status: 204\n    timeout: 5s\n"
	resp, err := cl.ReloadConfig(ctx, bad, false)
	if err != nil {
		t.Fatalf("ReloadConfig() error = %v", err)
	}
	if resp.GetApplied() {
		t.Fatal("invalid candidate was applied")
	}
	view, err := cl.GetConfig(ctx)
	if err != nil {
		t.Fatalf("GetConfig() error = %v", err)
	}
	if !strings.Contains(view.GetYaml(), cfg.Healthcheck.VPNConnect.URL) {
		t.Fatalf("running config changed after a rejected reload:\n%s", view.GetYaml())
	}
}

const kurclConfigApplied = kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_APPLIED

// containsFieldValue reports whether the typed config projection has key=value.
func containsFieldValue(view *kurclv1.GetConfigResponse, key, value string) bool {
	for _, category := range view.GetCategories() {
		for _, field := range category.GetFields() {
			if field.GetKey() == key {
				return field.GetValue() == value
			}
		}
	}
	return false
}

// TestReloadConfirmedListenerMovesLivePort proves a confirmed listener change is
// actually applied to the running daemon and persisted.
func TestReloadConfirmedListenerMovesLivePort(t *testing.T) {
	cfg := config.Default()
	cfg.Core.Type = "fake"
	cfg.Daemon.AutoConnect = false
	cfg.SOCKS5.Port = 11090
	paths := tempPaths(t)
	if err := config.WriteFile(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	_, cl := startAt(t, cfg, paths, fake.New(fake.Config{ID: "fake", Version: "fake-1"}), nil)
	ctx := context.Background()

	next := cfg
	next.SOCKS5.Port = 11091
	resp, err := cl.ReloadConfig(ctx, reloadYAMLForTest(t, next), true)
	if err != nil {
		t.Fatalf("ReloadConfig() error = %v", err)
	}
	if !resp.GetApplied() {
		t.Fatalf("confirmed listener change not applied: %s", resp.GetWarnings())
	}
	if len(resp.GetDisruptive()) == 0 {
		t.Fatal("applied disruptive change did not report what it broke")
	}
	status, err := cl.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if got := status.GetStatus().GetSocks5Address(); got != next.SOCKS5.Address() {
		t.Fatalf("listener = %q, want %q", got, next.SOCKS5.Address())
	}
	onDisk, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if onDisk.SOCKS5.Port != 11091 {
		t.Fatalf("on-disk port = %d", onDisk.SOCKS5.Port)
	}
}
