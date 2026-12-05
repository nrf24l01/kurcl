// Package healthcheck implements the core-neutral health-check policy and
// scheduler for exactly three logical checks: vpn_connect, fallback_connect and
// ping. Node-specific probing is delegated to core.Core.Probe; this package
// never imports a concrete adapter.
package healthcheck

import (
	"net/url"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

const (
	// DefaultVPNConnectURL is the primary connectivity target.
	DefaultVPNConnectURL = "https://www.gstatic.com/generate_204"
	// DefaultFallbackConnectURL is the independent same-node fallback target.
	DefaultFallbackConnectURL = "https://cp.cloudflare.com/generate_204"
)

// TargetConfig configures one logical check target.
//
// Connectivity checks (vpn_connect, fallback_connect) are binary: the checker
// always issues exactly one request per target and requires its exact status, so
// Samples/Aggregate are ignored for them (they remain validated for symmetry and
// forward compatibility). Ping honors Samples and Aggregate (median).
type TargetConfig struct {
	URL            string
	ExpectedStatus int
	Timeout        time.Duration
	Samples        int
	Aggregate      core.Aggregate
}

// Config configures health-check policy and scheduling. It is independent of
// the daemon configuration file; Stage 3/4 wiring maps file values onto it.
type Config struct {
	ActiveInterval   time.Duration
	StandbyInterval  time.Duration
	Concurrency      int
	FailureThreshold int
	MaxResultAge     time.Duration
	VPNConnect       TargetConfig
	FallbackConnect  TargetConfig
	Ping             TargetConfig
}

// DefaultConfig returns the TASK §6 defaults.
func DefaultConfig() Config {
	return Config{
		ActiveInterval:   10 * time.Second,
		StandbyInterval:  120 * time.Second,
		Concurrency:      8,
		FailureThreshold: 2,
		MaxResultAge:     120 * time.Second,
		VPNConnect: TargetConfig{
			URL:            DefaultVPNConnectURL,
			ExpectedStatus: 204,
			Timeout:        5 * time.Second,
			Samples:        1,
			Aggregate:      core.AggregateMedian,
		},
		FallbackConnect: TargetConfig{
			URL:            DefaultFallbackConnectURL,
			ExpectedStatus: 204,
			Timeout:        5 * time.Second,
			Samples:        1,
			Aggregate:      core.AggregateMedian,
		},
		Ping: TargetConfig{
			URL:            DefaultVPNConnectURL,
			ExpectedStatus: 204,
			Timeout:        5 * time.Second,
			Samples:        3,
			Aggregate:      core.AggregateMedian,
		},
	}
}

func (c Config) withDefaults() Config {
	defaults := DefaultConfig()
	if c.ActiveInterval <= 0 {
		c.ActiveInterval = defaults.ActiveInterval
	}
	if c.StandbyInterval <= 0 {
		c.StandbyInterval = defaults.StandbyInterval
	}
	if c.Concurrency <= 0 {
		c.Concurrency = defaults.Concurrency
	}
	if c.FailureThreshold <= 0 {
		c.FailureThreshold = defaults.FailureThreshold
	}
	if c.MaxResultAge <= 0 {
		c.MaxResultAge = defaults.MaxResultAge
	}
	c.VPNConnect = mergeTarget(c.VPNConnect, defaults.VPNConnect)
	c.FallbackConnect = mergeTarget(c.FallbackConnect, defaults.FallbackConnect)
	c.Ping = mergeTarget(c.Ping, defaults.Ping)
	return c
}

func mergeTarget(c, defaults TargetConfig) TargetConfig {
	if c.URL == "" {
		c.URL = defaults.URL
	}
	if c.ExpectedStatus == 0 {
		c.ExpectedStatus = defaults.ExpectedStatus
	}
	if c.Timeout <= 0 {
		c.Timeout = defaults.Timeout
	}
	if c.Samples <= 0 {
		c.Samples = defaults.Samples
	}
	if c.Aggregate == "" {
		c.Aggregate = defaults.Aggregate
	}
	return c
}

// Validate checks health-check configuration. It does not apply defaults.
func (c Config) Validate() error {
	if c.ActiveInterval <= 0 {
		return invalidConfig("active interval must be positive")
	}
	if c.StandbyInterval <= 0 {
		return invalidConfig("standby interval must be positive")
	}
	if c.Concurrency <= 0 {
		return invalidConfig("concurrency must be positive")
	}
	if c.FailureThreshold <= 0 {
		return invalidConfig("failure threshold must be positive")
	}
	if c.MaxResultAge <= 0 {
		return invalidConfig("max result age must be positive")
	}
	if err := validateTarget("vpn_connect", c.VPNConnect); err != nil {
		return err
	}
	if err := validateTarget("fallback_connect", c.FallbackConnect); err != nil {
		return err
	}
	if err := validateTarget("ping", c.Ping); err != nil {
		return err
	}
	return nil
}

func validateTarget(name string, target TargetConfig) error {
	parsed, err := url.Parse(target.URL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return invalidConfig(name + " url must be an absolute https URL")
	}
	if target.ExpectedStatus < 100 || target.ExpectedStatus > 599 {
		return invalidConfig(name + " expected status must be 100-599")
	}
	if target.Timeout <= 0 {
		return invalidConfig(name + " timeout must be positive")
	}
	if target.Samples <= 0 {
		return invalidConfig(name + " samples must be positive")
	}
	if target.Aggregate != core.AggregateMedian {
		return invalidConfig(name + " aggregate must be median")
	}
	return nil
}

func invalidConfig(detail string) error {
	return core.NewError(core.ErrorKindInvalidConfig, "healthcheck.Config.Validate", nil, detail)
}
