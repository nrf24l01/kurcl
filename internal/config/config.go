// Package config loads, validates, redacts and atomically writes Kurcl's YAML
// configuration. It uses XDG Base Directory paths and contains no backend
// adapter imports.
package config

import (
	"fmt"
	"net"
	"strings"
	"time"
)

// Config is the complete Kurcl configuration. Fields are populated from
// Default() before YAML decoding so omitted values retain documented defaults.
type Config struct {
	Daemon        DaemonConfig        `yaml:"daemon"`
	Core          CoreConfig          `yaml:"core"`
	SOCKS5        SOCKS5Config        `yaml:"socks5"`
	Selector      SelectorConfig      `yaml:"selector"`
	Subscriptions SubscriptionsConfig `yaml:"subscriptions"`
	Healthcheck   HealthcheckConfig   `yaml:"healthcheck"`
	Logging       LoggingConfig       `yaml:"logging"`
}

// DaemonConfig controls startup intent. AutoConnect is used only on first
// database initialization; explicit persisted connect/disconnect wins later.
type DaemonConfig struct {
	AutoConnect bool `yaml:"auto_connect"`
}

// CoreConfig selects a backend by ID and gives its executable path. Kurcl never
// downloads or executes an unverified binary. MaxNodes is the maximum runtime
// pool the core accepts; the subscription pool may be larger and must be
// partitioned by the daemon rather than failing the whole pool. The current
// resource contract caps it at 512 (one private probe listener per node).
type CoreConfig struct {
	Type     string `yaml:"type"`
	Binary   string `yaml:"binary"`
	MaxNodes int    `yaml:"max_nodes"`
}

// SOCKS5Config is the application listener. Only loopback bindings are allowed
// until authentication and LAN access are implemented.
type SOCKS5Config struct {
	Listen string `yaml:"listen"`
	Port   int    `yaml:"port"`
}

// Address returns host:port, bracketing IPv6 literals. A valid single bracket
// pair around an IPv6 literal is accepted and normalized; validation rejects
// malformed brackets before Address is used.
func (c SOCKS5Config) Address() string {
	host := c.Listen
	if normalized, err := normalizeListenHost(c.Listen); err == nil {
		host = normalized
		// Preserve explicit IPv6 brackets when the caller wrote them, even if
		// net canonicalizes an IPv4-mapped address to dotted form.
		trimmed := strings.TrimSpace(c.Listen)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			host = trimmed[1 : len(trimmed)-1]
		}
	}
	return net.JoinHostPort(host, fmt.Sprintf("%d", c.Port))
}

// SelectorConfig configures the backend-neutral sticky selector.
type SelectorConfig struct {
	Strategy         string         `yaml:"strategy"`
	Failback         bool           `yaml:"failback"`
	SelectionTimeout Duration       `yaml:"selection_timeout"`
	Cooldown         CooldownConfig `yaml:"cooldown"`
}

// CooldownConfig bounds failed-candidate recovery cooldown.
type CooldownConfig struct {
	Initial Duration `yaml:"initial"`
	Maximum Duration `yaml:"maximum"`
}

// SubscriptionsConfig controls refresh and bounded fetching.
type SubscriptionsConfig struct {
	RefreshInterval      Duration `yaml:"refresh_interval"`
	FetchMode            string   `yaml:"fetch_mode"`
	ProxyURL             string   `yaml:"proxy_url,omitempty"`
	FetchTimeout         Duration `yaml:"fetch_timeout"`
	MaxConcurrentFetches int      `yaml:"max_concurrent_fetches"`
	MaxResponseBytes     int      `yaml:"max_response_bytes"`
	MaxNodes             int      `yaml:"max_nodes"`
	MaxLineBytes         int      `yaml:"max_line_bytes"`
	MaxAttempts          int      `yaml:"max_attempts"`
}

// HealthcheckConfig configures exactly the three logical checks.
type HealthcheckConfig struct {
	ActiveInterval   Duration          `yaml:"active_interval"`
	StandbyInterval  Duration          `yaml:"standby_interval"`
	Concurrency      int               `yaml:"concurrency"`
	FailureThreshold int               `yaml:"failure_threshold"`
	MaxResultAge     Duration          `yaml:"max_result_age"`
	VPNConnect       ConnectivityCheck `yaml:"vpn_connect"`
	FallbackConnect  ConnectivityCheck `yaml:"fallback_connect"`
	Ping             PingCheck         `yaml:"ping"`
}

// ConnectivityCheck is a proxied HTTPS connectivity target.
type ConnectivityCheck struct {
	URL            string   `yaml:"url"`
	ExpectedStatus int      `yaml:"expected_status"`
	Timeout        Duration `yaml:"timeout"`
}

// PingCheck configures comparable proxied latency sampling.
type PingCheck struct {
	URL            string   `yaml:"url"`
	ExpectedStatus int      `yaml:"expected_status"`
	Samples        int      `yaml:"samples"`
	Timeout        Duration `yaml:"timeout"`
	Aggregation    string   `yaml:"aggregation"`
}

// LoggingConfig controls structured logging.
type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// Default returns the documented TASK defaults.
func Default() Config {
	return Config{
		Daemon: DaemonConfig{AutoConnect: true},
		Core: CoreConfig{
			Type:     "mihomo",
			Binary:   "/usr/bin/mihomo",
			MaxNodes: 128,
		},
		SOCKS5: SOCKS5Config{Listen: "127.0.0.1", Port: 1080},
		Selector: SelectorConfig{
			Strategy:         "sticky-lowest-latency",
			Failback:         false,
			SelectionTimeout: Duration(60 * time.Second),
			Cooldown: CooldownConfig{
				Initial: Duration(30 * time.Second),
				Maximum: Duration(5 * time.Minute),
			},
		},
		Subscriptions: SubscriptionsConfig{
			RefreshInterval:      Duration(6 * time.Hour),
			FetchMode:            "direct",
			FetchTimeout:         Duration(30 * time.Second),
			MaxConcurrentFetches: 4,
			MaxResponseBytes:     8 << 20,
			MaxNodes:             5000,
			MaxLineBytes:         64 << 10,
			MaxAttempts:          3,
		},
		Healthcheck: HealthcheckConfig{
			ActiveInterval:   Duration(10 * time.Second),
			StandbyInterval:  Duration(120 * time.Second),
			Concurrency:      8,
			FailureThreshold: 2,
			MaxResultAge:     Duration(120 * time.Second),
			VPNConnect: ConnectivityCheck{
				URL:            "https://www.gstatic.com/generate_204",
				ExpectedStatus: 204,
				Timeout:        Duration(5 * time.Second),
			},
			FallbackConnect: ConnectivityCheck{
				URL:            "https://cp.cloudflare.com/generate_204",
				ExpectedStatus: 204,
				Timeout:        Duration(5 * time.Second),
			},
			Ping: PingCheck{
				URL:            "https://www.gstatic.com/generate_204",
				ExpectedStatus: 204,
				Samples:        3,
				Timeout:        Duration(5 * time.Second),
				Aggregation:    "median",
			},
		},
		Logging: LoggingConfig{Level: "info", Format: "text"},
	}
}
