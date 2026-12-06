package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// InputStep is one deterministic scripted input for fixture runs. It is only
// used by the test-only fixture launcher (Options.AutoInput) and by headless
// golden rendering; production never sets it.
type InputStep struct {
	// Kind is "key", "text" or "resize".
	Kind string
	// Value is a key name (enter, tab, esc, up, down, space, shift+tab), literal
	// text for "text", or "WxH" for "resize".
	Value string
}

// inputStepMsg wraps a scripted message so Update can advance the queue and
// guarantee each step is applied in order, once.
type inputStepMsg struct{ inner tea.Msg }

// inputAdvanceMsg is delivered shortly after a step so the step's own command
// messages (OpenModal, form init/focus) are processed before the next key. A
// small delay keeps the script deterministic against the real runtime's
// concurrent command execution without blocking the event loop.
type inputAdvanceMsg struct{}

// inputWaitMsg carries a scripted wait duration before the next step.
type inputWaitMsg struct{ d time.Duration }

// buildAutoInput expands steps into the concrete Bubble Tea messages the real
// key router would receive.
func buildAutoInput(steps []InputStep) []tea.Msg {
	out := make([]tea.Msg, 0, len(steps)*4)
	for _, st := range steps {
		switch strings.ToLower(strings.TrimSpace(st.Kind)) {
		case "key":
			if msg, ok := namedKey(st.Value); ok {
				out = append(out, msg)
			}
		case "text":
			for _, r := range st.Value {
				out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		case "resize":
			var w, h int
			if n, err := parseSize(st.Value, &w, &h); err == nil && n == 2 {
				out = append(out, tea.WindowSizeMsg{Width: w, Height: h})
			}
		case "wait":
			d, err := time.ParseDuration(strings.TrimSpace(st.Value) + "ms")
			if err != nil || d < 0 {
				d = 50 * time.Millisecond
			}
			out = append(out, inputWaitMsg{d: d})
		}
	}
	return out
}

func namedKey(name string) (tea.Msg, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "enter", "return":
		return tea.KeyPressMsg{Code: tea.KeyEnter}, true
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}, true
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, true
	case "esc", "escape":
		return tea.KeyPressMsg{Code: tea.KeyEsc}, true
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}, true
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}, true
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}, true
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}, true
	case "space":
		return tea.KeyPressMsg{Code: ' ', Text: " "}, true
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}, true
	}
	if len([]rune(name)) == 1 {
		r := []rune(name)[0]
		return tea.KeyPressMsg{Code: r, Text: string(r)}, true
	}
	return nil, false
}

func parseSize(s string, w, h *int) (int, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "x")
	if len(parts) != 2 {
		return 0, errBadSize
	}
	var a, b int
	for _, r := range parts[0] {
		if r < '0' || r > '9' {
			return 0, errBadSize
		}
		a = a*10 + int(r-'0')
	}
	for _, r := range parts[1] {
		if r < '0' || r > '9' {
			return 0, errBadSize
		}
		b = b*10 + int(r-'0')
	}
	if a <= 0 || b <= 0 {
		return 0, errBadSize
	}
	*w, *h = a, b
	return 2, nil
}

type sizeError struct{}

func (sizeError) Error() string { return "invalid size" }

var errBadSize = sizeError{}

// startAutoInput returns the first scripted command and queues the rest. It is
// a no-op when no script is configured or it already ran.
func (m *Model) startAutoInput() tea.Cmd {
	if m.inputApplied || len(m.inputQueue) > 0 || len(m.opts.AutoInput) == 0 {
		return nil
	}
	m.inputApplied = true
	m.inputQueue = buildAutoInput(m.opts.AutoInput)
	return m.nextInputCmd()
}

func (m *Model) nextInputCmd() tea.Cmd {
	if len(m.inputQueue) == 0 {
		return nil
	}
	next := m.inputQueue[0]
	m.inputQueue = m.inputQueue[1:]
	if w, ok := next.(inputWaitMsg); ok {
		// An explicit wait: schedule the next step after the requested delay.
		return tea.Tick(w.d, func(time.Time) tea.Msg { return inputAdvanceMsg{} })
	}
	return func() tea.Msg { return inputStepMsg{inner: next} }
}

// scheduleInputAdvance delays the next scripted step until the current step's
// commands have had a chance to deliver their messages.
func scheduleInputAdvance() tea.Cmd {
	return tea.Tick(20*time.Millisecond, func(time.Time) tea.Msg { return inputAdvanceMsg{} })
}
