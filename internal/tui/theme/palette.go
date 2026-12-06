// Package theme centralises every colour, style and symbol used by the Kurcl
// terminal UI. No screen may hardcode an ANSI sequence or a colour; it must use
// the semantic tokens below.
package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Mode selects the dark or light semantic palette.
type Mode int

const (
	ModeDark Mode = iota
	ModeLight
)

func (m Mode) String() string {
	if m == ModeLight {
		return "light"
	}
	return "dark"
}

// Profile is the colour capability of the terminal. TrueColor is the default;
// ANSI256 and ANSI16 degrade the exact truecolor palette; ProfileNone renders
// with terminal-native colours and ASCII status symbols.
type Profile int

const (
	ProfileTrueColor Profile = iota
	ProfileANSI256
	ProfileANSI16
	ProfileNone
)

func (p Profile) String() string {
	switch p {
	case ProfileANSI256:
		return "ansi256"
	case ProfileANSI16:
		return "ansi16"
	case ProfileNone:
		return "none"
	default:
		return "truecolor"
	}
}

// Status is a semantic state. Status is supplementary to text: every component
// that renders a status also renders a word or an ASCII symbol.
type Status int

const (
	StatusNeutral Status = iota
	StatusInfo
	StatusSuccess
	StatusWarning
	StatusDanger
	StatusMuted
)

func (s Status) String() string {
	switch s {
	case StatusInfo:
		return "info"
	case StatusSuccess:
		return "success"
	case StatusWarning:
		return "warning"
	case StatusDanger:
		return "danger"
	case StatusMuted:
		return "muted"
	default:
		return "neutral"
	}
}

// Palette is the resolved semantic palette for a mode and profile. Surface is
// intentionally not painted over the whole terminal: bounded components use
// SurfaceRaised when they need a raised background. TrueColor values are the
// exact values required by TUI_SPEC.md §2.1.
type Palette struct {
	Surface       color.Color
	SurfaceRaised color.Color
	Text          color.Color
	Muted         color.Color
	Border        color.Color
	Accent        color.Color
	Success       color.Color
	Warning       color.Color
	Danger        color.Color
	Info          color.Color
}

// HexPalette is the exact truecolor palette from TUI_SPEC.md §2.1.
type HexPalette struct {
	Surface       string
	SurfaceRaised string
	Text          string
	Muted         string
	Border        string
	Accent        string
	Success       string
	Warning       string
	Danger        string
	Info          string
}

// DarkHex and LightHex are exported so tests and documentation can assert the
// exact specification values without duplicating them.
var (
	DarkHex = HexPalette{
		Surface:       "#11151C",
		SurfaceRaised: "#1B2330",
		Text:          "#E2E8F0",
		Muted:         "#94A3B8",
		Border:        "#344155",
		Accent:        "#81B7FF",
		Success:       "#69D9A5",
		Warning:       "#F0C36B",
		Danger:        "#FF818B",
		Info:          "#A5B4FC",
	}
	LightHex = HexPalette{
		Surface:       "#FFFFFF",
		SurfaceRaised: "#F1F4F8",
		Text:          "#172033",
		Muted:         "#526278",
		Border:        "#A6B2C2",
		Accent:        "#245BB5",
		Success:       "#18734B",
		Warning:       "#895900",
		Danger:        "#B42439",
		Info:          "#4549A4",
	}
)

// ansi256 and ansi16 fallbacks approximate the truecolor palette. ANSI16 uses
// only the sixteen basic colours so it works on every terminal.
type ansiFallback struct {
	surfaceRaised string
	text          string
	muted         string
	border        string
	accent        string
	success       string
	warning       string
	danger        string
	info          string
}

var (
	darkANSI256 = ansiFallback{
		surfaceRaised: "236",
		text:          "252",
		muted:         "241",
		border:        "238",
		accent:        "69",
		success:       "42",
		warning:       "214",
		danger:        "203",
		info:          "111",
	}
	lightANSI256 = ansiFallback{
		surfaceRaised: "254",
		text:          "235",
		muted:         "244",
		border:        "250",
		accent:        "25",
		success:       "28",
		warning:       "130",
		danger:        "124",
		info:          "61",
	}
	// ANSI-16 has no exact DESIGN mapping (DESIGN §2.3 specifies ANSI-256).
	// These choices keep muted text legible on raised surfaces: dark uses a
	// blue raised surface with white/gray foregrounds; light uses a bright
	// white surface with dark foregrounds. Do not reuse the same index for
	// muted and surfaceRaised (that was a 1:1 contrast bug).
	darkANSI16 = ansiFallback{
		surfaceRaised: "4",
		text:          "15",
		muted:         "7",
		border:        "8",
		accent:        "14",
		success:       "10",
		warning:       "11",
		danger:        "9",
		info:          "14",
	}
	lightANSI16 = ansiFallback{
		surfaceRaised: "15",
		text:          "0",
		muted:         "8",
		border:        "8",
		accent:        "4",
		success:       "2",
		warning:       "3",
		danger:        "1",
		info:          "6",
	}
)

// DarkPalette and LightPalette return the exact truecolor palettes.
func DarkPalette() Palette  { return hexToPalette(DarkHex) }
func LightPalette() Palette { return hexToPalette(LightHex) }

func hexToPalette(h HexPalette) Palette {
	return Palette{
		Surface:       lipgloss.Color(h.Surface),
		SurfaceRaised: lipgloss.Color(h.SurfaceRaised),
		Text:          lipgloss.Color(h.Text),
		Muted:         lipgloss.Color(h.Muted),
		Border:        lipgloss.Color(h.Border),
		Accent:        lipgloss.Color(h.Accent),
		Success:       lipgloss.Color(h.Success),
		Warning:       lipgloss.Color(h.Warning),
		Danger:        lipgloss.Color(h.Danger),
		Info:          lipgloss.Color(h.Info),
	}
}

// PaletteFor resolves the exact truecolor palette for a mode and degrades it to
// the requested terminal profile. Surface stays terminal-native for every
// profile; only raised/bounded surfaces receive a background colour.
func PaletteFor(mode Mode, profile Profile) Palette {
	if profile == ProfileNone {
		n := lipgloss.NoColor{}
		return Palette{
			Surface:       n,
			SurfaceRaised: n,
			Text:          n,
			Muted:         n,
			Border:        n,
			Accent:        n,
			Success:       n,
			Warning:       n,
			Danger:        n,
			Info:          n,
		}
	}
	if profile == ProfileTrueColor {
		if mode == ModeLight {
			return LightPalette()
		}
		return DarkPalette()
	}
	f := darkANSI256
	if mode == ModeLight {
		f = lightANSI256
	}
	if profile == ProfileANSI16 {
		if mode == ModeLight {
			f = lightANSI16
		} else {
			f = darkANSI16
		}
	}
	return Palette{
		Surface:       lipgloss.NoColor{},
		SurfaceRaised: lipgloss.Color(f.surfaceRaised),
		Text:          lipgloss.Color(f.text),
		Muted:         lipgloss.Color(f.muted),
		Border:        lipgloss.Color(f.border),
		Accent:        lipgloss.Color(f.accent),
		Success:       lipgloss.Color(f.success),
		Warning:       lipgloss.Color(f.warning),
		Danger:        lipgloss.Color(f.danger),
		Info:          lipgloss.Color(f.info),
	}
}
