package app

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/selector"
	"github.com/Technik12345/kurcl/internal/storage"
)

func TestDaemonConfigMapsUserConfiguration(t *testing.T) {
	cfg := config.Default()
	cfg.Core.MaxNodes = 42
	cfg.SOCKS5.Port = 2080
	cfg.Subscriptions.RefreshInterval = config.Duration(3 * time.Hour)
	paths := config.Paths{ConfigFile: "/tmp/config.yaml"}

	got := daemonConfig(cfg, paths, "1.2.3")
	if got.MaxNodes != 42 {
		t.Errorf("MaxNodes = %d, want 42", got.MaxNodes)
	}
	if got.SOCKS5Address != "127.0.0.1:2080" {
		t.Errorf("SOCKS5Address = %q", got.SOCKS5Address)
	}
	if got.SubscriptionRefresh != 3*time.Hour {
		t.Errorf("SubscriptionRefresh = %s", got.SubscriptionRefresh)
	}
	if got.AppVersion != "1.2.3" || got.ConfigPath != "/tmp/config.yaml" {
		t.Errorf("version/path = %q/%q", got.AppVersion, got.ConfigPath)
	}
	if got.Health.ActiveInterval != cfg.Healthcheck.ActiveInterval.Duration() {
		t.Errorf("health active interval not mapped")
	}
	if got.Selector.Strategy != selector.StickyLowestLatency {
		t.Errorf("selector strategy = %q", got.Selector.Strategy)
	}
}

func TestSelectorConfigDeduplicatesPingTargets(t *testing.T) {
	cfg := config.Default()
	cfg.Healthcheck.FallbackConnect.URL = cfg.Healthcheck.Ping.URL
	got := selectorConfig(cfg)
	if len(got.PingTargets) != 1 {
		t.Fatalf("ping targets = %v, want 1 after dedup", got.PingTargets)
	}
}

func TestStatusConversionPreservesDistinctFields(t *testing.T) {
	status := daemon.Status{
		State:   daemon.StateConnected,
		Desired: storage.DesiredConnected,
		Core:    daemon.CoreStatus{ID: "fake", Version: "v", State: core.StateReady},
		Selection: &daemon.Selection{
			NodeID: "n1", Generation: 3, SelectedAt: time.Now(),
		},
		SOCKS5Address: "127.0.0.1:1080",
		EventSequence: 7,
	}
	got := statusFromDaemon(status)
	if got.State != contract.DaemonConnected || got.Desired != storage.DesiredConnected {
		t.Fatalf("state/desired = %q/%q", got.State, got.Desired)
	}
	if got.Selection == nil || got.Selection.NodeID != "n1" || got.Selection.Generation != 3 {
		t.Fatalf("selection = %+v", got.Selection)
	}
	if got.Core.ID != "fake" || got.EventSequence != 7 {
		t.Fatalf("core/sequence = %+v/%d", got.Core, got.EventSequence)
	}
}

func TestNodeAndHealthConversion(t *testing.T) {
	latency := 12 * time.Millisecond
	view := daemon.NodeView{
		Node:      node.Node{ID: "n1", Name: "A"},
		Manual:    true,
		SourceIDs: []string{"s1"},
		Active:    true,
		Health: daemon.Health{
			State:   selector.HealthHealthy,
			Latency: &latency,
			Checks: []daemon.HealthResult{{
				NodeID: "n1", Check: core.ProbePing, State: selector.HealthHealthy, Latency: &latency,
			}},
		},
		Warnings: []string{"excluded: capacity"},
	}
	got := nodeFromDaemon(view)
	if !got.Manual || !got.Active || got.SourceIDs[0] != "s1" {
		t.Fatalf("node metadata = %+v", got)
	}
	if got.Health.State != selector.HealthHealthy || got.Health.Latency == nil || *got.Health.Latency != latency {
		t.Fatalf("health = %+v", got.Health)
	}
	if len(got.Health.Checks) != 1 || got.Health.Checks[0].Check != core.ProbePing {
		t.Fatalf("checks = %+v", got.Health.Checks)
	}
	if len(got.Warnings) != 1 {
		t.Fatalf("warnings = %v", got.Warnings)
	}
	// Conversion must copy, not alias, daemon-owned slices/pointers.
	const expected = 12 * time.Millisecond
	*view.Health.Latency = time.Second
	if *got.Health.Latency != expected {
		t.Fatalf("latency pointer aliased the daemon value")
	}
}

func TestTestEventConversion(t *testing.T) {
	latency := 5 * time.Millisecond
	event := daemon.TestEvent{
		NodeID:   "n1",
		Check:    core.ProbePing,
		Progress: daemon.Progress{Completed: 2, Total: 3},
		Result:   &daemon.TestResult{NodeID: "n1", Kind: core.ProbePing, Status: selector.HealthHealthy, Latency: &latency},
	}
	got := testEventFromDaemon(event)
	if got.NodeID != "n1" || got.Progress.Completed != 2 || got.Progress.Total != 3 {
		t.Fatalf("event = %+v", got)
	}
	if got.Result == nil || got.Result.State != selector.HealthHealthy {
		t.Fatalf("result = %+v", got.Result)
	}
}

func TestEventConversionCoversPayloads(t *testing.T) {
	status := daemon.Status{State: daemon.StateConnected}
	event := daemon.Event{
		Sequence: 5,
		Kind:     daemon.EventStatusChanged,
		Status:   &status,
		NodesChanged: &daemon.NodesChanged{
			Revision:       2,
			ChangedNodeIDs: []node.ID{"n1"},
		},
	}
	got := eventFromDaemon(event)
	if got.Sequence != 5 || got.Kind != contract.EventStatusChanged || got.Status == nil {
		t.Fatalf("event = %+v", got)
	}
	if got.NodesChanged == nil || len(got.NodesChanged.ChangedNodeIDs) != 1 || got.NodesChanged.ChangedNodeIDs[0] != "n1" {
		t.Fatalf("nodes changed = %+v", got.NodesChanged)
	}
}

func TestRestartWarningsFlagLiveChanges(t *testing.T) {
	previous := config.Default()
	next := previous
	next.Selector.SelectionTimeout = config.Duration(30 * time.Second)
	next.Healthcheck.Concurrency = 4
	next.SOCKS5.Port = 2080
	warnings := restartWarnings(previous, next)
	if len(warnings) < 3 {
		t.Fatalf("warnings = %v, want selector/healthcheck/socks5 notices", warnings)
	}
}

func TestViewRedactsFetchProxy(t *testing.T) {
	cfg := config.Default()
	cfg.Subscriptions.FetchMode = "proxy"
	cfg.Subscriptions.ProxyURL = "socks5h://user:secret@127.0.0.1:1080"
	rt := &Runtime{
		cfgNow: cfg,
		paths:  config.Paths{ConfigFile: "/tmp/config.yaml"},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	view, err := rt.View(context.Background())
	if err != nil {
		t.Fatalf("View() error = %v", err)
	}
	if view.Path != "/tmp/config.yaml" {
		t.Fatalf("path = %q", view.Path)
	}
	if containsSecret(view.YAML) {
		t.Fatalf("redacted view leaked proxy credential")
	}
}

func containsSecret(yaml string) bool {
	return stringContains(yaml, "secret") || stringContains(yaml, "proxy_url")
}

func stringContains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
