package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/nrf24l01/kurcl/internal/config"
	"github.com/nrf24l01/kurcl/internal/daemon"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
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

// View returns the active configuration (already redacted) plus typed,
// editable settings. It intentionally shows the running configuration plus the
// on-disk values an editor would change: GetConfig is a truthful view of what
// the daemon is actually using, and Category fields reflect the on-disk file so
// an edit round-trips. The YAML field is the running (redacted) configuration.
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
	// Fields reflect what an editor would change: the on-disk file when it is
	// present and valid, otherwise the active configuration. The YAML above is
	// always the running configuration.
	fields := active
	if onDisk, loadErr := config.Load(r.paths.ConfigFile); loadErr == nil {
		fields = onDisk
	}
	warnings := []string{
		"this is the active configuration",
		"settings can be saved from the UI or `kurctctl config set key=value`; kurcld applies them at startup, so a restart is required",
	}
	if warning := r.diskDriftWarning(active); warning != "" {
		warnings = append(warnings, warning)
	}
	return daemon.ConfigView{
		YAML:            string(data),
		Path:            r.paths.ConfigFile,
		Warnings:        warnings,
		Revision:        revision,
		ReadOnly:        false,
		Categories:      configCategories(fields, r.paths.ConfigFile),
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

// configCategories builds the typed settings projection from the single source
// of truth in config.Settings(). Values are redacted; Kind/Options drive the
// editor widget so the TUI never guesses a field type.
func configCategories(cfg config.Config, configPath string) []daemon.ConfigCategory {
	groups := config.SettingGroups()
	out := make([]daemon.ConfigCategory, 0, len(groups)+1)
	for _, group := range groups {
		out = append(out, daemon.ConfigCategory{Name: group.Name, Label: group.Label})
	}
	index := make(map[string]int, len(out))
	for i := range out {
		index[out[i].Name] = i
	}
	for _, setting := range config.Settings() {
		value, err := cfg.SettingValue(setting.Key)
		if err != nil {
			value = ""
		}
		field := daemon.ConfigField{
			Key:      setting.Key,
			Label:    setting.Label,
			Value:    value,
			ReadOnly: setting.ReadOnly,
			Secret:   setting.Secret,
			Kind:     string(setting.Kind),
			Options:  append([]string(nil), setting.Options...),
		}
		i, ok := index[setting.Group]
		if !ok {
			continue
		}
		out[i].Fields = append(out[i].Fields, field)
	}
	// Informational rows that are not writable settings.
	general := index["general"]
	out[general].Fields = append(out[general].Fields, daemon.ConfigField{
		Key: "config.path", Label: "Configuration path", Value: configPath, ReadOnly: true, Kind: "path",
	})
	return out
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

// Update validates and atomically persists edited settings to the on-disk
// configuration. It never mutates the running runtime: the daemon's policy is
// fixed at construction, so saved differences are reported as restart-required.
// The candidate is parsed from the current file (to preserve keys this build
// does not model), each update is applied, then the whole candidate is
// validated before anything is written.
func (r *Runtime) Update(ctx context.Context, expectedRevision uint64, updates []daemon.ConfigUpdate) (daemon.ConfigUpdateResult, error) {
	if err := ctx.Err(); err != nil {
		return daemon.ConfigUpdateResult{}, err
	}
	if len(updates) == 0 {
		return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: no settings supplied", contract.ErrConfigValidation)
	}
	for _, update := range updates {
		if _, ok := config.LookupSetting(update.Key); !ok {
			return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: unknown setting %q", contract.ErrConfigValidation, update.Key)
		}
	}

	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()

	r.mu.Lock()
	active := r.cfgNow
	revision := r.configRevision
	r.mu.Unlock()
	if expectedRevision != 0 && expectedRevision != revision {
		return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: expected revision %d, current revision %d",
			contract.ErrConfigConflict, expectedRevision, revision)
	}

	candidate, found, err := loadDiskCandidate(r.paths.ConfigFile)
	if err != nil {
		return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: %v", contract.ErrConfigValidation, err)
	}
	if !found {
		candidate = active
	}
	for _, update := range updates {
		if setting, ok := config.LookupSetting(update.Key); ok && setting.Secret &&
			update.Value == config.SecretPlaceholder {
			// Never persist the redacted display placeholder as a real secret.
			return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: %s is a redacted secret; enter a new value or leave it unchanged",
				contract.ErrConfigValidation, update.Key)
		}
		if err := candidate.ApplySetting(update.Key, update.Value); err != nil {
			return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: %v", contract.ErrConfigValidation, err)
		}
	}
	if err := candidate.Validate(); err != nil {
		return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: %v", contract.ErrConfigValidation, err)
	}

	saved := true
	if candidate == active && sameAsDisk(candidate, r.paths.ConfigFile) {
		saved = false
	}
	if err := config.WriteFile(r.paths.ConfigFile, candidate); err != nil {
		return daemon.ConfigUpdateResult{}, fmt.Errorf("%w: write configuration: %v", contract.ErrConfigValidation, err)
	}

	restart := restartRequiredReasons(active, candidate)
	applyState := daemon.ConfigRestartRequired
	warnings := []string{"saved to " + r.paths.ConfigFile + "; restart kurcld to apply it"}
	if len(restart) == 0 {
		applyState = daemon.ConfigApplied
		warnings = []string{"saved to " + r.paths.ConfigFile + "; matches the running daemon"}
	} else if saved && candidate == active {
		warnings = []string{"saved to " + r.paths.ConfigFile + "; running daemon already matches it"}
	}
	r.setConfigApplyState(applyState, restart)

	// Bump the revision on every successful save so a stale editor can detect
	// that someone else wrote the file.
	r.mu.Lock()
	r.configRevision++
	newRevision := r.configRevision
	r.mu.Unlock()

	view, viewErr := r.View(ctx)
	var status daemon.Status
	var statusErr error
	if r.service != nil {
		status, statusErr = r.service.Status(ctx)
	}
	result := daemon.ConfigUpdateResult{
		Saved:           saved,
		Revision:        newRevision,
		Warnings:        warnings,
		ApplyState:      applyState,
		RestartRequired: restart,
		View:            view,
		Status:          status,
	}
	if viewErr != nil {
		return result, viewErr
	}
	return result, statusErr
}

// loadDiskCandidate loads the on-disk config when it exists. A missing file is
// reported with found=false; any other error (including invalid YAML) is
// returned so an edit cannot silently overwrite a broken file with defaults.
func loadDiskCandidate(path string) (config.Config, bool, error) {
	candidate, err := config.Load(path)
	if err == nil {
		return candidate, true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return config.Config{}, false, nil
	}
	return config.Config{}, false, err
}

// sameAsDisk reports whether cfg already matches the on-disk file.
func sameAsDisk(cfg config.Config, path string) bool {
	onDisk, err := config.Load(path)
	return err == nil && onDisk == cfg
}
