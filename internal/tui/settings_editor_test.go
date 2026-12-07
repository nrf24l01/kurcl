package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

func editorConfigView() viewmodel.ConfigView {
	return viewmodel.ConfigView{
		Revision: 5,
		Loaded:   true,
		Categories: []viewmodel.ConfigCategoryView{{
			Name: "logging", Label: "Logging",
			Fields: []viewmodel.ConfigFieldView{
				{Key: "logging.level", Label: "Level", Value: "info", Kind: "enum", Options: []string{"debug", "info", "warn"}},
				{Key: "logging.format", Label: "Format", Value: "text", Kind: "enum", Options: []string{"text", "json"}},
				{Key: "config.path", Label: "Configuration path", Value: "/home/u/c.yaml", ReadOnly: true},
			},
		}},
	}
}

func keyOf(s string) tea.KeyPressMsg {
	if len(s) == 1 {
		return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
	}
	switch s {
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	default:
		panic("unsupported key " + s)
	}
}

func newTestEditor() *settingsEditorModal {
	return newSettingsEditorModal(theme.DarkTheme(), keymap.Default(), 1, editorConfigView())
}

func TestSettingsEditorListsEveryField(t *testing.T) {
	m := newTestEditor()
	if len(m.fields) != 3 {
		t.Fatalf("fields = %d, want 3", len(m.fields))
	}
	out := m.View(80, 24)
	for _, want := range []string{"logging.level", "logging.format", "config.path", "(read-only)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list missing %q:\n%s", want, out)
		}
	}
}

func TestSettingsEditorEnumSaveSendsRevisionAndKey(t *testing.T) {
	m := newTestEditor()
	next, cmd := m.Update(keyOf("enter")) // edit logging.level
	m = next.(*settingsEditorModal)
	if !m.editing {
		t.Fatal("Enter did not begin editing")
	}
	// Move to debug and save.
	next, _ = m.Update(keyOf("up"))
	m = next.(*settingsEditorModal)
	next, cmd = m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	if cmd == nil {
		t.Fatal("save produced no command")
	}
	req, ok := cmd().(settingsSaveRequest)
	if !ok {
		t.Fatalf("cmd msg = %#v", cmd())
	}
	if req.key != "logging.level" || req.value != "debug" || req.revision != 5 {
		t.Fatalf("save request = %+v", req)
	}
	// Successful save shows restart-required when the daemon says so.
	next, _ = m.Update(settingsSavedMsg{id: 1, resp: &kurclv1.UpdateConfigResponse{
		Saved:           true,
		Revision:        6,
		ApplyState:      kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED,
		RestartRequired: []string{"logging"},
	}})
	m = next.(*settingsEditorModal)
	if !m.saved {
		t.Fatal("saved not set")
	}
	if !strings.Contains(m.View(80, 24), "restart required") {
		t.Fatalf("restart-required not shown:\n%s", m.View(80, 24))
	}
}

func TestSettingsEditorNoOpEnumSendNoRPC(t *testing.T) {
	m := newTestEditor()
	next, _ := m.Update(keyOf("enter")) // open logging.level (info)
	m = next.(*settingsEditorModal)
	// Cursor starts at info; Enter saves the same value and closes without RPC.
	next, cmd := m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	if cmd != nil {
		if _, isSave := cmd().(settingsSaveRequest); isSave {
			t.Fatal("no-op enum save issued an RPC")
		}
	}
}

func TestSettingsEditorFreeTextEditing(t *testing.T) {
	view := editorConfigView()
	view.Categories[0].Fields = append(view.Categories[0].Fields, viewmodel.ConfigFieldView{
		Key: "socks5.port", Label: "Port", Value: "1080", Kind: "int",
	})
	m := newSettingsEditorModal(theme.DarkTheme(), keymap.Default(), 1, view)
	// Move to socks5.port and edit.
	for i := 0; i < 3; i++ {
		next, _ := m.Update(keyOf("down"))
		m = next.(*settingsEditorModal)
	}
	next, _ := m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	if !m.editing || m.enumMode {
		t.Fatalf("free-text edit not started: %+v", m)
	}
	// Clear and type a new port.
	for m.cursor > 0 {
		next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		m = next.(*settingsEditorModal)
	}
	for _, r := range "1081" {
		next, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(*settingsEditorModal)
	}
	next, cmd := m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	if cmd == nil {
		t.Fatal("no save command")
	}
	req := cmd().(settingsSaveRequest)
	if req.key != "socks5.port" || req.value != "1081" {
		t.Fatalf("save = %+v", req)
	}
}

func TestSettingsEditorReadOnlyFieldDoesNotSave(t *testing.T) {
	m := newTestEditor()
	for i := 0; i < 2; i++ {
		next, _ := m.Update(keyOf("down"))
		m = next.(*settingsEditorModal)
	}
	next, _ := m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	next, cmd := m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	if cmd != nil {
		if _, isSave := cmd().(settingsSaveRequest); isSave {
			t.Fatal("read-only field issued a save RPC")
		}
	}
}

func TestSettingsEditorAdoptsSavedRevision(t *testing.T) {
	m := newTestEditor()
	next, _ := m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	next, _ = m.Update(keyOf("up"))
	m = next.(*settingsEditorModal)
	next, cmd := m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	req := cmd().(settingsSaveRequest)
	if req.revision != 5 {
		t.Fatalf("first save revision = %d, want 5", req.revision)
	}
	next, _ = m.Update(settingsSavedMsg{id: 1, resp: &kurclv1.UpdateConfigResponse{
		Saved: true, Revision: 6,
		ApplyState: kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED,
	}})
	m = next.(*settingsEditorModal)
	// A second edit must use the new revision, not the stale one.
	next, _ = m.Update(keyOf("enter")) // leave result state back to list
	m = next.(*settingsEditorModal)
	next, _ = m.Update(keyOf("down"))
	m = next.(*settingsEditorModal)
	next, _ = m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	next, _ = m.Update(keyOf("down")) // change format text -> json
	m = next.(*settingsEditorModal)
	next, cmd = m.Update(keyOf("enter"))
	m = next.(*settingsEditorModal)
	if cmd == nil {
		t.Fatal("second save produced no command")
	}
	req = cmd().(settingsSaveRequest)
	if req.revision != 6 {
		t.Fatalf("second save revision = %d, want 6", req.revision)
	}
}
