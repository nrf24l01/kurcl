package mihomo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ensurePrivateDir creates path with mode 0700 and verifies it is a real
// directory, not a symlink. It refuses to loosen an existing broader mode.
func ensurePrivateDir(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("mihomo: directory path must not be empty")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("mihomo: directory %q must be absolute", path)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("mihomo: create directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("mihomo: stat directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("mihomo: directory %q must not be a symlink", path)
	}
	if !info.IsDir() {
		return fmt.Errorf("mihomo: path %q is not a directory", path)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("mihomo: chmod directory: %w", err)
	}
	return nil
}

// writePrivateFile atomically writes data to path with mode 0600.
func writePrivateFile(path string, data []byte) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("mihomo: file path must not be empty")
	}
	dir := filepath.Dir(path)
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("mihomo: create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("mihomo: chmod temporary file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("mihomo: write temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("mihomo: sync temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("mihomo: close temporary file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("mihomo: replace file: %w", err)
	}
	if dirHandle, err := os.Open(dir); err == nil {
		_ = dirHandle.Sync()
		_ = dirHandle.Close()
	}
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func removeIfExists(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func verifyPrivateFile(path string, want os.FileMode) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&^want != 0 {
		return fmt.Errorf("mihomo: %s mode %o is broader than %o", filepath.Base(path), info.Mode().Perm(), want)
	}
	return nil
}
