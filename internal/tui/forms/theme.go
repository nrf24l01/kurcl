package forms

import (
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// huhTheme maps the Kurcl semantic theme onto Huh's field/title/error styles.
// It deliberately does not use Huh's ThemeCharm default: the dialog frame,
// buttons, status and focus ring stay owned by our components.
func huhTheme(t theme.Theme) huh.Theme {
	return huh.ThemeFunc(func(bool) *huh.Styles {
		s := huh.ThemeBase(!t.IsNoColor())
		st := t.Styles

		s.Form.Base = st.Base
		s.Group.Base = st.Base
		s.Group.Title = st.Title
		s.Group.Description = st.Muted
		s.FieldSeparator = lipgloss.NewStyle().SetString("\n")
		if t.IsNoColor() {
			s.FieldSeparator = lipgloss.NewStyle().SetString("\n")
		}

		focusedBase := lipgloss.NewStyle().
			PaddingLeft(1).
			BorderStyle(lipgloss.ThickBorder()).
			BorderLeft(true)
		if fg := st.Accent.GetForeground(); fg != nil {
			focusedBase = focusedBase.BorderForeground(fg)
		}
		s.Focused.Base = focusedBase
		s.Focused.Card = focusedBase
		s.Focused.Title = st.Title
		s.Focused.Description = st.Muted
		s.Focused.ErrorIndicator = st.Danger.SetString(" *")
		s.Focused.ErrorMessage = st.Danger
		s.Focused.SelectSelector = st.Accent.SetString("> ")
		s.Focused.NextIndicator = st.Accent.SetString(" ->")
		s.Focused.PrevIndicator = st.Accent.SetString("<- ")
		s.Focused.Option = st.Value
		s.Focused.SelectedOption = st.Success
		s.Focused.SelectedPrefix = st.Success.SetString("[x] ")
		s.Focused.UnselectedPrefix = st.Muted.SetString("[ ] ")
		s.Focused.UnselectedOption = st.Muted
		s.Focused.MultiSelectSelector = st.Accent.SetString("> ")
		s.Focused.FocusedButton = st.ButtonPrimaryFocus
		s.Focused.BlurredButton = st.Button
		s.Focused.TextInput.Cursor = st.Accent
		s.Focused.TextInput.CursorText = st.Value
		s.Focused.TextInput.Placeholder = st.Muted
		s.Focused.TextInput.Prompt = st.Accent
		s.Focused.TextInput.Text = st.Value

		s.Blurred = s.Focused
		s.Blurred.Base = s.Blurred.Base.BorderStyle(lipgloss.HiddenBorder())
		s.Blurred.Card = s.Blurred.Base
		s.Blurred.NextIndicator = lipgloss.NewStyle()
		s.Blurred.PrevIndicator = lipgloss.NewStyle()

		s.Help.ShortKey = st.FooterKey
		s.Help.ShortDesc = st.FooterDesc
		s.Help.ShortSeparator = st.Muted
		s.Help.FullKey = st.FooterKey
		s.Help.FullDesc = st.FooterDesc
		s.Help.FullSeparator = st.Muted
		s.Help.Ellipsis = st.Muted
		return s
	})
}
