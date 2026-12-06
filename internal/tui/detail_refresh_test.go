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
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
	"google.golang.org/protobuf/proto"
)

func countCalls(calls []string, prefix string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// TestActiveDetailRefreshesOnNewSnapshotRevision proves a cached active-node
// detail is refetched when the snapshot revision advances, and an older detail
// response cannot overwrite the newer one.
func TestActiveDetailRefreshesOnNewSnapshotRevision(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := testClock()
	fake := fixtures.NewClient(fixtures.MustLookup(fixtures.F01), clock)
	m := NewWithOptions(ctx, cancel, fake, Options{
		Theme:         theme.Options{Mode: theme.ModeDark, Profile: theme.ProfileTrueColor},
		ThemeExplicit: true, InitialPage: keymap.PageOverview, Clock: clock,
		DisableLiveTicks: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Init()

	resp, _ := fake.Snapshot(ctx)
	_, cmd := m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	// Deliver the first detail request.
	drainCmd(t, m, cmd)
	active := m.snap.ActiveNodeID()
	if active == "" {
		t.Fatal("fixture has no active node")
	}
	first := countCalls(fake.Calls(), "GetNode:"+active)
	if first < 1 {
		t.Fatalf("first snapshot did not request active detail: %d", first)
	}

	// Second snapshot with a higher revision must trigger another GetNode.
	resp2 := proto.Clone(resp).(*kurclv1.GetSnapshotResponse)
	resp2.Revision = resp.GetRevision() + 1
	if resp2.Status != nil {
		resp2.Status.Revision = resp2.Revision
	}
	_, cmd = m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp2})
	drainCmd(t, m, cmd)
	second := countCalls(fake.Calls(), "GetNode:"+active)
	if second <= first {
		t.Fatalf("new revision did not refresh active detail: before=%d after=%d", first, second)
	}

	// An older detail response must be discarded.
	oldRev := m.detailRev[active]
	d, err := fake.GetNode(ctx, active)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	m.Update(detailMsg{id: active, rev: oldRev - 1, epoch: m.snapshotEpoch, detail: d.GetNode()})
	if m.detailRev[active] != oldRev {
		t.Fatalf("older detail response overwrote newer detail: rev %d -> %d", oldRev, m.detailRev[active])
	}
}

// drainCmd executes a command and feeds the resulting messages back through
// root, bounded and without awaiting timer commands.
func drainCmd(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	queue := []tea.Cmd{cmd}
	for i := 0; i < 32 && len(queue) > 0; i++ {
		c := queue[0]
		queue = queue[1:]
		msg, ok := runCmdAsync(c, 10*time.Millisecond)
		if !ok {
			continue
		}
		switch v := msg.(type) {
		case nil:
			continue
		case tea.BatchMsg:
			queue = append(queue, v...)
			continue
		case tea.QuitMsg:
			return
		}
		_, next := m.Update(msg)
		if next != nil {
			queue = append(queue, next)
		}
	}
}

// TestSnapshotIDChangeClearsDetails proves a daemon restart (new snapshot ID)
// clears cached details and activity so stale check results cannot carry over.
func TestSnapshotIDChangeClearsDetails(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F01, 120, 40)
	active := m.snap.ActiveNodeID()
	if active == "" || len(m.details) == 0 {
		t.Skip("no cached detail to clear")
	}
	m.activity = append(m.activity, viewmodel.ActivityView{At: testClock().At, Level: viewmodel.LogLevelInfo, Source: "daemon", Message: "old event"})
	resp, _ := fake.Snapshot(context.Background())
	// Change the snapshot ID to simulate a daemon restart.
	if resp.Cursor != nil {
		resp.Cursor.SnapshotId = "restarted-generation"
	}
	m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp})
	if len(m.details) != 0 {
		t.Fatalf("details not cleared on snapshot ID change: %d", len(m.details))
	}
	if len(m.activity) != 0 {
		t.Fatalf("activity not cleared on snapshot ID change: %d", len(m.activity))
	}
}
