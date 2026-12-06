package tui

import (
	"os"
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// detectThemeOptions resolves a conservative theme from the environment. The
// terminal background message may still switch dark/light; profile stays within
// what the terminal advertises.
func detectThemeOptions() theme.Options {
	opts := theme.DefaultOptions()
	term := strings.ToLower(os.Getenv("TERM"))
	colorTerm := strings.ToLower(os.Getenv("COLORTERM"))
	if os.Getenv("NO_COLOR") != "" || term == "dumb" {
		opts.Profile = theme.ProfileNone
		return opts
	}
	switch {
	case colorTerm == "truecolor" || colorTerm == "24bit":
		opts.Profile = theme.ProfileTrueColor
	case strings.Contains(term, "256color"):
		opts.Profile = theme.ProfileANSI256
	case term != "":
		opts.Profile = theme.ProfileANSI16
	default:
		opts.Profile = theme.ProfileANSI256
	}
	return opts
}
