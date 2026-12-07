package tui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/mihomoinstall"
	"github.com/nrf24l01/kurcl/internal/tui/fixtures"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
)

func TestInstallCoreModalEscCancels(t *testing.T) {
	m := newInstallCoreModal(theme.DarkTheme())
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = next.(*installCoreModal)
	if !m.Closed() {
		t.Fatal("Esc did not close the installer")
	}
	if m.Result() != nil {
		t.Fatalf("cancel produced %#v", m.Result())
	}
}

func TestInstallCoreModalConfirmRequestsInstall(t *testing.T) {
	m := newInstallCoreModal(theme.DarkTheme())
	m.dir = "/tmp/fake-bin"
	// Move focus to Install then Enter.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(*installCoreModal)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(*installCoreModal)
	if !m.Closed() {
		t.Fatal("confirm did not close")
	}
	req, ok := m.Result().(pages.InstallMihomo)
	if !ok {
		t.Fatalf("result = %#v", m.Result())
	}
	if req.Dir != "/tmp/fake-bin" {
		t.Fatalf("dir = %q", req.Dir)
	}
}

func TestInstallCoreViewShowsPinnedVersionAndDestination(t *testing.T) {
	m := newInstallCoreModal(theme.DarkTheme())
	m.dir = "/home/u/.local/bin"
	out := m.View(80, 20)
	for _, want := range []string{mihomoinstall.Version, "/home/u/.local/bin", "does not change core.binary"} {
		if !strings.Contains(out, want) {
			t.Fatalf("view missing %q:\n%s", want, out)
		}
	}
}

func TestDefaultInstallDirUsesHome(t *testing.T) {
	prev := userHomeDir
	userHomeDir = func() (string, error) { return "/home/u", nil }
	t.Cleanup(func() { userHomeDir = prev })
	if got := defaultInstallDir(); got != filepath.Join("/home/u", ".local", "bin") {
		t.Fatalf("dir = %q", got)
	}
}

func TestInstallResultSuccessRefreshesConfig(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, cmd := m.handleInstallCoreResult(installMihomoResultMsg{result: mihomoinstall.Result{
		Path: "/home/u/.local/bin/mihomo", Version: mihomoinstall.Version,
	}})
	if cmd == nil {
		t.Fatal("success produced no refresh command")
	}
	// The notification must mention the exact path and that a restart is needed.
	if !strings.Contains(m.toast.message, "installed") || !strings.Contains(m.toast.detail, "/home/u/.local/bin/mihomo") {
		t.Fatalf("toast = %+v", m.toast)
	}
}

func TestInstallResultAlreadyInstalled(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, _ = m.handleInstallCoreResult(installMihomoResultMsg{result: mihomoinstall.Result{
		Path: "/home/u/.local/bin/mihomo", Version: mihomoinstall.Version, AlreadyInstalled: true,
	}})
	if !strings.Contains(m.toast.message, "already installed") {
		t.Fatalf("toast = %+v", m.toast)
	}
}

func TestInstallResultErrorIsVisible(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, _ = m.handleInstallCoreResult(installMihomoResultMsg{err: errors.New("checksum mismatch")})
	if !strings.Contains(strings.ToLower(m.toast.message), "failed") {
		t.Fatalf("toast = %+v", m.toast)
	}
}
