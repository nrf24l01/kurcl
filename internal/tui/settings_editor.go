package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

// settingsEditorModal lists every editable configuration field grouped by
// category and edits one at a time. It is a thin client of the typed
// config.Update RPC: it never parses YAML and never claims a saved change is
// live when the daemon reports restart_required.
type settingsEditorModal struct {
	id   uint64
	th   theme.Theme
	keys keymap.KeyMap

	width, height int
	scroll        int

	revision uint64
	groups   []viewmodel.ConfigCategoryView
	fields   []settingsField // flattened, in display order

	listIndex int
	editing   bool

	field    viewmodel.ConfigFieldView
	value    string
	cursor   int
	enumMode bool
	base     string

	saving        bool
	saved         bool
	resultMessage string
	resultDetail  string
	resultStatus  theme.Status

	closed bool
}

type settingsField struct {
	group int
	field viewmodel.ConfigFieldView
}

func newSettingsEditorModal(th theme.Theme, keys keymap.KeyMap, id uint64, cfg viewmodel.ConfigView) *settingsEditorModal {
	m := &settingsEditorModal{
		id:       id,
		th:       th,
		keys:     keys,
		revision: cfg.Revision,
		groups:   cfg.Categories,
	}
	for gi, group := range cfg.Categories {
		for _, field := range group.Fields {
			m.fields = append(m.fields, settingsField{group: gi, field: field})
		}
	}
	// Start on the first editable field so Enter does something useful.
	for i, f := range m.fields {
		if !f.field.ReadOnly {
			m.listIndex = i
			break
		}
	}
	return m
}

func (m *settingsEditorModal) Kind() keymap.ModalKind { return keymap.ModalFullScreenDialog }

func (m *settingsEditorModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	switch msg := msg.(type) {
	case settingsSavedMsg:
		if msg.id != m.id {
			return m, nil
		}
		m.saving = false
		if msg.err != nil {
			m.resultStatus = theme.StatusDanger
			m.resultMessage = "Save failed"
			m.resultDetail = rpcErrorText(msg.err)
			return m, nil
		}
		m.saved = true
		m.resultStatus = theme.StatusSuccess
		m.resultMessage = "Saved"
		if len(msg.resp.GetRestartRequired()) > 0 {
			m.resultMessage = "Saved — restart required"
			m.resultStatus = theme.StatusWarning
		}
		// Adopt the new revision so a follow-up edit in the same dialog is not
		// rejected as a stale save.
		if rev := msg.resp.GetRevision(); rev != 0 {
			m.revision = rev
		}
		// Refresh the field list from the response so a saved value is shown.
		if len(msg.resp.GetCategories()) > 0 {
			m.applyCategories(msg.resp.GetCategories())
		}
		if len(msg.resp.GetWarnings()) > 0 {
			m.resultDetail = components.SanitizeMultiline(strings.Join(msg.resp.GetWarnings(), "\n"))
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *settingsEditorModal) applyCategories(categories []*kurclv1.ConfigCategory) {
	groups := make([]viewmodel.ConfigCategoryView, 0, len(categories))
	fields := make([]settingsField, 0, len(m.fields))
	for gi, category := range categories {
		group := viewmodel.ConfigCategoryView{Name: category.GetName(), Label: category.GetLabel()}
		for _, f := range category.GetFields() {
			field := viewmodel.ConfigFieldView{
				Key: f.GetKey(), Label: f.GetLabel(), Value: f.GetValue(),
				ReadOnly: f.GetReadOnly(), Secret: f.GetSecret(),
				Kind: f.GetKind(), Options: append([]string(nil), f.GetOptions()...),
			}
			group.Fields = append(group.Fields, field)
			fields = append(fields, settingsField{group: gi, field: field})
		}
		groups = append(groups, group)
	}
	// Preserve the cursor by key.
	selectedKey := ""
	if m.listIndex >= 0 && m.listIndex < len(m.fields) {
		selectedKey = m.fields[m.listIndex].field.Key
	}
	m.groups = groups
	m.fields = fields
	m.listIndex = 0
	for i, f := range m.fields {
		if f.field.Key == selectedKey {
			m.listIndex = i
			break
		}
	}
}

func (m *settingsEditorModal) handleKey(msg tea.KeyPressMsg) (pages.Modal, tea.Cmd) {
	key := msg.String()
	if m.saving {
		return m, nil
	}
	if !m.editing {
		switch key {
		case "esc", "q":
			m.closed = true
		case "up", "k":
			m.moveList(-1)
		case "down", "j":
			m.moveList(1)
		case "enter":
			return m.beginEdit()
		}
		return m, nil
	}
	switch key {
	case "esc":
		m.editing = false
		m.resultMessage, m.resultDetail, m.saved = "", "", false
		return m, nil
	case "ctrl+s":
		return m.save()
	case "enter":
		if m.saved {
			m.editing = false
			m.saved = false
			return m, nil
		}
		return m.save()
	}
	if m.field.ReadOnly || m.saved {
		return m, nil
	}
	if m.enumMode {
		switch key {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.field.Options)-1 {
				m.cursor++
			}
		}
		if m.cursor >= 0 && m.cursor < len(m.field.Options) {
			m.value = m.field.Options[m.cursor]
		}
		return m, nil
	}
	switch key {
	case "left":
		if m.cursor > 0 {
			m.cursor--
		}
	case "right":
		if m.cursor < len(m.value) {
			m.cursor++
		}
	case "home":
		m.cursor = 0
	case "end":
		m.cursor = len(m.value)
	case "backspace":
		if m.cursor > 0 {
			m.value = m.value[:m.cursor-1] + m.value[m.cursor:]
			m.cursor--
		}
	case "delete":
		if m.cursor < len(m.value) {
			m.value = m.value[:m.cursor] + m.value[m.cursor+1:]
		}
	default:
		if len(key) == 1 && key >= " " && key != "\x7f" {
			m.value = m.value[:m.cursor] + key + m.value[m.cursor:]
			m.cursor++
		}
	}
	return m, nil
}

func (m *settingsEditorModal) moveList(delta int) {
	next := m.listIndex + delta
	for next >= 0 && next < len(m.fields) {
		m.listIndex = next
		return
	}
}

func (m *settingsEditorModal) beginEdit() (pages.Modal, tea.Cmd) {
	if m.listIndex < 0 || m.listIndex >= len(m.fields) {
		return m, nil
	}
	field := m.fields[m.listIndex].field
	m.field = field
	m.base = field.Value
	m.value = field.Value
	m.cursor = len(m.value)
	m.saved = false
	m.resultMessage, m.resultDetail = "", ""
	m.enumMode = len(field.Options) > 0 || field.Kind == "bool"
	if m.enumMode && field.Kind != "bool" {
		m.cursor = optionIndex(field.Options, field.Value)
	}
	if field.Kind == "bool" {
		// Render booleans as a two-choice list.
		m.field.Options = []string{"true", "false"}
		m.enumMode = true
		m.cursor = 0
		if field.Value == "false" {
			m.cursor = 1
		}
		m.value = m.field.Options[m.cursor]
	} else if field.Secret && field.Value != "" {
		// A configured secret is never shown; editing replaces it.
		m.value = ""
		m.cursor = 0
	}
	m.editing = true
	return m, nil
}

func (m *settingsEditorModal) save() (pages.Modal, tea.Cmd) {
	if m.field.ReadOnly {
		m.editing = false
		return m, nil
	}
	if m.value == m.base && !m.enumMode {
		m.editing = false
		return m, nil
	}
	if m.value == m.base {
		// Selected an unchanged enum/bool value: close without an RPC.
		m.editing = false
		return m, nil
	}
	m.saving = true
	id := m.id
	key := m.field.Key
	value := m.value
	revision := m.revision
	return m, func() tea.Msg {
		return settingsSaveRequest{id: id, key: key, value: value, revision: revision}
	}
}

func (m *settingsEditorModal) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	m.width, m.height = width, height
	var lines []string
	title := "Settings"
	if m.editing {
		title = "Edit: " + components.SanitizeLine(m.field.Label)
		lines = m.editLines()
	} else {
		lines = m.listLines()
	}
	h := max(1, height-3)
	scroll := min(max(0, m.scroll), max(0, len(lines)-h))
	end := min(len(lines), scroll+h)
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect:     layout.Rect{W: width, H: height},
		Title:    title,
		Body:     strings.Join(lines[scroll:end], "\n"),
		Footer:   m.footer(),
		Focused:  true,
		PaddingH: 1,
	})
}

func (m *settingsEditorModal) listLines() []string {
	var lines []string
	currentGroup := -1
	for i, entry := range m.fields {
		if entry.group != currentGroup {
			currentGroup = entry.group
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, m.th.Styles.Section.Render(components.SanitizeLine(m.groups[entry.group].Label)))
		}
		marker := "  "
		if i == m.listIndex {
			marker = m.th.Symbols.Focus + " "
		}
		value := entry.field.Value
		if entry.field.Secret && value != "" {
			value = "<configured; redacted>"
		}
		if value == "" {
			value = "—"
		}
		readOnly := ""
		if entry.field.ReadOnly {
			readOnly = " (read-only)"
		}
		line := fmt.Sprintf("%s%-38s %s%s", marker, entry.field.Key, components.SanitizeLine(value), readOnly)
		if i == m.listIndex {
			line = m.th.Styles.Accent.Render(line)
		}
		lines = append(lines, line)
	}
	if m.resultMessage != "" && !m.editing {
		lines = append(lines, "")
		lines = append(lines, m.th.StatusStyle(m.resultStatus).Render(components.SanitizeLine(m.resultMessage)))
	}
	return lines
}

func (m *settingsEditorModal) editLines() []string {
	var lines []string
	lines = append(lines, m.th.Styles.Muted.Render(components.SanitizeLine(m.field.Key)))
	lines = append(lines, "")
	if m.field.ReadOnly {
		lines = append(lines, "This setting is informational only and cannot be edited.")
		lines = append(lines, "Value: "+components.SanitizeLine(m.value))
		return lines
	}
	switch {
	case m.field.Kind == "bool":
		current := "off"
		if m.value == "true" {
			current = "on"
		}
		lines = append(lines, "Toggle with ↑/↓ then Enter. Current: "+current)
		lines = append(lines, m.enumChoices()...)
	case m.enumMode:
		lines = append(lines, "Choose with ↑/↓ then Enter:")
		lines = append(lines, m.enumChoices()...)
	default:
		switch m.field.Kind {
		case "duration":
			lines = append(lines, m.th.Styles.Muted.Render("Examples: 30s, 5m, 2h"))
		case "url":
			lines = append(lines, m.th.Styles.Muted.Render("Absolute URL (http/https, or socks5 for the fetch proxy)"))
		case "int":
			lines = append(lines, m.th.Styles.Muted.Render("Integer value"))
		case "path":
			lines = append(lines, m.th.Styles.Muted.Render("Absolute path (restart applies it)"))
		case "listen":
			lines = append(lines, m.th.Styles.Muted.Render("Loopback address, e.g. 127.0.0.1"))
		}
		lines = append(lines, "Value: "+renderCursor(m.value, m.cursor))
	}
	if m.resultMessage != "" {
		lines = append(lines, "")
		lines = append(lines, m.th.StatusStyle(m.resultStatus).Render(components.SanitizeLine(m.resultMessage)))
		if m.resultDetail != "" {
			lines = append(lines, components.Wrap(components.SanitizeMultiline(m.resultDetail), max(10, m.width-4)))
		}
	}
	return lines
}

func (m *settingsEditorModal) enumChoices() []string {
	out := make([]string, 0, len(m.field.Options))
	for i, option := range m.field.Options {
		marker := "  "
		if i == m.cursor {
			marker = m.th.Symbols.Focus + " "
		}
		out = append(out, marker+components.SanitizeLine(option))
	}
	return out
}

func renderCursor(value string, cursor int) string {
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(value) {
		cursor = len(value)
	}
	return components.SanitizeLine(value[:cursor]) + "▏" + components.SanitizeLine(value[cursor:])
}

func (m *settingsEditorModal) footer() string {
	if m.saving {
		return "Saving… · Esc close"
	}
	if !m.editing {
		return "↑↓ choose setting · Enter edit · Esc close"
	}
	if m.saved {
		return "Enter/Esc back to list"
	}
	if m.field.ReadOnly {
		return "Esc back"
	}
	if m.enumMode {
		return "↑↓ choose · Enter save · Esc cancel"
	}
	return "Type to edit · ←→ move · Enter save · Esc cancel"
}

func (m *settingsEditorModal) Resize(width, height int) { m.width, m.height = width, height }

func (m *settingsEditorModal) DesiredSize(termW, termH int) (int, int, bool) {
	fullscreen := termW < 60 || termH < 18
	width := min(90, max(50, termW-4))
	height := min(24, max(12, termH-4))
	return width, height, fullscreen
}

func (m *settingsEditorModal) Closed() bool { return m.closed }

func (m *settingsEditorModal) Result() tea.Msg {
	// Root refetches the config view when the modal closes after a save.
	if m.saved {
		return pages.ReloadConfigView{}
	}
	return nil
}

func (m *settingsEditorModal) ReturnFocus() keymap.Focus { return keymap.FocusDetail }
func (m *settingsEditorModal) Destructive() bool         { return false }
func (m *settingsEditorModal) Reset()                    { m.value = "" }

// settingsSaveRequest and settingsSavedMsg are the root<->modal contract.
type settingsSaveRequest struct {
	id       uint64
	key      string
	value    string
	revision uint64
}

type settingsSavedMsg struct {
	id   uint64
	resp *kurclv1.UpdateConfigResponse
	err  error
}

// openSettingsEditor pushes the settings editor for the current config view.
func (m *Model) openSettingsEditor() tea.Cmd {
	if len(m.modals) > 0 {
		return m.notify("Close the current dialog first", "settings open in their own dialog", theme.StatusWarning)
	}
	if !m.snap.Config.Loaded {
		return m.notify("Settings not loaded", "waiting for the daemon's configuration", theme.StatusWarning)
	}
	m.settingsSeq++
	m.pushModal(newSettingsEditorModal(m.theme, m.keys, m.settingsSeq, m.snap.Config))
	return nil
}

func optionIndex(options []string, value string) int {
	for i, option := range options {
		if option == value {
			return i
		}
	}
	return 0
}
