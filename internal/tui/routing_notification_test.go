package tui

import (
	"strings"
	"testing"

	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

func TestRoutingNotificationMatchesEffectiveMode(t *testing.T) {
	for _, tc := range []struct {
		mode  viewmodel.RouteMode
		state viewmodel.State
		want  string
	}{
		{viewmodel.RouteModeSingle, viewmodel.StateConnected, "auto-switch off (pinned)"},
		{viewmodel.RouteModeRoundRobin, viewmodel.StateConnected, "auto-switch on"},
		{viewmodel.RouteModeSticky, viewmodel.StateConnected, "auto-switch on"},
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
		if strings.Contains(got, "sticky") {
			t.Errorf("%s notification still speaks sticky: %q", tc.mode, got)
		}
	}
}

func TestFailoverNotificationNamesAutoSwitch(t *testing.T) {
	m := Model{snap: viewmodel.Snapshot{Status: viewmodel.DaemonView{
		State:   viewmodel.StateFailover,
		Routing: viewmodel.RoutingView{Present: true, EffectiveMode: viewmodel.RouteModeSticky, ConfiguredMode: viewmodel.RouteModeSticky},
	}}}
	got := m.notificationLine()
	if !strings.Contains(got, "Auto-switch") || !strings.Contains(got, "working proxy") {
		t.Fatalf("failover notification = %q, want auto-switch moving to a working proxy", got)
	}
}
