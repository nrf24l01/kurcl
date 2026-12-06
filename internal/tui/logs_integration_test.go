package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/charmbracelet/x/ansi"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func logEntry(at time.Time, source, msg string, seq uint64) *kurclv1.LogEntry {
	return &kurclv1.LogEntry{
		At: timestamppb.New(at), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
		Source: source, Message: msg, Sequence: seq,
	}
}

// loadedLogsModel builds the root with the Logs page active and its bounded
// entries populated from the deterministic fixture stream.
func loadedLogsModel(t *testing.T) *Model {
	t.Helper()
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageLogs)
	m.logGen = 1
	m.logStream = nil
	clock := testClock()
	for i, msg := range []string{
		"daemon started",
		"selected Finland 3",
		"node compatibility check rejected 1 node",
		"refreshed Personal",
	} {
		source := "daemon"
		if i == 3 {
			source = "subscription"
		}
		m.Update(logEntryMsg{gen: 1, entry: logEntry(clock.At, source, msg, uint64(i+1))})
	}
	// Root coalesces log repaints to the ~1 Hz clock tick; deliver one so the
	// view reflects the buffered entries, exactly as production does.
	m.Update(clockTickMsg{})
	return m
}

func TestLogsSourceFilterModalResultReachesPage(t *testing.T) {
	m := loadedLogsModel(t)
	before := ansi.Strip(m.View().Content)
	if !strings.Contains(before, "refreshed Personal") {
		t.Fatalf("fixture logs not rendered:\n%s", before)
	}
	// f opens the source chooser on the Logs page.
	pump(t, m, keyRune('f'))
	if len(m.modals) != 1 {
		t.Fatalf("source filter modal did not open")
	}
	// Move to a specific source and apply.
	for i := 0; i < 4; i++ {
		pump(t, m, keyCode(tea.KeyDown))
	}
	pump(t, m, keyCode(tea.KeyEnter))
	if len(m.modals) != 0 {
		t.Fatalf("modal did not close on enter")
	}
	after := ansi.Strip(m.View().Content)
	if after == before {
		t.Fatalf("source filter result was dropped by root; view unchanged:\n%s", after)
	}
}

func TestLogsLevelFilterModalResultReachesPage(t *testing.T) {
	m := loadedLogsModel(t)
	before := ansi.Strip(m.View().Content)
	pump(t, m, keyRune('l'))
	if len(m.modals) != 1 {
		t.Fatalf("level filter modal did not open")
	}
	// Select a higher level so the INFO entries disappear.
	for i := 0; i < 3; i++ {
		pump(t, m, keyCode(tea.KeyDown))
	}
	pump(t, m, keyCode(tea.KeyEnter))
	if len(m.modals) != 0 {
		t.Fatalf("level modal did not close")
	}
	after := ansi.Strip(m.View().Content)
	if after == before {
		t.Fatalf("level filter result was dropped by root:\n%s", after)
	}
}

func TestModalResultNotDuplicatedAcrossPages(t *testing.T) {
	m := loadedLogsModel(t)
	before := ansi.Strip(m.View().Content)
	// Choose a non-default source once.
	pump(t, m, keyRune('f'))
	pump(t, m, keyCode(tea.KeyDown))
	pump(t, m, keyCode(tea.KeyEnter))
	first := ansi.Strip(m.View().Content)
	if first == before {
		t.Fatal("first filter apply had no effect")
	}
	// The chooser now starts on the current source; applying it again must be
	// stable, not double-applied or routed to a second page.
	pump(t, m, keyRune('f'))
	pump(t, m, keyCode(tea.KeyEnter))
	second := ansi.Strip(m.View().Content)
	if second != first {
		t.Fatalf("repeating the same filter changed the view twice:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestSettingsHasNoNoOpEditableButtons(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageSettings)
	out := ansi.Strip(m.View().Content)
	for _, banned := range []string{"[ Apply ]", "[ Save ]", "[ Edit ]"} {
		if strings.Contains(out, banned) {
			t.Fatalf("settings shows a no-op editable control %q:\n%s", banned, out)
		}
	}
	if !strings.Contains(strings.ToLower(out), "read-only") && !strings.Contains(strings.ToLower(out), "read only") {
		t.Fatalf("settings does not label read-only state:\n%s", out)
	}
}

func TestConfigReloadResultReachesSettings(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageSettings)
	// The settings page consumes a typed reload result.
	before := ansi.Strip(m.View().Content)
	_, cmd := m.Update(reloadConfigResultMsg{resp: &kurclv1.ReloadConfigResponse{
		ApplyState: kurclv1.ConfigApplyState_CONFIG_APPLY_STATE_RESTART_REQUIRED,
	}})
	if cmd == nil {
		t.Fatal("reload result produced no follow-up commands")
	}
	out := ansi.Strip(m.View().Content)
	if out == before {
		t.Fatalf("settings page did not receive the typed reload result:\n%s", out)
	}
	if strings.Contains(out, "APPLIED") && !strings.Contains(out, "RESTART") {
		t.Fatalf("reload result claimed APPLIED:\n%s", out)
	}
}

func TestConfigReloadErrorKeepsSettingsUsable(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageSettings)
	_, _ = m.Update(reloadConfigResultMsg{err: context.DeadlineExceeded})
	out := ansi.Strip(m.View().Content)
	if strings.Contains(out, "APPLIED") {
		t.Fatalf("failed reload claimed APPLIED:\n%s", out)
	}
}
