package tui

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/theme"
)

// TestOverlappingReloadsDoNotWedge proves that a reload arriving while a
// snapshot is in flight is coalesced and then actually issued when the in-flight
// response arrives — the queue never wedges.
func TestOverlappingReloadsDoNotWedge(t *testing.T) {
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
	// First snapshot request is now in flight (Init issues it).
	_ = m.Init()
	if m.snapshotPending == 0 {
		t.Fatal("expected an in-flight snapshot after Init")
	}
	// Two reloads while in flight: both coalesce, neither invalidates the
	// active request.
	if cmd := m.reloadSnapshotCmd(); cmd != nil {
		t.Fatal("reload while in flight should coalesce, not issue a new request")
	}
	if cmd := m.reloadSnapshotCmd(); cmd != nil {
		t.Fatal("second coalesced reload issued a request")
	}
	if !m.snapshotQueued {
		t.Fatal("queued flag not set")
	}
	// Deliver the in-flight response. It must process and launch the queued
	// reload.
	resp, err := fake.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	pending := m.snapshotPending
	_, cmd := m.Update(snapshotMsg{req: pending, epoch: m.snapshotEpoch, resp: resp})
	if cmd == nil {
		t.Fatal("processing the in-flight snapshot did not relaunch the queued reload")
	}
	if m.snapshotQueued {
		t.Fatal("queued flag not cleared after relaunch")
	}
	if m.snapshotPending == 0 {
		t.Fatal("queued reload was not actually issued (pending still empty)")
	}
	// The relaunched request must complete.
	resp2, _ := fake.Snapshot(ctx)
	_, _ = m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp2})
	if m.snapshotPending != 0 {
		t.Fatal("second snapshot did not release the pending slot")
	}
}

// TestStaleEpochResponseIgnoredAndResnapshot proves that after a reconnect bumps
// the epoch, a late response from the old epoch is ignored, the pending slot is
// released, and a fresh snapshot is issued.
func TestStaleEpochResponseIgnoredAndResnapshot(t *testing.T) {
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
	_ = m.Init()
	oldEpoch := m.snapshotEpoch
	oldReq := m.snapshotPending
	// Simulate a reconnect: bump epoch, then issue a fresh request.
	m.bumpSnapshotEpoch()
	cmd := m.reloadSnapshotCmd()
	if cmd == nil {
		t.Fatal("reconnect did not issue a fresh snapshot")
	}
	if m.snapshotEpoch == oldEpoch {
		t.Fatal("epoch did not advance")
	}
	// A late response from the old epoch/request must be ignored and must not
	// clobber the new pending request.
	beforePending := m.snapshotPending
	resp, _ := fake.Snapshot(ctx)
	_, _ = m.Update(snapshotMsg{req: oldReq, epoch: oldEpoch, resp: resp})
	if m.snapshotPending != beforePending {
		t.Fatalf("stale-epoch response clobbered the new pending request: %d -> %d", beforePending, m.snapshotPending)
	}
	if m.snap.RPCOffline {
		t.Fatal("stale response wrongly marked offline")
	}
	// The new request still completes.
	resp2, _ := fake.Snapshot(ctx)
	_, _ = m.Update(snapshotMsg{req: m.snapshotPending, epoch: m.snapshotEpoch, resp: resp2})
	if m.snapshotPending != 0 {
		t.Fatal("new snapshot did not release pending")
	}
}
