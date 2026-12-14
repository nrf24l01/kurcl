package format

import (
	"testing"

	"github.com/nrf24l01/kurcl/internal/tui/viewmodel"
)

func TestStateLabelRenamesNoAvailablePlainly(t *testing.T) {
	if got := StateLabel(viewmodel.StateNoAvailable); got != "NO WORKING PROXY" {
		t.Fatalf("StateLabel(no available) = %q, want NO WORKING PROXY", got)
	}
}

func TestRouteModeLabelsSpeakUserVocabulary(t *testing.T) {
	cases := map[viewmodel.RouteMode]string{
		viewmodel.RouteModeSticky:     "auto-switch",
		viewmodel.RouteModeSingle:     "pinned",
		viewmodel.RouteModeRoundRobin: "round-robin",
	}
	for mode, want := range cases {
		if got := RouteModeLabel(mode); got != want {
			t.Fatalf("RouteModeLabel(%v) = %q, want %q", mode, got, want)
		}
	}
}
