package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// Paths are Kurcl's XDG-resolved filesystem locations.
type Paths struct {
	ConfigFile   string
	DataDir      string
	DatabaseFile string
	StateDir     string
	RuntimeDir   string
	DaemonSocket string
	CoreSocket   string
}

// DefaultPaths resolves paths from the current process environment.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}
	return ResolvePaths(os.Getenv, home)
}

// ResolvePaths applies XDG Base Directory rules with environment overrides.
// Relative XDG values are rejected because they are not portable or private.
func ResolvePaths(getenv func(string) string, home string) (Paths, error) {
	if home == "" {
		return Paths{}, fmt.Errorf("home directory must not be empty")
	}
	configHome, err := xdgDir(getenv, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err != nil {
		return Paths{}, err
	}
	dataHome, err := xdgDir(getenv, "XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	if err != nil {
		return Paths{}, err
	}
	stateHome, err := xdgDir(getenv, "XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	if err != nil {
		return Paths{}, err
	}
	runtimeBase := getenv("XDG_RUNTIME_DIR")
	if runtimeBase == "" {
		runtimeBase = fmt.Sprintf("/run/user/%d", os.Getuid())
		if _, statErr := os.Stat(runtimeBase); statErr != nil {
			runtimeBase = filepath.Join(stateHome, "run")
		}
	} else if !filepath.IsAbs(runtimeBase) {
		return Paths{}, fmt.Errorf("XDG_RUNTIME_DIR must be an absolute path")
	}

	dataDir := filepath.Join(dataHome, "kurcl")
	stateDir := filepath.Join(stateHome, "kurcl")
	runtimeDir := filepath.Join(runtimeBase, "kurcl")
	return Paths{
		ConfigFile:   filepath.Join(configHome, "kurcl", "config.yaml"),
		DataDir:      dataDir,
		DatabaseFile: filepath.Join(dataDir, "state.db"),
		StateDir:     stateDir,
		RuntimeDir:   runtimeDir,
		DaemonSocket: filepath.Join(runtimeDir, "daemon.sock"),
		CoreSocket:   filepath.Join(runtimeDir, "core.sock"),
	}, nil
}

func xdgDir(getenv func(string) string, key, fallback string) (string, error) {
	value := getenv(key)
	if value == "" {
		return fallback, nil
	}
	if !filepath.IsAbs(value) {
		return "", fmt.Errorf("%s must be an absolute path", key)
	}
	return value, nil
}
