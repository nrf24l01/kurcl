package tui

import (
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

func TestRoutingNotificationMatchesEffectiveMode(t *testing.T) {
	for _, tc := range []struct {
		mode  viewmodel.RouteMode
		state viewmodel.State
		want  string
	}{
		{viewmodel.RouteModeSingle, viewmodel.StateConnected, "no automatic fallback"},
		{viewmodel.RouteModeRoundRobin, viewmodel.StateConnected, "round-robin"},
		{viewmodel.RouteModeSticky, viewmodel.StateConnected, "automatic failover enabled"},
		{viewmodel.RouteModeSingle, viewmodel.StateFailover, "pinned"},
		{viewmodel.RouteModeRoundRobin, viewmodel.StateFailover, "members"},
		{viewmodel.RouteModeSingle, viewmodel.StateConnecting, "pinned"},
		{viewmodel.RouteModeRoundRobin, viewmodel.StateConnecting, "members"},
	} {
		m := Model{snap: viewmodel.Snapshot{Status: viewmodel.DaemonView{
			State: tc.state,
			Routing: viewmodel.RoutingView{
				Present: true, EffectiveMode: tc.mode, ConfiguredMode: tc.mode,
			},
		}}}
		got := m.notificationLine()
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s/%s notification=%q, want %q", tc.mode, tc.state, got, tc.want)
		}
		if tc.mode != viewmodel.RouteModeSticky && strings.Contains(got, "sticky lowest latency") {
			t.Errorf("%s notification falsely describes sticky routing: %q", tc.mode, got)
		}
	}
}
