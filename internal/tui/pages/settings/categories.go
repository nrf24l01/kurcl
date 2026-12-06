package settings

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

type categoryItem struct{ cat category }

func (i categoryItem) FilterValue() string { return i.cat.label + " " + i.cat.name }

type categoryDelegate struct {
	theme *theme.Theme
}

func (d *categoryDelegate) Height() int  { return 1 }
func (d *categoryDelegate) Spacing() int { return 0 }
func (d *categoryDelegate) Update(tea.Msg, *list.Model) tea.Cmd {
	return nil
}

func (d *categoryDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	it, ok := item.(categoryItem)
	if !ok {
		return
	}
	selected := index == m.Index()
	marker := "  "
	if selected {
		marker = d.theme.Symbols.Focus + " "
	}
	label := it.cat.label
	if selected {
		label = d.theme.Styles.Selection.Render(label)
	} else {
		label = d.theme.Styles.Value.Render(label)
	}
	fmt.Fprint(w, components.FitLine(marker+label, m.Width()))
}

// normalize folds a display name or field key into a comparable token. It is
// used only for matching typed labels/keys, never for interpreting messages.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// findField searches a specific category (or all categories when cats is
// empty) for the first field whose normalized key or label matches one of the
// normalized aliases.
func (m *Model) findField(cats []string, aliases ...string) (viewmodel.ConfigFieldView, bool) {
	want := make([]string, 0, len(aliases))
	for _, a := range aliases {
		if n := normalize(a); n != "" {
			want = append(want, n)
		}
	}
	if len(want) == 0 {
		return viewmodel.ConfigFieldView{}, false
	}
	matches := func(f viewmodel.ConfigFieldView) bool {
		nk, nl := normalize(f.Key), normalize(f.Label)
		for _, w := range want {
			if nk == w || nl == w {
				return true
			}
		}
		return false
	}
	for _, cat := range m.snap.config.Categories {
		if len(cats) > 0 {
			ok := false
			for _, c := range cats {
				if normalize(cat.Name) == normalize(c) || normalize(cat.Label) == normalize(c) {
					ok = true
					break
				}
			}
			if !ok {
				continue
			}
		}
		for _, f := range cat.Fields {
			if matches(f) {
				return f, true
			}
		}
	}
	return viewmodel.ConfigFieldView{}, false
}

func (m *Model) categoryField(cat string, aliases ...string) (viewmodel.ConfigFieldView, bool) {
	return m.findField([]string{cat}, aliases...)
}

func (m *Model) anyField(aliases ...string) (viewmodel.ConfigFieldView, bool) {
	return m.findField(nil, aliases...)
}

// fieldValue renders a redacted field value. Missing is deliberately distinct
// from an empty configured value.
func fieldValue(f viewmodel.ConfigFieldView, ok bool) (string, theme.Status) {
	if !ok {
		return "Not reported by daemon", theme.StatusMuted
	}
	if f.Secret {
		return "•••• (hidden)", theme.StatusMuted
	}
	v := strings.TrimSpace(f.Value)
	if v == "" {
		return "—", theme.StatusMuted
	}
	return components.SanitizeMultiline(v), theme.StatusNeutral
}

func fieldLabel(f viewmodel.ConfigFieldView, fallback string) string {
	if strings.TrimSpace(f.Label) != "" {
		return components.SanitizeLine(f.Label)
	}
	if strings.TrimSpace(f.Key) != "" {
		return humanizeKey(f.Key)
	}
	return fallback
}

func humanizeKey(key string) string {
	key = strings.TrimSpace(key)
	key = strings.NewReplacer("_", " ", ".", " ", "-", " ").Replace(key)
	key = strings.Join(strings.Fields(key), " ")
	if key == "" {
		return "Value"
	}
	return strings.ToUpper(key[:1]) + key[1:]
}

func reasonText(r viewmodel.Reason) string {
	code := strings.TrimSpace(string(r.Code))
	msg := components.SanitizeLine(r.Message)
	switch {
	case code != "" && code != "NONE" && msg != "":
		return code + ": " + msg
	case code != "" && code != "NONE":
		return code
	default:
		return msg
	}
}

func capability(m viewmodel.DiagnosticsView, names ...string) (viewmodel.CapabilityStatusView, bool) {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[normalize(n)] = true
	}
	for _, c := range m.Capabilities {
		if want[normalize(c.Name)] {
			return c, true
		}
	}
	return viewmodel.CapabilityStatusView{}, false
}

func supportStatus(s viewmodel.CapabilitySupport) theme.Status {
	switch s {
	case viewmodel.SupportSupported:
		return theme.StatusSuccess
	case viewmodel.SupportUnsupported:
		return theme.StatusWarning
	case viewmodel.SupportUnknown:
		return theme.StatusMuted
	default:
		return theme.StatusMuted
	}
}

func availabilityStatus(a viewmodel.Availability) theme.Status {
	switch a {
	case viewmodel.AvailabilityReady:
		return theme.StatusSuccess
	case viewmodel.AvailabilityStopped, viewmodel.AvailabilityBlocked:
		return theme.StatusWarning
	case viewmodel.AvailabilityError:
		return theme.StatusDanger
	default:
		return theme.StatusMuted
	}
}

func outcomeStatus(o viewmodel.CheckOutcome) theme.Status {
	switch o {
	case viewmodel.CheckOutcomePass:
		return theme.StatusSuccess
	case viewmodel.CheckOutcomeFail:
		return theme.StatusDanger
	case viewmodel.CheckOutcomeStale, viewmodel.CheckOutcomeUnsupported, viewmodel.CheckOutcomeUnavailable:
		return theme.StatusWarning
	case viewmodel.CheckOutcomeChecking:
		return theme.StatusInfo
	default:
		return theme.StatusMuted
	}
}

func applyStatus(s viewmodel.ConfigApplyState) theme.Status {
	switch s {
	case viewmodel.ConfigApplyApplied:
		return theme.StatusSuccess
	case viewmodel.ConfigApplyNotApplied, viewmodel.ConfigApplyRestart:
		return theme.StatusWarning
	case viewmodel.ConfigApplyValidation:
		return theme.StatusDanger
	default:
		return theme.StatusMuted
	}
}

func listenerLabel(s viewmodel.ListenerState) (string, theme.Status) {
	switch s {
	case viewmodel.ListenerVerified:
		return "VERIFIED", theme.StatusSuccess
	case viewmodel.ListenerListening:
		return "LISTENING (unverified)", theme.StatusInfo
	case viewmodel.ListenerConfigured:
		return "CONFIGURED ONLY", theme.StatusWarning
	case viewmodel.ListenerStopped:
		return "STOPPED", theme.StatusWarning
	case viewmodel.ListenerError:
		return "ERROR", theme.StatusDanger
	default:
		return "UNKNOWN", theme.StatusMuted
	}
}

func outcomeLabel(o viewmodel.CheckOutcome) string {
	if o == "" || o == viewmodel.CheckOutcomeUnspecified {
		return "NOT RUN"
	}
	return strings.ReplaceAll(string(o), "_", " ")
}

func coreStateLabel(s viewmodel.CoreState) string {
	if s == "" || s == viewmodel.CoreStateUnspecified {
		return "UNKNOWN"
	}
	return string(s)
}
