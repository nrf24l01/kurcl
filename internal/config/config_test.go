package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultMatchesTaskDefaults(t *testing.T) {
	cfg := Default()
	if !cfg.Daemon.AutoConnect {
		t.Fatalf("auto_connect = false, want true")
	}
	if cfg.Core.Type != "mihomo" || cfg.Core.Binary == "" {
		t.Fatalf("core = %+v", cfg.Core)
	}
	if cfg.SOCKS5.Listen != "127.0.0.1" || cfg.SOCKS5.Port != 1080 {
		t.Fatalf("socks5 = %+v", cfg.SOCKS5)
	}
	if cfg.SOCKS5.Address() != "127.0.0.1:1080" {
		t.Fatalf("Address() = %q", cfg.SOCKS5.Address())
	}
	if cfg.Selector.Strategy != "sticky-lowest-latency" || cfg.Selector.Failback {
		t.Fatalf("selector = %+v", cfg.Selector)
	}
	if cfg.Selector.SelectionTimeout.Duration() != 60*time.Second {
		t.Fatalf("selection_timeout = %v", cfg.Selector.SelectionTimeout)
	}
	if cfg.Selector.Cooldown.Initial.Duration() != 30*time.Second || cfg.Selector.Cooldown.Maximum.Duration() != 5*time.Minute {
		t.Fatalf("cooldown = %+v", cfg.Selector.Cooldown)
	}
	if cfg.Subscriptions.RefreshInterval.Duration() != 6*time.Hour {
		t.Fatalf("refresh_interval = %v", cfg.Subscriptions.RefreshInterval)
	}
	if cfg.Subscriptions.FetchMode != "direct" {
		t.Fatalf("fetch_mode = %q", cfg.Subscriptions.FetchMode)
	}
	if cfg.Healthcheck.ActiveInterval.Duration() != 10*time.Second ||
		cfg.Healthcheck.StandbyInterval.Duration() != 120*time.Second ||
		cfg.Healthcheck.Concurrency != 8 ||
		cfg.Healthcheck.FailureThreshold != 2 ||
		cfg.Healthcheck.MaxResultAge.Duration() != 120*time.Second {
		t.Fatalf("healthcheck = %+v", cfg.Healthcheck)
	}
	if cfg.Healthcheck.VPNConnect.URL != "https://www.gstatic.com/generate_204" ||
		cfg.Healthcheck.VPNConnect.ExpectedStatus != 204 ||
		cfg.Healthcheck.VPNConnect.Timeout.Duration() != 5*time.Second {
		t.Fatalf("vpn_connect = %+v", cfg.Healthcheck.VPNConnect)
	}
	if cfg.Healthcheck.FallbackConnect.URL != "https://cp.cloudflare.com/generate_204" {
		t.Fatalf("fallback_connect = %+v", cfg.Healthcheck.FallbackConnect)
	}
	if cfg.Healthcheck.Ping.Samples != 3 || cfg.Healthcheck.Ping.Aggregation != "median" {
		t.Fatalf("ping = %+v", cfg.Healthcheck.Ping)
	}
	if cfg.Logging.Level != "info" || cfg.Logging.Format != "text" {
		t.Fatalf("logging = %+v", cfg.Logging)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestLoadSampleConfigStrictly(t *testing.T) {
	source, err := filepath.Abs(filepath.Join("..", "..", "configs", "config.sample.yaml"))
	if err != nil {
		t.Fatalf("Abs() error = %v", err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("ReadFile(sample) error = %v", err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(sample) error = %v", err)
	}
	if cfg.Healthcheck.Ping.Samples != 3 {
		t.Fatalf("sample ping samples = %d", cfg.Healthcheck.Ping.Samples)
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	_, err := Parse([]byte("daemon:\n  auto_connect: true\n  surprise: true\n"))
	if err == nil {
		t.Fatalf("Parse() error = nil, want unknown field rejection")
	}
	if !strings.Contains(err.Error(), "surprise") {
		t.Fatalf("error = %q, want unknown field named", err)
	}
}

func TestLoopbackSOCKSBindingIsMandatory(t *testing.T) {
	for _, listen := range []string{"0.0.0.0", "::", "192.0.2.1", "localhost", ""} {
		t.Run("reject_"+strings.ReplaceAll(listen, ":", "_"), func(t *testing.T) {
			cfg := Default()
			cfg.SOCKS5.Listen = listen
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate(%q) error = nil, want loopback rejection", listen)
			}
		})
	}
	for _, listen := range []string{"127.0.0.1", "::1", "127.0.0.2"} {
		t.Run("accept_"+strings.ReplaceAll(listen, ":", "_"), func(t *testing.T) {
			cfg := Default()
			cfg.SOCKS5.Listen = listen
			if err := cfg.Validate(); err != nil {
				t.Fatalf("Validate(%q) error = %v", listen, err)
			}
		})
	}
}

func TestDurationParsingAndMarshaling(t *testing.T) {
	cfg, err := Parse([]byte("selector:\n  selection_timeout: 90s\nsubscriptions:\n  refresh_interval: 2h30m\n"))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Selector.SelectionTimeout.Duration() != 90*time.Second {
		t.Fatalf("selection_timeout = %v", cfg.Selector.SelectionTimeout)
	}
	if cfg.Subscriptions.RefreshInterval.Duration() != 2*time.Hour+30*time.Minute {
		t.Fatalf("refresh_interval = %v", cfg.Subscriptions.RefreshInterval)
	}
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if !strings.Contains(string(data), "selection_timeout: 1m30s") {
		t.Fatalf("marshaled durations = %s", data)
	}

	for _, raw := range []string{"selector:\n  selection_timeout: 6 hours\n", "selector:\n  selection_timeout: 5\n", "selector:\n  selection_timeout: \"\"\n"} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Fatalf("Parse(%q) error = nil, want duration rejection", raw)
		}
	}
}

func TestValidationRejectsUnsafeOrUnsupportedValues(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"port zero", func(c *Config) { c.SOCKS5.Port = 0 }},
		{"strategy", func(c *Config) { c.Selector.Strategy = "fastest" }},
		{"failback", func(c *Config) { c.Selector.Failback = true }},
		{"selection timeout", func(c *Config) { c.Selector.SelectionTimeout = 0 }},
		{"cooldown order", func(c *Config) { c.Selector.Cooldown.Maximum = Duration(time.Second) }},
		{"refresh interval", func(c *Config) { c.Subscriptions.RefreshInterval = 0 }},
		{"fetch mode", func(c *Config) { c.Subscriptions.FetchMode = "tor" }},
		{"fetch timeout", func(c *Config) { c.Subscriptions.FetchTimeout = 0 }},
		{"fetch concurrency", func(c *Config) { c.Subscriptions.MaxConcurrentFetches = 0 }},
		{"health concurrency", func(c *Config) { c.Healthcheck.Concurrency = 0 }},
		{"failure threshold", func(c *Config) { c.Healthcheck.FailureThreshold = 0 }},
		{"health url", func(c *Config) { c.Healthcheck.VPNConnect.URL = "ftp://example.net/x" }},
		{"health status", func(c *Config) { c.Healthcheck.VPNConnect.ExpectedStatus = 0 }},
		{"health timeout", func(c *Config) { c.Healthcheck.Ping.Timeout = 0 }},
		{"ping samples", func(c *Config) { c.Healthcheck.Ping.Samples = 0 }},
		{"ping aggregation", func(c *Config) { c.Healthcheck.Ping.Aggregation = "mean" }},
		{"log level", func(c *Config) { c.Logging.Level = "trace" }},
		{"log format", func(c *Config) { c.Logging.Format = "xml" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate() error = nil")
			}
		})
	}
}

func TestXDGPathsHonorEnvironmentOverrides(t *testing.T) {
	env := map[string]string{
		"XDG_CONFIG_HOME": "/custom/config",
		"XDG_DATA_HOME":   "/custom/data",
		"XDG_STATE_HOME":  "/custom/state",
		"XDG_RUNTIME_DIR": "/custom/runtime",
	}
	paths, err := ResolvePaths(func(key string) string { return env[key] }, "/home/alice")
	if err != nil {
		t.Fatalf("ResolvePaths() error = %v", err)
	}
	if paths.ConfigFile != "/custom/config/kurcl/config.yaml" {
		t.Fatalf("ConfigFile = %q", paths.ConfigFile)
	}
	if paths.DatabaseFile != "/custom/data/kurcl/state.db" {
		t.Fatalf("DatabaseFile = %q", paths.DatabaseFile)
	}
	if paths.StateDir != "/custom/state/kurcl" {
		t.Fatalf("StateDir = %q", paths.StateDir)
	}
	if paths.RuntimeDir != "/custom/runtime/kurcl" {
		t.Fatalf("RuntimeDir = %q", paths.RuntimeDir)
	}
}

func TestXDGPathsDefaults(t *testing.T) {
	paths, err := ResolvePaths(func(string) string { return "" }, "/home/alice")
	if err != nil {
		t.Fatalf("ResolvePaths() error = %v", err)
	}
	if paths.ConfigFile != "/home/alice/.config/kurcl/config.yaml" {
		t.Fatalf("ConfigFile = %q", paths.ConfigFile)
	}
	if paths.DatabaseFile != "/home/alice/.local/share/kurcl/state.db" {
		t.Fatalf("DatabaseFile = %q", paths.DatabaseFile)
	}
	if paths.StateDir != "/home/alice/.local/state/kurcl" {
		t.Fatalf("StateDir = %q", paths.StateDir)
	}
	if paths.RuntimeDir == "" {
		t.Fatalf("RuntimeDir empty, want documented fallback")
	}
}

func TestLoadOrCreateWritesDefaultsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kurcl", "config.yaml")
	cfg, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate() error = %v", err)
	}
	if !cfg.Daemon.AutoConnect {
		t.Fatalf("auto_connect = false")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}

	cfg.Daemon.AutoConnect = false
	if err := WriteFile(path, cfg); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	reloaded, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate(existing) error = %v", err)
	}
	if reloaded.Daemon.AutoConnect {
		t.Fatalf("LoadOrCreate overwrote existing config")
	}
}

func TestWriteAtomicUsesPrivatePermissionsAndPreservesOnInvalid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.yaml")
	cfg := Default()
	if err := WriteFile(path, cfg); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(config) error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %o, want 700", dirInfo.Mode().Perm())
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	invalid := cfg
	invalid.SOCKS5.Listen = "0.0.0.0"
	if err := WriteFile(path, invalid); err == nil {
		t.Fatalf("WriteFile(invalid) error = nil")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(after) error = %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("invalid write changed working config")
	}
}

func TestRedactedYAMLRemovesSecretProxyURL(t *testing.T) {
	cfg := Default()
	cfg.Subscriptions.FetchMode = "proxy"
	cfg.Subscriptions.ProxyURL = "socks5://user:pass@127.0.0.1:1080"
	redacted, err := cfg.RedactedYAML()
	if err != nil {
		t.Fatalf("RedactedYAML() error = %v", err)
	}
	if strings.Contains(string(redacted), "user:pass") {
		t.Fatalf("RedactedYAML leaked proxy credentials:\n%s", redacted)
	}
	if !strings.Contains(string(redacted), "fetch_mode: proxy") {
		t.Fatalf("RedactedYAML lost non-secret fields:\n%s", redacted)
	}
}
