package healthcheck

import (
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

func TestDefaultConfigMatchesTaskDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.ActiveInterval != 10*time.Second {
		t.Fatalf("ActiveInterval = %v, want 10s", cfg.ActiveInterval)
	}
	if cfg.StandbyInterval != 120*time.Second {
		t.Fatalf("StandbyInterval = %v, want 120s", cfg.StandbyInterval)
	}
	if cfg.Concurrency != 8 {
		t.Fatalf("Concurrency = %d, want 8", cfg.Concurrency)
	}
	if cfg.FailureThreshold != 2 {
		t.Fatalf("FailureThreshold = %d, want 2", cfg.FailureThreshold)
	}
	if cfg.MaxResultAge != 120*time.Second {
		t.Fatalf("MaxResultAge = %v, want 120s", cfg.MaxResultAge)
	}

	if cfg.VPNConnect.URL != "https://www.gstatic.com/generate_204" {
		t.Fatalf("VPNConnect.URL = %q", cfg.VPNConnect.URL)
	}
	if cfg.FallbackConnect.URL != "https://cp.cloudflare.com/generate_204" {
		t.Fatalf("FallbackConnect.URL = %q", cfg.FallbackConnect.URL)
	}
	if cfg.Ping.URL != cfg.VPNConnect.URL {
		t.Fatalf("Ping.URL = %q, want %q", cfg.Ping.URL, cfg.VPNConnect.URL)
	}
	for name, target := range map[string]TargetConfig{
		"vpn_connect":      cfg.VPNConnect,
		"fallback_connect": cfg.FallbackConnect,
		"ping":             cfg.Ping,
	} {
		if target.ExpectedStatus != 204 {
			t.Fatalf("%s.ExpectedStatus = %d, want 204", name, target.ExpectedStatus)
		}
		if target.Timeout != 5*time.Second {
			t.Fatalf("%s.Timeout = %v, want 5s", name, target.Timeout)
		}
	}
	if cfg.Ping.Samples != 3 {
		t.Fatalf("Ping.Samples = %d, want 3", cfg.Ping.Samples)
	}
	if cfg.Ping.Aggregate != core.AggregateMedian {
		t.Fatalf("Ping.Aggregate = %q, want median", cfg.Ping.Aggregate)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() error = %v", err)
	}
}

func TestConfigValidateRejectsInvalidValues(t *testing.T) {
	valid := DefaultConfig()
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"zero active interval", func(c *Config) { c.ActiveInterval = 0 }},
		{"zero standby interval", func(c *Config) { c.StandbyInterval = 0 }},
		{"zero concurrency", func(c *Config) { c.Concurrency = 0 }},
		{"zero threshold", func(c *Config) { c.FailureThreshold = 0 }},
		{"zero max age", func(c *Config) { c.MaxResultAge = 0 }},
		{"http target", func(c *Config) { c.VPNConnect.URL = "http://example.com/generate_204" }},
		{"missing target", func(c *Config) { c.FallbackConnect.URL = "" }},
		{"bad status", func(c *Config) { c.Ping.ExpectedStatus = 99 }},
		{"zero timeout", func(c *Config) { c.VPNConnect.Timeout = 0 }},
		{"zero samples", func(c *Config) { c.Ping.Samples = 0 }},
		{"non median aggregate", func(c *Config) { c.Ping.Aggregate = core.Aggregate("mean") }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := valid
			test.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("Validate() = nil, want error")
			}
		})
	}
}
