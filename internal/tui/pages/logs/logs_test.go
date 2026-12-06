package logs

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

var testNow = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func newTest(t *testing.T, snap viewmodel.Snapshot) *Model {
	t.Helper()
	m := New(pages.Deps{Clock: pages.RealClock{}, Theme: theme.DarkTheme(), Keys: keymap.Default()}).(*Model)
	m.SetSnapshot(snap)
	return m
}

func resize(m *Model, w, h int) layout.Rect {
	body := layout.Compute(w, h).Body
	if body.Empty() {
		body = layout.Rect{W: max(1, w), H: max(1, h)}
	}
	m.Resize(body)
	return body
}

func assertBounds(t *testing.T, out string, rect layout.Rect) {
	t.Helper()
	if rect.Empty() {
		if out != "" {
			t.Fatalf("empty rect rendered %q", out)
		}
		return
	}
	lines := strings.Split(out, "\n")
	if len(lines) != rect.H {
		t.Fatalf("height = %d, want %d\n%s", len(lines), rect.H, out)
	}
	for i, line := range lines {
		if got := components.CellWidth(line); got != rect.W {
			t.Fatalf("line %d width = %d, want %d: %q", i, got, rect.W, line)
		}
	}
}

func logSnapshot(now time.Time, entries ...viewmodel.LogEntryView) viewmodel.Snapshot {
	history := viewmodel.LogHistoryView{Capacity: MaxEntries, Retained: uint32(len(entries))}
	if len(entries) > 0 {
		history.FirstSequence = entries[0].Sequence
		history.LastSequence = entries[len(entries)-1].Sequence
	}
	sources := []viewmodel.LogSourceView{
		{Source: "daemon", Status: viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady}},
		{Source: "core", Status: viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityStopped, Reason: viewmodel.Reason{Code: viewmodel.ReasonCoreStopped, Message: "core is stopped"}}},
	}
	stream := viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady}
	return viewmodel.Snapshot{
		Revision: 6,
		Status: viewmodel.DaemonView{
			State:      viewmodel.StateConnected,
			Core:       viewmodel.CoreStatusView{ID: "mihomo", State: viewmodel.CoreStateStopped},
			LogStream:  stream,
			LogHistory: history,
			LogSources: sources,
		},
		Logs: viewmodel.LogsView{
			Stream:  stream,
			History: history,
			Sources: sources,
			Entries: entries,
			LastAt:  &now,
		},
	}
}

func sampleEntries() []viewmodel.LogEntryView {
	return []viewmodel.LogEntryView{
		{At: testNow.Add(-3 * time.Second), Level: viewmodel.LogLevelInfo, Source: "daemon", Message: "daemon started", Sequence: 1},
		{At: testNow.Add(-2 * time.Second), Level: viewmodel.LogLevelWarn, Source: "core", Message: "core is not running", Sequence: 2},
		{At: testNow.Add(-1 * time.Second), Level: viewmodel.LogLevelError, Source: "health", Message: "probe failed token=supersecret", Sequence: 3},
	}
}

func runeKey(s string) []tea.KeyPressMsg {
	out := make([]tea.KeyPressMsg, 0, len(s))
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

func key(c rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: c} }

func TestF06DaemonLogsVisibleWhileCoreStopped(t *testing.T) {
	snap := logSnapshot(testNow, sampleEntries()...)
	m := newTest(t, snap)
	rect := resize(m, 120, 40)
	out := m.View(rect)
	assertBounds(t, out, rect)
	if !strings.Contains(out, "daemon started") {
		t.Fatalf("daemon log missing while core stopped:\n%s", out)
	}
	if strings.Contains(out, "unsupported by adapter") {
		t.Fatalf("daemon log stream incorrectly disabled by stopped core:\n%s", out)
	}
	// Filtering to core shows a typed unavailable reason, not an empty global
	// failure and not "unsupported". Use a daemon-only snapshot so the empty
	// core-source state is visible.
	m.SetSnapshot(logSnapshot(testNow, sampleEntries()[0]))
	next, _ := m.Update(setSourceMsg{source: "core"})
	m = next.(*Model)
	out = m.View(rect)
	if !strings.Contains(out, "Core logs unavailable") {
		t.Fatalf("core source reason missing:\n%s", out)
	}
	if !strings.Contains(out, "CORE_STOPPED") {
		t.Fatalf("typed core reason missing:\n%s", out)
	}
}

func TestF10StaleAndLiveFromNow(t *testing.T) {
	snap := logSnapshot(testNow)
	snap.Stale = true
	snap.RPCOffline = true
	snap.Logs.Stale = true
	snap.Logs.History = viewmodel.LogHistoryView{}
	snap.Logs.LastAt = &testNow
	m := newTest(t, snap)
	rect := resize(m, 100, 30)
	out := m.View(rect)
	assertBounds(t, out, rect)
	if !strings.Contains(out, "Disconnected from daemon") {
		t.Fatalf("reconnect banner missing:\n%s", out)
	}
	if !strings.Contains(out, "last received "+testNow.Local().Format("15:04:05")) {
		t.Fatalf("last received missing:\n%s", out)
	}
	if strings.Contains(out, "0 retained") {
		t.Fatalf("fabricated retained history:\n%s", out)
	}
	if !strings.Contains(out, "Last received") && !strings.Contains(out, "last received") {
		t.Fatalf("stale metadata missing:\n%s", out)
	}
}

func TestFollowPausePreservesAnchorAndCountsNew(t *testing.T) {
	var entries []viewmodel.LogEntryView
	for i := 1; i <= 80; i++ {
		entries = append(entries, viewmodel.LogEntryView{
			At: testNow.Add(time.Duration(i) * time.Second), Level: viewmodel.LogLevelInfo,
			Source: "daemon", Message: "entry " + strings.Repeat("x", i%7), Sequence: uint64(i),
		})
	}
	m := newTest(t, logSnapshot(testNow, entries...))
	rect := resize(m, 60, 18)
	if m.paused {
		t.Fatal("initial state must follow")
	}
	if !m.viewport.AtBottom() {
		t.Fatal("follow must start at the bottom")
	}
	// Page up pauses and moves away from the bottom.
	before := m.topSeq()
	next, _ := m.Update(key(tea.KeyPgUp))
	m = next.(*Model)
	if !m.paused {
		t.Fatal("manual scroll must pause follow")
	}
	if m.viewport.AtBottom() {
		t.Fatal("page up must move away from bottom")
	}
	if out := m.View(rect); !strings.Contains(out, "PAUSED") {
		t.Fatalf("paused state missing from header:\n%s", out)
	}
	afterTop := m.topSeq()
	if afterTop != before && afterTop == 0 {
		t.Fatal("invalid top sequence")
	}
	// Incoming entries while paused must not move the visible anchor.
	extra := append(append([]viewmodel.LogEntryView(nil), entries...),
		viewmodel.LogEntryView{At: testNow.Add(81 * time.Second), Level: viewmodel.LogLevelInfo, Source: "daemon", Message: "new one", Sequence: 81},
		viewmodel.LogEntryView{At: testNow.Add(82 * time.Second), Level: viewmodel.LogLevelInfo, Source: "daemon", Message: "new two", Sequence: 82},
	)
	m.SetSnapshot(logSnapshot(testNow, extra...))
	if m.topSeq() != afterTop {
		t.Fatalf("visible anchor jumped: before=%d after=%d", afterTop, m.topSeq())
	}
	if m.newCount != 2 {
		t.Fatalf("newCount = %d, want 2", m.newCount)
	}
	if out := m.View(rect); !strings.Contains(out, "PAUSED") {
		t.Fatalf("paused header missing:\n%s", out)
	}
	// End follows the bottom again.
	next, _ = m.Update(key(tea.KeyEnd))
	m = next.(*Model)
	if m.paused || !m.viewport.AtBottom() {
		t.Fatal("End must resume follow at the bottom")
	}
	// Space toggles pause, then follow.
	next, _ = m.Update(key(tea.KeySpace))
	m = next.(*Model)
	if !m.paused {
		t.Fatal("space must pause")
	}
	next, _ = m.Update(key(tea.KeySpace))
	m = next.(*Model)
	if m.paused {
		t.Fatal("space must resume")
	}
}

func (m *Model) topSeq() uint64 {
	if len(m.lines) == 0 || m.viewport.YOffset() >= len(m.lineEntry) {
		return 0
	}
	fi := m.lineEntry[m.viewport.YOffset()]
	if fi < 0 || fi >= len(m.filtered) {
		return 0
	}
	return m.entries[m.filtered[fi]].seq
}

func TestFiltersAndSearch(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	resize(m, 100, 30)
	next, _ := m.Update(setSourceMsg{source: "core"})
	m = next.(*Model)
	if len(m.filtered) != 1 || m.entries[m.filtered[0]].source != "core" {
		t.Fatalf("source filter = %#v", m.filtered)
	}
	next, _ = m.Update(setLevelMsg{level: viewmodel.LogLevelWarn})
	m = next.(*Model)
	if len(m.filtered) != 1 || m.entries[m.filtered[0]].level != viewmodel.LogLevelWarn {
		t.Fatalf("level filter did not apply: %#v", m.filtered)
	}
	next, _ = m.Update(setSourceMsg{source: "all"})
	m = next.(*Model)
	next, _ = m.Update(setLevelMsg{level: viewmodel.LogLevelError})
	m = next.(*Model)
	if len(m.filtered) != 1 {
		t.Fatalf("expected one error entry, got %#v", m.filtered)
	}

	// Search through the actual Bubbles textinput, then commit.
	next, _ = m.Update(setLevelMsg{level: viewmodel.LogLevelDebug})
	m = next.(*Model)
	next, _ = m.Update(key('/'))
	m = next.(*Model)
	if !m.searching || m.focus != keymap.FocusText {
		t.Fatal("/ must open a focused search input")
	}
	for _, k := range runeKey("health") {
		next, _ = m.Update(k)
		m = next.(*Model)
	}
	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(*Model)
	if m.searching || m.searchQuery != "health" {
		t.Fatalf("search commit failed: %q searching=%v", m.searchQuery, m.searching)
	}
	if len(m.filtered) != 1 || m.entries[m.filtered[0]].source != "health" {
		t.Fatalf("search did not filter: %#v", m.filtered)
	}
	// Cancel restores the previous query.
	next, _ = m.Update(key('/'))
	m = next.(*Model)
	for _, k := range runeKey("nope") {
		next, _ = m.Update(k)
		m = next.(*Model)
	}
	next, _ = m.Update(key(tea.KeyEscape))
	m = next.(*Model)
	if m.searchQuery != "health" || m.searching {
		t.Fatalf("Esc must restore the previous query: %q", m.searchQuery)
	}
	// Typing q in the search field must not quit.
	next, _ = m.Update(key('/'))
	m = next.(*Model)
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	m = next.(*Model)
	if cmd != nil {
		if msg := cmd(); msg != nil {
			if _, ok := msg.(pages.Quit); ok {
				t.Fatal("typing q in search emitted Quit")
			}
		}
	}
	if !strings.Contains(m.search.Value(), "q") {
		t.Fatal("q was not delivered to the text input")
	}
}

func TestBoundedCacheAndSanitization(t *testing.T) {
	var entries []viewmodel.LogEntryView
	big := strings.Repeat("a", 900)
	for i := 1; i <= 2500; i++ {
		entries = append(entries, viewmodel.LogEntryView{
			At: testNow, Level: viewmodel.LogLevelInfo, Source: "daemon",
			Message: big, Sequence: uint64(i),
		})
	}
	m := newTest(t, logSnapshot(testNow, entries...))
	if len(m.entries) > MaxEntries {
		t.Fatalf("entries = %d, want <= %d", len(m.entries), MaxEntries)
	}
	if m.entriesBytes > MaxTotalBytes {
		t.Fatalf("bytes = %d, want <= %d", m.entriesBytes, MaxTotalBytes)
	}
	rebuilds := m.rebuilds
	m.SetSnapshot(logSnapshot(testNow, entries...))
	if m.rebuilds != rebuilds {
		t.Fatalf("identical snapshot rebuilt the cache: %d -> %d", rebuilds, m.rebuilds)
	}
	resize(m, 100, 30)
	stable := m.rebuilds
	for i := 0; i < 5; i++ {
		_ = m.View(layout.Rect{W: 100, H: 30})
	}
	if m.rebuilds != stable {
		t.Fatalf("View rebuilt the cache %d times", m.rebuilds-stable)
	}

	malicious := "\x1b[31mred\x1b]0;evil\x07 password=hunter2 " + strings.Repeat("Z", MaxMessageBytes*2)
	m2 := newTest(t, logSnapshot(testNow, viewmodel.LogEntryView{
		At: testNow, Level: viewmodel.LogLevelInfo, Source: "daemon",
		Message: malicious, Sequence: 9,
	}))
	if len(m2.entries) != 1 {
		t.Fatal("missing malicious entry")
	}
	got := m2.entries[0].message
	if len(got) > MaxMessageBytes+32 {
		t.Fatalf("message not capped: %d", len(got))
	}
	if strings.Contains(got, "\x1b") || strings.Contains(got, "evil") || strings.Contains(got, "hunter2") {
		t.Fatalf("unsafe text survived sanitization: %q", got)
	}
	if !m2.entries[0].localTruncated {
		t.Fatal("local truncation flag missing")
	}
	rect := resize(m2, 100, 30)
	out := m2.View(rect)
	if strings.Contains(out, "evil") || strings.Contains(out, "hunter2") {
		t.Fatalf("unsafe text reached the view")
	}
}

func TestEntryModalTruncationAndScroll(t *testing.T) {
	e := entry{
		at: testNow, level: viewmodel.LogLevelError, source: "core",
		message: strings.Repeat("line of error text\n", 40), truncated: true,
		localTruncated: true, originalBytes: 9000, seq: 12,
	}
	modal := newEntryModal(theme.DarkTheme(), keymap.Default(), e)
	modal.Resize(80, 20)
	out := modal.View(80, 20)
	if !strings.Contains(out, "Truncation") || !strings.Contains(out, "source") || !strings.Contains(out, "view") {
		t.Fatalf("truncation reason missing:\n%s", out)
	}
	if !strings.Contains(out, "ESC") && !strings.Contains(out, "esc") {
		t.Fatalf("close hint missing")
	}
	next, _ := modal.Update(key(tea.KeyPgDown))
	modal = next.(*entryModal)
	if modal.vp.YOffset() == 0 {
		t.Fatal("modal did not scroll")
	}
	next, _ = modal.Update(key(tea.KeyEscape))
	modal = next.(*entryModal)
	if !modal.Closed() {
		t.Fatal("Esc must close the entry modal")
	}
	if got := modal.View(80, 20); components.CellWidth(strings.Split(got, "\n")[0]) != 80 {
		t.Fatal("modal view has wrong width")
	}
}

func TestFilterModalUsesBubblesList(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	source := newFilterModal(keymap.ModalTextDetail, theme.DarkTheme(), m.sourceOptions(), "core", true)
	if len(source.list.Items()) < 6 {
		t.Fatalf("source options = %d", len(source.list.Items()))
	}
	source.Resize(50, 10)
	out := source.View(50, 10)
	if !strings.Contains(out, "Log source") || !strings.Contains(out, "Core") {
		t.Fatalf("source modal content missing:\n%s", out)
	}
	if components.CellWidth(strings.Split(out, "\n")[0]) != 50 {
		t.Fatal("modal width mismatch")
	}
	next, _ := source.Update(key(tea.KeyEnter))
	source = next.(*filterModal)
	if !source.Closed() {
		t.Fatal("enter must close the filter modal")
	}
	if _, ok := source.Result().(setSourceMsg); !ok {
		t.Fatalf("result = %#v", source.Result())
	}
}

func TestThemeAndSizeBounds(t *testing.T) {
	snap := logSnapshot(testNow, sampleEntries()...)
	for _, th := range theme.AllVariants() {
		for _, size := range [][2]int{{60, 18}, {72, 24}, {80, 24}, {100, 30}, {120, 40}, {150, 70}, {40, 12}, {119, 30}, {120, 30}, {95, 24}, {96, 24}} {
			m := newTest(t, snap)
			m.SetTheme(th)
			body := resize(m, size[0], size[1])
			out := m.View(body)
			assertBounds(t, out, body)
			if again := m.View(body); again != out {
				t.Fatalf("View is not pure at %dx%d profile %d", size[0], size[1], th.Profile)
			}
			if th.Profile == theme.ProfileNone && strings.Contains(out, "\x1b[") {
				t.Fatalf("no-color output contains ANSI: %q", out)
			}
			if th.Profile != theme.ProfileNone && !strings.Contains(out, th.Symbols.Focus) {
				t.Fatalf("focused log marker missing for profile %d", th.Profile)
			}
		}
	}
}

func TestHints(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	resize(m, 100, 30)
	has := func(a keymap.Action) bool {
		for _, h := range m.Hints() {
			if h == a {
				return true
			}
		}
		return false
	}
	for _, a := range []keymap.Action{keymap.ActionSearch, keymap.ActionSource, keymap.ActionLevel, keymap.ActionPause, keymap.ActionFollow, keymap.ActionInspect} {
		if !has(a) {
			t.Fatalf("hint %s missing", a)
		}
	}
	m.beginSearch()
	if has(keymap.ActionSource) {
		t.Fatal("normal hints must not leak into text focus")
	}
	if !has(keymap.ActionSubmit) || !has(keymap.ActionBack) {
		t.Fatal("text hints missing")
	}
}

func TestResizeWhilePausedPreservesVisibleEntry(t *testing.T) {
	var entries []viewmodel.LogEntryView
	for i := 1; i <= 120; i++ {
		entries = append(entries, viewmodel.LogEntryView{
			At: testNow.Add(time.Duration(i) * time.Second), Level: viewmodel.LogLevelInfo,
			Source: "daemon", Message: strings.Repeat("word ", i%11+1), Sequence: uint64(i),
		})
	}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 100, 30)
	next, _ := m.Update(key(tea.KeyPgUp))
	m = next.(*Model)
	if !m.paused {
		t.Fatal("expected paused")
	}
	seq := m.topSeq()
	rect := resize(m, 60, 18)
	if got := m.topSeq(); got != seq {
		t.Fatalf("resize moved the visible anchor: %d -> %d", seq, got)
	}
	assertBounds(t, m.View(rect), rect)
}

func TestHeaderReflectsFiltersAndRetention(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	resize(m, 120, 40)
	next, _ := m.Update(setSourceMsg{source: "core"})
	m = next.(*Model)
	next, _ = m.Update(setLevelMsg{level: viewmodel.LogLevelWarn})
	m = next.(*Model)
	out := m.View(m.rect)
	if !strings.Contains(out, "Source [Core]") || !strings.Contains(out, "Level [WARN+]") {
		t.Fatalf("header filters missing:\n%s", out)
	}
	if !strings.Contains(out, "3 retained") {
		t.Fatalf("retained count missing:\n%s", out)
	}
	if !strings.Contains(out, "FOLLOW") {
		t.Fatalf("follow state missing:\n%s", out)
	}
}

func TestNoEntriesMatchesState(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	rect := resize(m, 80, 24)
	next, _ := m.Update(setSourceMsg{source: "selector"})
	m = next.(*Model)
	out := m.View(rect)
	if !strings.Contains(out, "No entries match the current filters") {
		t.Fatalf("filtered empty state missing:\n%s", out)
	}
	assertBounds(t, out, rect)
}

func TestEnterOpensEntryAndFilterOpenersEmitRootActions(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	resize(m, 120, 40)
	next, cmd := m.Update(key(tea.KeyEnter))
	m = next.(*Model)
	msg := cmd()
	open, ok := msg.(pages.OpenModal)
	if !ok {
		t.Fatalf("Enter returned %#v", msg)
	}
	if _, ok := open.Modal.(*entryModal); !ok {
		t.Fatalf("Enter modal = %T", open.Modal)
	}

	next, cmd = m.Update(key('f'))
	m = next.(*Model)
	open, ok = cmd().(pages.OpenModal)
	if !ok {
		t.Fatal("f must open the source modal")
	}
	if _, ok := open.Modal.(*filterModal); !ok {
		t.Fatalf("source modal = %T", open.Modal)
	}
	next, cmd = m.Update(key('l'))
	m = next.(*Model)
	open, ok = cmd().(pages.OpenModal)
	if !ok {
		t.Fatal("l must open the level modal")
	}
	if _, ok := open.Modal.(*filterModal); !ok {
		t.Fatalf("level modal = %T", open.Modal)
	}
}

func TestEnterWithoutEntriesExplains(t *testing.T) {
	m := newTest(t, logSnapshot(testNow))
	resize(m, 80, 24)
	next, cmd := m.Update(key(tea.KeyEnter))
	m = next.(*Model)
	msg := cmd()
	notify, ok := msg.(pages.Notify)
	if !ok {
		t.Fatalf("empty Enter returned %#v", msg)
	}
	if notify.Status != theme.StatusMuted {
		t.Fatalf("notify = %#v", notify)
	}
}

func emptyLogSnapshot() viewmodel.Snapshot {
	s := logSnapshot(testNow)
	s.Logs.Entries = nil
	s.Logs.LastAt = nil
	s.Logs.History = viewmodel.LogHistoryView{}
	s.Status.LogHistory = viewmodel.LogHistoryView{}
	return s
}

func TestRingShrinkAndClearNeverPanics(t *testing.T) {
	var entries []viewmodel.LogEntryView
	for i := 1; i <= 60; i++ {
		entries = append(entries, viewmodel.LogEntryView{
			At: testNow.Add(time.Duration(i) * time.Second), Level: viewmodel.LogLevelInfo,
			Source: "daemon", Message: "entry", Sequence: uint64(i),
		})
	}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 100, 30)

	// Shrink to a few entries.
	m.SetSnapshot(logSnapshot(testNow, entries[:5]...))
	if len(m.entries) != 5 {
		t.Fatalf("entries = %d, want 5", len(m.entries))
	}
	resize(m, 100, 30)

	// Clear entirely, as root does on a snapshot-generation change.
	m.SetSnapshot(emptyLogSnapshot())
	if len(m.entries) != 0 || len(m.filtered) != 0 {
		t.Fatalf("cache not cleared: entries=%d filtered=%d", len(m.entries), len(m.filtered))
	}
	out := m.View(m.rect)
	assertBounds(t, out, m.rect)

	// Daemon restart: new generation, different sequence space.
	var restarted []viewmodel.LogEntryView
	for i := 900; i <= 905; i++ {
		restarted = append(restarted, viewmodel.LogEntryView{
			At: testNow.Add(time.Duration(i) * time.Second), Level: viewmodel.LogLevelInfo,
			Source: "daemon", Message: "restart", Sequence: uint64(i),
		})
	}
	m.SetSnapshot(logSnapshot(testNow, restarted...))
	out = m.View(m.rect)
	assertBounds(t, out, m.rect)
	if !strings.Contains(out, "restart") {
		t.Fatalf("restarted entries missing:\n%s", out)
	}
}

func TestRingShrinkWhilePausedPreservesNearestAnchor(t *testing.T) {
	var entries []viewmodel.LogEntryView
	for i := 1; i <= 80; i++ {
		entries = append(entries, viewmodel.LogEntryView{
			At: testNow.Add(time.Duration(i) * time.Second), Level: viewmodel.LogLevelInfo,
			Source: "daemon", Message: "entry", Sequence: uint64(i),
		})
	}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 100, 30)
	next, _ := m.Update(key(tea.KeyPgUp))
	m = next.(*Model)
	if !m.paused {
		t.Fatal("expected paused")
	}
	// Drop the visible entry and everything after it; the page must fall back
	// to the nearest surviving entry, not panic or jump to a fabricated row.
	m.SetSnapshot(logSnapshot(testNow, entries[:3]...))
	out := m.View(m.rect)
	assertBounds(t, out, m.rect)
	if len(m.filtered) != 3 {
		t.Fatalf("filtered = %d, want 3", len(m.filtered))
	}
}

func TestBannerUpdatesAfterResize(t *testing.T) {
	snap := logSnapshot(testNow, sampleEntries()...)
	m := newTest(t, snap)
	resize(m, 100, 30)
	if strings.Contains(m.View(m.rect), "RPC reconnecting") {
		t.Fatal("unexpected banner before stale transition")
	}

	stale := logSnapshot(testNow, sampleEntries()...)
	stale.Stale = true
	stale.RPCOffline = true
	m.SetSnapshot(stale)
	out := m.View(m.rect)
	if !strings.Contains(out, "RPC reconnecting") {
		t.Fatalf("banner missing after resize:\n%s", out)
	}
	assertBounds(t, out, m.rect)

	// Stream availability transition with no entry change must also show.
	errSnap := logSnapshot(testNow, sampleEntries()...)
	errSnap.Logs.Stream = viewmodel.CapabilityStatusView{
		Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityError,
		Reason: viewmodel.Reason{Code: viewmodel.ReasonLogsUnavailable, Message: "stream failed"},
	}
	m.SetSnapshot(errSnap)
	if !m.bannerVisible() || m.bannerRect.Empty() {
		t.Fatalf("availability transition did not relayout banner: visible=%v rect=%+v", m.bannerVisible(), m.bannerRect)
	}
	if line, _ := m.bannerLine(); !strings.Contains(line, "ERROR") || !strings.Contains(line, "LOGS_UNAVAILABLE") {
		t.Fatalf("availability transition missing: %q", line)
	}

	// Banner disappears and the body grows back without a blank row.
	m.SetSnapshot(logSnapshot(testNow, sampleEntries()...))
	if m.bannerVisible() || !m.bannerRect.Empty() {
		t.Fatalf("banner did not clear: visible=%v rect=%+v", m.bannerVisible(), m.bannerRect)
	}
	out = m.View(m.rect)
	if strings.Contains(out, "RPC reconnecting") {
		t.Fatalf("stale banner text remained:\n%s", out)
	}
	assertBounds(t, out, m.rect)
}

func TestSourceSanitizedAndRedactedEverywhere(t *testing.T) {
	evil := "evil\x1b]0;pwned\x07 token=supersecret"
	entries := []viewmodel.LogEntryView{{
		At: testNow, Level: viewmodel.LogLevelInfo, Source: evil,
		Message: "hello", Sequence: 1,
	}}
	snap := logSnapshot(testNow, entries...)
	snap.Logs.Sources = append(snap.Logs.Sources, viewmodel.LogSourceView{
		Source: evil,
		Status: viewmodel.CapabilityStatusView{Support: viewmodel.SupportSupported, Availability: viewmodel.AvailabilityReady},
	})
	m := newTest(t, snap)
	resize(m, 120, 40)
	assertClean := func(label, text string) {
		t.Helper()
		// Styled output legitimately contains the UI's own ANSI escapes; only
		// untrusted payload bytes must be gone.
		for _, bad := range []string{"pwned", "supersecret", "]0;"} {
			if strings.Contains(text, bad) {
				t.Fatalf("%s leaked %q:\n%s", label, bad, text)
			}
		}
	}
	assertClean("view", m.View(m.rect))
	for _, opt := range m.sourceOptions() {
		assertClean("source option", opt.Label+" "+opt.Detail+" "+opt.Value)
	}
	e, ok := m.selectedEntry()
	if !ok {
		t.Fatal("no selected entry")
	}
	if strings.ContainsAny(e.source, "\x1b\x07") {
		t.Fatalf("stored source kept control bytes: %q", e.source)
	}
	assertClean("entry source", e.source)
	modal := newEntryModal(theme.DarkTheme(), keymap.Default(), e)
	modal.Resize(80, 20)
	assertClean("entry modal", modal.View(80, 20))
}

func TestRedactsJSONAndURLUserinfo(t *testing.T) {
	entries := []viewmodel.LogEntryView{
		{At: testNow, Level: viewmodel.LogLevelInfo, Source: "daemon",
			Message: `{"access_token":"supersecret","password":"hunter2"}`, Sequence: 1},
		{At: testNow, Level: viewmodel.LogLevelInfo, Source: "daemon",
			Message: `fetch failed https://alice:hunter2@example.test/private?token=abc`, Sequence: 2},
	}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 120, 40)
	out := m.View(m.rect)
	for _, bad := range []string{"supersecret", "hunter2", "token=abc"} {
		if strings.Contains(out, bad) {
			t.Fatalf("credential %q leaked:\n%s", bad, out)
		}
	}
	for _, e := range m.entries {
		if strings.Contains(e.message, "supersecret") || strings.Contains(e.message, "hunter2") {
			t.Fatalf("credential survived ingest: %q", e.message)
		}
	}
}

func TestHeightOnlyResizeFollowAndPausedAnchor(t *testing.T) {
	var entries []viewmodel.LogEntryView
	for i := 1; i <= 200; i++ {
		entries = append(entries, viewmodel.LogEntryView{
			At: testNow.Add(time.Duration(i) * time.Second), Level: viewmodel.LogLevelInfo,
			Source: "daemon", Message: "entry", Sequence: uint64(i),
		})
	}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 100, 50)
	if !m.viewport.AtBottom() {
		t.Fatal("follow not at bottom before shrink")
	}
	// Follow mode, height-only shrink must stay at the bottom.
	resize(m, 100, 30)
	if !m.viewport.AtBottom() {
		t.Fatalf("follow lost after height shrink: y=%d max? header=%q", m.viewport.YOffset(), m.headerLine())
	}
	if !strings.Contains(m.headerLine(), "FOLLOW") {
		t.Fatal("follow header lost")
	}

	// Paused mode, height-only grow must preserve the visible anchor.
	next, _ := m.Update(key(tea.KeyPgUp))
	m = next.(*Model)
	if !m.paused {
		t.Fatal("expected paused")
	}
	seq := m.topSeq()
	resize(m, 100, 50)
	if got := m.topSeq(); got != seq {
		t.Fatalf("paused anchor moved on grow: %d -> %d", seq, got)
	}
	resize(m, 100, 24)
	if got := m.topSeq(); got != seq {
		t.Fatalf("paused anchor moved on shrink: %d -> %d", seq, got)
	}
}

func TestStructuredFieldsSearchAndDetail(t *testing.T) {
	entries := []viewmodel.LogEntryView{{
		At: testNow, Level: viewmodel.LogLevelInfo, Source: "daemon", Message: "request handled",
		Sequence: 1,
		Fields: []viewmodel.LogFieldView{
			{Key: "request_id", Value: "abc123"},
			{Key: "authorization", Value: "Bearer topsecret"},
			{Key: "note", Value: "safe\x1b]0;pwned\x07"},
		},
	}}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 120, 40)
	next, _ := m.Update(key('/'))
	m = next.(*Model)
	for _, k := range runeKey("request_id") {
		next, _ = m.Update(k)
		m = next.(*Model)
	}
	next, _ = m.Update(key(tea.KeyEnter))
	m = next.(*Model)
	if len(m.filtered) != 1 {
		t.Fatalf("field search did not match: %#v", m.filtered)
	}
	e, ok := m.selectedEntry()
	if !ok || len(e.fields) != 3 {
		t.Fatalf("fields missing: %#v", e.fields)
	}
	modal := newEntryModal(theme.DarkTheme(), keymap.Default(), e)
	modal.Resize(90, 24)
	out := modal.View(90, 24)
	if !strings.Contains(out, "request_id") || !strings.Contains(out, "abc123") {
		t.Fatalf("field missing from detail:\n%s", out)
	}
	for _, bad := range []string{"topsecret", "pwned", "]0;"} {
		if strings.Contains(out, bad) {
			t.Fatalf("field leaked %q:\n%s", bad, out)
		}
	}
	for _, f := range e.fields {
		if strings.ContainsAny(f.value, "\x1b\x07") {
			t.Fatalf("stored field kept control bytes: %q", f.value)
		}
	}
}

func TestLiveLogsFromNowWhenOfflineNoHistory(t *testing.T) {
	snap := emptyLogSnapshot()
	snap.RPCOffline = true
	snap.Stale = true
	snap.Logs.Stale = true
	m := newTest(t, snap)
	resize(m, 100, 30)
	out := m.View(m.rect)
	if !strings.Contains(out, "Live logs from now") {
		t.Fatalf("Live logs from now missing:\n%s", out)
	}
	if strings.Contains(out, "0 retained") {
		t.Fatalf("fabricated retained history:\n%s", out)
	}
}

func TestLastReceivedUsesRealDataAndClears(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	if m.lastReceived == nil || !m.lastReceived.Equal(testNow) {
		t.Fatalf("lastReceived = %v, want snapshot data time", m.lastReceived)
	}
	// Metadata-only update with no new entries keeps the real data time.
	m.SetSnapshot(logSnapshot(testNow, sampleEntries()...))
	if m.lastReceived == nil || !m.lastReceived.Equal(testNow) {
		t.Fatalf("metadata update changed lastReceived: %v", m.lastReceived)
	}
	// Empty snapshot clears instead of retaining stale metadata or using now.
	m.SetSnapshot(emptyLogSnapshot())
	if m.lastReceived != nil {
		t.Fatalf("stale lastReceived retained: %v", m.lastReceived)
	}
}

func TestNormalEscHasDefinedEffect(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	resize(m, 100, 30)
	next, cmd := m.Update(key(tea.KeyEscape))
	m = next.(*Model)
	msg, ok := cmd().(pages.Notify)
	if !ok {
		t.Fatal("Esc must not be silently swallowed")
	}
	if !strings.Contains(msg.Message, "Nothing to close") {
		t.Fatalf("notify = %#v", msg)
	}
	next, _ = m.Update(setSourceMsg{source: "core"})
	m = next.(*Model)
	next, cmd = m.Update(key(tea.KeyEscape))
	m = next.(*Model)
	msg = cmd().(pages.Notify)
	if m.filterSource != sourceAll {
		t.Fatalf("Esc did not clear filters: %q", m.filterSource)
	}
	if !strings.Contains(msg.Message, "Filters cleared") {
		t.Fatalf("notify = %#v", msg)
	}
}

func TestFilterModalResultAppliedByPage(t *testing.T) {
	m := newTest(t, logSnapshot(testNow, sampleEntries()...))
	resize(m, 120, 40)
	modal := newFilterModal(keymap.ModalTextDetail, theme.DarkTheme(), m.sourceOptions(), "all", true)
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyDown}} {
		next, _ := modal.Update(k)
		modal = next.(*filterModal)
	}
	next, _ := modal.Update(key(tea.KeyEnter))
	modal = next.(*filterModal)
	if !modal.Closed() || modal.Result() == nil {
		t.Fatal("modal did not produce a result")
	}
	// Simulate root forwarding the modal result to the originating page.
	page, _ := m.Update(modal.Result())
	m = page.(*Model)
	if m.filterSource == sourceAll {
		t.Fatal("page did not apply its own modal result")
	}
}

// TestFreeformCredentialKeyParity covers review P2-R1: freeform text must redact
// the same generic *_key / *_token style keys that sensitiveKey masks for
// structured fields, without over-redacting unrelated words.
func TestFreeformCredentialKeyParity(t *testing.T) {
	leaky := []string{
		"db_key=sample",
		"signing_key: sample2",
		"encryption_key = sample3",
		"DB_KEY=sample4",
		"Signing_Key=sample5",
		"api.token=sample6",
		`{"db_key":"sample7","signing_key":"sample8"}`,
		"token=one;password=two",
		"note db_key=sample9 trailing",
	}
	for _, text := range leaky {
		got := redactSecrets(text)
		for _, secret := range []string{"sample", "one", "two"} {
			if strings.Contains(got, secret) {
				t.Fatalf("redactSecrets(%q) = %q still contains %q", text, got, secret)
			}
		}
	}
	safe := []string{
		"monkey=sample",
		"supersecret=sample",
		"keynote=1",
		"security_key_note=1",
		"hello world",
	}
	for _, text := range safe {
		if got := redactSecrets(text); got != text {
			t.Fatalf("over-redacted %q -> %q", text, got)
		}
	}
}

// TestFreeformCredentialReachesNoView proves the parity also holds end to end:
// a multi-value line with sensitive suffixes never reaches stored entries or
// the rendered view.
func TestFreeformCredentialReachesNoView(t *testing.T) {
	msg := "start db_key=sampleA; signing_key=sampleB encryption_key=sampleC"
	entries := []viewmodel.LogEntryView{{
		At: testNow, Level: viewmodel.LogLevelInfo, Source: "daemon", Message: msg, Sequence: 1,
		Fields: []viewmodel.LogFieldView{{Key: "db_key", Value: "structuredSecret"}},
	}}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 120, 40)
	out := m.View(m.rect)
	for _, secret := range []string{"sampleA", "sampleB", "sampleC", "structuredSecret"} {
		if strings.Contains(out, secret) {
			t.Fatalf("%q reached the view:\n%s", secret, out)
		}
		if e, ok := m.selectedEntry(); ok {
			if strings.Contains(e.message, secret) {
				t.Fatalf("%q survived ingest: %q", secret, e.message)
			}
			for _, f := range e.fields {
				if strings.Contains(f.value, secret) {
					t.Fatalf("%q survived structured ingest: %q", secret, f.value)
				}
			}
		}
	}
}

// TestStructuredDottedDashedCredentialKeys covers N1: structured sensitiveKey
// must normalize '.' and '-' separators and match case variants, so db.key,
// my.app.token and signing-key are masked exactly like db_key.
func TestStructuredDottedDashedCredentialKeys(t *testing.T) {
	type tc struct {
		key   string
		value string
	}
	cases := []tc{
		{"db.key", "rawDBsecret"},
		{"my.app.token", "rawAppSecret"},
		{"signing-key", "rawSigningSecret"},
		{"DB.KEY", "rawUpperDB"},
		{"Signing-Key", "rawUpperSigning"},
	}
	fields := make([]viewmodel.LogFieldView, 0, len(cases)+1)
	for _, c := range cases {
		fields = append(fields, viewmodel.LogFieldView{Key: c.key, Value: c.value})
	}
	fields = append(fields, viewmodel.LogFieldView{Key: "request_id", Value: "visible-abc"})

	entries := []viewmodel.LogEntryView{{
		At: testNow, Level: viewmodel.LogLevelInfo, Source: "daemon",
		Message: "handled", Sequence: 1, Fields: fields,
	}}
	m := newTest(t, logSnapshot(testNow, entries...))
	resize(m, 120, 40)

	e, ok := m.selectedEntry()
	if !ok {
		t.Fatal("no selected entry")
	}
	if len(e.fields) != len(cases)+1 {
		t.Fatalf("fields = %d, want %d", len(e.fields), len(cases)+1)
	}
	for _, c := range cases {
		for _, f := range e.fields {
			if strings.EqualFold(f.key, c.key) && strings.Contains(f.value, c.value) {
				t.Fatalf("structured field %q stored raw secret %q", f.key, c.value)
			}
		}
	}
	// The non-secret value must remain visible for legitimate use.
	if e.fields[len(e.fields)-1].value != "visible-abc" {
		t.Fatalf("non-secret value altered: %q", e.fields[len(e.fields)-1].value)
	}

	// Search must not match a raw secret value through the masked field.
	search := func(text string) {
		m.searchQuery = ""
		m.search.SetValue("")
		next, _ := m.Update(key('/'))
		m = next.(*Model)
		for _, r := range runeKey(text) {
			next, _ = m.Update(r)
			m = next.(*Model)
		}
		next, _ = m.Update(key(tea.KeyEnter))
		m = next.(*Model)
	}
	for _, c := range cases {
		search(c.value)
		if len(m.filtered) != 0 {
			t.Fatalf("search matched raw secret %q via field %q", c.value, c.key)
		}
	}
	// A legitimate search still works.
	search("visible-abc")
	if len(m.filtered) != 1 {
		t.Fatalf("non-secret search did not match: %#v", m.filtered)
	}

	// Detail must render the masked marker and the non-secret value, never raw.
	e, _ = m.selectedEntry()
	modal := newEntryModal(theme.DarkTheme(), keymap.Default(), e)
	modal.Resize(96, 28)
	detail := modal.content(92)
	for _, c := range cases {
		if strings.Contains(detail, c.value) {
			t.Fatalf("detail leaked raw secret %q for key %q", c.value, c.key)
		}
	}
	if !strings.Contains(detail, "visible-abc") {
		t.Fatalf("non-secret detail value missing:\n%s", detail)
	}
	if !strings.Contains(detail, "[redacted]") {
		t.Fatalf("masked marker missing:\n%s", detail)
	}
}
