package config

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Validate rejects unknown strategies, non-loopback listeners, missing units,
// malformed health targets and unsafe fetch settings.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Core.Type) == "" {
		return fmt.Errorf("core.type must not be empty")
	}
	if strings.TrimSpace(c.Core.Binary) == "" {
		return fmt.Errorf("core.binary must not be empty")
	}

	listen := strings.TrimSpace(c.SOCKS5.Listen)
	if listen == "" {
		return fmt.Errorf("socks5.listen must not be empty")
	}
	ip := net.ParseIP(strings.Trim(listen, "[]"))
	if ip == nil {
		return fmt.Errorf("socks5.listen must be a literal loopback IP address")
	}
	if !ip.IsLoopback() {
		return fmt.Errorf("socks5.listen must be loopback; non-loopback bindings require authentication that is not implemented")
	}
	if c.SOCKS5.Port < 1 || c.SOCKS5.Port > 65535 {
		return fmt.Errorf("socks5.port must be between 1 and 65535")
	}

	if c.Selector.Strategy != "sticky-lowest-latency" {
		return fmt.Errorf("selector.strategy must be sticky-lowest-latency")
	}
	if c.Selector.Failback {
		return fmt.Errorf("selector.failback must be false in this release")
	}
	if c.Selector.SelectionTimeout.Duration() <= 0 {
		return fmt.Errorf("selector.selection_timeout must be positive")
	}
	if c.Selector.Cooldown.Initial.Duration() <= 0 {
		return fmt.Errorf("selector.cooldown.initial must be positive")
	}
	if c.Selector.Cooldown.Maximum.Duration() <= 0 {
		return fmt.Errorf("selector.cooldown.maximum must be positive")
	}
	if c.Selector.Cooldown.Maximum.Duration() < c.Selector.Cooldown.Initial.Duration() {
		return fmt.Errorf("selector.cooldown.maximum must be >= initial")
	}

	subs := c.Subscriptions
	if subs.RefreshInterval.Duration() <= 0 {
		return fmt.Errorf("subscriptions.refresh_interval must be positive")
	}
	switch subs.FetchMode {
	case "direct", "proxy":
	default:
		return fmt.Errorf("subscriptions.fetch_mode must be direct or proxy")
	}
	if subs.FetchMode == "proxy" {
		if strings.TrimSpace(subs.ProxyURL) == "" {
			return fmt.Errorf("subscriptions.proxy_url is required when fetch_mode is proxy")
		}
		parsed, err := url.Parse(subs.ProxyURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("subscriptions.proxy_url must be an absolute URL")
		}
		switch parsed.Scheme {
		case "socks5", "socks5h":
		default:
			return fmt.Errorf("subscriptions.proxy_url must use socks5 or socks5h")
		}
	}
	if subs.FetchTimeout.Duration() <= 0 {
		return fmt.Errorf("subscriptions.fetch_timeout must be positive")
	}
	if subs.MaxConcurrentFetches < 1 || subs.MaxConcurrentFetches > 32 {
		return fmt.Errorf("subscriptions.max_concurrent_fetches must be between 1 and 32")
	}
	if subs.MaxResponseBytes < 64<<10 || subs.MaxResponseBytes > 64<<20 {
		return fmt.Errorf("subscriptions.max_response_bytes must be between 65536 and 67108864")
	}
	if subs.MaxNodes < 1 || subs.MaxNodes > 100000 {
		return fmt.Errorf("subscriptions.max_nodes must be between 1 and 100000")
	}
	if subs.MaxLineBytes < 1024 || subs.MaxLineBytes > 1<<20 {
		return fmt.Errorf("subscriptions.max_line_bytes must be between 1024 and 1048576")
	}
	if subs.MaxAttempts < 1 || subs.MaxAttempts > 5 {
		return fmt.Errorf("subscriptions.max_attempts must be between 1 and 5")
	}

	h := c.Healthcheck
	if h.ActiveInterval.Duration() <= 0 {
		return fmt.Errorf("healthcheck.active_interval must be positive")
	}
	if h.StandbyInterval.Duration() <= 0 {
		return fmt.Errorf("healthcheck.standby_interval must be positive")
	}
	if h.Concurrency < 1 || h.Concurrency > 64 {
		return fmt.Errorf("healthcheck.concurrency must be between 1 and 64")
	}
	if h.FailureThreshold < 1 || h.FailureThreshold > 100 {
		return fmt.Errorf("healthcheck.failure_threshold must be between 1 and 100")
	}
	if h.MaxResultAge.Duration() <= 0 {
		return fmt.Errorf("healthcheck.max_result_age must be positive")
	}
	if err := validateConnectivity("healthcheck.vpn_connect", h.VPNConnect); err != nil {
		return err
	}
	if err := validateConnectivity("healthcheck.fallback_connect", h.FallbackConnect); err != nil {
		return err
	}
	if err := validateConnectivity("healthcheck.ping", ConnectivityCheck{
		URL: h.Ping.URL, ExpectedStatus: h.Ping.ExpectedStatus, Timeout: h.Ping.Timeout,
	}); err != nil {
		return err
	}
	if h.Ping.Samples < 1 || h.Ping.Samples > 20 {
		return fmt.Errorf("healthcheck.ping.samples must be between 1 and 20")
	}
	if h.Ping.Aggregation != "median" {
		return fmt.Errorf("healthcheck.ping.aggregation must be median")
	}

	switch c.Logging.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("logging.level must be debug, info, warn or error")
	}
	switch c.Logging.Format {
	case "text", "json":
	default:
		return fmt.Errorf("logging.format must be text or json")
	}
	return nil
}

func validateConnectivity(field string, check ConnectivityCheck) error {
	parsed, err := url.Parse(strings.TrimSpace(check.URL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("%s.url must be an absolute http(s) URL", field)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%s.url must use http or https", field)
	}
	if parsed.User != nil {
		return fmt.Errorf("%s.url must not contain credentials", field)
	}
	if check.ExpectedStatus < 100 || check.ExpectedStatus > 599 {
		return fmt.Errorf("%s.expected_status must be between 100 and 599", field)
	}
	if check.Timeout.Duration() <= 0 {
		return fmt.Errorf("%s.timeout must be positive", field)
	}
	return nil
}
