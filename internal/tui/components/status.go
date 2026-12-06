package components

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// StatusPillSpec renders a textual semantic status. Color is supplementary: the
// label and symbol always carry the meaning.
type StatusPillSpec struct {
	Label    string
	Status   theme.Status
	Active   bool
	Width    int
	Brackets bool
	Focused  bool
}

func StatusPill(t theme.Theme, spec StatusPillSpec) string {
	label := SanitizeLine(spec.Label)
	if label == "" {
		if spec.Active {
			label = "ACTIVE"
		} else {
			label = strings.ToUpper(spec.Status.String())
		}
	}
	status := spec.Status
	if spec.Active {
		status = theme.StatusSuccess
	}
	sym := t.StatusSymbol(status)
	text := sym + " " + label
	if t.IsNoColor() {
		// DESIGN.md §2.4: ASCII status pills are bracketed words, not colour.
		// The independent production-active marker is always "* ACTIVE".
		if spec.Active {
			text = "* " + strings.ToUpper(label)
		} else {
			text = "[" + strings.ToUpper(label) + "]"
		}
	} else if spec.Brackets {
		text = "[ " + text + " ]"
	}
	style := t.StatusStyle(status)
	if spec.Focused && !t.IsNoColor() {
		style = style.Bold(true)
	}
	out := style.Render(text)
	if spec.Width > 0 {
		return Pad(out, spec.Width)
	}
	return out
}

// KeyHintSpec is one key/description pair. Disabled hints render nothing so a
// footer never advertises an action that is currently unavailable.
type KeyHintSpec struct {
	Keys        string
	Description string
	Enabled     bool
	Width       int
}

func KeyHint(t theme.Theme, spec KeyHintSpec) string {
	if !spec.Enabled {
		return ""
	}
	keys := SanitizeLine(spec.Keys)
	desc := SanitizeLine(spec.Description)
	var out string
	if keys == "" {
		out = t.Styles.FooterDesc.Render(desc)
	} else {
		out = t.Styles.FooterKey.Render(keys) + " " + t.Styles.FooterDesc.Render(desc)
	}
	if spec.Width > 0 {
		return Pad(out, spec.Width)
	}
	return out
}

// Tab is one top-level navigation item.
type Tab struct {
	ID         string
	Label      string
	ShortLabel string
	Number     int
	Disabled   bool
	Badge      string
}

// TabBarSpec renders the top-level tab bar. Active tabs use bold accent plus an
// underline and raised surface; inactive tabs remain readable text.
type TabBarSpec struct {
	Width   int
	Tabs    []Tab
	Active  int
	Compact bool
	Focused bool
}

func TabBar(t theme.Theme, spec TabBarSpec) string {
	if len(spec.Tabs) == 0 {
		return ""
	}
	items := make([]string, 0, len(spec.Tabs))
	compact := spec.Compact || (spec.Width > 0 && spec.Width < layout.BreakpointCompact)
	for i, tab := range spec.Tabs {
		label := tab.Label
		if compact && tab.ShortLabel != "" {
			label = tab.ShortLabel
		}
		label = SanitizeLine(label)
		num := tab.Number
		if num == 0 {
			num = i + 1
		}
		text := strconv.Itoa(num) + " " + label
		if badge := SanitizeLine(tab.Badge); badge != "" {
			text += " " + badge
		}
		switch {
		case tab.Disabled:
			text = t.Styles.Muted.Render(text)
		case i == spec.Active:
			text = t.Styles.TabActive.Render("[ " + text + " ]")
		default:
			text = t.Styles.TabInactive.Render(text)
		}
		items = append(items, text)
	}
	out := strings.Join(items, "  ")
	if spec.Width > 0 {
		return Pad(ClipTail(out, spec.Width, t.Symbols.Ellipsis), spec.Width)
	}
	return out
}

// MetricSpec is a label/value line. Values (latency, counts, rates) align right.
type MetricSpec struct {
	Label   string
	Value   string
	Unit    string
	Status  theme.Status
	Width   int
	Focused bool
}

func Metric(t theme.Theme, spec MetricSpec) string {
	label := SanitizeLine(spec.Label)
	value := SanitizeLine(spec.Value)
	unit := SanitizeLine(spec.Unit)
	valueStyle := t.StatusStyle(spec.Status)
	if spec.Focused && !t.IsNoColor() {
		valueStyle = valueStyle.Bold(true)
	}
	left := t.Styles.Label.Render(label)
	right := valueStyle.Render(value)
	if unit != "" {
		right += " " + t.Styles.Muted.Render(unit)
	}
	if spec.Width <= 0 {
		return left + " " + right
	}
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if lw+rw+1 > spec.Width {
		left = ClipTail(left, max(0, spec.Width-rw-1), "")
		lw = lipgloss.Width(left)
	}
	if lw+rw+1 > spec.Width {
		return Pad(right, spec.Width)
	}
	return Pad(left+strings.Repeat(" ", spec.Width-lw-rw)+right, spec.Width)
}

// DetailFieldSpec is a label/value field for detail panes. Values may be
// multiline; continuation lines align under the value column.
type DetailFieldSpec struct {
	Label      string
	Value      string
	Width      int
	LabelWidth int
	Status     theme.Status
	Wrap       bool
}

func DetailField(t theme.Theme, spec DetailFieldSpec) string {
	label := SanitizeLine(spec.Label)
	value := SanitizeMultiline(spec.Value)
	labelW := spec.LabelWidth
	if labelW <= 0 {
		labelW = 14
	}
	if spec.Width > 0 {
		labelW = min(labelW, max(0, spec.Width/3))
	}
	valueW := 0
	if spec.Width > 0 {
		valueW = max(1, spec.Width-labelW-1)
	}
	if spec.Wrap && valueW > 0 {
		value = Wrap(value, valueW)
	}
	lines := strings.Split(value, "\n")
	if len(lines) == 0 {
		lines = []string{""}
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		prefix := strings.Repeat(" ", labelW) + " "
		if i == 0 {
			prefix = Pad(t.Styles.Label.Render(label), labelW) + " "
		}
		rendered := prefix + t.StatusStyle(spec.Status).Render(line)
		if spec.Width > 0 {
			rendered = Pad(rendered, spec.Width)
		}
		out = append(out, rendered)
	}
	return strings.Join(out, "\n")
}

// ToastSpec is a transient notification line. It is never used to replace a
// persistent page error.
type ToastSpec struct {
	Width   int
	Message string
	Detail  string
	Status  theme.Status
	Visible bool
}

func Toast(t theme.Theme, spec ToastSpec) string {
	if !spec.Visible {
		return ""
	}
	msg := SanitizeLine(spec.Message)
	detail := SanitizeLine(spec.Detail)
	if msg == "" && detail == "" {
		return ""
	}
	text := msg
	if detail != "" {
		if text != "" {
			text += "  "
		}
		text += t.Styles.Muted.Render(detail)
	}
	prefix := t.StatusSymbol(spec.Status)
	out := t.Styles.Toast.Render(t.StatusStyle(spec.Status).Render(prefix+" ") + text)
	if spec.Width > 0 {
		return Pad(out, spec.Width)
	}
	return out
}
