package logs

import (
	"fmt"
	"strings"

	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

type entryPrefix struct {
	text string
	time string
	lev  string
	src  string
	srcW int
	w    int
	// styles are applied piecewise; continuation lines use spaces only.
}

func levelLabel(l viewmodel.LogLevel) string {
	switch l {
	case viewmodel.LogLevelDebug:
		return "DEBUG"
	case viewmodel.LogLevelWarn:
		return "WARN"
	case viewmodel.LogLevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

func shortLevel(l viewmodel.LogLevel) string {
	switch l {
	case viewmodel.LogLevelDebug:
		return "D"
	case viewmodel.LogLevelWarn:
		return "W"
	case viewmodel.LogLevelError:
		return "E"
	default:
		return "I"
	}
}

func levelStatus(l viewmodel.LogLevel) theme.Status {
	switch l {
	case viewmodel.LogLevelDebug:
		return theme.StatusMuted
	case viewmodel.LogLevelWarn:
		return theme.StatusWarning
	case viewmodel.LogLevelError:
		return theme.StatusDanger
	default:
		return theme.StatusInfo
	}
}

func prefixFor(e *entry, width int) entryPrefix {
	ts := e.at.Format("15:04:05")
	lev := levelLabel(e.level)
	src := e.source
	if width >= 104 {
		ts = e.at.Format("15:04:05.000")
	} else if width < 56 {
		lev = shortLevel(e.level)
	}
	if width < 86 {
		src = ""
	}
	if width < 34 {
		// A timestamp alone would consume most of the region; show the level
		// and message instead.
		ts = ""
	}
	parts := make([]string, 0, 3)
	srcW := 0
	if ts != "" {
		parts = append(parts, ts)
	}
	if lev != "" {
		parts = append(parts, fmt.Sprintf("%-4s", lev))
	}
	if src != "" {
		srcW = 12
		if width < 104 {
			srcW = 8
		}
		src = components.Clip(src, srcW)
		parts = append(parts, fmt.Sprintf("%-*s", srcW, src))
	}
	text := strings.Join(parts, " ")
	if text != "" {
		text += " "
	}
	return entryPrefix{text: text, time: ts, lev: lev, src: src, srcW: srcW, w: components.CellWidth(text)}
}

func (m *Model) renderEntry(e *entry, width int) []string {
	if width <= 0 {
		return nil
	}
	p := prefixFor(e, width)
	msgW := width - p.w
	msg := e.message
	if msg == "" {
		msg = "(empty message)"
	}
	if e.localTruncated {
		msg += "\n[truncated by view]"
	} else if e.truncated {
		msg += "\n[truncated by source]"
	}
	if msgW < 8 {
		// Very narrow fallback: the message is the only useful content.
		p = entryPrefix{}
		msgW = width
	}
	if msgW <= 0 {
		return []string{components.Clip(redactSecrets(msg), width)}
	}

	styledPrefix := m.stylePrefix(p)
	contPrefix := strings.Repeat(" ", p.w)
	if p.w == 0 {
		contPrefix = ""
	}

	var out []string
	for _, raw := range strings.Split(msg, "\n") {
		wrapped := components.Wrap(raw, msgW)
		if wrapped == "" {
			wrapped = " "
		}
		for i, line := range strings.Split(wrapped, "\n") {
			prefix := contPrefix
			if i == 0 {
				prefix = styledPrefix
			}
			styledMsg := m.theme.Styles.Value.Render(line)
			out = append(out, components.Clip(prefix+styledMsg, width))
		}
	}
	if len(out) == 0 {
		out = []string{components.Clip(styledPrefix, width)}
	}
	return out
}

func (m *Model) stylePrefix(p entryPrefix) string {
	if p.w == 0 {
		return ""
	}
	var b strings.Builder
	if p.time != "" {
		b.WriteString(m.theme.Styles.Muted.Render(p.time))
		if p.lev != "" || p.src != "" {
			b.WriteString(" ")
		}
	}
	if p.lev != "" {
		lev := fmt.Sprintf("%-4s", p.lev)
		b.WriteString(m.theme.StatusStyle(levelStatus(m.entriesLevel(p.lev))).Render(lev))
		if p.src != "" {
			b.WriteString(" ")
		}
	}
	if p.src != "" {
		b.WriteString(m.theme.Styles.Muted.Render(fmt.Sprintf("%-*s", p.srcW, p.src)))
	}
	if p.w > 0 {
		b.WriteString(" ")
	}
	return b.String()
}

// entriesLevel recovers a level from a human label for style selection. The
// prefix carries the already-normalized label; unknown falls back to INFO.
func (m *Model) entriesLevel(label string) viewmodel.LogLevel {
	switch strings.TrimSpace(label) {
	case "DEBUG", "D":
		return viewmodel.LogLevelDebug
	case "WARN", "W":
		return viewmodel.LogLevelWarn
	case "ERROR", "E":
		return viewmodel.LogLevelError
	default:
		return viewmodel.LogLevelInfo
	}
}
