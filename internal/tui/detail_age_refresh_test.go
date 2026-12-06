package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/tui/fixtures"
)

// TestActiveDetailRefreshesWhenStaleByAge proves the age-stale refresh path is
// reachable at an unchanged snapshot revision. Before the force flag existed,
// requestDetail returned early whenever detailRev >= revision, so a detail that
// was current by revision but older than 15s could never be refreshed and the
// Overview "Checked Ns ago" row froze forever.
func TestActiveDetailRefreshesWhenStaleByAge(t *testing.T) {
	m, fake := newModelForTest(t, fixtures.F13, 120, 40)
	id := m.snap.ActiveNodeID()
	if id == "" {
		t.Fatal("fixture has no active node")
	}
	rev := m.snap.Revision
	m.detailRev[id] = rev
	m.detailFetchedAt[id] = m.now
	m.detailsQueued = map[string]uint64{}
	m.detailQueuedAt = map[string]time.Time{}

	// Current by revision and recent by age: no fetch.
	if cmd := m.maybeRefreshActiveDetail(); cmd != nil {
		t.Fatal("refreshed a fresh, recent detail")
	}

	// Current by revision but stale by age (>15s): must issue a forced GetNode.
	m.detailFetchedAt[id] = m.now.Add(-16 * time.Second)
	cmd := m.maybeRefreshActiveDetail()
	if cmd == nil {
		t.Fatal("age-stale detail at the same revision was not refreshed")
	}
	if msg := cmd(); msg == nil {
		t.Fatal("forced detail command produced no message")
	}
	if _, ok := m.detailsQueued[id]; !ok {
		t.Fatal("forced refresh was not recorded as in flight")
	}

	// An in-flight marker younger than the TTL dedupes a non-forced request.
	// Use a revision ahead of the cached one so the revision check does not
	// return first.
	m.detailRev[id] = rev - 1
	m.detailsQueued[id] = rev
	m.detailQueuedAt[id] = m.now
	if cmd := m.requestDetail(id, rev); cmd != nil {
		t.Fatal("in-flight detail was requested again within the TTL")
	}

	// A marker older than the TTL is treated as lost and must not block.
	m.detailQueuedAt[id] = m.now.Add(-6 * time.Second)
	if cmd := m.requestDetail(id, rev); cmd == nil {
		t.Fatal("expired in-flight marker blocked the refresh")
	}

	// The fake client still serves the node, so the forced command is a real
	// request rather than an invented result.
	if _, err := fake.GetNode(context.Background(), id); err != nil {
		t.Fatalf("fixture node detail: %v", err)
	}
}
