package components

import (
	"math"
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/nrf24l01/kurcl/internal/tui/keymap"
	"github.com/nrf24l01/kurcl/internal/tui/layout"
	"github.com/nrf24l01/kurcl/internal/tui/theme"
)

// review contrast helper: sRGB relative luminance over terminal palette RGB.
func reviewLuminance(c interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) float64 {
	r, g, b, _ := c.RGBA()
	f := func(v uint32) float64 {
		x := float64(v) / 65535
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*f(r) + 0.7152*f(g) + 0.0722*f(b)
}

func reviewContrast(a, b interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) float64 {
	l1, l2 := reviewLuminance(a), reviewLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func TestReviewTableUnfocusedSemanticStyles(t *testing.T) {
	th := theme.DarkTheme()
	rows := []TableRow{
		{ID: "healthy", Cells: []TableCell{
			{Text: "healthy"}, {Text: "VLESS/XHTTP"},
			{Text: "HEALTHY", Status: theme.StatusSuccess}, {Text: "24 ms"},
		}},
		{ID: "failed", Cells: []TableCell{
			{Text: "failed"}, {Text: "HY2"},
			{Text: "FAILED", Status: theme.StatusDanger}, {Text: "—"},
		}},
		{ID: "muted", Cells: []TableCell{
			{Text: "disabled"}, {Text: "—"},
			{Text: "DISABLED", Muted: true}, {Text: "—"},
		}},
		{ID: "neutral", Cells: []TableCell{
			{Text: "neutral"}, {Text: "—"}, {Text: "UNKNOWN"}, {Text: "—"},
		}},
	}
	out := NewDataTable(layout.NodeColumns()).
		WithRows(rows).
		WithRect(layout.Rect{W: 80, H: 8}).
		WithFocused(false).
		View(th)

	if !strings.Contains(out, "\x1b[") {
		t.Fatalf("table emitted no styled ANSI:\n%q", out)
	}
	// Dark success #69D9A5 and danger #FF818B must appear even without focus.
	if !strings.Contains(out, "38;2;105;217;165") {
		t.Fatalf("unfocused HEALTHY row lost success color:\n%q", out)
	}
	if !strings.Contains(out, "\x1b[38;2;255;129;139mFAILED") {
		t.Fatalf("unfocused FAILED row lost danger color:\n%q", out)
	}
	// Muted/disabled must use the muted token, not neutral text.
	if !strings.Contains(out, "38;2;148;163;184mDISABLED") {
		t.Fatalf("unfocused muted cell lost muted color:\n%q", out)
	}
	// Plain text must still be intact; tests must not strip all styling.
	if !strings.Contains(ansi.Strip(out), "HEALTHY") {
		t.Fatalf("plain text lost:\n%s", out)
	}
}

func TestReviewFocusedRowKeepsSemanticContrast(t *testing.T) {
	for _, th := range theme.AllVariants() {
		rows := []TableRow{{ID: "x", Cells: []TableCell{
			{Text: "row"}, {Text: "proto"},
			{Text: "HEALTHY", Status: theme.StatusSuccess},
			{Text: "muted", Muted: true},
		}}}
		out := NewDataTable(layout.NodeColumns()).
			WithRows(rows).
			WithRect(layout.Rect{W: 80, H: 4}).
			WithFocused(true).
			View(th)
		assertBlock(t, "focused semantic/"+th.Profile.String(), out, 80, 4)
		if th.IsNoColor() {
			if strings.Contains(out, "\x1b") {
				t.Fatalf("%s: no-color focused row emitted ANSI: %q", th.Profile, out)
			}
			if !strings.Contains(ansi.Strip(out), "›") && !strings.Contains(ansi.Strip(out), ">") {
				t.Fatalf("%s: focused row has no marker: %q", th.Profile, out)
			}
			continue
		}
		if th.Styles.RowFocused.GetBackground() == nil {
			t.Fatalf("%s: focused row has no background", th.Profile)
		}
		fg := th.Styles.Muted.GetForeground()
		bg := th.Styles.RowFocused.GetBackground()
		if fg != nil && bg != nil {
			// DESIGN §2.3 mandates the exact ANSI-256 indices, whose
			// muted-on-raised pair is ~2.2:1. Truecolor and ANSI-16 must stay
			// at >=3:1; ANSI-256 is checked against the documented mapping.
			minContrast := 3.0
			if th.Profile == theme.ProfileANSI256 {
				minContrast = 2.0
			}
			if ratio := reviewContrast(fg, bg); ratio < minContrast {
				t.Fatalf("%s: muted-on-raised contrast %.2f < %.1f", th.Profile, ratio, minContrast)
			}
		}
	}
}

func TestReviewANSI16ContrastAndTokens(t *testing.T) {
	cases := []struct {
		mode    theme.Mode
		raised  string
		text    string
		muted   string
		border  string
		accent  string
		success string
		warning string
		danger  string
		info    string
	}{
		{theme.ModeDark, "4", "15", "7", "8", "14", "10", "11", "9", "14"},
		{theme.ModeLight, "15", "0", "8", "8", "4", "2", "3", "1", "6"},
	}
	for _, tc := range cases {
		p := theme.PaletteFor(tc.mode, theme.ProfileANSI16)
		want := []struct {
			name string
			got  any
			want any
		}{
			{"raised", p.SurfaceRaised, lipgloss.Color(tc.raised)},
			{"text", p.Text, lipgloss.Color(tc.text)},
			{"muted", p.Muted, lipgloss.Color(tc.muted)},
			{"border", p.Border, lipgloss.Color(tc.border)},
			{"accent", p.Accent, lipgloss.Color(tc.accent)},
			{"success", p.Success, lipgloss.Color(tc.success)},
			{"warning", p.Warning, lipgloss.Color(tc.warning)},
			{"danger", p.Danger, lipgloss.Color(tc.danger)},
			{"info", p.Info, lipgloss.Color(tc.info)},
		}
		for _, w := range want {
			if w.got != w.want {
				t.Fatalf("%s ANSI16 %s = %v, want %v", tc.mode, w.name, w.got, w.want)
			}
		}

		th := theme.ANSI16Theme(tc.mode)
		fg := th.Styles.Muted.GetForeground()
		bg := th.Styles.RowFocused.GetBackground()
		if fg == nil || bg == nil {
			t.Fatalf("%s: missing muted fg or raised bg", tc.mode)
		}
		if sameRGBA(fg, bg) {
			t.Fatalf("%s: ANSI16 muted fg equals raised bg", tc.mode)
		}
		if ratio := reviewContrast(fg, bg); ratio < 3 {
			t.Fatalf("%s: ANSI16 muted-on-raised contrast %.2f < 3", tc.mode, ratio)
		}
		tfg := th.Styles.Value.GetForeground()
		if ratio := reviewContrast(tfg, bg); ratio < 4.5 {
			t.Fatalf("%s: ANSI16 text-on-raised contrast %.2f < 4.5", tc.mode, ratio)
		}
		// Dialog labels use the same muted/raised pair; assert it is legible.
		if ratio := reviewContrast(th.Styles.FieldLabel.GetForeground(), th.Styles.Dialog.GetBackground()); ratio < 3 {
			t.Fatalf("%s: ANSI16 dialog label contrast %.2f < 3", tc.mode, ratio)
		}
	}
}

func TestReviewNoColorTextDialogASCIIBorder(t *testing.T) {
	th := theme.NoColorTheme(theme.ModeDark)
	ov := TextDialog(th, TextDialogSpec{
		TermW: 100, TermH: 30, Title: "Add subscription", Label: "Source URL",
		InputView: "https://provider.example/sub",
	})
	if strings.Contains(ov.Content, "\x1b") {
		t.Fatalf("no-color TextDialog emitted ANSI: %q", ov.Content)
	}
	if strings.ContainsAny(ov.Content, "┌┐└┘─│╭╮╰╯") {
		t.Fatalf("no-color TextDialog emitted Unicode box drawing:\n%s", ov.Content)
	}
	if !strings.ContainsAny(ov.Content, "+-|") {
		t.Fatalf("no-color TextDialog has no ASCII border:\n%s", ov.Content)
	}
}

func TestReviewEmptyStateReservesActions(t *testing.T) {
	th := theme.DarkTheme()
	msg := strings.Repeat("A very long diagnostic explanation that wraps many times. ", 12)
	rect := layout.Rect{W: 40, H: 6}
	out := EmptyState(th, EmptyStateSpec{
		Rect: rect, Title: "NO USABLE NODES", Message: msg,
		Actions: []Action{{Label: "Inspect nodes", Kind: ActionPrimary, Enabled: true}},
	})
	assertBlock(t, "empty actions", out, 40, 6)
	plain := ansi.Strip(out)
	if !strings.Contains(plain, "Inspect nodes") {
		t.Fatalf("mandatory action clipped:\n%s", plain)
	}
	// The body scrolls, but actions remain visible at every offset.
	for _, off := range []int{0, 1, 5, 99} {
		scrolled := EmptyState(th, EmptyStateSpec{
			Rect: rect, Title: "NO USABLE NODES", Message: msg,
			Actions: []Action{{Label: "Inspect nodes", Kind: ActionPrimary, Enabled: true}},
			Scroll:  off,
		})
		if !strings.Contains(ansi.Strip(scrolled), "Inspect nodes") {
			t.Fatalf("scroll %d clipped actions:\n%s", off, ansi.Strip(scrolled))
		}
	}
	// Extremely short region still keeps the action row.
	tiny := EmptyState(th, EmptyStateSpec{
		Rect: layout.Rect{W: 30, H: 2}, Title: "X", Message: msg,
		Actions: []Action{{Label: "Retry", Kind: ActionPrimary, Enabled: true}},
	})
	if !strings.Contains(ansi.Strip(tiny), "Retry") {
		t.Fatalf("tiny empty state clipped action: %q", ansi.Strip(tiny))
	}
}

func TestReviewKeymapFocusAwareAndReadOnly(t *testing.T) {
	km := keymap.Default()

	// Settings advertise the typed editor; it must map to the real settings
	// editor action and never to an unimplemented fake.
	editHint := false
	for _, b := range km.HintsFor(keymap.Context{Page: keymap.PageSettings}, nil) {
		if b.Help().Desc == "edit" || b.Help().Key == "e" {
			editHint = true
		}
	}
	if !editHint {
		t.Fatal("settings must advertise the typed settings editor")
	}

	// Nodes contract: no add/toggle/refresh actions.
	for _, b := range km.HintsFor(keymap.Context{Page: keymap.PageNodes}, nil) {
		switch b.Help().Key {
		case "a", "space":
			t.Fatalf("nodes advertises non-contract action: %+v", b.Help())
		}
	}

	// Detail focus must differ from primary focus and expose Esc.
	primary := km.HintsFor(keymap.Context{Page: keymap.PageNodes, Focus: keymap.FocusPrimary}, nil)
	detail := km.HintsFor(keymap.Context{Page: keymap.PageNodes, Focus: keymap.FocusDetail}, nil)
	if sameBindings(primary, detail) {
		t.Fatal("detail focus help equals primary focus help")
	}
	if !hasHelpKey(detail, "esc") {
		t.Fatalf("detail focus lacks Esc/back hint: %+v", bindingHelps(detail))
	}
	for _, b := range detail {
		switch b.Help().Desc {
		case "select node", "test", "test all", "filter", "sort":
			t.Fatalf("detail focus advertises table action: %+v", b.Help())
		}
	}

	// Modal full help must respect the enabled predicate.
	if groups := km.FullHelpFor(keymap.Context{Modal: keymap.ModalConfirm}, func(keymap.Action) bool { return false }); len(groups) != 0 {
		t.Fatalf("disabled confirm modal still shows full help: %+v", groups)
	}
	if groups := km.FullHelpFor(keymap.Context{Modal: keymap.ModalTextDetail}, func(keymap.Action) bool { return false }); len(groups) != 0 {
		t.Fatalf("disabled text modal still shows full help: %+v", groups)
	}

	// Help modal hints must be routable through MatchModal.
	helpHints := km.HintsFor(keymap.Context{Modal: keymap.ModalHelp}, nil)
	if !hasHelpKey(helpHints, "?") || !hasHelpKey(helpHints, "esc") {
		t.Fatalf("help modal hints missing close keys: %+v", bindingHelps(helpHints))
	}
	if a, ok := km.MatchModal(tea.KeyPressMsg{Code: '?', Text: "?"}); !ok || a != keymap.ActionHelp {
		t.Fatalf("MatchModal(?) = %q ok=%v, want help", a, ok)
	}
	if _, ok := km.MatchModal(tea.KeyPressMsg{Code: tea.KeyEscape}); !ok {
		t.Fatal("MatchModal(esc) must be routable")
	}
}

func TestReviewDialogHeightCapAndFallback(t *testing.T) {
	th := theme.DarkTheme()
	long := strings.Repeat("Diagnostic line that is long enough to wrap in the dialog body. ", 30)
	ov := ConfirmDialog(th, ConfirmDialogSpec{
		TermW: 120, TermH: 40, Title: "Failure", Message: long,
		ConfirmLabel: "Retry", CancelLabel: "Cancel", Destructive: true,
	})
	if ov.Fullscreen {
		t.Fatal("120x40 long-body confirm must not be fullscreen")
	}
	if ov.Rect.H > 20 || ov.Rect.H > 36 {
		t.Fatalf("confirm height %d exceeds DESIGN cap 20", ov.Rect.H)
	}
	if ov.Rect.W > 72 || ov.Rect.W > 116 {
		t.Fatalf("confirm width %d exceeds DESIGN cap 72", ov.Rect.W)
	}
	assertBlock(t, "confirm capped", ov.Content, ov.Rect.W, ov.Rect.H)
	scrolled := ConfirmDialog(th, ConfirmDialogSpec{
		TermW: 120, TermH: 40, Title: "Failure", Message: long,
		ConfirmLabel: "Retry", CancelLabel: "Cancel", Destructive: true, Scroll: 5,
	})
	if scrolled.Content == ov.Content {
		t.Fatal("confirm Scroll did not change the visible body")
	}
	if scrolled.Fullscreen || scrolled.Rect.H > 20 {
		t.Fatalf("scrolled confirm lost its cap: %+v", scrolled)
	}

	text := TextDialog(th, TextDialogSpec{
		TermW: 120, TermH: 40, Title: "Edit", Label: "URL",
		InputView: "https://provider.example/sub", Error: long,
	})
	if text.Fullscreen || text.Rect.H > 20 {
		t.Fatalf("text dialog not capped: %+v", text)
	}
	assertBlock(t, "text capped", text.Content, text.Rect.W, text.Rect.H)

	// Width/height thresholds only: 60x18 is centered, not fullscreen.
	at60 := ConfirmDialog(th, ConfirmDialogSpec{TermW: 60, TermH: 18, Title: "Confirm", Message: "Proceed?"})
	if at60.Fullscreen {
		t.Fatalf("60x18 should be centered: %+v", at60)
	}
	assertBlock(t, "60x18 confirm", at60.Content, at60.Rect.W, at60.Rect.H)

	// 40x12 remains the deterministic fullscreen fallback.
	narrow := ConfirmDialog(th, ConfirmDialogSpec{TermW: 40, TermH: 12, Title: "Confirm", Message: "Proceed?"})
	if !narrow.Fullscreen || narrow.Rect.W != 40 || narrow.Rect.H != 12 {
		t.Fatalf("40x12 fallback wrong: %+v", narrow)
	}

	// Default focus is visibly Cancel, not the destructive action.
	noColor := ConfirmDialog(theme.NoColorTheme(theme.ModeDark), ConfirmDialogSpec{
		TermW: 100, TermH: 30, Title: "Remove", Message: "Remove this?",
		ConfirmLabel: "Remove", CancelLabel: "Cancel", Destructive: true,
	})
	plain := ansi.Strip(noColor.Content)
	if !strings.Contains(plain, "> [ Cancel ]") {
		t.Fatalf("cancel is not the visible default focus:\n%s", plain)
	}
	if strings.Contains(plain, "> [ Remove ]") {
		t.Fatalf("destructive action is focused by default:\n%s", plain)
	}
}

func TestReviewTinyPanelSanitizes(t *testing.T) {
	th := theme.DarkTheme()
	out := BoundedPanel(th, PanelSpec{
		Rect:  layout.Rect{W: 3, H: 3},
		Title: "\x1b]0;pwn\x07X",
		Body:  "\x1b[31mred\x1b[0m",
	})
	if strings.Contains(out, "\x1b") {
		t.Fatalf("tiny panel leaked ANSI/OSC: %q", out)
	}
	if strings.Contains(out, "pwn") {
		t.Fatalf("tiny panel leaked OSC payload: %q", out)
	}
}

func TestReviewSetRowsSteadyStateAllocations(t *testing.T) {
	rows := benchRows(5000)
	dt := NewDataTable(layout.NodeColumns()).WithRect(layout.Rect{W: 120, H: 40})
	dt.SetRows(rows) // warm the Bubbles navigation model
	allocs := testing.AllocsPerRun(50, func() {
		dt.SetRows(rows)
	})
	if allocs > 2 {
		t.Fatalf("steady-state SetRows allocs = %.1f, want <= 2", allocs)
	}
}

func TestReviewStatusPillNoColorActive(t *testing.T) {
	th := theme.NoColorTheme(theme.ModeDark)
	out := StatusPill(th, StatusPillSpec{Active: true})
	if !strings.Contains(out, "* ACTIVE") {
		t.Fatalf("no-color active pill = %q, want '* ACTIVE'", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("no-color pill emitted ANSI: %q", out)
	}
	plain := StatusPill(th, StatusPillSpec{Label: "HEALTHY", Status: theme.StatusSuccess})
	if !strings.Contains(plain, "[HEALTHY]") {
		t.Fatalf("no-color status pill = %q", plain)
	}
}

func TestReviewNodeColumnsCompact(t *testing.T) {
	compact := layout.NodeColumnsCompact()
	alloc := layout.AllocateColumns(60, compact, 1)
	var keys []string
	for _, c := range alloc {
		if c.Visible {
			keys = append(keys, c.Key)
		}
	}
	if len(keys) == 0 || len(keys) > 3 {
		t.Fatalf("compact columns = %v, want 1-3 essential columns", keys)
	}
	for _, k := range keys {
		if k == "source" || k == "age" || k == "protocol" {
			t.Fatalf("compact columns include optional %q: %v", k, keys)
		}
	}
}

func sameRGBA(a, b interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) bool {
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

func sameBindings(a, b []key.Binding) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Help() != b[i].Help() {
			return false
		}
	}
	return true
}

func hasHelpKey(bs []key.Binding, keyName string) bool {
	for _, b := range bs {
		for _, k := range b.Keys() {
			if k == keyName {
				return true
			}
		}
	}
	return false
}

func bindingHelps(bs []key.Binding) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.Help().Key+"="+b.Help().Desc)
	}
	return out
}

func TestReviewHelpersASCIIByDefault(t *testing.T) {
	if got := TruncateMiddle("abcdefghijklmnopqrstuvwxyz", 10); strings.ContainsRune(got, '…') {
		t.Fatalf("TruncateMiddle default leaked Unicode ellipsis: %q", got)
	}
	if got := TruncateMiddle("abcdefghijklmnopqrstuvwxyz", 10); CellWidth(got) != 10 {
		t.Fatalf("TruncateMiddle width = %d (%q)", CellWidth(got), got)
	}
	msg := "one two three four five six seven eight nine ten eleven twelve"
	if got := WrapBlock(msg, 12, 2, 0); strings.ContainsRune(got, '…') {
		t.Fatalf("WrapBlock default leaked Unicode ellipsis: %q", got)
	}
	// Explicit theme-aware tails remain available and are the caller's choice.
	if got := TruncateMiddleTail("abcdefghijklmnopqrstuvwxyz", 10, "…"); !strings.ContainsRune(got, '…') {
		t.Fatalf("explicit tail not used: %q", got)
	}
	if got := TruncateMiddleTail("abcdefghijklmnopqrstuvwxyz", 10, "..."); CellWidth(got) != 10 {
		t.Fatalf("explicit ASCII tail width = %d (%q)", CellWidth(got), got)
	}
	// No-color theme ellipsis is ASCII, so theme-aware callers stay ASCII.
	if got := theme.NoColorTheme(theme.ModeDark).Symbols.Ellipsis; got != "..." {
		t.Fatalf("no-color ellipsis = %q, want ...", got)
	}
	// External Unicode content is still clipped by grapheme width, not bytes.
	if got := TruncateMiddle("你好世界abcdef", 8); CellWidth(got) > 8 {
		t.Fatalf("CJK TruncateMiddle width = %d (%q)", CellWidth(got), got)
	}
}

func TestReviewTruncateMiddleThemeExplicit(t *testing.T) {
	dark := theme.DarkTheme()
	if got := TruncateMiddleTheme(dark, "abcdefghijklmnopqrstuvwxyz", 10); !strings.ContainsRune(got, '…') {
		t.Fatalf("truecolor theme tail not used: %q", got)
	}
	none := theme.NoColorTheme(theme.ModeDark)
	if got := TruncateMiddleTheme(none, "abcdefghijklmnopqrstuvwxyz", 10); strings.ContainsRune(got, '…') {
		t.Fatalf("no-color theme leaked Unicode ellipsis: %q", got)
	}
	if got := TruncateMiddleTheme(none, "abcdefghijklmnopqrstuvwxyz", 10); CellWidth(got) != 10 {
		t.Fatalf("theme-aware width = %d (%q)", CellWidth(got), got)
	}
}

// TestTableRoleMarkerGeometry proves the optional routing-role marker cell is
// rendered independently of focus/active and never overflows the table width.
func TestTableRoleMarkerGeometry(t *testing.T) {
	for _, th := range theme.AllVariants() {
		rows := []TableRow{
			{ID: "a", Role: "P", Active: true, Cells: []TableCell{{Text: "node a"}, {Text: "VLESS"}}},
			{ID: "b", Role: "M", Cells: []TableCell{{Text: "node b"}, {Text: "VLESS"}}},
			{ID: "c", Cells: []TableCell{{Text: "node c"}, {Text: "VLESS"}}},
		}
		out := NewDataTable([]layout.ColumnSpec{
			{Key: "name", Title: "NAME", Min: 8, Preferred: 12, Max: 20, Flexible: true},
			{Key: "proto", Title: "PROTOCOL", Min: 6, Preferred: 8, Max: 10},
		}).WithRows(rows).WithRect(layout.Rect{W: 40, H: 5}).WithFocused(true).View(th)
		assertBlock(t, "role marker/"+th.Profile.String(), out, 40, 5)
		plain := ansi.Strip(out)
		if !strings.Contains(plain, "P") || !strings.Contains(plain, "M") {
			t.Fatalf("%s: role markers missing:\n%s", th.Profile, plain)
		}
	}
}
