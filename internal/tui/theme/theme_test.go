package theme

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestSpecPaletteExact(t *testing.T) {
	cases := []struct {
		name string
		got  HexPalette
		want HexPalette
	}{
		{"dark", DarkHex, HexPalette{
			Surface: "#11151C", SurfaceRaised: "#1B2330", Text: "#E2E8F0",
			Muted: "#94A3B8", Border: "#344155", Accent: "#81B7FF",
			Success: "#69D9A5", Warning: "#F0C36B", Danger: "#FF818B", Info: "#A5B4FC",
		}},
		{"light", LightHex, HexPalette{
			Surface: "#FFFFFF", SurfaceRaised: "#F1F4F8", Text: "#172033",
			Muted: "#526278", Border: "#A6B2C2", Accent: "#245BB5",
			Success: "#18734B", Warning: "#895900", Danger: "#B42439", Info: "#4549A4",
		}},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Fatalf("%s palette mismatch:\n got %#v\nwant %#v", tc.name, tc.got, tc.want)
		}
	}
}

func TestAllVariantsResolve(t *testing.T) {
	variants := AllVariants()
	if len(variants) != 8 {
		t.Fatalf("expected 8 variants, got %d", len(variants))
	}
	for _, th := range variants {
		if th.Styles.Title.Render("x") == "" {
			t.Fatalf("%s/%s has no title style", th.Mode, th.Profile)
		}
		if th.Symbols.Focus == "" || th.Symbols.Active == "" {
			t.Fatalf("%s/%s missing symbols", th.Mode, th.Profile)
		}
	}
}

func TestNoColorHasNoColorSGR(t *testing.T) {
	for _, mode := range []Mode{ModeDark, ModeLight} {
		th := NoColorTheme(mode)
		out := th.Styles.Title.Render("KURCL") + th.Styles.Panel.Render("x") + th.Styles.RowFocused.Render("row")
		if strings.Contains(out, "\x1b[38") || strings.Contains(out, "\x1b[48") {
			t.Fatalf("no-color theme emitted color SGR: %q", out)
		}
		if th.Symbols.Focus != ">" || th.Symbols.Active != "*" {
			t.Fatalf("no-color symbols must be ASCII, got %+v", th.Symbols)
		}
	}
}

func TestANSI16And256EmitSGR(t *testing.T) {
	for _, th := range []Theme{ANSI16Theme(ModeDark), ANSI256Theme(ModeDark)} {
		out := th.Styles.Title.Render("x")
		if !strings.Contains(out, "\x1b[") {
			t.Fatalf("%s should emit an SGR sequence", th.Profile)
		}
	}
}

func TestStatusSemantics(t *testing.T) {
	th := DarkTheme()
	if got := th.ActiveLabel(false); got != "" {
		t.Fatalf("inactive label = %q, want empty", got)
	}
	if got := th.ActiveLabel(true); !strings.Contains(got, "ACTIVE") || !strings.Contains(got, "●") {
		t.Fatalf("active label = %q", got)
	}
	if th.StatusStyle(StatusDanger).GetForeground() == nil {
		t.Fatal("danger style has no foreground")
	}
	if th.StatusSymbol(StatusSuccess) != "●" {
		t.Fatalf("success symbol = %q, want active dot", th.StatusSymbol(StatusSuccess))
	}
}

func TestLightDarkDiffer(t *testing.T) {
	dark, light := DarkTheme(), LightTheme()
	if dark.Palette.Text == light.Palette.Text {
		t.Fatal("dark and light text tokens must differ")
	}
	if dark.Styles.Title.Render("x") == light.Styles.Title.Render("x") {
		t.Fatal("dark and light title styles must differ")
	}
}

func TestNoColorASCIIBordersAndPills(t *testing.T) {
	th := NoColorTheme(ModeDark)
	panel := th.Styles.Panel.Render("x")
	if !strings.Contains(panel, "+") || strings.Contains(panel, "╭") {
		t.Fatalf("no-color panel must use ASCII borders: %q", panel)
	}
}

func TestANSI256FallbackMapping(t *testing.T) {
	dark := PaletteFor(ModeDark, ProfileANSI256)
	light := PaletteFor(ModeLight, ProfileANSI256)
	cases := []struct {
		name string
		got  any
		want any
	}{
		{"dark raised", dark.SurfaceRaised, lipgloss.Color("236")},
		{"dark text", dark.Text, lipgloss.Color("252")},
		{"dark muted", dark.Muted, lipgloss.Color("241")},
		{"dark border", dark.Border, lipgloss.Color("238")},
		{"dark accent", dark.Accent, lipgloss.Color("69")},
		{"dark success", dark.Success, lipgloss.Color("42")},
		{"dark warning", dark.Warning, lipgloss.Color("214")},
		{"dark danger", dark.Danger, lipgloss.Color("203")},
		{"dark info", dark.Info, lipgloss.Color("111")},
		{"light raised", light.SurfaceRaised, lipgloss.Color("254")},
		{"light text", light.Text, lipgloss.Color("235")},
		{"light muted", light.Muted, lipgloss.Color("244")},
		{"light border", light.Border, lipgloss.Color("250")},
		{"light accent", light.Accent, lipgloss.Color("25")},
		{"light success", light.Success, lipgloss.Color("28")},
		{"light warning", light.Warning, lipgloss.Color("130")},
		{"light danger", light.Danger, lipgloss.Color("124")},
		{"light info", light.Info, lipgloss.Color("61")},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Fatalf("%s = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

func TestDetect(t *testing.T) {
	dark, light := true, false
	cases := []struct {
		in   DetectInput
		mode Mode
		prof Profile
	}{
		{DetectInput{Preference: "light", BackgroundDark: &dark}, ModeLight, ProfileANSI256},
		{DetectInput{BackgroundDark: &light, ColorTerm: "truecolor"}, ModeLight, ProfileTrueColor},
		{DetectInput{BackgroundDark: &dark, NoColor: true, ColorTerm: "truecolor"}, ModeDark, ProfileNone},
		{DetectInput{BackgroundDark: &dark, Term: "dumb"}, ModeDark, ProfileNone},
		{DetectInput{BackgroundDark: &dark, ANSI16: true}, ModeDark, ProfileANSI16},
		{DetectInput{Preference: "ansi", BackgroundDark: &dark, ColorTerm: "truecolor"}, ModeDark, ProfileANSI256},
	}
	for _, tc := range cases {
		got := Detect(tc.in)
		if got.Mode != tc.mode || got.Profile != tc.prof {
			t.Fatalf("Detect(%+v) = %s/%s, want %s/%s", tc.in, got.Mode, got.Profile, tc.mode, tc.prof)
		}
	}
}

func TestANSI16FallbackTokensAreDistinct(t *testing.T) {
	cases := []struct {
		mode Mode
		want map[string]string
	}{
		{ModeDark, map[string]string{
			"raised": "4", "text": "15", "muted": "7", "border": "8",
			"accent": "14", "success": "10", "warning": "11", "danger": "9", "info": "14",
		}},
		{ModeLight, map[string]string{
			"raised": "15", "text": "0", "muted": "8", "border": "8",
			"accent": "4", "success": "2", "warning": "3", "danger": "1", "info": "6",
		}},
	}
	for _, tc := range cases {
		p := PaletteFor(tc.mode, ProfileANSI16)
		got := map[string]any{
			"raised": p.SurfaceRaised, "text": p.Text, "muted": p.Muted,
			"border": p.Border, "accent": p.Accent, "success": p.Success,
			"warning": p.Warning, "danger": p.Danger, "info": p.Info,
		}
		for name, want := range tc.want {
			if got[name] != lipgloss.Color(want) {
				t.Fatalf("%s ANSI16 %s = %v, want %s", tc.mode, name, got[name], want)
			}
		}
		th := ANSI16Theme(tc.mode)
		fg := th.Styles.Muted.GetForeground()
		bg := th.Styles.RowFocused.GetBackground()
		if fg == nil || bg == nil {
			t.Fatalf("%s: missing muted fg or raised bg", tc.mode)
		}
		if fg == bg {
			t.Fatalf("%s: muted fg equals raised bg", tc.mode)
		}
	}
}
