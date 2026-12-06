package tui

import (
	"strings"
	"testing"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func testLogEntry(seq uint64, message string) *kurclv1.LogEntry {
	return &kurclv1.LogEntry{
		At:       timestamppb.Now(),
		Level:    kurclv1.LogLevel_LOG_LEVEL_INFO,
		Source:   "core",
		Message:  message,
		Sequence: seq,
	}
}

func countMessages(m Model, message string) int {
	count := 0
	for _, entry := range m.logs {
		if entry != nil && entry.GetMessage() == message {
			count++
		}
	}
	return count
}

// M-1b: after a resync resets the cursor to 0, replaying an already-buffered
// sequence must not append a duplicate, but must advance the cursor so the
// backlog is consumed and newer entries are accepted.
func TestFinalAuditLogResyncReplayNotDuplicated(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.appendLog(testLogEntry(10, "ten"))
	if m.lastLogSeq != 10 {
		t.Fatalf("lastLogSeq = %d, want 10", m.lastLogSeq)
	}
	if countMessages(m, "ten") != 1 {
		t.Fatal("pre-buffer missing")
	}

	// Simulate the resync recovery path: cursor reset to 0, buffer retained.
	if !m.handleLogStreamFailure(status.Error(codes.Internal, "events: resync required")) {
		t.Fatal("resync should schedule a reconnect")
	}
	if m.lastLogSeq != 0 {
		t.Fatalf("lastLogSeq = %d, want 0 after resync reset", m.lastLogSeq)
	}

	// Replay from 0 includes the already-buffered seq 10.
	m.appendLog(testLogEntry(10, "ten"))
	if got := countMessages(m, "ten"); got != 1 {
		t.Fatalf("replayed seq 10 duplicated: %d copies", got)
	}
	if m.lastLogSeq != 10 {
		t.Fatalf("lastLogSeq = %d, want 10 after consuming replay", m.lastLogSeq)
	}

	// A genuinely new entry is accepted.
	m.appendLog(testLogEntry(11, "eleven"))
	if got := countMessages(m, "eleven"); got != 1 {
		t.Fatalf("new seq 11 not accepted: %d copies", got)
	}
	if m.lastLogSeq != 11 {
		t.Fatalf("lastLogSeq = %d, want 11", m.lastLogSeq)
	}
}

// A new daemon snapshot generation must clear the seen set so the same numeric
// sequence is accepted as a new entry.
func TestFinalAuditLogSeenResetsOnNewGeneration(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.appendLog(testLogEntry(10, "old-generation"))
	m.resetStreamCursors()
	if m.lastLogSeq != 0 {
		t.Fatalf("lastLogSeq = %d after generation reset", m.lastLogSeq)
	}
	m.appendLog(testLogEntry(10, "new-generation"))
	if got := countMessages(m, "new-generation"); got != 1 {
		t.Fatalf("new generation seq 10 rejected: %d copies", got)
	}
	if got := countMessages(m, "old-generation"); got != 1 {
		t.Fatalf("old generation entry corrupted: %d copies", got)
	}
}

// The seen set must stay bounded alongside the log buffer.
func TestFinalAuditLogSeenBounded(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	for i := uint64(1); i <= uint64(maxLogEntries+500); i++ {
		m.appendLog(testLogEntry(i, "line"))
	}
	if len(m.logs) > maxLogEntries {
		t.Fatalf("log buffer = %d, want <= %d", len(m.logs), maxLogEntries)
	}
	if len(m.logSeen) > maxLogEntries+maxLogSeenSlack {
		t.Fatalf("seen set = %d, want <= %d", len(m.logSeen), maxLogEntries+maxLogSeenSlack)
	}
	if len(m.logSeenQueue) > maxLogEntries+maxLogSeenSlack {
		t.Fatalf("seen queue = %d, want <= %d", len(m.logSeenQueue), maxLogEntries+maxLogSeenSlack)
	}
}

// Locally generated gap markers carry sequence 0 and must never collide with
// each other or with real sequences.
func TestFinalAuditLogGapMarkersSeqZeroDoNotCollide(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.appendLog(testLogEntry(5, "real"))
	m.appendLogNotice("first marker")
	m.appendLogNotice("second marker")
	if got := countMessages(m, "first marker"); got != 1 {
		t.Fatalf("first marker copies = %d", got)
	}
	if got := countMessages(m, "second marker"); got != 1 {
		t.Fatalf("second marker copies = %d", got)
	}
	if m.lastLogSeq != 5 {
		t.Fatalf("markers changed lastLogSeq to %d", m.lastLogSeq)
	}
	for _, entry := range m.logs {
		if entry.GetSource() == "tui" && entry.GetSequence() != 0 {
			t.Fatalf("gap marker sequence = %d, want 0", entry.GetSequence())
		}
	}
}

// Recovery must preserve pause/follow and the event cursor, and a new snapshot
// id must reset both the log cursor and the seen set.
func TestFinalAuditLogRecoveryPreservesStateAndResetsOnSnapshot(t *testing.T) {
	m := loadedModel(t, &fakeClient{snapshotResp: testSnapshot()})
	m.appendLog(testLogEntry(9, "nine"))
	m.logsPaused = true
	m.logsFollow = false
	m.lastEventSeq = 77

	restarted := proto.Clone(testSnapshot()).(*kurclv1.GetSnapshotResponse)
	restarted.Cursor = &kurclv1.EventCursor{Sequence: 1, SnapshotId: "snap-2"}
	next, _ := m.Update(snapshotMsg{resp: restarted})
	m = next.(Model)

	if m.lastLogSeq != 0 {
		t.Fatalf("lastLogSeq = %d after new snapshot", m.lastLogSeq)
	}
	if len(m.logSeen) != 0 {
		t.Fatalf("seen set = %d after new snapshot, want 0", len(m.logSeen))
	}
	if !m.logsPaused || m.logsFollow {
		t.Fatal("pause/follow state not preserved across snapshot")
	}
	m.appendLog(testLogEntry(9, "nine-new-gen"))
	if got := countMessages(m, "nine-new-gen"); got != 1 {
		t.Fatalf("new generation seq 9 rejected: %d copies", got)
	}
	if !strings.Contains(viewString(m), "nine-new-gen") && m.view == viewLogs {
		t.Fatal("new generation entry not rendered")
	}
}
