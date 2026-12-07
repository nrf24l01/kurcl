package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/nrf24l01/kurcl/internal/mihomoinstall"
	"github.com/nrf24l01/kurcl/internal/tui/components"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
)

// installMihomo is a seam so tests never touch the network.
var installMihomo = mihomoinstall.Install

// installCoreModal confirms downloading the pinned Mihomo binary into the
// user's local bin directory. It reports the exact destination and never claims
// the running configuration changed: after a successful install the user still
// sets core.binary and restarts the daemon.
type installCoreModal struct {
	th     theme.Theme
	dir    string
	focus  int // 0 = cancel, 1 = install
	closed bool
	result tea.Msg
}

func newInstallCoreModal(th theme.Theme) *installCoreModal {
	return &installCoreModal{th: th, dir: defaultInstallDir()}
}

func defaultInstallDir() string {
	home, err := userHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(".local", "bin")
	}
	return filepath.Join(home, ".local", "bin")
}

var userHomeDir = osUserHomeDir

func (m *installCoreModal) Kind() keymap.ModalKind { return keymap.ModalConfirm }

func (m *installCoreModal) Update(msg tea.Msg) (pages.Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "esc", "n":
		m.closed = true
	case "tab", "shift+tab", "left", "right":
		m.focus = 1 - m.focus
	case "enter":
		if m.focus == 1 {
			m.closed = true
			m.result = pages.InstallMihomo{Dir: m.dir}
		}
	case "y":
		m.closed = true
		m.result = pages.InstallMihomo{Dir: m.dir}
	}
	return m, nil
}

func (m *installCoreModal) View(width, height int) string {
	body := "Download the pinned Mihomo " + mihomoinstall.Version +
		" binary from the official release, verify its SHA-256 and version, and install only the binary.\n\n" +
		"Destination: " + displayHome(m.dir) + "\n\n" +
		"This does not change core.binary or restart the daemon. Afterwards set core.binary to the installed path and restart kurcld."
	buttons := m.button("Cancel", m.focus == 0, false) + "  " + m.button("Install", m.focus == 1, true)
	return components.BoundedPanel(m.th, components.PanelSpec{
		Rect:      layout.Rect{W: width, H: height},
		Title:     "Install Mihomo",
		Body:      components.SanitizeMultiline(body),
		Footer:    buttons,
		Focused:   true,
		PaddingH:  1,
		WrapBody:  true,
		FooterRaw: true,
	})
}

// displayHome abbreviates the user's home directory so screenshots and shared
// terminals do not expose the account name. The install itself still uses the
// absolute path.
func displayHome(path string) string {
	home, err := userHomeDir()
	if err != nil || home == "" || home == "/" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(filepath.Separator)) {
		return "~" + path[len(home):]
	}
	return path
}

func (m *installCoreModal) button(label string, focused, primary bool) string {
	label = components.SanitizeLine(label)
	if m.th.IsNoColor() {
		if focused {
			return "> [ " + label + " ]"
		}
		return "  [ " + label + " ]"
	}
	style := m.th.Styles.Button
	if focused {
		style = m.th.Styles.ButtonFocused
	}
	_ = primary
	return style.Render("[ " + label + " ]")
}

func (m *installCoreModal) Resize(int, int) {}

func (m *installCoreModal) DesiredSize(termW, termH int) (int, int, bool) {
	fullscreen := termW < 60 || termH < 18
	return min(78, max(44, termW-4)), min(18, max(10, termH-4)), fullscreen
}

func (m *installCoreModal) Closed() bool              { return m.closed }
func (m *installCoreModal) Result() tea.Msg           { return m.result }
func (m *installCoreModal) ReturnFocus() keymap.Focus { return keymap.FocusDetail }
func (m *installCoreModal) Destructive() bool         { return false }
func (m *installCoreModal) Reset()                    {}

// installMihomoResultMsg reports the background install outcome.
type installMihomoResultMsg struct {
	result mihomoinstall.Result
	err    error
}

func installMihomoCmd(ctx context.Context, dir string) tea.Cmd {
	return func() tea.Msg {
		result, err := installMihomo(ctx, mihomoinstall.Options{Dir: dir})
		return installMihomoResultMsg{result: result, err: err}
	}
}

func (m *Model) startInstallCore(dir string) tea.Cmd {
	return installMihomoCmd(m.ctx, dir)
}

func (m *Model) handleInstallCoreResult(msg installMihomoResultMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m, m.notify("Mihomo install failed", rpcErrorText(msg.err), theme.StatusDanger)
	}
	message := "Mihomo " + msg.result.Version + " installed"
	if msg.result.AlreadyInstalled {
		message = "Mihomo " + msg.result.Version + " already installed"
	}
	detail := "Set core.binary to " + msg.result.Path + " and restart the daemon (C or `kurctctl core restart`)."
	return m, tea.Batch(
		m.notify(message, detail, theme.StatusSuccess),
		getConfigCmd(m.ctx, m.client),
	)
}

// osUserHomeDir is a seam so tests can control the default install directory.
var osUserHomeDir = func() (string, error) { return os.UserHomeDir() }
