package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SettingKind identifies how a setting value is parsed and which widget an
// editor should use. It is a UI hint, not a security boundary: every write is
// still validated by Config.Validate.
type SettingKind string

const (
	SettingBool     SettingKind = "bool"
	SettingInt      SettingKind = "int"
	SettingDuration SettingKind = "duration"
	SettingString   SettingKind = "string"
	SettingURL      SettingKind = "url"
	SettingPath     SettingKind = "path"
	SettingEnum     SettingKind = "enum"
	SettingListen   SettingKind = "listen"
)

// SettingGroup is one editable category of settings.
type SettingGroup struct {
	Name  string
	Label string
}

// Setting describes one editable configuration key.
type Setting struct {
	Key     string
	Label   string
	Group   string
	Kind    SettingKind
	Options []string
	// ReadOnly marks values that are displayed but cannot be written through
	// the settings API (informational rows such as the config path).
	ReadOnly bool
	// Secret marks values that are never returned verbatim.
	Secret bool
}

// SettingGroups returns the editable categories in display order.
func SettingGroups() []SettingGroup {
	return []SettingGroup{
		{Name: "general", Label: "General"},
		{Name: "socks5", Label: "SOCKS5 listener"},
		{Name: "core", Label: "Core"},
		{Name: "selection", Label: "Selection"},
		{Name: "healthcheck", Label: "Health checks"},
		{Name: "subscriptions", Label: "Subscriptions"},
		{Name: "logging", Label: "Logging"},
	}
}

// Settings returns every editable setting in stable display order. Keys are
// unique and correspond to ApplySetting/SettingValue.
func Settings() []Setting {
	return []Setting{
		{Key: "daemon.auto_connect", Label: "Auto-connect (first initialization)", Group: "general", Kind: SettingBool},

		{Key: "socks5.listen", Label: "Listen address", Group: "socks5", Kind: SettingListen},
		{Key: "socks5.port", Label: "Port", Group: "socks5", Kind: SettingInt},

		{Key: "core.type", Label: "Adapter", Group: "core", Kind: SettingEnum, Options: []string{"mihomo"}},
		{Key: "core.binary", Label: "Executable", Group: "core", Kind: SettingPath},
		{Key: "core.max_nodes", Label: "Max loaded nodes", Group: "core", Kind: SettingInt},

		{Key: "selector.strategy", Label: "Strategy", Group: "selection", Kind: SettingEnum, Options: []string{"sticky-lowest-latency"}},
		{Key: "selector.failback", Label: "Automatic failback", Group: "selection", Kind: SettingBool},
		{Key: "selector.selection_timeout", Label: "Selection timeout", Group: "selection", Kind: SettingDuration},
		{Key: "selector.cooldown.initial", Label: "Cooldown initial", Group: "selection", Kind: SettingDuration},
		{Key: "selector.cooldown.maximum", Label: "Cooldown maximum", Group: "selection", Kind: SettingDuration},

		{Key: "healthcheck.active_interval", Label: "Active interval", Group: "healthcheck", Kind: SettingDuration},
		{Key: "healthcheck.standby_interval", Label: "Standby interval", Group: "healthcheck", Kind: SettingDuration},
		{Key: "healthcheck.concurrency", Label: "Concurrency", Group: "healthcheck", Kind: SettingInt},
		{Key: "healthcheck.failure_threshold", Label: "Failure threshold", Group: "healthcheck", Kind: SettingInt},
		{Key: "healthcheck.max_result_age", Label: "Max result age", Group: "healthcheck", Kind: SettingDuration},
		{Key: "healthcheck.vpn_connect.url", Label: "VPN connect URL", Group: "healthcheck", Kind: SettingURL},
		{Key: "healthcheck.vpn_connect.expected_status", Label: "VPN expected status", Group: "healthcheck", Kind: SettingInt},
		{Key: "healthcheck.vpn_connect.timeout", Label: "VPN timeout", Group: "healthcheck", Kind: SettingDuration},
		{Key: "healthcheck.fallback_connect.url", Label: "Fallback URL", Group: "healthcheck", Kind: SettingURL},
		{Key: "healthcheck.fallback_connect.expected_status", Label: "Fallback expected status", Group: "healthcheck", Kind: SettingInt},
		{Key: "healthcheck.fallback_connect.timeout", Label: "Fallback timeout", Group: "healthcheck", Kind: SettingDuration},
		{Key: "healthcheck.ping.url", Label: "Ping URL", Group: "healthcheck", Kind: SettingURL},
		{Key: "healthcheck.ping.expected_status", Label: "Ping expected status", Group: "healthcheck", Kind: SettingInt},
		{Key: "healthcheck.ping.samples", Label: "Ping samples", Group: "healthcheck", Kind: SettingInt},
		{Key: "healthcheck.ping.timeout", Label: "Ping timeout", Group: "healthcheck", Kind: SettingDuration},
		{Key: "healthcheck.ping.aggregation", Label: "Ping aggregation", Group: "healthcheck", Kind: SettingEnum, Options: []string{"median"}},

		{Key: "subscriptions.refresh_interval", Label: "Default refresh interval", Group: "subscriptions", Kind: SettingDuration},
		{Key: "subscriptions.fetch_mode", Label: "Default fetch mode", Group: "subscriptions", Kind: SettingEnum, Options: []string{"direct", "proxy"}},
		{Key: "subscriptions.proxy_url", Label: "Fetch proxy", Group: "subscriptions", Kind: SettingURL, Secret: true},
		{Key: "subscriptions.fetch_timeout", Label: "Fetch timeout", Group: "subscriptions", Kind: SettingDuration},
		{Key: "subscriptions.max_concurrent_fetches", Label: "Max concurrent fetches", Group: "subscriptions", Kind: SettingInt},
		{Key: "subscriptions.max_response_bytes", Label: "Max response bytes", Group: "subscriptions", Kind: SettingInt},
		{Key: "subscriptions.max_nodes", Label: "Max nodes", Group: "subscriptions", Kind: SettingInt},
		{Key: "subscriptions.max_line_bytes", Label: "Max line bytes", Group: "subscriptions", Kind: SettingInt},
		{Key: "subscriptions.max_attempts", Label: "Max attempts", Group: "subscriptions", Kind: SettingInt},

		{Key: "logging.level", Label: "Level", Group: "logging", Kind: SettingEnum, Options: []string{"debug", "info", "warn", "error"}},
		{Key: "logging.format", Label: "Format", Group: "logging", Kind: SettingEnum, Options: []string{"text", "json"}},
	}
}

// SecretPlaceholder is returned by SettingValue for a configured secret.
const SecretPlaceholder = "<configured; redacted>"

// LookupSetting returns the descriptor for key.
func LookupSetting(key string) (Setting, bool) {
	for _, s := range Settings() {
		if s.Key == key {
			return s, true
		}
	}
	return Setting{}, false
}

// SettingValue returns the display value for key. Secrets are redacted; an
// empty secret is returned as an empty string so an editor can tell whether it
// is configured.
func (c Config) SettingValue(key string) (string, error) {
	switch key {
	case "daemon.auto_connect":
		return strconv.FormatBool(c.Daemon.AutoConnect), nil
	case "socks5.listen":
		return c.SOCKS5.Listen, nil
	case "socks5.port":
		return strconv.Itoa(c.SOCKS5.Port), nil
	case "core.type":
		return c.Core.Type, nil
	case "core.binary":
		return c.Core.Binary, nil
	case "core.max_nodes":
		return strconv.Itoa(c.Core.MaxNodes), nil
	case "selector.strategy":
		return c.Selector.Strategy, nil
	case "selector.failback":
		return strconv.FormatBool(c.Selector.Failback), nil
	case "selector.selection_timeout":
		return c.Selector.SelectionTimeout.String(), nil
	case "selector.cooldown.initial":
		return c.Selector.Cooldown.Initial.String(), nil
	case "selector.cooldown.maximum":
		return c.Selector.Cooldown.Maximum.String(), nil
	case "healthcheck.active_interval":
		return c.Healthcheck.ActiveInterval.String(), nil
	case "healthcheck.standby_interval":
		return c.Healthcheck.StandbyInterval.String(), nil
	case "healthcheck.concurrency":
		return strconv.Itoa(c.Healthcheck.Concurrency), nil
	case "healthcheck.failure_threshold":
		return strconv.Itoa(c.Healthcheck.FailureThreshold), nil
	case "healthcheck.max_result_age":
		return c.Healthcheck.MaxResultAge.String(), nil
	case "healthcheck.vpn_connect.url":
		return c.Healthcheck.VPNConnect.URL, nil
	case "healthcheck.vpn_connect.expected_status":
		return strconv.Itoa(c.Healthcheck.VPNConnect.ExpectedStatus), nil
	case "healthcheck.vpn_connect.timeout":
		return c.Healthcheck.VPNConnect.Timeout.String(), nil
	case "healthcheck.fallback_connect.url":
		return c.Healthcheck.FallbackConnect.URL, nil
	case "healthcheck.fallback_connect.expected_status":
		return strconv.Itoa(c.Healthcheck.FallbackConnect.ExpectedStatus), nil
	case "healthcheck.fallback_connect.timeout":
		return c.Healthcheck.FallbackConnect.Timeout.String(), nil
	case "healthcheck.ping.url":
		return c.Healthcheck.Ping.URL, nil
	case "healthcheck.ping.expected_status":
		return strconv.Itoa(c.Healthcheck.Ping.ExpectedStatus), nil
	case "healthcheck.ping.samples":
		return strconv.Itoa(c.Healthcheck.Ping.Samples), nil
	case "healthcheck.ping.timeout":
		return c.Healthcheck.Ping.Timeout.String(), nil
	case "healthcheck.ping.aggregation":
		return c.Healthcheck.Ping.Aggregation, nil
	case "subscriptions.refresh_interval":
		return c.Subscriptions.RefreshInterval.String(), nil
	case "subscriptions.fetch_mode":
		return c.Subscriptions.FetchMode, nil
	case "subscriptions.proxy_url":
		if strings.TrimSpace(c.Subscriptions.ProxyURL) == "" {
			return "", nil
		}
		return SecretPlaceholder, nil
	case "subscriptions.fetch_timeout":
		return c.Subscriptions.FetchTimeout.String(), nil
	case "subscriptions.max_concurrent_fetches":
		return strconv.Itoa(c.Subscriptions.MaxConcurrentFetches), nil
	case "subscriptions.max_response_bytes":
		return strconv.Itoa(c.Subscriptions.MaxResponseBytes), nil
	case "subscriptions.max_nodes":
		return strconv.Itoa(c.Subscriptions.MaxNodes), nil
	case "subscriptions.max_line_bytes":
		return strconv.Itoa(c.Subscriptions.MaxLineBytes), nil
	case "subscriptions.max_attempts":
		return strconv.Itoa(c.Subscriptions.MaxAttempts), nil
	case "logging.level":
		return c.Logging.Level, nil
	case "logging.format":
		return c.Logging.Format, nil
	}
	return "", fmt.Errorf("unknown setting %q", key)
}

// ApplySetting parses value for key and stores it. It does not run Validate;
// callers apply a batch and validate once so cross-field rules are enforced.
// A configured secret may be replaced by its redacted placeholder only when it
// is unchanged, which ApplySetting cannot detect; callers must send secrets
// only when the user actually edits them.
func (c *Config) ApplySetting(key, value string) error {
	setting, ok := LookupSetting(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	if setting.ReadOnly {
		return fmt.Errorf("setting %q is read-only", key)
	}
	value = strings.TrimSpace(value)
	parseBool := func() (bool, error) {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return false, fmt.Errorf("%s: %q is not a boolean", key, value)
		}
		return parsed, nil
	}
	parseInt := func() (int, error) {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return 0, fmt.Errorf("%s: %q is not an integer", key, value)
		}
		return parsed, nil
	}
	parseDuration := func() (Duration, error) {
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return 0, fmt.Errorf("%s: %q is not a duration (examples: 30s, 5m, 2h)", key, value)
		}
		return Duration(parsed), nil
	}
	requireEnum := func() error {
		for _, option := range setting.Options {
			if value == option {
				return nil
			}
		}
		return fmt.Errorf("%s must be one of %s", key, strings.Join(setting.Options, ", "))
	}

	switch key {
	case "daemon.auto_connect":
		parsed, err := parseBool()
		if err != nil {
			return err
		}
		c.Daemon.AutoConnect = parsed
	case "socks5.listen":
		c.SOCKS5.Listen = value
	case "socks5.port":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.SOCKS5.Port = parsed
	case "core.type":
		if err := requireEnum(); err != nil {
			return err
		}
		c.Core.Type = value
	case "core.binary":
		c.Core.Binary = value
	case "core.max_nodes":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Core.MaxNodes = parsed
	case "selector.strategy":
		if err := requireEnum(); err != nil {
			return err
		}
		c.Selector.Strategy = value
	case "selector.failback":
		parsed, err := parseBool()
		if err != nil {
			return err
		}
		c.Selector.Failback = parsed
	case "selector.selection_timeout":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Selector.SelectionTimeout = parsed
	case "selector.cooldown.initial":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Selector.Cooldown.Initial = parsed
	case "selector.cooldown.maximum":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Selector.Cooldown.Maximum = parsed
	case "healthcheck.active_interval":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Healthcheck.ActiveInterval = parsed
	case "healthcheck.standby_interval":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Healthcheck.StandbyInterval = parsed
	case "healthcheck.concurrency":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Healthcheck.Concurrency = parsed
	case "healthcheck.failure_threshold":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Healthcheck.FailureThreshold = parsed
	case "healthcheck.max_result_age":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Healthcheck.MaxResultAge = parsed
	case "healthcheck.vpn_connect.url":
		c.Healthcheck.VPNConnect.URL = value
	case "healthcheck.vpn_connect.expected_status":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Healthcheck.VPNConnect.ExpectedStatus = parsed
	case "healthcheck.vpn_connect.timeout":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Healthcheck.VPNConnect.Timeout = parsed
	case "healthcheck.fallback_connect.url":
		c.Healthcheck.FallbackConnect.URL = value
	case "healthcheck.fallback_connect.expected_status":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Healthcheck.FallbackConnect.ExpectedStatus = parsed
	case "healthcheck.fallback_connect.timeout":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Healthcheck.FallbackConnect.Timeout = parsed
	case "healthcheck.ping.url":
		c.Healthcheck.Ping.URL = value
	case "healthcheck.ping.expected_status":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Healthcheck.Ping.ExpectedStatus = parsed
	case "healthcheck.ping.samples":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Healthcheck.Ping.Samples = parsed
	case "healthcheck.ping.timeout":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Healthcheck.Ping.Timeout = parsed
	case "healthcheck.ping.aggregation":
		if err := requireEnum(); err != nil {
			return err
		}
		c.Healthcheck.Ping.Aggregation = value
	case "subscriptions.refresh_interval":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Subscriptions.RefreshInterval = parsed
	case "subscriptions.fetch_mode":
		if err := requireEnum(); err != nil {
			return err
		}
		c.Subscriptions.FetchMode = value
	case "subscriptions.proxy_url":
		c.Subscriptions.ProxyURL = value
	case "subscriptions.fetch_timeout":
		parsed, err := parseDuration()
		if err != nil {
			return err
		}
		c.Subscriptions.FetchTimeout = parsed
	case "subscriptions.max_concurrent_fetches":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Subscriptions.MaxConcurrentFetches = parsed
	case "subscriptions.max_response_bytes":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Subscriptions.MaxResponseBytes = parsed
	case "subscriptions.max_nodes":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Subscriptions.MaxNodes = parsed
	case "subscriptions.max_line_bytes":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Subscriptions.MaxLineBytes = parsed
	case "subscriptions.max_attempts":
		parsed, err := parseInt()
		if err != nil {
			return err
		}
		c.Subscriptions.MaxAttempts = parsed
	case "logging.level":
		if err := requireEnum(); err != nil {
			return err
		}
		c.Logging.Level = value
	case "logging.format":
		if err := requireEnum(); err != nil {
			return err
		}
		c.Logging.Format = value
	default:
		return fmt.Errorf("unknown setting %q", key)
	}
	return nil
}
