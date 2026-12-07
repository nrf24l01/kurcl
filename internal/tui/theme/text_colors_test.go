package theme

import (
	"image/color"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestSemanticTextRolesUseDistinctColorHierarchy(t *testing.T) {
	for _, mode := range []Mode{ModeDark, ModeLight} {
		for _, profile := range []Profile{ProfileTrueColor, ProfileANSI256, ProfileANSI16} {
			th := New(Options{Mode: mode, Profile: profile})
			for _, role := range []struct {
				name  string
				style lipgloss.Style
				want  color.Color
			}{
				{"section", th.Styles.Section, th.Palette.Info},
				{"label", th.Styles.Label, th.Palette.Info},
				{"field label", th.Styles.FieldLabel, th.Palette.Info},
				{"table header", th.Styles.TableHeader, th.Palette.Accent},
				{"shortcut key", th.Styles.FooterKey, th.Palette.Accent},
				{"body value", th.Styles.Value, th.Palette.Text},
			} {
				r, g, b, a := role.style.GetForeground().RGBA()
				wr, wg, wb, wa := role.want.RGBA()
				if r != wr || g != wg || b != wb || a != wa {
					t.Errorf("%s/%s %s has wrong semantic foreground", mode, profile, role.name)
				}
				if out := role.style.Render("label 443"); !strings.Contains(out, "label 443") {
					t.Errorf("%s/%s %s removed its text label", mode, profile, role.name)
				}
			}
		}
	}
}

func TestSemanticTextHierarchyNoColorPreservesPlainLabels(t *testing.T) {
	for _, mode := range []Mode{ModeDark, ModeLight} {
		th := NoColorTheme(mode)
		for _, style := range []lipgloss.Style{
			th.Styles.Section, th.Styles.Label, th.Styles.FieldLabel,
			th.Styles.TableHeader, th.Styles.FooterKey, th.Styles.Value,
		} {
			if got := style.Render("TLS handshake: failed"); got != "TLS handshake: failed" {
				t.Errorf("%s no-color role must remain plain and labelled: %q", mode, got)
			}
		}
	}
}
