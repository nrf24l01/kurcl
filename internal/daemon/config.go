package daemon

import (
	"errors"
	"time"

	"github.com/Technik12345/kurcl/internal/healthcheck"
	"github.com/Technik12345/kurcl/internal/selector"
)

// Config configures the daemon reconciliation service. The zero value is not
// valid; use DefaultConfig and override fields.
type Config struct {
	// Health and Selector are the neutral policy configurations. Their
	// failure thresholds and freshness windows must agree for correct failover.
	Health   healthcheck.Config
	Selector selector.Config

	// SubscriptionRefresh is the fallback periodic refresh interval for sources
	// that do not carry their own interval (default 6h).
	SubscriptionRefresh time.Duration
	// SubscriptionFetchTimeout bounds one scheduled refresh fetch.
	SubscriptionFetchTimeout time.Duration
	// SubscriptionTick is how often due sources are checked (default 30s).
	SubscriptionTick time.Duration

	// SOCKS5Address is the production listener address reported in status and
	// passed to the core runtime config.
	SOCKS5Address string

	// MaxNodes bounds the number of nodes handed to the core. Zero uses the
	// core's advertised capability.
	MaxNodes int

	// RetryInitial and RetryMax bound the backoff used when desired connectivity
	// is enabled but no node is available or the core is in error.
	RetryInitial time.Duration
	RetryMax     time.Duration

	// CoreStartTimeout bounds a Start, CoreStopTimeout bounds a Stop and
	// CoreOpTimeout bounds Reload/Reject cleanup.
	CoreStartTimeout time.Duration
	CoreStopTimeout  time.Duration
	CoreOpTimeout    time.Duration

	// EventCapacity and EventQueue bound the sequenced event hub.
	EventCapacity int
	EventQueue    int

	// AppVersion and ConfigPath are surfaced in status for diagnostics.
	AppVersion string
	ConfigPath string
}

// DefaultConfig returns daemon defaults aligned with TASK §6/§7/§12.
func DefaultConfig() Config {
	return Config{
		Health:                   healthcheck.DefaultConfig(),
		Selector:                 selector.DefaultConfig(),
		SubscriptionRefresh:      6 * time.Hour,
		SubscriptionFetchTimeout: 30 * time.Second,
		SubscriptionTick:         30 * time.Second,
		SOCKS5Address:            "127.0.0.1:1080",
		RetryInitial:             time.Second,
		RetryMax:                 30 * time.Second,
		CoreStartTimeout:         30 * time.Second,
		CoreStopTimeout:          15 * time.Second,
		CoreOpTimeout:            5 * time.Second,
		EventCapacity:            1024,
		EventQueue:               256,
	}
}

func (c Config) withDefaults() Config {
	defaults := DefaultConfig()
	if c.Health.ActiveInterval <= 0 {
		c.Health = mergeHealth(c.Health, defaults.Health)
	}
	if c.Selector.Strategy == "" {
		c.Selector = mergeSelector(c.Selector, defaults.Selector)
	}
	if c.SubscriptionRefresh <= 0 {
		c.SubscriptionRefresh = defaults.SubscriptionRefresh
	}
	if c.SubscriptionFetchTimeout <= 0 {
		c.SubscriptionFetchTimeout = defaults.SubscriptionFetchTimeout
	}
	if c.SubscriptionTick <= 0 {
		c.SubscriptionTick = defaults.SubscriptionTick
	}
	if c.RetryInitial <= 0 {
		c.RetryInitial = defaults.RetryInitial
	}
	if c.RetryMax < c.RetryInitial {
		c.RetryMax = defaults.RetryMax
	}
	if c.RetryMax < c.RetryInitial {
		c.RetryMax = c.RetryInitial
	}
	if c.CoreStartTimeout <= 0 {
		c.CoreStartTimeout = defaults.CoreStartTimeout
	}
	if c.CoreStopTimeout <= 0 {
		c.CoreStopTimeout = defaults.CoreStopTimeout
	}
	if c.CoreOpTimeout <= 0 {
		c.CoreOpTimeout = defaults.CoreOpTimeout
	}
	if c.EventCapacity <= 0 {
		c.EventCapacity = defaults.EventCapacity
	}
	if c.EventQueue <= 0 {
		c.EventQueue = defaults.EventQueue
	}
	return c
}

func mergeHealth(c, defaults healthcheck.Config) healthcheck.Config {
	// healthcheck applies its own defaults via NewChecker/NewScheduler; here we
	// only need to know whether the caller supplied a non-zero config.
	if c.ActiveInterval <= 0 {
		return defaults
	}
	return c
}

func mergeSelector(c, defaults selector.Config) selector.Config {
	if c.Strategy == "" {
		return defaults
	}
	return c
}

// Validate checks the daemon configuration without applying defaults.
func (c Config) Validate() error {
	if err := c.Health.Validate(); err != nil {
		return err
	}
	if err := c.Selector.Validate(); err != nil {
		return err
	}
	if c.SubscriptionRefresh <= 0 {
		return errors.New("daemon: subscription refresh interval must be positive")
	}
	if c.SubscriptionFetchTimeout <= 0 {
		return errors.New("daemon: subscription fetch timeout must be positive")
	}
	if c.SubscriptionTick <= 0 {
		return errors.New("daemon: subscription tick must be positive")
	}
	if c.RetryInitial <= 0 || c.RetryMax < c.RetryInitial {
		return errors.New("daemon: retry backoff bounds are invalid")
	}
	if c.CoreStartTimeout <= 0 || c.CoreStopTimeout <= 0 || c.CoreOpTimeout <= 0 {
		return errors.New("daemon: core timeouts must be positive")
	}
	if c.EventCapacity < 1 || c.EventQueue < 1 {
		return errors.New("daemon: event bounds must be positive")
	}
	return nil
}
