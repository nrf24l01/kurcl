package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadEnforcesPrivateExistingConfigAndParent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kurcl")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("daemon:\n  auto_connect: true\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(file) error = %v", err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", fileInfo.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("config dir mode = %o, want 700", dirInfo.Mode().Perm())
	}
}

func TestLoadAndWriteRejectSharedParentWithoutChmod(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	path := filepath.Join(parent, "config.yaml")
	if err := os.WriteFile(path, []byte("daemon:\n  auto_connect: true\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Fatalf("Load(shared parent) error = nil, want rejection")
	}
	if err := WriteFile(path, Default()); err == nil {
		t.Fatalf("WriteFile(shared parent) error = nil, want rejection")
	}
	info, err := os.Stat(parent)
	if err != nil {
		t.Fatalf("Stat(parent) error = %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("shared parent mode = %o, want unchanged 755", info.Mode().Perm())
	}
}

func TestLoadCreatesMissingPrivateParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "kurcl", "config.yaml")
	if err := WriteFile(path, Default()); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("created dir mode = %o, want 700", info.Mode().Perm())
	}
}

func TestLoadRejectsSymlinkConfig(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(target, []byte("daemon:\n  auto_connect: true\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if _, err := Load(link); err == nil {
		t.Fatalf("Load(symlink) error = nil, want rejection")
	}
}

func TestLoadAndWriteRequireAbsolutePaths(t *testing.T) {
	if _, err := Load("config.yaml"); err == nil {
		t.Fatalf("Load(relative) error = nil, want rejection")
	}
	if err := WriteFile("config.yaml", Default()); err == nil {
		t.Fatalf("WriteFile(relative) error = nil, want rejection")
	}
}

func TestWriteFileRejectsSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if err := WriteFile(link, Default()); err == nil {
		t.Fatalf("WriteFile(symlink) error = nil, want rejection")
	}
}

func TestSocksListenRejectsMalformedBrackets(t *testing.T) {
	for _, listen := range []string{
		"[127.0.0.1", "127.0.0.1]", "[[::1]]", "[::1]]", "[[::1]", "[::1]x", "[]", "[::1",
	} {
		t.Run(strings.NewReplacer("[", "_", "]", "_", ":", "_").Replace(listen), func(t *testing.T) {
			cfg := Default()
			cfg.SOCKS5.Listen = listen
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate(%q) error = nil, want malformed bracket rejection", listen)
			}
		})
	}
}

func TestSocksListenAcceptsBracketedIPv6(t *testing.T) {
	for _, listen := range []string{"[::1]", "::1", "127.0.0.1", "[::ffff:127.0.0.1]"} {
		t.Run(listen, func(t *testing.T) {
			cfg := Default()
			cfg.SOCKS5.Listen = listen
			if err := cfg.Validate(); err != nil {
				t.Fatalf("Validate(%q) error = %v", listen, err)
			}
			if got := cfg.SOCKS5.Address(); strings.Count(got, "[") != strings.Count(got, "]") {
				t.Fatalf("Address() = %q has unbalanced brackets", got)
			}
			if strings.HasPrefix(listen, "[") && !strings.Contains(cfg.SOCKS5.Address(), "]") {
				t.Fatalf("Address() = %q lost IPv6 brackets", cfg.SOCKS5.Address())
			}
		})
	}
}

func TestCoreMaxNodesIsBounded(t *testing.T) {
	cfg := Default()
	if cfg.Core.MaxNodes <= 0 {
		t.Fatalf("default core.max_nodes = %d, want positive", cfg.Core.MaxNodes)
	}
	for _, value := range []int{0, -1, 513, 100000} {
		cfg := Default()
		cfg.Core.MaxNodes = value
		if err := cfg.Validate(); err == nil {
			t.Fatalf("Validate(max_nodes=%d) error = nil", value)
		}
	}
	cfg = Default()
	cfg.Core.MaxNodes = 512
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate(max_nodes=512) error = %v", err)
	}
}

func TestLoadRejectsOversizedFileBeforeReading(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, make([]byte, MaxConfigBytes+1), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Fatalf("Load(oversized) error = nil")
	}
}
