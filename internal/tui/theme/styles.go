package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Styles is the complete set of shared Lip Gloss styles. Screens must not
// construct their own colour-bearing styles; they may only add dimensions
// (width, height, padding, alignment) to these semantic styles.
type Styles struct {
	Base      lipgloss.Style
	Title     lipgloss.Style
	Subtitle  lipgloss.Style
	Section   lipgloss.Style
	Label     lipgloss.Style
	Value     lipgloss.Style
	Muted     lipgloss.Style
	Accent    lipgloss.Style
	Success   lipgloss.Style
	Warning   lipgloss.Style
	Danger    lipgloss.Style
	Info      lipgloss.Style
	Neutral   lipgloss.Style
	Selection lipgloss.Style

	Panel        lipgloss.Style
	PanelFocused lipgloss.Style
	PanelTitle   lipgloss.Style

	TabBar      lipgloss.Style
	TabActive   lipgloss.Style
	TabInactive lipgloss.Style

	TableHeader lipgloss.Style
	TableRow    lipgloss.Style
	RowFocused  lipgloss.Style
	RowActive   lipgloss.Style
	FocusMarker lipgloss.Style
	ActiveMark  lipgloss.Style

	Footer             lipgloss.Style
	FooterNotification lipgloss.Style
	FooterKey          lipgloss.Style
	FooterDesc         lipgloss.Style

	Dialog        lipgloss.Style
	DialogFocused lipgloss.Style
	DialogTitle   lipgloss.Style

	Button              lipgloss.Style
	ButtonFocused       lipgloss.Style
	ButtonPrimary       lipgloss.Style
	ButtonPrimaryFocus  lipgloss.Style
	ButtonDanger        lipgloss.Style
	ButtonDangerFocused lipgloss.Style
	ButtonDisabled      lipgloss.Style

	Toast       lipgloss.Style
	ErrorBanner lipgloss.Style

	FieldLabel lipgloss.Style
	FieldValue lipgloss.Style

	Spinner        lipgloss.Style
	Progress       lipgloss.Style
	ProgressEmpty  lipgloss.Style
	ScrollHint     lipgloss.Style
	DialogBackdrop lipgloss.Style
}

// Symbols is the ASCII/Unicode vocabulary used by components. ProfileNone uses
// ASCII symbols so the UI remains readable without a patched font or colour.
type Symbols struct {
	Focus     string
	Active    string
	Bullet    string
	Check     string
	Cross     string
	Warning   string
	Info      string
	Up        string
	Down      string
	Separator string
	Ellipsis  string
}

func SymbolsFor(profile Profile) Symbols {
	if profile == ProfileNone {
		return Symbols{
			Focus:     ">",
			Active:    "*",
			Bullet:    "-",
			Check:     "ok",
			Cross:     "x",
			Warning:   "!",
			Info:      "i",
			Up:        "^",
			Down:      "v",
			Separator: "|",
			Ellipsis:  "...",
		}
	}
	return Symbols{
		Focus:     "›",
		Active:    "●",
		Bullet:    "•",
		Check:     "✓",
		Cross:     "✗",
		Warning:   "!",
		Info:      "i",
		Up:        "↑",
		Down:      "↓",
		Separator: "·",
		Ellipsis:  "…",
	}
}

func foreground(s lipgloss.Style, c color.Color) lipgloss.Style {
	if c == nil {
		return s
	}
	if _, ok := c.(lipgloss.NoColor); ok {
		return s
	}
	return s.Foreground(c)
}

func background(s lipgloss.Style, c color.Color) lipgloss.Style {
	if c == nil {
		return s
	}
	if _, ok := c.(lipgloss.NoColor); ok {
		return s
	}
	return s.Background(c)
}

func borderForeground(s lipgloss.Style, c color.Color) lipgloss.Style {
	if c == nil {
		return s
	}
	if _, ok := c.(lipgloss.NoColor); ok {
		return s
	}
	return s.BorderForeground(c)
}

func buildStyles(p Palette, noColor bool) Styles {
	border := lipgloss.RoundedBorder()
	if noColor {
		border = lipgloss.ASCIIBorder()
	}
	panel := lipgloss.NewStyle().
		Border(border).
		BorderForeground(p.Border)
	panel = borderForeground(panel, p.Border)

	panelFocused := panel
	panelFocused = borderForeground(panelFocused, p.Accent)

	// Buttons are deliberately single-line: a bordered Lip Gloss block would
	// be three lines tall and cannot share a footer line with key hints.
	button := lipgloss.NewStyle().Padding(0, 1)
	button = foreground(button, p.Text)

	buttonFocused := lipgloss.NewStyle().Padding(0, 1).Bold(true).Underline(true)
	buttonFocused = foreground(buttonFocused, p.Accent)
	buttonFocused = background(buttonFocused, p.SurfaceRaised)

	buttonPrimary := lipgloss.NewStyle().Padding(0, 1).Bold(true)
	buttonPrimary = background(buttonPrimary, p.Accent)
	buttonPrimary = foreground(buttonPrimary, p.Surface)

	buttonPrimaryFocus := buttonPrimary.Underline(true)
	if noColor {
		buttonPrimaryFocus = buttonFocused
	}

	buttonDanger := lipgloss.NewStyle().Padding(0, 1).Bold(true)
	buttonDanger = foreground(buttonDanger, p.Danger)

	buttonDangerFocused := buttonDanger.Underline(true)
	buttonDangerFocused = background(buttonDangerFocused, p.Danger)
	buttonDangerFocused = foreground(buttonDangerFocused, p.Surface)
	if noColor {
		buttonDangerFocused = buttonFocused
	}

	buttonDisabled := lipgloss.NewStyle().Padding(0, 1)
	buttonDisabled = foreground(buttonDisabled, p.Muted)

	tabActive := lipgloss.NewStyle().Bold(true).Underline(true)
	tabActive = foreground(tabActive, p.Accent)
	tabActive = background(tabActive, p.SurfaceRaised)
	tabInactive := lipgloss.NewStyle()
	tabInactive = foreground(tabInactive, p.Muted)

	rowFocused := lipgloss.NewStyle().Bold(true)
	rowFocused = background(rowFocused, p.SurfaceRaised)
	rowFocused = foreground(rowFocused, p.Text)
	if noColor {
		rowFocused = lipgloss.NewStyle().Bold(true).Underline(true)
	}

	dialog := lipgloss.NewStyle().
		Border(border).
		Padding(0, 1)
	dialog = borderForeground(dialog, p.Accent)
	dialog = background(dialog, p.SurfaceRaised)
	dialog = foreground(dialog, p.Text)

	dialogFocused := dialog
	dialogFocused = borderForeground(dialogFocused, p.Accent)

	s := Styles{
		Base: lipgloss.NewStyle(),

		Title:     foreground(lipgloss.NewStyle().Bold(true), p.Accent),
		Subtitle:  foreground(lipgloss.NewStyle(), p.Muted),
		Section:   foreground(lipgloss.NewStyle().Bold(true), p.Info),
		Label:     foreground(lipgloss.NewStyle(), p.Info),
		Value:     foreground(lipgloss.NewStyle(), p.Text),
		Muted:     foreground(lipgloss.NewStyle(), p.Muted),
		Accent:    foreground(lipgloss.NewStyle(), p.Accent),
		Success:   foreground(lipgloss.NewStyle(), p.Success),
		Warning:   foreground(lipgloss.NewStyle(), p.Warning),
		Danger:    foreground(lipgloss.NewStyle(), p.Danger),
		Info:      foreground(lipgloss.NewStyle(), p.Info),
		Neutral:   foreground(lipgloss.NewStyle(), p.Text),
		Selection: foreground(lipgloss.NewStyle().Bold(true), p.Accent),

		Panel:        panel,
		PanelFocused: panelFocused,
		PanelTitle:   foreground(lipgloss.NewStyle().Bold(true), p.Text),

		TabBar:      foreground(lipgloss.NewStyle(), p.Muted),
		TabActive:   tabActive,
		TabInactive: tabInactive,

		TableHeader: foreground(lipgloss.NewStyle().Bold(true), p.Accent),
		TableRow:    foreground(lipgloss.NewStyle(), p.Text),
		RowFocused:  rowFocused,
		RowActive:   foreground(lipgloss.NewStyle().Bold(true), p.Success),
		FocusMarker: foreground(lipgloss.NewStyle().Bold(true), p.Accent),
		ActiveMark:  foreground(lipgloss.NewStyle().Bold(true), p.Success),

		Footer:             foreground(lipgloss.NewStyle(), p.Muted),
		FooterNotification: foreground(lipgloss.NewStyle(), p.Text),
		FooterKey:          foreground(lipgloss.NewStyle().Bold(true), p.Accent),
		FooterDesc:         foreground(lipgloss.NewStyle(), p.Muted),

		Dialog:        dialog,
		DialogFocused: dialogFocused,
		DialogTitle:   foreground(lipgloss.NewStyle().Bold(true), p.Text),

		Button:              button,
		ButtonFocused:       buttonFocused,
		ButtonPrimary:       buttonPrimary,
		ButtonPrimaryFocus:  buttonPrimaryFocus,
		ButtonDanger:        buttonDanger,
		ButtonDangerFocused: buttonDangerFocused,
		ButtonDisabled:      buttonDisabled,

		Toast:       foreground(background(lipgloss.NewStyle().Padding(0, 1), p.SurfaceRaised), p.Text),
		ErrorBanner: borderForeground(lipgloss.NewStyle().Border(border).Padding(0, 1), p.Danger),

		FieldLabel: foreground(lipgloss.NewStyle(), p.Info),
		FieldValue: foreground(lipgloss.NewStyle(), p.Text),

		Spinner:       foreground(lipgloss.NewStyle(), p.Accent),
		Progress:      foreground(lipgloss.NewStyle(), p.Accent),
		ProgressEmpty: foreground(lipgloss.NewStyle(), p.Border),
		ScrollHint:    foreground(lipgloss.NewStyle(), p.Muted),

		DialogBackdrop: background(lipgloss.NewStyle(), p.Surface),
	}
	if noColor {
		s = plainStyles(s)
	}
	return s
}

func plain(s lipgloss.Style) lipgloss.Style {
	return s.Bold(false).Italic(false).Underline(false).Strikethrough(false).Reverse(false).Blink(false).Faint(false)
}

func plainStyles(s Styles) Styles {
	s.Base = plain(s.Base)
	s.Title = plain(s.Title)
	s.Subtitle = plain(s.Subtitle)
	s.Section = plain(s.Section)
	s.Label = plain(s.Label)
	s.Value = plain(s.Value)
	s.Muted = plain(s.Muted)
	s.Accent = plain(s.Accent)
	s.Success = plain(s.Success)
	s.Warning = plain(s.Warning)
	s.Danger = plain(s.Danger)
	s.Info = plain(s.Info)
	s.Neutral = plain(s.Neutral)
	s.Selection = plain(s.Selection)
	s.Panel = plain(s.Panel)
	s.PanelFocused = plain(s.PanelFocused)
	s.PanelTitle = plain(s.PanelTitle)
	s.TabBar = plain(s.TabBar)
	s.TabActive = plain(s.TabActive)
	s.TabInactive = plain(s.TabInactive)
	s.TableHeader = plain(s.TableHeader)
	s.TableRow = plain(s.TableRow)
	s.RowFocused = plain(s.RowFocused)
	s.RowActive = plain(s.RowActive)
	s.FocusMarker = plain(s.FocusMarker)
	s.ActiveMark = plain(s.ActiveMark)
	s.Footer = plain(s.Footer)
	s.FooterNotification = plain(s.FooterNotification)
	s.FooterKey = plain(s.FooterKey)
	s.FooterDesc = plain(s.FooterDesc)
	s.Dialog = plain(s.Dialog)
	s.DialogFocused = plain(s.DialogFocused)
	s.DialogTitle = plain(s.DialogTitle)
	s.Button = plain(s.Button)
	s.ButtonFocused = plain(s.ButtonFocused)
	s.ButtonPrimary = plain(s.ButtonPrimary)
	s.ButtonPrimaryFocus = plain(s.ButtonPrimaryFocus)
	s.ButtonDanger = plain(s.ButtonDanger)
	s.ButtonDangerFocused = plain(s.ButtonDangerFocused)
	s.ButtonDisabled = plain(s.ButtonDisabled)
	s.Toast = plain(s.Toast)
	s.ErrorBanner = plain(s.ErrorBanner)
	s.FieldLabel = plain(s.FieldLabel)
	s.FieldValue = plain(s.FieldValue)
	s.Spinner = plain(s.Spinner)
	s.Progress = plain(s.Progress)
	s.ProgressEmpty = plain(s.ProgressEmpty)
	s.ScrollHint = plain(s.ScrollHint)
	s.DialogBackdrop = plain(s.DialogBackdrop)
	return s
}

// Theme is an immutable, fully resolved visual configuration. Build one per
// terminal session and pass it by value to pure render functions.
type Theme struct {
	Mode          Mode
	Profile       Profile
	ReducedMotion bool
	Palette       Palette
	Styles        Styles
	Symbols       Symbols
}

// Options configures a Theme.
type Options struct {
	Mode          Mode
	Profile       Profile
	ReducedMotion bool
}

func DefaultOptions() Options {
	return Options{Mode: ModeDark, Profile: ProfileTrueColor}
}

// New resolves a Theme. Unknown profile values degrade to truecolor.
func New(opts Options) Theme {
	if opts.Profile < ProfileTrueColor || opts.Profile > ProfileNone {
		opts.Profile = ProfileTrueColor
	}
	p := PaletteFor(opts.Mode, opts.Profile)
	return Theme{
		Mode:          opts.Mode,
		Profile:       opts.Profile,
		ReducedMotion: opts.ReducedMotion,
		Palette:       p,
		Styles:        buildStyles(p, opts.Profile == ProfileNone),
		Symbols:       SymbolsFor(opts.Profile),
	}
}

func DarkTheme() Theme  { return New(Options{Mode: ModeDark, Profile: ProfileTrueColor}) }
func LightTheme() Theme { return New(Options{Mode: ModeLight, Profile: ProfileTrueColor}) }

func ANSI256Theme(mode Mode) Theme { return New(Options{Mode: mode, Profile: ProfileANSI256}) }
func ANSI16Theme(mode Mode) Theme  { return New(Options{Mode: mode, Profile: ProfileANSI16}) }
func NoColorTheme(mode Mode) Theme { return New(Options{Mode: mode, Profile: ProfileNone}) }

// AllVariants returns every theme required by the visual regression suite.
func AllVariants() []Theme {
	return []Theme{
		DarkTheme(),
		LightTheme(),
		ANSI256Theme(ModeDark),
		ANSI256Theme(ModeLight),
		ANSI16Theme(ModeDark),
		ANSI16Theme(ModeLight),
		NoColorTheme(ModeDark),
		NoColorTheme(ModeLight),
	}
}

func (t Theme) IsNoColor() bool { return t.Profile == ProfileNone }

// StatusStyle returns the semantic foreground style for a status.
func (t Theme) StatusStyle(s Status) lipgloss.Style {
	switch s {
	case StatusInfo:
		return t.Styles.Info
	case StatusSuccess:
		return t.Styles.Success
	case StatusWarning:
		return t.Styles.Warning
	case StatusDanger:
		return t.Styles.Danger
	case StatusMuted:
		return t.Styles.Muted
	default:
		return t.Styles.Neutral
	}
}

// StatusSymbol returns a one-cell (ASCII in no-color mode) status marker.
func (t Theme) StatusSymbol(s Status) string {
	switch s {
	case StatusInfo:
		return t.Symbols.Info
	case StatusSuccess:
		return t.Symbols.Active
	case StatusWarning:
		return t.Symbols.Warning
	case StatusDanger:
		return t.Symbols.Cross
	case StatusMuted:
		return t.Symbols.Bullet
	default:
		return t.Symbols.Bullet
	}
}

// ActiveLabel is the independent production-node marker. It is deliberately
// separate from row focus: moving the cursor never changes the active node.
func (t Theme) ActiveLabel(active bool) string {
	if !active {
		return ""
	}
	return t.Symbols.Active + " ACTIVE"
}

func (t Theme) FocusMarker(focused bool) string {
	if !focused {
		return " "
	}
	return t.Symbols.Focus
}

func (t Theme) ActiveMarker(active bool) string {
	if !active {
		return " "
	}
	return t.Symbols.Active
}
