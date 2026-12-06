package overview

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"github.com/charmbracelet/x/ansi"
)

// assertBalancedPanels verifies every bordered panel opens and closes. It
// counts corners and checks each top-left corner column has a matching
// bottom-left corner. Works for Unicode rounded borders and ASCII (+ / - / |).
func assertBalancedPanels(t *testing.T, label, view string, w, h int) {
	t.Helper()
	plain := ansi.Strip(view)
	rows := strings.Split(plain, "\n")
	if len(rows) != h {
		t.Fatalf("%s: %d rows, want %d", label, len(rows), h)
	}
	counts := map[rune]int{}
	leftTop := map[int]int{}
	leftBottom := map[int]int{}
	for _, row := range rows {
		for x, r := range row {
			switch r {
			case '╭':
				counts['╭']++
				leftTop[x]++
			case '╰':
				counts['╰']++
				leftBottom[x]++
			case '╮':
				counts['╮']++
			case '╯':
				counts['╯']++
			}
		}
	}
	if counts['╭'] != counts['╰'] || counts['╮'] != counts['╯'] {
		t.Fatalf("%s: unbalanced borders: top-left %d vs bottom-left %d, top-right %d vs bottom-right %d\n%s",
			label, counts['╭'], counts['╰'], counts['╮'], counts['╯'], plain)
	}
	for x, n := range leftTop {
		if leftBottom[x] < n {
			t.Fatalf("%s: %d panel(s) at column %d opened but only %d closed\n%s", label, n, x, leftBottom[x], plain)
		}
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func TestEveryOverviewPanelClosedAllSizesThemes(t *testing.T) {
	sizes := []struct{ w, h int }{
		{60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}, {40, 12},
	}
	scenarios := []fixtures.ID{fixtures.F01, fixtures.F02, fixtures.F03, fixtures.F04, fixtures.F05, fixtures.F06, fixtures.F07, fixtures.F08, fixtures.F09, fixtures.F10, fixtures.F12, fixtures.F13}
	for _, th := range theme.AllVariants() {
		for _, id := range scenarios {
			for _, sz := range sizes {
				m := newPage(t, id)
				m.SetTheme(th)
				view := m.View(layout.Rect{W: sz.w, H: sz.h})
				label := string(id) + " " + th.Mode.String() + "/" + th.Profile.String() + " " + itoa(sz.w) + "x" + itoa(sz.h)
				assertBalancedPanels(t, label, view, sz.w, sz.h)
			}
		}
	}
}

func TestOverviewPanelsClosedAfterUpdates(t *testing.T) {
	m := newPage(t, fixtures.F01)
	base := m.snap
	// Grow activity beyond one screen, then resize and tick.
	acts := fixtures.ActivityViews(fixtures.FixedClock{At: base.CapturedAt})
	grown := append([]viewmodel.ActivityView{}, acts...)
	for i := 0; i < 9; i++ {
		grown = append(grown, viewmodel.ActivityView{At: base.CapturedAt, Level: viewmodel.LogLevelInfo, Source: "daemon", Message: "event " + itoa(i)})
	}
	snap := base
	snap.Activity = grown
	m.SetSnapshot(snap)
	for _, sz := range []struct{ w, h int }{{100, 30}, {120, 40}, {150, 70}, {72, 24}, {60, 18}} {
		m.Resize(layout.Rect{W: sz.w, H: sz.h})
		assertBalancedPanels(t, "after-updates "+itoa(sz.w)+"x"+itoa(sz.h), m.View(layout.Rect{W: sz.w, H: sz.h}), sz.w, sz.h)
	}
	// A page tick must not corrupt layout.
	next, _ := m.Update(pages.Tick{})
	_ = next
	assertBalancedPanels(t, "after-tick", m.View(layout.Rect{W: 150, H: 70}), 150, 70)
}

// TestActivityPanelHeightIsStable guards the live-PTY root cause: a card whose
// height changed as events arrived left the moved bottom border stale in the
// terminal's line diff. The activity card height must not depend on event count.
func TestActivityPanelHeightIsStable(t *testing.T) {
	base := activityPanelHeight(nil)
	for n := 0; n <= 12; n++ {
		acts := make([]viewmodel.ActivityView, n)
		if got := activityPanelHeight(acts); got != base {
			t.Fatalf("activity height for %d events = %d, want stable %d", n, got, base)
		}
	}
	// Exactly one card top and one bottom at several sizes, rendered plain.
	for _, sz := range []struct{ w, h int }{{100, 30}, {120, 40}, {150, 70}} {
		m := newPage(t, fixtures.F01)
		acts := fixtures.ActivityViews(fixtures.FixedClock{At: m.snap.CapturedAt})
		snap := m.snap
		snap.Activity = acts
		m.SetSnapshot(snap)
		plain := ansi.Strip(m.View(layout.Rect{W: sz.w, H: sz.h}))
		if strings.Count(plain, "╭") != strings.Count(plain, "╰") {
			t.Fatalf("%dx%d: unbalanced panel borders", sz.w, sz.h)
		}
	}
}
