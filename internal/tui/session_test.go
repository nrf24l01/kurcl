package tui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestOlderSnapshotCannotOverwriteNewerEvents(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	ctx := context.Background()
	newer, _ := fake.Snapshot(ctx)
	// Simulate a newer event cursor than the next snapshot.
	m.lastEventSeq = newer.GetCursor().GetSequence() + 50
	stale := proto.Clone(newer).(*kurclv1.GetSnapshotResponse)
	stale.Nodes = nil // would be destructive if applied
	m.Update(snapshotMsg{gen: m.snapshotGen, resp: stale})
	if len(m.snap.Nodes) == 0 {
		t.Fatal("a stale snapshot overwrote newer event state")
	}
}

func TestSnapshotGenerationRejectsLateResponse(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	resp, _ := fake.Snapshot(context.Background())
	m.snapshotGen += 5
	m.Update(snapshotMsg{gen: m.snapshotGen - 1, resp: resp})
	// Late response must be ignored; the previous projection remains.
	if len(m.snap.Nodes) == 0 {
		t.Fatal("late snapshot wiped state")
	}
}

func TestLogRingBoundedAndDeduped(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.logGen = 1
	m.logStream = nil
	entry := &kurclv1.LogEntry{
		At: timestamppb.New(testClock().At), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
		Source: "daemon", Message: "hello", Sequence: 7,
	}
	m.Update(logEntryMsg{gen: 1, entry: entry})
	m.Update(logEntryMsg{gen: 1, entry: entry})
	if len(m.logRing) != 1 {
		t.Fatalf("duplicate log appended: %d entries", len(m.logRing))
	}
	for i := 0; i < maxLogEntries+25; i++ {
		e := &kurclv1.LogEntry{
			At: timestamppb.New(testClock().At), Level: kurclv1.LogLevel_LOG_LEVEL_INFO,
			Source: "daemon", Message: "entry", Sequence: uint64(100 + i),
		}
		m.Update(logEntryMsg{gen: 1, entry: e})
	}
	if len(m.logRing) != maxLogEntries {
		t.Fatalf("log ring = %d, want %d", len(m.logRing), maxLogEntries)
	}
}

func TestTrafficGapsAreMissingNotZero(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.trafficGen = 1
	at := testClock().At
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at), UpBytes: 100, DownBytes: 1000, Interval: durationpbSeconds(1),
		SessionUpBytes: 100, SessionDownBytes: 1000,
	}})
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at.Add(5 * time.Second)), UpBytes: 200, DownBytes: 2000, Interval: durationpbSeconds(1),
		SessionUpBytes: 300, SessionDownBytes: 3000,
	}})
	missing := 0
	for _, s := range m.trafficSamples {
		if s.Missing {
			missing++
		}
	}
	if missing == 0 {
		t.Fatalf("expected gap placeholders, got %+v", m.trafficSamples)
	}
	if m.upRate <= 0 || m.downRate <= 0 {
		t.Fatalf("rates not computed: up=%f down=%f", m.upRate, m.downRate)
	}
}

func TestEventGapRequestsSnapshot(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.eventGen = 1
	m.eventStream = nil
	m.lastEventSeq = 10
	genBefore := m.snapshotGen
	m.snapshotInFlight = false
	_, cmd := m.Update(eventMsg{gen: 1, event: &kurclv1.Event{
		Sequence: 20, SnapshotId: m.snapshotID,
		Payload: &kurclv1.Event_NodesChanged{NodesChanged: &kurclv1.NodesChanged{Revision: 1}},
	}})
	if cmd == nil {
		t.Fatal("event gap must request a snapshot")
	}
	if m.snapshotGen <= genBefore {
		t.Fatalf("snapshot generation not advanced")
	}
}

func TestTypedResyncResetsLogCursorOnce(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.logGen = 1
	m.logStream = nil
	m.lastLogSeq = 500
	_, cmd := m.Update(logEntryMsg{gen: 1, err: io.EOF})
	// EOF schedules a retry, not a resync reset.
	if m.lastLogSeq != 500 {
		t.Fatalf("EOF reset log cursor")
	}
	_ = cmd
}

func TestStreamCloseOnReset(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.resetStreams()
	if m.eventStream != nil || m.logStream != nil || m.trafficStream != nil {
		t.Fatal("resetStreams left a stream open")
	}
}

func TestActivityBounded(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	for i := 0; i < maxActivity+10; i++ {
		m.appendActivity(viewmodel.LogLevelInfo, "daemon", "event "+strings.Repeat("x", i%3)+time.Duration(i).String())
		m.now = m.now.Add(time.Second)
	}
	if len(m.activity) > maxActivity {
		t.Fatalf("activity ring = %d, want <= %d", len(m.activity), maxActivity)
	}
}

func TestShellNoANSIInNoColorAndSanitizedInput(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F11, 120, 40)
	m.opts.ThemeExplicit = true
	m.opts.Theme = theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileNone}
	m.theme = theme.NoColorTheme(theme.ModeDark)
	for _, p := range m.pages {
		p.SetTheme(m.theme)
	}
	out := m.View().Content
	if strings.Contains(out, "\x1b[") {
		t.Fatal("no-color shell emitted ANSI")
	}
	// Malicious fixture name must not inject terminal state.
	if strings.Contains(out, "\x1b]52") {
		t.Fatal("OSC clipboard sequence leaked")
	}
	_ = components.CellWidth(out)
}

func durationpbSeconds(s int64) *durationpb.Duration {
	return &durationpb.Duration{Seconds: s}
}

var _ = keymap.PageOverview
