package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/daemon"
)

// Config I/O is a composition concern, so the runtime implements the daemon's
// ConfigController. The neutral daemon forwards GetConfig/ReloadConfig here.
//
// MVP reload semantics: the running daemon's policy (core backend, listener,
// selector, health checks, subscription scheduling and logger) is fixed at
// construction. `config reload` therefore validates a candidate and reports
// whether it can be applied, but it never rewrites the working file and never
// half-applies a change. A change that differs from the active runtime is
// rejected with an explicit restart-required result (`applied=false`); the
// operator edits the on-disk file and restarts the service. A candidate that
// matches the active runtime is a valid no-op and is also reported as not
// applied, so no spurious core reload or membership event is triggered.

// View returns the active configuration (already redacted) and warnings. It
// intentionally shows the running configuration, not a diverged on-disk file:
// GetConfig is a truthful view of what the daemon is actually using.
func (r *Runtime) View(ctx context.Context) (daemon.ConfigView, error) {
	if err := ctx.Err(); err != nil {
		return daemon.ConfigView{}, err
	}
	r.mu.Lock()
	active := r.cfgNow
	revision := r.configRevision
	applyState := r.configApplyState
	restartRequired := append([]string(nil), r.configRestartRequired...)
	r.mu.Unlock()

	data, err := active.RedactedYAML()
	if err != nil {
		return daemon.ConfigView{}, err
	}
	warnings := []string{
		"this is the active configuration; changes to core, socks5, selector, healthcheck, subscriptions or logging require a daemon restart",
		"structured settings are read-only in this release; use the external config file and restart kurcld",
	}
	if warning := r.diskDriftWarning(active); warning != "" {
		warnings = append(warnings, warning)
	}
	return daemon.ConfigView{
		YAML:            string(data),
		Path:            r.paths.ConfigFile,
		Warnings:        warnings,
		Revision:        revision,
		ReadOnly:        true,
		Categories:      configCategories(active, r.paths.ConfigFile),
		Status:          applyState,
		RestartRequired: restartRequired,
	}, nil
}

// diskDriftWarning reports, without side effects, whether the on-disk file
// differs from the active configuration or is invalid.
func (r *Runtime) diskDriftWarning(active config.Config) string {
	onDisk, err := config.Load(r.paths.ConfigFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "on-disk configuration file does not exist; the active configuration is in use"
		}
		return "on-disk configuration is invalid or unreadable; the active configuration is in use: " + err.Error()
	}
	if onDisk == active {
		return ""
	}
	return "on-disk configuration differs from the running daemon; restart kurcld to apply it"
}

// Reload validates a candidate configuration (empty reloads from disk) and
// reports whether it can be applied. It never writes a candidate it cannot
// apply and never mutates the running runtime. The running daemon's policy is
// fixed at construction, so every live-behavior change is reported through
// RestartRequired with Applied=false; only a true no-op is accepted without a
// restart request (also Applied=false, since nothing changed).
func (r *Runtime) Reload(ctx context.Context, yamlText string) (daemon.ReloadResult, error) {
	if err := ctx.Err(); err != nil {
		return daemon.ReloadResult{}, err
	}

	var candidate config.Config
	var err error
	source := "replacement"
	if yamlText == "" {
		source = "on-disk"
		candidate, err = config.Load(r.paths.ConfigFile)
	} else {
		candidate, err = config.Parse([]byte(yamlText))
	}
	if err != nil {
		return r.reloadRejected(ctx, fmt.Sprintf("configuration is invalid and was not applied: %v", err))
	}

	// Validate the backend ID against the registry before anything else. An
	// unknown backend must never be persisted (it would brick the next start).
	if _, ok := r.registry.Lookup(candidate.Core.Type); !ok {
		return r.reloadRejected(ctx, fmt.Sprintf(
			"unknown core backend %q (registered: %v); configuration was not applied or written",
			candidate.Core.Type, r.registry.IDs()))
	}

	r.mu.Lock()
	active := r.cfgNow
	r.mu.Unlock()

	if candidate == active {
		return r.reloadRejected(ctx, fmt.Sprintf(
			"%s configuration is unchanged; the running daemon already matches it", source))
	}

	restart := restartRequiredReasons(active, candidate)
	warnings := []string{"configuration was not applied; restart kurcld to apply it"}
	if yamlText != "" {
		warnings = append(warnings, "replacement configuration was not written; edit the on-disk file and restart kurcld")
	}
	status, statusErr := r.service.Status(ctx)
	r.setConfigApplyState(daemon.ConfigRestartRequired, restart)
	r.mu.Lock()
	revision := r.configRevision
	r.mu.Unlock()
	return daemon.ReloadResult{
		Applied:           false,
		RestartRequired:   restart,
		MembershipChanged: false,
		Warnings:          warnings,
		Status:            status,
		Revision:          revision,
		ApplyState:        daemon.ConfigRestartRequired,
	}, statusErr
}

// reloadRejected returns an applied=false result with warnings. It is a clean
// rejection, not an error, so the CLI reports the reason without treating it as
// a transport failure.
func (r *Runtime) reloadRejected(ctx context.Context, warnings ...string) (daemon.ReloadResult, error) {
	status, statusErr := r.service.Status(ctx)
	r.setConfigApplyState(daemon.ConfigNotApplied, nil)
	r.mu.Lock()
	revision := r.configRevision
	r.mu.Unlock()
	return daemon.ReloadResult{
		Applied:    false,
		Warnings:   warnings,
		Status:     status,
		Revision:   revision,
		ApplyState: daemon.ConfigNotApplied,
	}, statusErr
}

func (r *Runtime) setConfigApplyState(state daemon.ConfigApplyState, restart []string) {
	r.mu.Lock()
	r.configApplyState = state
	r.configRestartRequired = append([]string(nil), restart...)
	r.mu.Unlock()
}

// restartRequiredReasons lists exactly the categories that differ and cannot be
// applied live.
func restartRequiredReasons(previous, next config.Config) []string {
	var reasons []string
	if previous.Core != next.Core {
		reasons = append(reasons, "core.type/core.binary/core.max_nodes")
	}
	if previous.SOCKS5 != next.SOCKS5 {
		reasons = append(reasons, "socks5 listener")
	}
	if previous.Selector != next.Selector {
		reasons = append(reasons, "selector")
	}
	if previous.Healthcheck != next.Healthcheck {
		reasons = append(reasons, "healthcheck")
	}
	if previous.Subscriptions != next.Subscriptions {
		reasons = append(reasons, "subscription fetch/refresh")
	}
	if previous.Daemon != next.Daemon {
		reasons = append(reasons, "daemon.auto_connect (first initialization only)")
	}
	if previous.Logging != next.Logging {
		reasons = append(reasons, "logging")
	}
	return reasons
}

// configCategories builds the typed read-only settings projection. Every field
// is explicitly read-only; this release has no writable policy RPC.
func configCategories(cfg config.Config, configPath string) []daemon.ConfigCategory {
	field := func(key, label, value string) daemon.ConfigField {
		return daemon.ConfigField{Key: key, Label: label, Value: value, ReadOnly: true}
	}
	secretField := func(key, label, value string) daemon.ConfigField {
		return daemon.ConfigField{Key: key, Label: label, Value: value, ReadOnly: true, Secret: true}
	}
	proxyValue := cfg.Subscriptions.ProxyURL
	if proxyValue != "" {
		proxyValue = "<configured; redacted>"
	}
	return []daemon.ConfigCategory{
		{Name: "general", Label: "General", Fields: []daemon.ConfigField{
			field("daemon.auto_connect", "Auto-connect (first initialization)", fmt.Sprintf("%t", cfg.Daemon.AutoConnect)),
			field("config.path", "Configuration path", configPath),
		}},
		{Name: "socks5", Label: "SOCKS5 listener", Fields: []daemon.ConfigField{
			field("socks5.listen", "Listen address", cfg.SOCKS5.Listen),
			field("socks5.port", "Port", fmt.Sprintf("%d", cfg.SOCKS5.Port)),
			field("socks5.direct_fallback", "Direct fallback", "Disabled (required)"),
		}},
		{Name: "core", Label: "Core", Fields: []daemon.ConfigField{
			field("core.type", "Adapter", cfg.Core.Type),
			field("core.binary", "Executable", cfg.Core.Binary),
			field("core.max_nodes", "Max loaded nodes", fmt.Sprintf("%d", cfg.Core.MaxNodes)),
		}},
		{Name: "selection", Label: "Selection", Fields: []daemon.ConfigField{
			field("selector.strategy", "Strategy", cfg.Selector.Strategy),
			field("selector.failback", "Automatic failback", fmt.Sprintf("%t", cfg.Selector.Failback)),
			field("selector.selection_timeout", "Selection timeout", cfg.Selector.SelectionTimeout.String()),
			field("selector.cooldown.initial", "Cooldown initial", cfg.Selector.Cooldown.Initial.String()),
			field("selector.cooldown.maximum", "Cooldown maximum", cfg.Selector.Cooldown.Maximum.String()),
		}},
		{Name: "healthcheck", Label: "Health checks", Fields: []daemon.ConfigField{
			field("healthcheck.active_interval", "Active interval", cfg.Healthcheck.ActiveInterval.String()),
			field("healthcheck.standby_interval", "Standby interval", cfg.Healthcheck.StandbyInterval.String()),
			field("healthcheck.concurrency", "Concurrency", fmt.Sprintf("%d", cfg.Healthcheck.Concurrency)),
			field("healthcheck.failure_threshold", "Failure threshold", fmt.Sprintf("%d", cfg.Healthcheck.FailureThreshold)),
			field("healthcheck.max_result_age", "Max result age", cfg.Healthcheck.MaxResultAge.String()),
			field("healthcheck.vpn_connect.url", "VPN connect URL", cfg.Healthcheck.VPNConnect.URL),
			field("healthcheck.vpn_connect.expected_status", "VPN expected status", fmt.Sprintf("%d", cfg.Healthcheck.VPNConnect.ExpectedStatus)),
			field("healthcheck.vpn_connect.timeout", "VPN timeout", cfg.Healthcheck.VPNConnect.Timeout.String()),
			field("healthcheck.fallback_connect.url", "Fallback URL", cfg.Healthcheck.FallbackConnect.URL),
			field("healthcheck.fallback_connect.expected_status", "Fallback expected status", fmt.Sprintf("%d", cfg.Healthcheck.FallbackConnect.ExpectedStatus)),
			field("healthcheck.fallback_connect.timeout", "Fallback timeout", cfg.Healthcheck.FallbackConnect.Timeout.String()),
			field("healthcheck.ping.url", "Ping URL", cfg.Healthcheck.Ping.URL),
			field("healthcheck.ping.expected_status", "Ping expected status", fmt.Sprintf("%d", cfg.Healthcheck.Ping.ExpectedStatus)),
			field("healthcheck.ping.samples", "Ping samples", fmt.Sprintf("%d", cfg.Healthcheck.Ping.Samples)),
			field("healthcheck.ping.timeout", "Ping timeout", cfg.Healthcheck.Ping.Timeout.String()),
			field("healthcheck.ping.aggregation", "Ping aggregation", cfg.Healthcheck.Ping.Aggregation),
		}},
		{Name: "subscriptions", Label: "Subscriptions", Fields: []daemon.ConfigField{
			field("subscriptions.refresh_interval", "Default refresh interval", cfg.Subscriptions.RefreshInterval.String()),
			field("subscriptions.fetch_mode", "Default fetch mode", cfg.Subscriptions.FetchMode),
			secretField("subscriptions.proxy_url", "Fetch proxy", proxyValue),
			field("subscriptions.fetch_timeout", "Fetch timeout", cfg.Subscriptions.FetchTimeout.String()),
			field("subscriptions.max_concurrent_fetches", "Max concurrent fetches", fmt.Sprintf("%d", cfg.Subscriptions.MaxConcurrentFetches)),
			field("subscriptions.max_response_bytes", "Max response bytes", fmt.Sprintf("%d", cfg.Subscriptions.MaxResponseBytes)),
			field("subscriptions.max_nodes", "Max nodes", fmt.Sprintf("%d", cfg.Subscriptions.MaxNodes)),
			field("subscriptions.max_attempts", "Max attempts", fmt.Sprintf("%d", cfg.Subscriptions.MaxAttempts)),
		}},
		{Name: "logging", Label: "Logging", Fields: []daemon.ConfigField{
			field("logging.level", "Level", cfg.Logging.Level),
			field("logging.format", "Format", cfg.Logging.Format),
		}},
	}
}

// WriteSampleConfig writes documented defaults when the config file is absent.
func WriteSampleConfig(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect config file: %w", err)
	}
	return config.WriteFile(path, config.Default())
}
