package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// MaxConfigBytes bounds configuration reads.
const MaxConfigBytes = 1 << 20

// Load reads and strictly validates a configuration file. Missing files are an
// error; use LoadOrCreate for first-run behavior. Existing config and parent
// permissions are enforced to 0600/0700 before the file is read.
func Load(path string) (Config, error) {
	if err := enforcePrivateConfig(path); err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	return Parse(data)
}

// LoadOrCreate loads path or atomically writes the documented defaults when it
// does not exist.
func LoadOrCreate(path string) (Config, error) {
	cfg, err := Load(path)
	if err == nil {
		return cfg, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}
	cfg = Default()
	if err := WriteFile(path, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Parse decodes YAML over Default(), rejects unknown fields and validates the
// result. An empty document yields defaults.
func Parse(data []byte) (Config, error) {
	if len(data) > MaxConfigBytes {
		return Config{}, fmt.Errorf("config exceeds %d bytes", MaxConfigBytes)
	}
	cfg := Default()
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return cfg, cfg.Validate()
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return Config{}, fmt.Errorf("parse config: %w", err)
		}
		return Config{}, fmt.Errorf("parse config: multiple YAML documents are not allowed")
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Marshal renders the configuration as YAML.
func (c Config) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return data, nil
}

// Redacted returns a copy safe for display. The only credential-bearing config
// field today is an optional subscription fetch proxy URL.
func (c Config) Redacted() Config {
	// Clearing (rather than replacing with an invalid placeholder) keeps the
	// redacted view parseable while removing any proxy credentials.
	c.Subscriptions.ProxyURL = ""
	return c
}

// RedactedYAML renders the redacted configuration view. It intentionally does
// not re-validate the redacted copy: removing a required secret makes the view
// display-only, just like a redacted node.
func (c Config) RedactedYAML() ([]byte, error) {
	data, err := yaml.Marshal(c.Redacted())
	if err != nil {
		return nil, fmt.Errorf("marshal redacted config: %w", err)
	}
	return data, nil
}

// WriteFile validates and atomically writes a private (0600) config file. The
// parent directory is created/enforced as 0700. An invalid config leaves any
// existing file untouched.
func WriteFile(path string, cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("config path must be absolute")
	}
	if existing, err := os.Lstat(path); err == nil && existing.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("config path must not be a symlink")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect config path: %w", err)
	}
	data, err := cfg.Marshal()
	if err != nil {
		return err
	}
	dir, err := ensurePrivateDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	target := filepath.Join(dir, filepath.Base(path))
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("set temporary config permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temporary config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temporary config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temporary config: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace config: %w", err)
	}
	if err := os.Chmod(target, 0o600); err != nil {
		return fmt.Errorf("enforce private config permissions: %w", err)
	}
	if dirHandle, err := os.Open(dir); err == nil {
		_ = dirHandle.Sync()
		_ = dirHandle.Close()
	}
	return nil
}

func enforcePrivateConfig(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("config path must be absolute")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("config path must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("config path must be a regular file")
	}
	if info.Size() > MaxConfigBytes {
		return fmt.Errorf("config exceeds %d bytes", MaxConfigBytes)
	}
	if _, err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	if info.Mode().Perm() != 0o600 {
		if err := os.Chmod(path, 0o600); err != nil {
			return fmt.Errorf("enforce private config permissions: %w", err)
		}
	}
	return nil
}

// ensurePrivateDir creates dir if it does not exist, resolves symlinks and
// validates that an existing directory is already private. It never chmods an
// existing directory: a path directly inside a shared directory such as /tmp or
// $HOME must fail explicitly instead of silently changing that directory's
// permissions.
func ensurePrivateDir(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("directory must be absolute")
	}
	if filepath.Clean(dir) == string(filepath.Separator) {
		return "", fmt.Errorf("directory must not be the filesystem root")
	}
	info, statErr := os.Stat(dir)
	created := false
	switch {
	case statErr == nil:
		if !info.IsDir() {
			return "", fmt.Errorf("private path is not a directory")
		}
	case errors.Is(statErr, os.ErrNotExist):
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("create private directory: %w", err)
		}
		created = true
	default:
		return "", fmt.Errorf("inspect private directory: %w", statErr)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve private directory: %w", err)
	}
	resolvedInfo, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("inspect private directory: %w", err)
	}
	if !resolvedInfo.IsDir() {
		return "", fmt.Errorf("private path is not a directory")
	}
	if resolvedInfo.Mode().Perm()&0o077 != 0 {
		if !created {
			return "", fmt.Errorf("directory %s has mode %04o and is not private; use a dedicated 0700 directory or fix its permissions", dir, resolvedInfo.Mode().Perm())
		}
		// Only tighten a directory this call just created.
		if err := os.Chmod(resolved, 0o700); err != nil {
			return "", fmt.Errorf("enforce private directory permissions: %w", err)
		}
	}
	return resolved, nil
}
