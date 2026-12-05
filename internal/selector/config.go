package selector

import (
	"net/url"
	"time"

	"github.com/Technik12345/kurcl/internal/core"
)

// Strategy identifies the only selection policy in the MVP.
type Strategy string

const StickyLowestLatency Strategy = "sticky-lowest-latency"

const (
	// DefaultPingTarget is the primary comparable latency target.
	DefaultPingTarget = "https://www.gstatic.com/generate_204"
	// DefaultFallbackPingTarget is used only when the primary target is globally
	// unavailable. Timings from different targets are never compared.
	DefaultFallbackPingTarget = "https://cp.cloudflare.com/generate_204"
)

// Config configures sticky lowest-latency selection.
type Config struct {
	Strategy         Strategy
	SelectionTimeout time.Duration
	MaxResultAge     time.Duration
	CooldownInitial  time.Duration
	CooldownMaximum  time.Duration
	FailureThreshold int
	ProbeConcurrency int
	// RejectTimeout bounds the detached cleanup context used to fail production
	// traffic closed even when the selection context was canceled.
	RejectTimeout time.Duration
	PingTargets   []string
}

// DefaultConfig returns TASK §7 defaults.
func DefaultConfig() Config {
	return Config{
		Strategy:         StickyLowestLatency,
		SelectionTimeout: 60 * time.Second,
		MaxResultAge:     120 * time.Second,
		CooldownInitial:  30 * time.Second,
		CooldownMaximum:  5 * time.Minute,
		FailureThreshold: 2,
		ProbeConcurrency: 8,
		RejectTimeout:    3 * time.Second,
		PingTargets:      []string{DefaultPingTarget, DefaultFallbackPingTarget},
	}
}

func (c Config) withDefaults() Config {
	defaults := DefaultConfig()
	if c.Strategy == "" {
		c.Strategy = defaults.Strategy
	}
	if c.SelectionTimeout <= 0 {
		c.SelectionTimeout = defaults.SelectionTimeout
	}
	if c.MaxResultAge <= 0 {
		c.MaxResultAge = defaults.MaxResultAge
	}
	if c.CooldownInitial <= 0 {
		c.CooldownInitial = defaults.CooldownInitial
	}
	if c.CooldownMaximum <= 0 {
		c.CooldownMaximum = defaults.CooldownMaximum
	}
	if c.FailureThreshold <= 0 {
		c.FailureThreshold = defaults.FailureThreshold
	}
	if c.ProbeConcurrency <= 0 {
		c.ProbeConcurrency = defaults.ProbeConcurrency
	}
	if c.RejectTimeout <= 0 {
		c.RejectTimeout = defaults.RejectTimeout
	}
	if len(c.PingTargets) == 0 {
		c.PingTargets = append([]string(nil), defaults.PingTargets...)
	}
	return c
}

// Validate checks selection configuration.
func (c Config) Validate() error {
	if c.Strategy != StickyLowestLatency {
		return core.NewError(core.ErrorKindInvalidConfig, "selector.Config.Validate", nil, "unsupported strategy "+string(c.Strategy))
	}
	if c.SelectionTimeout <= 0 || c.MaxResultAge <= 0 {
		return core.NewError(core.ErrorKindInvalidConfig, "selector.Config.Validate", nil, "durations must be positive")
	}
	if c.CooldownInitial <= 0 || c.CooldownMaximum < c.CooldownInitial {
		return core.NewError(core.ErrorKindInvalidConfig, "selector.Config.Validate", nil, "invalid cooldown bounds")
	}
	if c.FailureThreshold <= 0 || c.ProbeConcurrency <= 0 {
		return core.NewError(core.ErrorKindInvalidConfig, "selector.Config.Validate", nil, "threshold and concurrency must be positive")
	}
	if c.RejectTimeout <= 0 {
		return core.NewError(core.ErrorKindInvalidConfig, "selector.Config.Validate", nil, "reject timeout must be positive")
	}
	if len(c.PingTargets) == 0 {
		return core.NewError(core.ErrorKindInvalidConfig, "selector.Config.Validate", nil, "at least one ping target is required")
	}
	for _, target := range c.PingTargets {
		parsed, err := url.Parse(target)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return core.NewError(core.ErrorKindInvalidConfig, "selector.Config.Validate", err, "ping target must be an absolute https URL")
		}
	}
	return nil
}
