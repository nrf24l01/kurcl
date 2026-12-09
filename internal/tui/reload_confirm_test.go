package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/fixtures"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
)

func TestDisruptiveReloadModalListsItems(t *testing.T) {
	m := newDisruptiveReloadModal(theme.DarkTheme(), []string{
		"socks5.listener: existing connections will be closed",
		"core.binary: the mihomo process will be restarted",
	})
	out := m.View(80, 20)
	for _, want := range []string{"interrupt live connections", "socks5.listener", "core.binary", "Apply anyway"} {
		if !strings.Contains(out, want) {
			t.Fatalf("modal missing %q:\n%s", want, out)
		}
	}
}

func TestDisruptiveReloadModalDefaultsToCancel(t *testing.T) {
	m := newDisruptiveReloadModal(theme.DarkTheme(), []string{"x"})
	// Enter with default focus (Cancel) must not confirm.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(*disruptiveReloadModal)
	if req, ok := m.Result().(pages.ReloadConfig); ok && req.Confirm {
		t.Fatalf("default Enter confirmed the reload: %#v", req)
	}
}

func TestDisruptiveReloadModalConfirmEmitsConfirmedReload(t *testing.T) {
	m := newDisruptiveReloadModal(theme.DarkTheme(), []string{"x"})
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(*disruptiveReloadModal)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(*disruptiveReloadModal)
	req, ok := m.Result().(pages.ReloadConfig)
	if !ok || !req.Confirm {
		t.Fatalf("result = %#v", m.Result())
	}
}

func TestReloadResultWithConfirmationOpensModal(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	_, cmd := m.Update(reloadConfigResultMsg{resp: &kurclv1.ReloadConfigResponse{
		RequiresConfirmation: true,
		Disruptive:           []string{"socks5.listener: existing connections will be closed"},
		ApplyState:           kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_NOT_APPLIED,
	}})
	if cmd != nil {
		t.Fatal("confirmation should open a modal, not run a command")
	}
	if len(m.modals) == 0 {
		t.Fatal("no confirmation modal opened")
	}
	if _, ok := m.modals[len(m.modals)-1].(*disruptiveReloadModal); !ok {
		t.Fatalf("modal = %T", m.modals[len(m.modals)-1])
	}
}
