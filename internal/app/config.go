package app

import (
	"context"
	"fmt"
	"os"

	"github.com/Technik12345/kurcl/internal/config"
	"github.com/Technik12345/kurcl/internal/daemon"
)

// Config I/O is a composition concern, so the runtime implements the daemon's
// ConfigController. The neutral daemon forwards GetConfig/ReloadConfig here and
// reconciles the pool after a successful reload.

// View returns the effective configuration as already-redacted YAML.
func (r *Runtime) View(ctx context.Context) (daemon.ConfigView, error) {
	if err := ctx.Err(); err != nil {
		return daemon.ConfigView{}, err
	}
	r.mu.Lock()
	cfg := r.cfgNow
	r.mu.Unlock()
	data, err := cfg.RedactedYAML()
	if err != nil {
		return daemon.ConfigView{}, err
	}
	return daemon.ConfigView{
		YAML: string(data),
		Path: r.paths.ConfigFile,
		Warnings: []string{
			"changes to core, selector, health-check, subscription scheduling or logging require a daemon restart",
		},
	}, nil
}

// Reload validates a replacement configuration and writes it atomically. An
// empty YAML reloads the on-disk file. Invalid input leaves the working file and
// runtime untouched. Because the neutral daemon's policy configuration is fixed
// at construction, changes that affect live behavior are reported as
// restart-required warnings rather than silently ignored or half-applied.
func (r *Runtime) Reload(ctx context.Context, yamlText string) (daemon.ReloadResult, error) {
	if err := ctx.Err(); err != nil {
		return daemon.ReloadResult{}, err
	}

	var next config.Config
	var err error
	if yamlText == "" {
		next, err = config.Load(r.paths.ConfigFile)
	} else {
		next, err = config.Parse([]byte(yamlText))
	}
	if err != nil {
		status, _ := r.service.Status(ctx)
		return daemon.ReloadResult{Applied: false, Warnings: []string{err.Error()}, Status: status}, nil
	}

	if yamlText != "" {
		if err := config.WriteFile(r.paths.ConfigFile, next); err != nil {
			status, _ := r.service.Status(ctx)
			return daemon.ReloadResult{Applied: false, Warnings: []string{err.Error()}, Status: status}, nil
		}
	}

	r.mu.Lock()
	previous := r.cfgNow
	r.cfgNow = next
	r.mu.Unlock()

	warnings := restartWarnings(previous, next)
	status, statusErr := r.service.Status(ctx)
	return daemon.ReloadResult{Applied: true, Warnings: warnings, Status: status}, statusErr
}

func restartWarnings(previous, next config.Config) []string {
	var warnings []string
	if previous.Core.Type != next.Core.Type || previous.Core.Binary != next.Core.Binary || previous.Core.MaxNodes != next.Core.MaxNodes {
		warnings = append(warnings, "core.type/core.binary/core.max_nodes changes require a daemon restart")
	}
	if previous.SOCKS5 != next.SOCKS5 {
		warnings = append(warnings, "socks5 listener changes require a daemon restart")
	}
	if previous.Selector != next.Selector {
		warnings = append(warnings, "selector changes require a daemon restart")
	}
	if previous.Healthcheck != next.Healthcheck {
		warnings = append(warnings, "healthcheck changes require a daemon restart")
	}
	if previous.Subscriptions != next.Subscriptions {
		warnings = append(warnings, "subscription fetch/refresh changes take effect for new operations; refresh scheduling requires a daemon restart")
	}
	if previous.Daemon != next.Daemon {
		warnings = append(warnings, "daemon.auto_connect applies only on first initialization; it is not re-applied")
	}
	if previous.Logging != next.Logging {
		warnings = append(warnings, "logging changes require a daemon restart")
	}
	return warnings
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
