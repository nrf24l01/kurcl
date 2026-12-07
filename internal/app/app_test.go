package app

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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
	// Core stop must fit below the systemd unit's TimeoutStopSec together with
	// RPC drain and DB close.
	if got.CoreStopTimeout >= 15*time.Second {
		t.Errorf("CoreStopTimeout = %s, want < 15s", got.CoreStopTimeout)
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

func TestStatusRoutingConversion(t *testing.T) {
	status := daemon.Status{
		State: daemon.StateConnected,
		Routing: daemon.RoutingStatus{
			ConfiguredMode:      core.RouteModeRoundRobin,
			EffectiveMode:       core.RouteModeRoundRobin,
			Generation:          11,
			EffectiveGeneration: 12,
			State:               daemon.RouteApplyApplied,
			Reason:              core.Reason{Code: core.ReasonNone},
			PinnedID:            "pin-a",
			ActiveID:            "",
			Members:             []node.ID{"a", "b"},
			SupportedModes:      []core.RouteMode{core.RouteModeSticky, core.RouteModeSingle, core.RouteModeRoundRobin},
			LiveMembership:      true,
			Supported:           true,
		},
	}
	got := statusFromDaemon(status)
	if got.Routing.ConfiguredMode != core.RouteModeRoundRobin || got.Routing.Generation != 11 ||
		got.Routing.EffectiveGeneration != 12 || got.Routing.State != contract.RouteApplyApplied {
		t.Fatalf("routing = %+v", got.Routing)
	}
	if len(got.Routing.Members) != 2 || got.Routing.Members[0] != "a" || got.Routing.Members[1] != "b" {
		t.Fatalf("routing members = %v", got.Routing.Members)
	}
	if got.Routing.PinnedID != "pin-a" || got.Routing.ActiveID != "" {
		t.Fatalf("routing ids = %+v", got.Routing)
	}
}

func TestNodeRoutingProjectionConversion(t *testing.T) {
	view := daemon.NodeView{
		Node:           node.Node{ID: "n1", Name: "A"},
		BalancedMember: true,
		Pinned:         true,
		Active:         false,
	}
	got := nodeFromDaemon(view)
	if !got.BalancedMember || !got.Pinned || got.Active {
		t.Fatalf("node routing projection = balanced:%v pinned:%v active:%v", got.BalancedMember, got.Pinned, got.Active)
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

func TestRestartRequiredReasonsFlagLiveChanges(t *testing.T) {
	previous := config.Default()
	next := previous
	next.Selector.SelectionTimeout = config.Duration(30 * time.Second)
	next.Healthcheck.Concurrency = 4
	next.SOCKS5.Port = 2080
	next.Logging.Level = "debug"
	reasons := restartRequiredReasons(previous, next)
	if len(reasons) != 4 {
		t.Fatalf("reasons = %v, want selector/healthcheck/socks5/logging", reasons)
	}
}

func TestReloadResultFoldsRestartRequiredIntoWarnings(t *testing.T) {
	got := reloadResultFromDaemon(daemon.ReloadResult{
		Applied:         false,
		RestartRequired: []string{"socks5 listener"},
		Warnings:        []string{"configuration was not applied"},
	})
	if got.Applied {
		t.Fatalf("Applied = true")
	}
	joined := containsString(strings.Join(got.Warnings, "; "), "restart required: socks5 listener")
	if !joined || !containsString(strings.Join(got.Warnings, "; "), "configuration was not applied") {
		t.Fatalf("warnings = %v", got.Warnings)
	}
}

func TestViewRedactsFetchProxy(t *testing.T) {
	cfg := config.Default()
	cfg.Subscriptions.FetchMode = "proxy"
	cfg.Subscriptions.ProxyURL = "socks5h://user:secret@127.0.0.1:1080"
	rt := &Runtime{
		cfgNow: cfg,
		paths:  config.Paths{ConfigFile: filepath.Join(t.TempDir(), "missing.yaml")},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	view, err := rt.View(context.Background())
	if err != nil {
		t.Fatalf("View() error = %v", err)
	}
	if view.Path != rt.paths.ConfigFile {
		t.Fatalf("path = %q", view.Path)
	}
	if containsSecret(view.YAML) {
		t.Fatalf("redacted view leaked proxy credential")
	}
	if len(view.Warnings) == 0 {
		t.Fatalf("view has no warnings")
	}
}

func TestViewWarnsWhenDiskDiffers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	path := filepath.Join(dir, "config.yaml")
	active := config.Default()
	diverged := active
	diverged.SOCKS5.Port = 2080
	if err := config.WriteFile(path, diverged); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	rt := &Runtime{
		cfgNow: active,
		paths:  config.Paths{ConfigFile: path},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	view, err := rt.View(context.Background())
	if err != nil {
		t.Fatalf("View() error = %v", err)
	}
	if !containsSecret(view.YAML) && containsString(view.YAML, "port: 2080") {
		t.Fatalf("View() reflected the diverged on-disk port instead of the active runtime")
	}
	found := false
	for _, warning := range view.Warnings {
		if containsString(warning, "differs from the running daemon") {
			found = true
		}
	}
	if !found {
		t.Fatalf("View() warnings = %v, want on-disk drift warning", view.Warnings)
	}
}

func TestEnsurePrivateDirCreatesAndSecures(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b", "kurcl")
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatalf("ensurePrivateDir() error = %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %04o, want 0700", info.Mode().Perm())
	}
}

func TestEnsurePrivateDirRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if err := ensurePrivateDir(link); err == nil {
		t.Fatalf("ensurePrivateDir() accepted a symlink")
	}
}

func containsSecret(yaml string) bool {
	return containsString(yaml, "secret") || containsString(yaml, "proxy_url")
}

func containsString(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
