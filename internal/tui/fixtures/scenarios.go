// Package fixtures provides deterministic, sanitized scenario data and a fake
// pages.Client for tests and the test-only screenshot launcher. It must never
// be imported by production cmd/kurctctl or by the root package.
package fixtures

import (
	"time"

	"github.com/Technik12345/kurcl/internal/tui/keymap"
)

// ID identifies a required fixture scenario.
type ID string

const (
	F01 ID = "F01"
	F02 ID = "F02"
	F03 ID = "F03"
	F04 ID = "F04"
	F05 ID = "F05"
	F06 ID = "F06"
	F07 ID = "F07"
	F08 ID = "F08"
	F09 ID = "F09"
	F10 ID = "F10"
	F11 ID = "F11"
	F12 ID = "F12"
	F13 ID = "F13"
	F14 ID = "F14"
	F15 ID = "F15"
)

// Screen is one capture screen selector.
type Screen string

const (
	ScreenOverview            Screen = "overview"
	ScreenNodes               Screen = "nodes"
	ScreenSubscriptions       Screen = "subscriptions"
	ScreenAddForm             Screen = "add-form"
	ScreenLogs                Screen = "logs"
	ScreenSettingsDiagnostics Screen = "settings-diagnostics"
)

// Scenario describes one deterministic fixture.
// Step is one scripted input applied after startup. It is metadata for the
// capture tool and the fixture launcher; it never runs in production.
type Step struct {
	Kind  string // "key" | "text" | "resize"
	Value string
}

type Scenario struct {
	ID          ID
	Name        string
	Screens     []Screen
	InitialPage keymap.Page
	Stale       bool
	// Input is the deterministic script the launcher applies after the first
	// snapshot so a capture shows the intended interactive state.
	Input []Step
}

// All returns every fixture ID in order.
func All() []ID {
	return []ID{F01, F02, F03, F04, F05, F06, F07, F08, F09, F10, F11, F12, F13, F14, F15}
}

var scenarios = map[ID]Scenario{
	F01: {ID: F01, Name: "connected", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenNodes, ScreenSubscriptions, ScreenSettingsDiagnostics}},
	F02: {ID: F02, Name: "connecting", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview}},
	F03: {ID: F03, Name: "degraded-fallback", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenNodes}},
	F04: {ID: F04, Name: "failover", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenNodes}},
	F05: {ID: F05, Name: "no-loadable-xhttp", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenNodes, ScreenSettingsDiagnostics}},
	F06: {ID: F06, Name: "core-stopped", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenLogs, ScreenSettingsDiagnostics}},
	F07: {ID: F07, Name: "core-missing", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenSettingsDiagnostics}},
	F08: {ID: F08, Name: "first-run", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenSubscriptions, ScreenAddForm}},
	F09: {ID: F09, Name: "refresh-failed", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview, ScreenSubscriptions}},
	F10: {ID: F10, Name: "rpc-reconnect", InitialPage: keymap.PageOverview, Stale: true, Screens: []Screen{ScreenOverview, ScreenLogs}},
	F11: {ID: F11, Name: "unicode-long", InitialPage: keymap.PageNodes, Screens: []Screen{ScreenOverview, ScreenNodes, ScreenLogs}},
	F12: {ID: F12, Name: "manual-disconnect", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview}},
	F13: {ID: F13, Name: "traffic-unsupported", InitialPage: keymap.PageOverview, Screens: []Screen{ScreenOverview}},
	F14: {ID: F14, Name: "node-disappears", InitialPage: keymap.PageNodes, Screens: []Screen{ScreenNodes}},
	F15: {ID: F15, Name: "form-validation", InitialPage: keymap.PageSubscriptions, Screens: []Screen{ScreenAddForm},
		// Open the real Add form, advance past the optional name to the URL
		// field, type an invalid value, then submit to show URL validation.
		// The URL entry stays masked; the typed value is never rendered.
		Input: []Step{
			{Kind: "key", Value: "a"},
			{Kind: "wait", Value: "60"},
			{Kind: "key", Value: "tab"},
			{Kind: "wait", Value: "30"},
			{Kind: "text", Value: "not-a-url"},
			{Kind: "key", Value: "enter"},
			{Kind: "key", Value: "enter"},
		}},
}

// Lookup returns a scenario by ID.
func Lookup(id ID) (Scenario, bool) {
	s, ok := scenarios[id]
	return s, ok
}

// MustLookup returns a scenario or panics; callers validate user input first.
func MustLookup(id ID) Scenario {
	s, ok := scenarios[id]
	if !ok {
		panic("fixtures: unknown scenario " + string(id))
	}
	return s
}

// FixedClock is a deterministic pages.Clock.
type FixedClock struct{ At time.Time }

// Now returns the fixed instant.
func (c FixedClock) Now() time.Time { return c.At }

// ParseTheme maps KURCL_THEME to a mode/profile pair used by the launcher.
func ParseTheme(name string) (mode string, ansi, none bool) {
	switch name {
	case "light":
		return "light", false, false
	case "ansi":
		return "dark", true, false
	case "none":
		return "dark", false, true
	default:
		return "dark", false, false
	}
}

// ScreenPage maps a capture screen selector to its initial page.
func ScreenPage(s Screen) keymap.Page {
	switch s {
	case ScreenNodes:
		return keymap.PageNodes
	case ScreenSubscriptions, ScreenAddForm:
		return keymap.PageSubscriptions
	case ScreenLogs:
		return keymap.PageLogs
	case ScreenSettingsDiagnostics:
		return keymap.PageSettings
	default:
		return keymap.PageOverview
	}
}
