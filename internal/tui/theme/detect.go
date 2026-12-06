package theme

import "strings"

// DetectInput is the terminal evidence available at startup. It is deliberately
// plain data so the root can gather it from tea.BackgroundColorMsg, environment
// variables and an explicit user preference without the theme package owning
// process state.
type DetectInput struct {
	// Preference is "auto", "dark", "light", "ansi" or "ascii" (empty means
	// auto). It wins over terminal evidence.
	Preference string
	// BackgroundDark is the terminal background query result; nil means the
	// terminal did not report it.
	BackgroundDark *bool
	// NoColor is true for NO_COLOR or TERM=dumb.
	NoColor bool
	// Term and ColorTerm are the corresponding environment values.
	Term      string
	ColorTerm string
	// ANSI256/ANSI16 describe a known terminal capability when environment
	// variables are insufficient.
	ANSI256 bool
	ANSI16  bool
}

// Detect resolves the startup theme options using DESIGN.md §2.2's order:
// explicit preference, background query, NO_COLOR/TERM=dumb, then colour
// capability. It never probes the terminal itself.
func Detect(in DetectInput) Options {
	mode := ModeDark
	if in.BackgroundDark != nil && !*in.BackgroundDark {
		mode = ModeLight
	}
	pref := strings.ToLower(strings.TrimSpace(in.Preference))
	switch pref {
	case "light":
		mode = ModeLight
	case "dark":
		mode = ModeDark
	}

	profile := ProfileANSI256
	if in.ANSI16 && !in.ANSI256 {
		profile = ProfileANSI16
	}
	ct := strings.ToLower(in.ColorTerm)
	if ct == "truecolor" || ct == "24bit" {
		profile = ProfileTrueColor
	}
	if in.NoColor || strings.EqualFold(in.Term, "dumb") || pref == "ascii" || pref == "none" {
		profile = ProfileNone
	} else if pref == "ansi" {
		profile = ProfileANSI256
	}
	return Options{Mode: mode, Profile: profile}
}
