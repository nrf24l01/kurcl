package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", ".."}, parts...)...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestSystemdUnitIsRootlessAndHardened locks in the deployment contract: a
// rootless user unit with a private runtime directory, bounded stop, process
// group termination and no privilege escalation.
func TestSystemdUnitIsRootlessAndHardened(t *testing.T) {
	unit := repoFile(t, "deployments", "systemd", "kurcld.service")
	required := []string{
		"[Unit]",
		"[Service]",
		"[Install]",
		"ExecStart=%h/.local/bin/kurcld",
		"Restart=on-failure",
		"RuntimeDirectory=kurcl",
		"RuntimeDirectoryMode=0700",
		"UMask=0077",
		"KillMode=control-group",
		"NoNewPrivileges=true",
		"WantedBy=default.target",
	}
	for _, line := range required {
		if !strings.Contains(unit, line) {
			t.Errorf("systemd unit missing %q", line)
		}
	}
	if strings.Contains(unit, "User=root") || strings.Contains(unit, "WantedBy=multi-user.target") {
		t.Errorf("systemd unit must be a rootless user unit")
	}
}

// TestMakefileInstallIsDestdirAwareAndConsistent proves the install target
// installs both binaries and generates a unit whose ExecStart matches the
// installed binary path.
func TestMakefileInstallIsDestdirAwareAndConsistent(t *testing.T) {
	makefile := repoFile(t, "Makefile")
	required := []string{
		"install:",
		"$(DESTDIR)",
		"kurcld",
		"curclctl",
		"deployments/systemd/kurcld.service",
		"ExecStart=$(BINDIR)/kurcld",
		"build-binaries:",
	}
	for _, fragment := range required {
		if !strings.Contains(makefile, fragment) {
			t.Errorf("Makefile missing %q", fragment)
		}
	}
	if !strings.Contains(makefile, "PREFIX ?= $(HOME)/.local") {
		t.Errorf("Makefile default PREFIX must match the documented user-local bin path")
	}
}

// TestReadmeDocumentsTruthfulLimitations ensures the README states the pinned
// core version, the node cap, the UDP limitation and the unverified remote
// interoperability, so operators are not misled.
func TestReadmeDocumentsTruthfulLimitations(t *testing.T) {
	readme := repoFile(t, "README.md")
	required := []string{
		"v1.19.34",
		"socks5h://127.0.0.1:1080",
		"sticky lowest-latency",
		"128",
		"core.max_nodes",
		"UDP is unsupported",
		"Remote interoperability is unverified",
		"auto_connect",
		"fail closed",
	}
	for _, fragment := range required {
		if !strings.Contains(readme, fragment) {
			t.Errorf("README missing %q", fragment)
		}
	}
}
