// Command bubbletea_selftest is a deliberately tiny, deterministic Bubble Tea
// v2 program used only by the capture toolchain's end-to-end tests.
//
// It is NOT Kurcl product UI and its output is NOT evidence about the redesign.
// It exists to prove that scripts/tui-capture drives a real Bubble Tea process
// in a real PTY, captures several frames, handles resize and keys, and records
// genuine ANSI colour/style cells.  Every screen is labelled TEST FIXTURE.
package main

import (
	"fmt"
	"image/color"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const banner = "TEST FIXTURE - TOOLCHAIN SELF-TEST - NOT PRODUCT UI"

type screen int

const (
	screenOverview screen = iota
	screenNodes
	screenLogs
	screenForm
	screenUnicode
)

var screenNames = []string{"overview", "nodes", "logs", "form", "unicode"}

type model struct {
	width   int
	height  int
	screen  screen
	focus   int
	counter int
	theme   string
	noColor bool
	clock   string
	id      string
}

func initialModel() model {
	theme := os.Getenv("KURCL_THEME")
	if theme == "" {
		theme = "dark"
	}
	noColor := os.Getenv("NO_COLOR") != ""
	clock := os.Getenv("KURCL_FIXTURE_CLOCK")
	if clock == "" {
		clock = "2026-01-01T00:00:00Z"
	}
	id := os.Getenv("KURCL_FIXTURE_ID")
	if id == "" {
		id = "SELFTEST"
	}
	m := model{
		width:   80,
		height:  24,
		theme:   theme,
		noColor: noColor,
		clock:   clock,
		id:      id,
	}
	switch strings.ToLower(os.Getenv("KURCL_FIXTURE_SCREEN")) {
	case "nodes":
		m.screen = screenNodes
	case "logs":
		m.screen = screenLogs
	case "form", "add-form":
		m.screen = screenForm
	case "unicode":
		m.screen = screenUnicode
	case "subscriptions", "settings-diagnostics", "settings":
		// This tiny fixture has no dedicated screen for these; keep the
		// overview so the capture is still deterministic and labelled.
		m.screen = screenOverview
	}
	return m
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.width < 20 {
			m.width = 20
		}
		if m.height < 8 {
			m.height = 8
		}
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "1":
			m.screen = screenOverview
		case "2":
			m.screen = screenNodes
		case "3":
			m.screen = screenLogs
		case "4", "a":
			m.screen = screenForm
		case "5", "u":
			m.screen = screenUnicode
		case "esc":
			m.screen = screenOverview
		case "tab":
			m.focus = (m.focus + 1) % 5
		case "shift+tab":
			m.focus = (m.focus + 4) % 5
		case "j", "down":
			m.focus = (m.focus + 1) % 5
		case "k", "up":
			m.focus = (m.focus + 4) % 5
		case "r":
			m.counter++
		}
	}
	return m, nil
}

func (m model) View() tea.View {
	lines := m.render()
	content := strings.Join(lines, "\n")
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "Kurcl capture selftest"
	return v
}

func (m model) render() []string {
	w := m.width
	h := m.height
	if w < 20 {
		w = 20
	}
	if h < 8 {
		h = 8
	}
	head := []string{
		fit(banner, w),
		fit(fmt.Sprintf("fixture %s  theme %s  clock %s", m.id, m.theme, m.clock), w),
		m.rule(w),
		m.header(w),
		m.rule(w),
	}
	foot := []string{
		m.rule(w),
		fit(m.footer(), w),
		fit("r repaint  tab/j/k focus  q quit", w),
	}
	bodyMax := h - len(head) - len(foot)
	if bodyMax < 0 {
		bodyMax = 0
	}
	body := m.body(w)
	if len(body) > bodyMax {
		body = body[:bodyMax]
	}
	lines := append([]string{}, head...)
	lines = append(lines, body...)
	for len(lines) < h-len(foot) {
		lines = append(lines, strings.Repeat(" ", w))
	}
	lines = append(lines, foot...)
	if len(lines) > h {
		lines = lines[:h]
	}
	return lines
}

func (m model) rule(w int) string {
	ch := "─"
	if m.noColor || m.theme == "none" {
		ch = "-"
	}
	return strings.Repeat(ch, w)
}

func (m model) header(w int) string {
	tab := func(i int, name string) string {
		label := fmt.Sprintf(" %d %s ", i+1, name)
		if screen(i) == m.screen {
			return m.style("accent", true).Render("[" + label + "]")
		}
		return m.style("muted", false).Render(" " + label + " ")
	}
	tabs := tab(0, "Overview") + tab(1, "Nodes") + tab(2, "Logs") + tab(3, "Form")
	right := m.style("success", false).Render("RPC OK") + "  " + m.style("success", false).Render("PROXY OK")
	return fit(tabs+"  "+right, w)
}

func (m model) body(w int) []string {
	switch m.screen {
	case screenNodes:
		return m.nodes(w)
	case screenLogs:
		return m.logs(w)
	case screenForm:
		return m.form(w)
	case screenUnicode:
		return m.unicode(w)
	default:
		return m.overview(w)
	}
}

func (m model) overview(w int) []string {
	active := m.style("success", true).Render("CONNECTED")
	lines := []string{
		"",
		fit("Connection", w),
		fit("  "+active+"  "+m.style("muted", false).Render("active node: Finland 3 · main"), w),
		fit("  latency 24 ms   SOCKS5 127.0.0.1:1080   uptime 18m 42s", w),
		"",
		fit("Pool", w),
		fit("  12 healthy   2 degraded   3 failed   1 incompatible", w),
		fit("  18 nodes from 2 subscriptions   sticky-lowest-latency", w),
		"",
		fit("Checks", w),
		fit("  VPN connect   PASS   24 ms", w),
		fit("  Fallback      NOT NEEDED", w),
		fit("  Ping median   24 ms", w),
		"",
	}
	return lines
}

func (m model) nodes(w int) []string {
	rows := []struct {
		name, proto, health, ping string
	}{
		{"Finland 3 · main", "VLESS/XHTTP", "HEALTHY", "24 ms"},
		{"Netherlands 1", "HY2", "HEALTHY", "41 ms"},
		{"Sweden 3", "VLESS/XHTTP", "DEGRADED", "68 ms"},
		{"Finland 2", "VLESS/XHTTP", "INCOMPAT", "—"},
		{"Germany 2", "HY2", "FAILED", "—"},
	}
	lines := []string{
		fit(fmt.Sprintf("Nodes (5)   focus %d/5   counter %d", m.focus+1, m.counter), w),
		m.style("muted", false).Render(fit("   NAME                 PROTOCOL       STATE      PING", w)),
	}
	for i, row := range rows {
		mark := " "
		if i == m.focus {
			mark = "›"
			if m.noColor || m.theme == "none" {
				mark = ">"
			}
		}
		text := fmt.Sprintf(" %s %-20s %-14s %-10s %s", mark, row.name, row.proto, row.health, row.ping)
		text = fit(text, w)
		if i == m.focus {
			text = m.style("raised", true).Render(text)
		} else if row.health == "FAILED" || row.health == "INCOMPAT" {
			text = m.style("danger", false).Render(text)
		} else if row.health == "DEGRADED" {
			text = m.style("warning", false).Render(text)
		}
		lines = append(lines, text)
	}
	lines = append(lines, fit("  Unicode: λ ✓ → ─  wide: 界 (font coverage reported separately)", w))
	return lines
}

func (m model) logs(w int) []string {
	lines := []string{
		fit("Logs   FOLLOW ●   128 retained", w),
		m.rule(w),
		fit("13:24:11.042  INFO   daemon   Selected node Finland 3 · main", w),
		fit("13:24:09.581  INFO   health   Initial probe completed: 12 healthy / 18", w),
		fit("13:23:59.003  WARN   core     Node compatibility check rejected 1 node", w),
		fit("13:23:58.120  INFO   sub      Refreshed Personal", w),
		fit("13:23:57.900  ERROR  core     TEST FIXTURE: redacted diagnostic reason", w),
		fit("", w),
		fit("Paused · 2 new   PgUp/PgDn scroll   space pause   / search", w),
	}
	return lines
}

func (m model) form(w int) []string {
	lines := []string{
		fit("Add subscription", w),
		m.rule(w),
		fit("Display name (optional)", w),
		fit("[ Personal                                           ]", w),
		fit("Source URL", w),
		fit("[ https://provider.example/••••••••••••••••••••••• ]", w),
		fit("[x] Enabled       Refresh interval: [ 6h ]", w),
		fit("Fetch mode: (•) Direct  ( ) Through active proxy", w),
		fit("", w),
		fit("Paste the full subscription URL. Credentials stay private.", w),
		fit("                          [ Cancel ]  [ Add subscription ]", w),
	}
	return lines
}

func (m model) unicode(w int) []string {
	lines := []string{
		fit("Renderer Unicode coverage probe (tooling only)", w),
		m.rule(w),
		fit("ASCII     ABC abc 0123 !?.,:;()[]{}", w),
		fit("Latin-1   é ł č ş   Greek  λ Ω π Σ   Cyrillic  д Я ж", w),
		fit("Box       ─ │ ┌ ┐ └ ┘ ├ ┤ ┬ ┴ ┼ ━", w),
		fit("Blocks    ▁ ▂ ▃ ▅ ▇ █ ░ ▒ ▓", w),
		fit("Arrows    ← → ↑ ↓ ↔     Geometric  ● ○ ◆ ◇ ■ □ ▪", w),
		fit("Math      ∑ √ ∞ ≈ ≠ ≤ ≥", w),
		fit("CJK       界 漢 字 日 本 語  （全角）", w),
		fit("Emoji     😀 🚀 ✅ ❌ ⚠", w),
		fit("Combining é ä ñ  (one cell each)", w),
		fit("", w),
		fit("A missing glyph is reported, not drawn as tofu.", w),
	}
	return lines
}

func (m model) footer() string {
	return "TEST FIXTURE  ·  " + screenNames[m.screen] + "  ·  focus " + fmt.Sprint(m.focus+1) + "/5"
}

func fit(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(text) > width {
		// This tiny fixture only uses ASCII for clipping-sensitive strings;
		// keep the helper simple and deterministic.
		runes := []rune(text)
		for len(runes) > 0 && lipgloss.Width(string(runes)) > width {
			runes = runes[:len(runes)-1]
		}
		text = string(runes)
	}
	pad := width - lipgloss.Width(text)
	if pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	return text
}

func (m model) style(token string, bold bool) lipgloss.Style {
	if m.noColor || m.theme == "none" {
		style := lipgloss.NewStyle()
		if bold {
			style = style.Bold(true)
		}
		return style
	}
	var foreground color.Color
	if m.theme == "ansi" {
		switch token {
		case "accent":
			foreground = lipgloss.Color("12")
		case "success":
			foreground = lipgloss.Color("10")
		case "warning":
			foreground = lipgloss.Color("11")
		case "danger":
			foreground = lipgloss.Color("9")
		case "muted":
			foreground = lipgloss.Color("8")
		case "raised":
			foreground = lipgloss.Color("0")
		default:
			foreground = lipgloss.Color("7")
		}
	} else {
		dark := map[string]string{
			"accent": "#81B7FF", "success": "#69D9A5", "warning": "#F0C36B",
			"danger": "#FF818B", "muted": "#94A3B8", "raised": "#1B2330",
		}
		light := map[string]string{
			"accent": "#245BB5", "success": "#18734B", "warning": "#895900",
			"danger": "#B42439", "muted": "#526278", "raised": "#F1F4F8",
		}
		table := dark
		if m.theme == "light" {
			table = light
		}
		foreground = lipgloss.Color(table[token])
	}
	style := lipgloss.NewStyle().Foreground(foreground)
	if token == "raised" {
		if m.theme == "ansi" {
			style = style.Background(foreground).Foreground(lipgloss.Color("15"))
		} else if m.theme == "light" {
			style = style.Background(foreground).Foreground(lipgloss.Color("#172033"))
		} else {
			style = style.Background(foreground).Foreground(lipgloss.Color("#E2E8F0"))
		}
	}
	if bold {
		style = style.Bold(true)
	}
	return style
}

func main() {
	if _, err := tea.NewProgram(initialModel()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "bubbletea selftest:", err)
		os.Exit(1)
	}
}
