package app

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/nrf24l01/kurcl/internal/config"
	"github.com/nrf24l01/kurcl/internal/daemon"
)

func TestConfigViewIsTypedAndEditable(t *testing.T) {
	cfg := config.Default()
	rt := &Runtime{
		cfgNow:           cfg,
		paths:            config.Paths{ConfigFile: filepath.Join(t.TempDir(), "config.yaml")},
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		configRevision:   7,
		configApplyState: daemon.ConfigApplied,
	}
	view, err := rt.View(context.Background())
	if err != nil {
		t.Fatalf("View() error = %v", err)
	}
	if view.ReadOnly || view.Revision != 7 || view.Status != daemon.ConfigApplied {
		t.Fatalf("view metadata = %+v", view)
	}
	if len(view.Categories) == 0 {
		t.Fatal("no typed config categories")
	}
	haveCore := false
	for _, category := range view.Categories {
		for _, field := range category.Fields {
			if field.Key == "config.path" && !field.ReadOnly {
				t.Fatalf("field %s/%s must stay read-only", category.Name, field.Key)
			}
			if field.Key != "config.path" && field.ReadOnly {
				t.Fatalf("field %s/%s should be editable", category.Name, field.Key)
			}
			if category.Name == "core" && field.Key == "core.binary" {
				haveCore = true
				if field.Value != cfg.Core.Binary {
					t.Fatalf("core.binary = %q", field.Value)
				}
			}
		}
	}
	if !haveCore {
		t.Fatal("core diagnostics category is missing the configured binary")
	}
}

func TestReloadResultPreservesTypedRestartRequired(t *testing.T) {
	got := reloadResultFromDaemon(daemon.ReloadResult{
		Applied:         false,
		RestartRequired: []string{"socks5 listener"},
		Warnings:        []string{"configuration was not applied"},
		Revision:        4,
		ApplyState:      daemon.ConfigRestartRequired,
	})
	if got.Applied || got.Revision != 4 {
		t.Fatalf("reload result = %+v", got)
	}
	if got.ApplyState != "RESTART_REQUIRED" {
		t.Fatalf("apply state = %q", got.ApplyState)
	}
	if len(got.RestartRequired) != 1 || got.RestartRequired[0] != "socks5 listener" {
		t.Fatalf("restart required = %v", got.RestartRequired)
	}
}
