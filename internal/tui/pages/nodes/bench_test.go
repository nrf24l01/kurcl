package nodes

import (
	"fmt"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/layout"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

func bigSnapshot(n int) viewmodel.Snapshot {
	nodes := make([]viewmodel.NodeView, n)
	for i := 0; i < n; i++ {
		lat := float64(20 + i%400)
		nodes[i] = viewmodel.NodeView{
			ID: fmt.Sprintf("node-%05d", i), Name: fmt.Sprintf("Node %05d", i),
			Enabled: true, Protocol: viewmodel.ProtocolVLESS, Transport: viewmodel.TransportXHTTP,
			Security: viewmodel.SecurityTLS, Server: "198.51.100.1", Port: 443,
			Health: viewmodel.HealthHealthy, LatencyMS: &lat,
			Eligibility: viewmodel.EligibilityEligible, LoadState: viewmodel.LoadStateLoaded,
			Tested: true, Loaded: true, InPool: true, Active: i == 0,
		}
	}
	return viewmodel.Snapshot{
		Revision: 1, Nodes: nodes, Details: map[string]viewmodel.NodeDetailView{},
		Status:     viewmodel.DaemonView{Selection: viewmodel.SelectionView{NodeID: nodes[0].ID}},
		CapturedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// BenchmarkNodes5000 measures the full filter/sort/row-build + visible render
// for a 5,000-node pool at 120x40.
func BenchmarkNodes5000(b *testing.B) {
	deps := pages.Deps{Theme: theme.DarkTheme(), Keys: keymap.Default()}
	snap := bigSnapshot(5000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m := New(deps).(*Model)
		m.Resize(layout.Rect{W: 120, H: 35})
		m.SetSnapshot(snap)
		_ = m.View(layout.Rect{W: 120, H: 35})
	}
}

// BenchmarkNodes5000StableEvent measures a repeated snapshot with only a clock
// change: rows must not be rebuilt every frame.
func BenchmarkNodes5000StableEvent(b *testing.B) {
	deps := pages.Deps{Theme: theme.DarkTheme(), Keys: keymap.Default()}
	snap := bigSnapshot(5000)
	m := New(deps).(*Model)
	m.Resize(layout.Rect{W: 120, H: 35})
	m.SetSnapshot(snap)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap.CapturedAt = snap.CapturedAt.Add(time.Second)
		m.SetSnapshot(snap)
		_ = m.View(layout.Rect{W: 120, H: 35})
	}
}
