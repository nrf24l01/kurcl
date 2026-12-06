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
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: stale})
	if len(m.snap.Nodes) == 0 {
		t.Fatal("a stale snapshot overwrote newer event state")
	}
}

func TestSnapshotGenerationRejectsLateResponse(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	resp, _ := fake.Snapshot(context.Background())
	// A response for a request that is not the one in flight must be ignored.
	m.Update(snapshotMsg{req: m.snapshotPending + 99, epoch: m.snapshotEpoch, resp: resp})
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
	genBefore := m.snapshotRequestID
	m.snapshotPending = 0
	_, cmd := m.Update(eventMsg{gen: 1, event: &kurclv1.Event{
		Sequence: 20, SnapshotId: m.snapshotID,
		Payload: &kurclv1.Event_NodesChanged{NodesChanged: &kurclv1.NodesChanged{Revision: 1}},
	}})
	if cmd == nil {
		t.Fatal("event gap must request a snapshot")
	}
	if m.snapshotRequestID <= genBefore {
		t.Fatalf("snapshot request id not advanced")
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

func TestTrafficPrimingHasNoRate(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.trafficGen = 1
	at := testClock().At
	// Priming sample: totals present, delta 0, no interval.
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at), HasTotals: true, UpTotal: 1000, DownTotal: 2000,
		SessionUpBytes: 0, SessionDownBytes: 0,
	}})
	if m.snap.Traffic.RateValid {
		t.Fatal("priming sample must not produce a rate")
	}
	if m.upRate != 0 || m.downRate != 0 {
		t.Fatalf("priming produced rates: up=%f down=%f", m.upRate, m.downRate)
	}
}

func TestTrafficRealZeroRateIsValidAfterInterval(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.trafficGen = 1
	at := testClock().At
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at), HasTotals: true, UpTotal: 1000, DownTotal: 2000,
	}})
	// Duplicate totals with a real 1s interval: true 0-byte delta.
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at.Add(time.Second)), HasTotals: true, UpTotal: 1000, DownTotal: 2000,
		UpBytes: 0, DownBytes: 0, Interval: durationpbSeconds(1),
		SessionUpBytes: 0, SessionDownBytes: 0,
	}})
	if !m.snap.Traffic.RateValid {
		t.Fatal("a real 1s interval must mark the rate valid even at 0 bytes")
	}
	if m.upRate != 0 || m.downRate != 0 {
		t.Fatalf("0-byte delta produced nonzero rate: up=%f down=%f", m.upRate, m.downRate)
	}
}

func TestTrafficCounterResetBreaksHistoryNoUnderflow(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.trafficGen = 1
	at := testClock().At
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at), HasTotals: true, UpTotal: 500000, DownTotal: 900000,
		Interval: durationpbSeconds(1), UpBytes: 5000, DownBytes: 9000,
		SessionUpBytes: 5000, SessionDownBytes: 9000, CounterEpoch: 1,
	}})
	before := len(m.trafficSamples)
	// Reset: new epoch, small totals, small delta.
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at.Add(time.Second)), HasTotals: true, UpTotal: 10, DownTotal: 20,
		Interval: durationpbSeconds(1), UpBytes: 10, DownBytes: 20,
		SessionUpBytes: 5010, SessionDownBytes: 9020,
		CounterReset: true, CounterEpoch: 2,
	}})
	if !m.snap.Traffic.Reset {
		t.Fatal("counter reset not marked")
	}
	if m.sessionUp != 5010 || m.sessionDown != 9020 {
		t.Fatalf("session counters = %d/%d, want daemon values 5010/9020", m.sessionUp, m.sessionDown)
	}
	// A reset inserts a discontinuity gap marker.
	if len(m.trafficSamples) <= before {
		t.Fatal("reset did not add a discontinuity sample")
	}
	// No fabricated huge rate from subtracting totals across epochs.
	if m.upRate > 100000 || m.downRate > 100000 {
		t.Fatalf("reset produced a spike: up=%f down=%f", m.upRate, m.downRate)
	}
}

func TestTrafficGapUsesRealTimestampsNotZeros(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.trafficGen = 1
	at := testClock().At
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at), Interval: durationpbSeconds(1), UpBytes: 100, DownBytes: 200,
	}})
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at.Add(4 * time.Second)), Interval: durationpbSeconds(1), UpBytes: 100, DownBytes: 200,
	}})
	missing := 0
	nonzero := 0
	for _, s := range m.trafficSamples {
		if s.Missing {
			missing++
		} else if s.Interval > 0 && (s.Up != 0 || s.Down != 0) {
			nonzero++
		}
	}
	if missing == 0 {
		t.Fatalf("expected gap markers, got %+v", m.trafficSamples)
	}
	if nonzero < 2 {
		t.Fatalf("real samples lost: %d", nonzero)
	}
}

func TestTestAllProgressIgnoresSkippedNodes(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	op := "test-skip"
	m.pending[op] = pendingOp{id: op, kind: "TEST", total: 6}
	m.Update(testStreamReadyMsg{op: op, stream: nil})
	// A skipped node carries no progress; it must not reset counters.
	skipped := &kurclv1.TestEvent{NodeId: "n-disabled", Result: &kurclv1.HealthCheckResult{
		Outcome: kurclv1.CheckOutcome_CHECK_OUTCOME_SKIPPED,
	}}
	m.Update(testEventMsg{op: op, event: skipped})
	if got := m.pending[op]; got.total != 6 || got.completed != 0 {
		t.Fatalf("skipped event changed progress: %+v", got)
	}
	// Eligible progress advances only by real completed/total.
	m.Update(testEventMsg{op: op, event: &kurclv1.TestEvent{NodeId: "n1", Progress: &kurclv1.Progress{Completed: 3, Total: 6}}})
	if got := m.pending[op]; got.completed != 3 || got.total != 6 {
		t.Fatalf("real progress not applied: %+v", got)
	}
}

func TestTrafficOlderSampleIgnoredNoRewind(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.trafficGen = 1
	at := testClock().At
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at.Add(11 * time.Second)), Interval: durationpbSeconds(1),
		UpBytes: 100, DownBytes: 200, SessionUpBytes: 1200, SessionDownBytes: 2400,
	}})
	before := m.sessionUp
	// Older/duplicate sample must be ignored, not treated as a reset.
	m.Update(trafficSampleMsg{gen: 1, sample: &kurclv1.TrafficSample{
		At: timestamppb.New(at.Add(10 * time.Second)), Interval: durationpbSeconds(1),
		UpBytes: 100, DownBytes: 200, SessionUpBytes: 900, SessionDownBytes: 1800,
	}})
	if m.sessionUp != before {
		t.Fatalf("older sample rewound session counters: %d -> %d", before, m.sessionUp)
	}
	if m.snap.Traffic.Reset {
		t.Fatal("older sample wrongly flagged a reset")
	}
}
