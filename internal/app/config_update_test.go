package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/nrf24l01/kurcl/internal/config"
	"github.com/nrf24l01/kurcl/internal/daemon"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
)

func newUpdateRuntime(t *testing.T, cfg config.Config) (*Runtime, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := config.WriteFile(path, cfg); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	rt := &Runtime{
		cfgNow:           cfg,
		paths:            config.Paths{ConfigFile: path},
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		configRevision:   1,
		configApplyState: daemon.ConfigApplied,
	}
	return rt, path
}

func TestUpdatePersistsEditedSettingAsNotApplied(t *testing.T) {
	cfg := config.Default()
	rt, path := newUpdateRuntime(t, cfg)

	result, err := rt.Update(context.Background(), 1, []daemon.ConfigUpdate{
		{Key: "logging.level", Value: "debug"},
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if !result.Saved {
		t.Fatal("saved = false, want true")
	}
	// logging.level can be applied by a reload, so saving it is NOT_APPLIED
	// rather than restart-required.
	if result.ApplyState != daemon.ConfigNotApplied {
		t.Fatalf("apply state = %q, want NOT_APPLIED", result.ApplyState)
	}
	if result.Revision != 2 {
		t.Fatalf("revision = %d, want 2", result.Revision)
	}
	onDisk, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if onDisk.Logging.Level != "debug" {
		t.Fatalf("on-disk level = %q", onDisk.Logging.Level)
	}
	// The running configuration must not change.
	if rt.cfgNow.Logging.Level == "debug" {
		t.Fatal("Update mutated the running runtime")
	}
	// The returned view reflects the new on-disk value so the editor round-trips.
	found := false
	for _, category := range result.View.Categories {
		for _, field := range category.Fields {
			if field.Key == "logging.level" {
				found = true
				if field.Value != "debug" {
					t.Fatalf("view logging.level = %q", field.Value)
				}
			}
		}
	}
	if !found {
		t.Fatal("logging.level missing from returned view")
	}
}

func TestUpdateRejectsStaleRevisionWithoutWriting(t *testing.T) {
	cfg := config.Default()
	rt, path := newUpdateRuntime(t, cfg)

	_, err := rt.Update(context.Background(), 99, []daemon.ConfigUpdate{
		{Key: "logging.level", Value: "debug"},
	})
	if !errors.Is(err, contract.ErrConfigConflict) {
		t.Fatalf("error = %v, want ErrConfigConflict", err)
	}
	onDisk, loadErr := config.Load(path)
	if loadErr != nil {
		t.Fatalf("Load() error = %v", loadErr)
	}
	if onDisk.Logging.Level != cfg.Logging.Level {
		t.Fatalf("stale update wrote the file: %q", onDisk.Logging.Level)
	}
}

func TestUpdateRejectsInvalidValueWithoutWriting(t *testing.T) {
	cfg := config.Default()
	rt, path := newUpdateRuntime(t, cfg)

	_, err := rt.Update(context.Background(), 1, []daemon.ConfigUpdate{
		{Key: "healthcheck.concurrency", Value: "9999"},
	})
	if !errors.Is(err, contract.ErrConfigValidation) {
		t.Fatalf("error = %v, want ErrConfigValidation", err)
	}
	onDisk, loadErr := config.Load(path)
	if loadErr != nil {
		t.Fatalf("Load() error = %v", loadErr)
	}
	if onDisk.Healthcheck.Concurrency != cfg.Healthcheck.Concurrency {
		t.Fatal("invalid update wrote the file")
	}
}

func TestUpdateRejectsUnknownSetting(t *testing.T) {
	cfg := config.Default()
	rt, _ := newUpdateRuntime(t, cfg)
	_, err := rt.Update(context.Background(), 1, []daemon.ConfigUpdate{{Key: "nope.nope", Value: "x"}})
	if !errors.Is(err, contract.ErrConfigValidation) {
		t.Fatalf("error = %v, want ErrConfigValidation", err)
	}
}

func TestUpdatePreservesRedactedSecretPlaceholder(t *testing.T) {
	cfg := config.Default()
	cfg.Subscriptions.FetchMode = "proxy"
	cfg.Subscriptions.ProxyURL = "socks5://127.0.0.1:1080"
	rt, path := newUpdateRuntime(t, cfg)

	// Editing an unrelated field must keep the real secret, never store the
	// redacted placeholder.
	result, err := rt.Update(context.Background(), 1, []daemon.ConfigUpdate{
		{Key: "logging.level", Value: "warn"},
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	onDisk, loadErr := config.Load(path)
	if loadErr != nil {
		t.Fatalf("Load() error = %v", loadErr)
	}
	if onDisk.Subscriptions.ProxyURL != "socks5://127.0.0.1:1080" {
		t.Fatalf("proxy_url = %q, want the real value preserved", onDisk.Subscriptions.ProxyURL)
	}
	for _, category := range result.View.Categories {
		for _, field := range category.Fields {
			if field.Key == "subscriptions.proxy_url" && field.Value == "socks5://127.0.0.1:1080" {
				t.Fatal("view leaked the fetch proxy secret")
			}
		}
	}
}

func TestUpdateMissingConfigFileSeedsActive(t *testing.T) {
	cfg := config.Default()
	rt, path := newUpdateRuntime(t, cfg)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	result, err := rt.Update(context.Background(), 1, []daemon.ConfigUpdate{
		{Key: "socks5.port", Value: "1081"},
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if !result.Saved {
		t.Fatal("saved = false")
	}
	onDisk, loadErr := config.Load(path)
	if loadErr != nil {
		t.Fatalf("Load() error = %v", loadErr)
	}
	if onDisk.SOCKS5.Port != 1081 {
		t.Fatalf("port = %d", onDisk.SOCKS5.Port)
	}
}

func TestUpdateRejectsRedactedSecretPlaceholder(t *testing.T) {
	cfg := config.Default()
	rt, path := newUpdateRuntime(t, cfg)
	_, err := rt.Update(context.Background(), 1, []daemon.ConfigUpdate{
		{Key: "subscriptions.proxy_url", Value: config.SecretPlaceholder},
	})
	if !errors.Is(err, contract.ErrConfigValidation) {
		t.Fatalf("error = %v, want ErrConfigValidation", err)
	}
	onDisk, loadErr := config.Load(path)
	if loadErr != nil {
		t.Fatalf("Load() error = %v", loadErr)
	}
	if onDisk.Subscriptions.ProxyURL != "" {
		t.Fatalf("placeholder was persisted: %q", onDisk.Subscriptions.ProxyURL)
	}
}
