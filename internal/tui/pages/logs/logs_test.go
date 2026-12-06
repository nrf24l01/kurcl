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
