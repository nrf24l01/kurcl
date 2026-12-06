package components

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/charmbracelet/x/ansi"
)

func assertBlock(t *testing.T, name, s string, w, h int) {
	t.Helper()
	if w < 0 || h < 0 {
		t.Fatalf("%s: negative size", name)
	}
	if s == "" {
		if w > 0 && h > 0 {
			t.Fatalf("%s: empty block for %dx%d", name, w, h)
		}
		return
	}
	lines := strings.Split(s, "\n")
	if len(lines) != h {
		t.Fatalf("%s: height %d, want %d\n%s", name, len(lines), h, s)
	}
	for i, line := range lines {
		if got := CellWidth(line); got > w {
			t.Fatalf("%s: line %d width %d > %d: %q", name, i, got, w, line)
		}
		if !validANSI(line) {
			t.Fatalf("%s: broken ANSI on line %d: %q", name, i, line)
		}
	}
}

// validANSI checks that every ESC sequence is terminated. It intentionally
// accepts the UI's own styling but rejects truncated CSI/OSC payloads.
func validANSI(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != 0x1b {
			continue
		}
		i++
		if i >= len(s) {
			return false
		}
		switch s[i] {
		case '[':
			i++
			for i < len(s) {
				if s[i] >= 0x40 && s[i] <= 0x7e {
					break
				}
				i++
			}
			if i >= len(s) {
				return false
			}
		case ']':
			i++
			for i < len(s) {
				if s[i] == 0x07 {
					break
				}
				if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
					i++
					break
				}
				i++
			}
			if i >= len(s) {
				return false
			}
		case 'P', 'X', '^', '_':
			i++
			for i < len(s) {
				if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
					i++
					break
				}
				i++
			}
			if i >= len(s) {
				return false
			}
		}
	}
	return true
}

func TestSanitizeRemovesTerminalSequences(t *testing.T) {
	in := "bad\x1b[31mred\x1b[0m\x1b]8;;https://evil.example\x07click\x1b]8;;\x07\n" +
		"next\r\nline\tX\u202Eevil\u200B\x1bPpayload\x1b\\end\x00\x7f"
	got := SanitizeLine(in)
	if strings.ContainsAny(got, "\x1b\x00\x7f") {
		t.Fatalf("control bytes survived: %q", got)
	}
	if strings.Contains(got, "\u202e") || strings.Contains(got, "\u200b") {
		t.Fatalf("bidi/zero-width survived: %q", got)
	}
	if strings.Contains(got, "payload") {
		t.Fatalf("DCS payload survived: %q", got)
	}
	if strings.Contains(got, "\n") || strings.Contains(got, "\r") {
		t.Fatalf("single-line sanitizer kept line break: %q", got)
	}
	for _, want := range []string{"bad", "red", "click", "next", "line", "end"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	multi := SanitizeMultiline("a\r\nb\tc\u2028d")
	if multi != "a\nb    c\nd" {
		t.Fatalf("multiline = %q", multi)
	}
	if got := SanitizeLine(string([]byte{0xff, 'a', 0xfe})); got != "a" {
		t.Fatalf("invalid utf8 = %q", got)
	}
}

func TestGraphemeClipping(t *testing.T) {
	cases := []struct {
		s     string
		width int
	}{
		{"你好世界", 4},
		{"e\u0301e\u0301e\u0301", 2},
		{"👨‍👩‍👧‍👦 family", 4},
		{"🇫🇮🇸🇪", 3},
	}
	for _, tc := range cases {
		got := Clip(tc.s, tc.width)
		if CellWidth(got) > tc.width {
			t.Fatalf("Clip(%q,%d) width %d", tc.s, tc.width, CellWidth(got))
		}
		if !validANSI(got) {
			t.Fatalf("Clip broke ANSI: %q", got)
		}
	}
	if CellWidth("e\u0301") != 1 {
		t.Fatalf("combining width = %d", CellWidth("e\u0301"))
	}
	if CellWidth("你好") != 4 {
		t.Fatalf("CJK width = %d", CellWidth("你好"))
	}
	if got := Pad("你好", 5); CellWidth(got) != 5 {
		t.Fatalf("Pad width = %d", CellWidth(got))
	}
	if got := TruncateMiddle("abcdefghijklmnopqrstuvwxyz", 10); CellWidth(got) != 10 {
		t.Fatalf("TruncateMiddle width = %d (%q)", CellWidth(got), got)
	}
}

func TestBoundedPanelExactAndThemes(t *testing.T) {
	for _, th := range theme.AllVariants() {
		for _, r := range []layout.Rect{
			{X: 0, Y: 0, W: 60, H: 10},
			{X: 2, Y: 3, W: 20, H: 5},
			{X: 0, Y: 0, W: 1, H: 1},
		} {
			out := BoundedPanel(th, PanelSpec{
				Rect: r, Title: "Connection", Subtitle: "secure",
				Body: "line one\nline two", Footer: "footer", Focused: true,
			})
			assertBlock(t, "panel", out, r.W, r.H)
		}
	}
}

func TestSectionHeaderStatusTabMetricDetail(t *testing.T) {
	th := theme.DarkTheme()
	assertBlock(t, "section", SectionHeader(th, SectionHeaderSpec{
		Width: 40, Title: "Overview", Detail: "connected", Right: "12 healthy",
	}), 40, 1)
	if got := StatusPill(th, StatusPillSpec{Label: "CONNECTED", Status: theme.StatusSuccess}); !strings.Contains(got, "CONNECTED") || !strings.Contains(got, "●") {
		t.Fatalf("status pill = %q", got)
	}
	tabs := TabBar(th, TabBarSpec{
		Width: 70, Active: 0,
		Tabs: []Tab{{Label: "Overview", ShortLabel: "Overview"}, {Label: "Nodes", ShortLabel: "Nodes"}},
	})
	assertBlock(t, "tabs", tabs, 70, 1)
	if !strings.Contains(ansi.Strip(tabs), "[ 1 Overview ]") {
		t.Fatalf("active tab not marked: %q", tabs)
	}
	metric := Metric(th, MetricSpec{Label: "Latency", Value: "24", Unit: "ms", Width: 30, Status: theme.StatusSuccess})
	assertBlock(t, "metric", metric, 30, 1)
	if !strings.HasSuffix(strings.TrimRight(ansi.Strip(metric), " "), "24 ms") {
		t.Fatalf("metric not right aligned: %q", metric)
	}
	field := DetailField(th, DetailFieldSpec{Label: "Error", Value: "one\ntwo", Width: 40, LabelWidth: 10, Status: theme.StatusDanger})
	lines := strings.Split(field, "\n")
	if len(lines) != 2 || CellWidth(lines[0]) != 40 || CellWidth(lines[1]) != 40 {
		t.Fatalf("detail field = %q", field)
	}
}

func TestEmptyErrorToastAndFooter(t *testing.T) {
	th := theme.DarkTheme()
	assertBlock(t, "empty", EmptyState(th, EmptyStateSpec{
		Rect: layout.Rect{W: 50, H: 10}, Title: "No subscriptions",
		Message: "Add a subscription to begin.", Actions: []Action{{Label: "Add", Kind: ActionPrimary, Enabled: true}},
	}), 50, 10)

	msg := "Primary and fallback both failed.\nThe core rejected the node.\nRetry after checking the endpoint.\nAdditional diagnostic text."
	errBlock := ErrorBanner(th, ErrorBannerSpec{Rect: layout.Rect{W: 60, H: 20}, Title: "NO USABLE NODES", Message: msg})
	assertBlock(t, "error", errBlock, 60, 20)
	for _, want := range []string{"Primary", "fallback", "core rejected", "Additional"} {
		if !strings.Contains(errBlock, want) {
			t.Fatalf("error banner lost %q:\n%s", want, errBlock)
		}
	}

	assertBlock(t, "toast", Toast(th, ToastSpec{Width: 40, Message: "Refreshed", Status: theme.StatusSuccess, Visible: true}), 40, 1)
	if got := Toast(th, ToastSpec{Visible: false, Message: "x"}); got != "" {
		t.Fatalf("hidden toast = %q", got)
	}

	hints := []key.Binding{
		key.NewBinding(key.WithKeys("j"), key.WithHelp("j", "down")),
		key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
		key.NewBinding(key.WithDisabled()),
	}
	footer := Footer(th, FooterSpec{Rect: layout.Rect{W: 70, H: 2}, Notification: "Connected", Hints: hints, Right: "kurcld v0.1"})
	assertBlock(t, "footer", footer, 70, 2)
	plainFooter := ansi.Strip(footer)
	if !strings.Contains(plainFooter, "Connected") || !strings.Contains(plainFooter, "j down") || !strings.Contains(plainFooter, "kurcld") {
		t.Fatalf("footer = %q", footer)
	}
	if strings.Contains(plainFooter, "next view") {
		t.Fatalf("old Tab page hint leaked: %q", footer)
	}
}

func TestLoadingStateReducedMotion(t *testing.T) {
	th := theme.DarkTheme()
	pending := LoadingState(th, LoadingStateSpec{
		Rect: layout.Rect{W: 40, H: 2}, Message: "Testing", Pending: true,
		SpinnerView: "SPIN", ReducedMotion: true,
		Progress: &Progress{Completed: 7, Total: 24, Width: 12},
	})
	if strings.Contains(pending, "SPIN") {
		t.Fatalf("reduced motion rendered spinner: %q", pending)
	}
	if !strings.Contains(pending, "7/24") {
		t.Fatalf("progress counts missing: %q", pending)
	}
	if got := LoadingState(th, LoadingStateSpec{Rect: layout.Rect{W: 40, H: 2}, Message: "Testing", Pending: false, SpinnerView: "SPIN"}); got != "" {
		t.Fatalf("not pending rendered %q", got)
	}
}

func TestDialogsAndOverlay(t *testing.T) {
	th := theme.DarkTheme()
	ov := ConfirmDialog(th, ConfirmDialogSpec{
		TermW: 120, TermH: 40, Title: "Remove subscription",
		Message:      "Remove Personal? Nodes still referenced by another source remain.",
		ConfirmLabel: "Remove", CancelLabel: "Cancel", Destructive: true,
		Focus: DialogFocusCancel,
	})
	if ov.Fullscreen {
		t.Fatal("wide dialog should be centred, not fullscreen")
	}
	assertBlock(t, "confirm", ov.Content, ov.Rect.W, ov.Rect.H)
	plainConfirm := ansi.Strip(ov.Content)
	for _, want := range []string{"Remove subscription", "Cancel", "Remove"} {
		if !strings.Contains(plainConfirm, want) {
			t.Fatalf("confirm missing %q:\n%s", want, ov.Content)
		}
	}
	narrow := ConfirmDialog(th, ConfirmDialogSpec{TermW: 40, TermH: 12, Title: "Confirm", Message: "Proceed?"})
	if !narrow.Fullscreen || narrow.Rect.W != 40 || narrow.Rect.H != 12 {
		t.Fatalf("narrow dialog not fullscreen: %+v", narrow)
	}
	assertBlock(t, "confirm narrow", narrow.Content, 40, 12)

	text := TextDialog(th, TextDialogSpec{
		TermW: 100, TermH: 30, Title: "Add subscription", Label: "Source URL",
		InputView: "https://provider.example/sub", Help: "Credentials stay private.",
		Error: "URL must use https://", Focus: DialogFocusConfirm,
	})
	assertBlock(t, "text dialog", text.Content, text.Rect.W, text.Rect.H)
	plainText := ansi.Strip(text.Content)
	if !strings.Contains(plainText, "Source URL") || !strings.Contains(plainText, "https://provider.example/sub") {
		t.Fatalf("text dialog missing content:\n%s", text.Content)
	}

	bg := strings.Repeat(strings.Repeat("b", 40)+"\n", 15)
	bg = strings.TrimSuffix(bg, "\n")
	composed := RenderOverlay(bg, ov, 120, 40)
	assertBlock(t, "overlay", composed, 120, 40)
	if !strings.Contains(composed, "Remove subscription") {
		t.Fatal("overlay content missing")
	}
}

func tableRows(n int) []TableRow {
	rows := make([]TableRow, n)
	for i := 0; i < n; i++ {
		rows[i] = TableRow{
			ID: "node-" + itoa(i),
			Cells: []TableCell{
				{Text: "row " + itoa(i)},
				{Text: "VLESS/XHTTP"},
				{Text: "HEALTHY", Status: theme.StatusSuccess},
				{Text: "24 ms", Align: layout.AlignRight},
			},
			Active: i == 1,
		}
	}
	return rows
}

func TestDataTableFocusActiveAndVisibility(t *testing.T) {
	th := theme.DarkTheme()
	dt := NewDataTable(layout.NodeColumns()).WithRows(tableRows(20)).WithRect(layout.Rect{W: 80, H: 10})
	dt.SetCursor(3)
	out := dt.View(th)
	assertBlock(t, "table", out, 80, 10)
	if !strings.Contains(out, "›") {
		t.Fatalf("focused row marker missing:\n%s", out)
	}
	if !strings.Contains(out, "●") {
		t.Fatalf("active row marker missing:\n%s", out)
	}
	if !strings.Contains(out, "48;2;27;35;48") {
		t.Fatalf("focused row has no raised background:\n%q", out)
	}
	if strings.Contains(out, "row 15") {
		t.Fatalf("table rendered off-window row:\n%s", out)
	}
	// The active row (1) is not the focused row (3); both markers must coexist.
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[2], "●") {
		t.Fatalf("active row lost its marker: %q", lines[2])
	}
	if strings.Contains(lines[2], "›") {
		t.Fatalf("active row incorrectly shown focused: %q", lines[2])
	}
}

func TestDataTableStableCursorAndNavigation(t *testing.T) {
	km := keymap.Default()
	dt := NewDataTable(layout.NodeColumns()).WithRows(tableRows(6)).WithRect(layout.Rect{W: 80, H: 8})
	dt.SetCursor(2)
	if dt.SelectedID() != "node-2" {
		t.Fatalf("selected = %q", dt.SelectedID())
	}
	rows := append([]TableRow(nil), dt.Rows()...)
	rows[0], rows[2] = rows[2], rows[0]
	dt.SetRows(rows)
	if dt.SelectedID() != "node-2" {
		t.Fatalf("cursor not restored by ID: %q", dt.SelectedID())
	}
	dt, _ = dt.Update(tea.KeyPressMsg{Code: 'j', Text: "j"}, km)
	if dt.SelectedID() != "node-1" {
		t.Fatalf("down moved to %q", dt.SelectedID())
	}
	dt, _ = dt.Update(tea.KeyPressMsg{Code: tea.KeyEnd}, km)
	if dt.Cursor() != 5 {
		t.Fatalf("end cursor = %d", dt.Cursor())
	}
	// Removing the selected row falls back to the nearest survivor.
	dt.SetRows(tableRows(3))
	if dt.Cursor() < 0 || dt.Cursor() >= 3 {
		t.Fatalf("cursor out of range after shrink: %d", dt.Cursor())
	}
}

func TestDataTableEmptyAndSplit(t *testing.T) {
	th := theme.DarkTheme()
	dt := NewDataTable(layout.NodeColumns()).WithRect(layout.Rect{W: 40, H: 5})
	out := dt.View(th)
	assertBlock(t, "empty table", out, 40, 5)
	if !strings.Contains(out, "No rows") {
		t.Fatalf("empty table text missing: %q", out)
	}
	main := strings.Repeat("m", 30) + "\n" + strings.Repeat("m", 30)
	detail := strings.Repeat("d", 10) + "\n" + strings.Repeat("d", 10)
	split := SplitPane(SplitPaneSpec{
		Rect: layout.Rect{W: 50, H: 3}, MainRect: layout.Rect{W: 38, H: 3},
		DetailRect: layout.Rect{W: 10, H: 3}, Main: main, Detail: detail, Gap: 2,
	})
	assertBlock(t, "split", split, 50, 3)
}

func TestComponentsAllThemesFit(t *testing.T) {
	for _, th := range theme.AllVariants() {
		dt := NewDataTable(layout.NodeColumns()).WithRows(tableRows(12)).WithRect(layout.Rect{W: 80, H: 12})
		dt.SetCursor(2)
		blocks := map[string]string{
			"table":   dt.View(th),
			"tabs":    TabBar(th, TabBarSpec{Width: 80, Active: 1, Tabs: []Tab{{Label: "Overview"}, {Label: "Nodes"}, {Label: "Subscriptions"}}}),
			"footer":  Footer(th, FooterSpec{Rect: layout.Rect{W: 80, H: 2}, Notification: "Connected", Hints: []key.Binding{key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit"))}, Right: "kurcld"}),
			"error":   ErrorBanner(th, ErrorBannerSpec{Rect: layout.Rect{W: 80, H: 10}, Title: "Failure", Message: "line one\nline two"}),
			"loading": LoadingState(th, LoadingStateSpec{Rect: layout.Rect{W: 80, H: 2}, Message: "Testing", Pending: true, SpinnerView: "x", ReducedMotion: true}),
		}
		for name, out := range blocks {
			w := 80
			h := 12
			switch name {
			case "tabs":
				h = 1
			case "footer", "loading":
				h = 2
			case "error":
				h = 10
			}
			assertBlock(t, name+"/"+th.Profile.String(), out, w, h)
			if th.IsNoColor() && strings.Contains(out, "\x1b") {
				t.Fatalf("%s emitted ANSI in no-color mode: %q", name, out)
			}
		}
		ov := ConfirmDialog(th, ConfirmDialogSpec{TermW: 120, TermH: 40, Title: "Confirm", Message: "Proceed?"})
		assertBlock(t, "dialog/"+th.Profile.String(), ov.Content, ov.Rect.W, ov.Rect.H)
	}
}

func TestWrapBlockScrollOffset(t *testing.T) {
	msg := "one two three four five six seven eight nine ten"
	top := WrapBlock(msg, 12, 2, 0)
	next := WrapBlock(msg, 12, 2, 1)
	if top == next {
		t.Fatalf("scroll offset did not change view: %q", top)
	}
	assertBlock(t, "wrap top", top, 12, 2)
	assertBlock(t, "wrap next", next, 12, 2)
}

func TestSparklineRealSamplesAndGaps(t *testing.T) {
	th := theme.DarkTheme()
	out := Sparkline(th, SparklineSpec{Width: 12, Height: 1, Samples: []float64{1, 2, 3, 0, 4, 5}, Missing: []bool{false, false, false, true, false, false}})
	assertBlock(t, "sparkline", out, 12, 1)
	if strings.Contains(ansi.Strip(out), "0") {
		t.Fatalf("sparkline invented a zero glyph: %q", out)
	}
	if got := Sparkline(th, SparklineSpec{Width: 10, Height: 2}); got != FitBlock("", 10, 2) {
		t.Fatalf("empty sparkline should be blank: %q", got)
	}
}
