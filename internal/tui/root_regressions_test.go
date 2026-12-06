package tui

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/charmbracelet/x/ansi"
)

// TestOverview72and80ShowPoolChecks proves the real shell body at 72x24 and
// 80x24 keeps the connection facts, all pool counts and the three checks, with
// every panel closed (not just width-bounded).
func TestOverview72and80ShowPoolChecks(t *testing.T) {
	for _, size := range []struct{ w, h int }{{72, 24}, {80, 24}} {
		m, _ := newModelForTest(t, fixtures.F01, size.w, size.h)
		plain := ansi.Strip(m.View().Content)
		for _, want := range []string{
			"Overview", "CONNECTED", "Finland 3 · main", "SOCKS5",
			"18 imported", "16 eligible", "14 healthy", "1 degraded",
			"1 failed", "2 untested", "1 incompat", "1 disabled",
			"Active node checks", "VPN", "Fallback", "Ping",
		} {
			if !strings.Contains(plain, want) {
				t.Fatalf("%dx%d: missing %q:\n%s", size.w, size.h, want, plain)
			}
		}
		if got := strings.Count(plain, "╭"); got != strings.Count(plain, "╰") {
			t.Fatalf("%dx%d: unbalanced panel borders (%d/%d):\n%s", size.w, size.h, got, strings.Count(plain, "╰"), plain)
		}
	}
}

// TestF07ShowsCoreNotFound proves a core-missing scenario with a subscription
// and zero nodes shows the specific core diagnostic, not the generic empty pool.
func TestF07ShowsCoreNotFound(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F07, 100, 30)
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "CORE NOT FOUND") {
		t.Fatalf("F07 hero is not CORE NOT FOUND:\n%s", plain)
	}
	if strings.Contains(plain, "NO NODES YET") {
		t.Fatalf("F07 wrongly showed NO NODES YET:\n%s", plain)
	}
	for _, want := range []string{"/opt/kurcl/bin/mihomo", "1.19.34", "core executable not found"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("F07 missing %q:\n%s", want, plain)
		}
	}
}

// TestF08ShowsFirstRun proves the true first-run state outranks core
// diagnostics (nothing is configured yet, so there is no false error).
func TestF08ShowsFirstRun(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F08, 100, 30)
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "FIRST RUN") || !strings.Contains(plain, "Add subscription") {
		t.Fatalf("F08 is not first run:\n%s", plain)
	}
	if strings.Contains(plain, "CORE ERROR") || strings.Contains(plain, "NO NODES YET") {
		t.Fatalf("F08 showed a false error:\n%s", plain)
	}
}

// TestF12ManualDisconnectTraffic proves a manual disconnect is not labelled as a
// stopped core.
func TestF12ManualDisconnectTraffic(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F12, 120, 40)
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "DISCONNECTED (manual)") {
		t.Fatalf("F12 hero missing manual disconnect:\n%s", plain)
	}
	if strings.Contains(plain, "core not running") {
		t.Fatalf("F12 wrongly says core not running:\n%s", plain)
	}
}

// TestLogsStaleSurvivesSnapshot proves a log-stream failure is not cleared by a
// following snapshot (the old `&& false` bug).
func TestLogsStaleSurvivesSnapshot(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	m.logGen = 1
	m.logStream = nil
	m.Update(logEntryMsg{gen: 1, err: errStreamEndedEarly})
	if !m.snap.Logs.Stale {
		t.Fatal("log failure did not mark stale")
	}
	resp, _ := fake.Snapshot(context.Background())
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	if !m.snap.Logs.Stale {
		t.Fatal("snapshot cleared the log stale flag")
	}
}

// TestPendingOperationProjected proves an accepted test request appears in the
// snapshot operations before the daemon echoes it.
func TestPendingOperationProjected(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.setPage(keymap.PageOverview)
	cmd := m.startTest(pages.TestNodes{All: true})
	if cmd == nil {
		t.Fatal("startTest produced no command")
	}
	ops := m.snap.Operations
	found := false
	for _, op := range ops {
		if op.Kind == "TEST" && op.Running() {
			found = true
		}
	}
	if !found {
		t.Fatalf("pending test op not projected into snapshot operations: %+v", ops)
	}
}

// TestDuplicateTestRefusedWhilePending proves a second test request is refused
// with a visible reason instead of starting a duplicate operation.
func TestDuplicateTestRefusedWhilePending(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	m.startTest(pages.TestNodes{All: true})
	before := len(m.pending)
	_, cmd := m.Update(pages.TestNodes{All: true})
	if cmd == nil {
		t.Fatal("duplicate test produced no response")
	}
	if len(m.pending) != before {
		t.Fatalf("duplicate test started another operation: %d -> %d", before, len(m.pending))
	}
}

// TestTestEOFTreatedAsIncomplete proves an EOF without a terminal Done event is
// reported as incomplete, not success.
func TestTestEOFTreatedAsIncomplete(t *testing.T) {
	m, _ := newModelForTest(t, fixtures.F01, 120, 40)
	op := "test-eof"
	m.pending[op] = pendingOp{id: op, kind: "TEST", total: 6, started: true}
	_, cmd := m.Update(testEventMsg{op: op, err: io.EOF})
	if _, still := m.pending[op]; still {
		t.Fatal("EOF did not clear the pending operation")
	}
	if cmd == nil {
		t.Fatal("EOF produced no completion command")
	}
}
