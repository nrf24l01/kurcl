package fixtures

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func TestAllScenariosLoad(t *testing.T) {
	clock := FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	t.Setenv("KURCL_THEME", "dark")
	for _, id := range All() {
		sc, ok := Lookup(id)
		if !ok {
			t.Fatalf("scenario %s missing from Lookup", id)
		}
		if sc.ID != id || sc.Name == "" || len(sc.Screens) == 0 {
			t.Fatalf("scenario %s incomplete: %+v", id, sc)
		}
		c := NewClient(sc, clock)
		resp, err := c.Snapshot(context.Background())
		if err != nil {
			// F10 deliberately simulates a disconnect.
			if id == F10 {
				continue
			}
			t.Fatalf("%s snapshot: %v", id, err)
		}
		if resp.GetStatus() == nil {
			t.Fatalf("%s has no status", id)
		}
	}
}

func TestDeterministicSnapshots(t *testing.T) {
	clock := FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	for _, id := range All() {
		a, _ := NewClient(MustLookup(id), clock).Snapshot(context.Background())
		b, _ := NewClient(MustLookup(id), clock).Snapshot(context.Background())
		if !proto.Equal(a, b) {
			t.Fatalf("%s snapshot is not deterministic", id)
		}
	}
}

func TestScenarioIntent(t *testing.T) {
	clock := FixedClock{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	f05, _ := NewClient(MustLookup(F05), clock).Snapshot(context.Background())
	if got := len(f05.GetNodes()); got != 4 {
		t.Fatalf("F05 nodes = %d, want 4", got)
	}
	if f05.GetPool().GetIncompatible() != 4 || f05.GetPool().GetEligible() != 0 {
		t.Fatalf("F05 pool = %+v", f05.GetPool())
	}
	for _, n := range f05.GetNodes() {
		if n.GetCompatibilityReason().GetCode() == 0 {
			t.Fatalf("F05 node lacks typed compatibility reason")
		}
		if n.GetHealth().String() == "HEALTH_STATE_INCOMPATIBLE" {
			t.Fatalf("F05 node forced unhealthy/incompatible health")
		}
	}
	f08, _ := NewClient(MustLookup(F08), clock).Snapshot(context.Background())
	if len(f08.GetSubscriptions()) != 0 || len(f08.GetNodes()) != 0 {
		t.Fatalf("F08 must be an empty first run")
	}
	f12, _ := NewClient(MustLookup(F12), clock).Snapshot(context.Background())
	if f12.GetStatus().GetDesiredConnectivity().String() != "DESIRED_CONNECTIVITY_DISCONNECTED" {
		t.Fatalf("F12 desired = %v", f12.GetStatus().GetDesiredConnectivity())
	}
	f13, _ := NewClient(MustLookup(F13), clock).Snapshot(context.Background())
	if f13.GetTrafficStream().GetSupport().String() != "CAPABILITY_SUPPORT_UNSUPPORTED" {
		t.Fatalf("F13 traffic support = %v", f13.GetTrafficStream().GetSupport())
	}
}

func TestNoSecretsInFixtures(t *testing.T) {
	for _, id := range All() {
		c := NewClient(MustLookup(id), FixedClock{At: time.Unix(0, 0).UTC()})
		resp, _ := c.Snapshot(context.Background())
		text := resp.String()
		for _, banned := range []string{"vless://", "vmess://", "hysteria2://", "trojan://", "ss://", "PASSWORD", "Bearer "} {
			if strings.Contains(text, banned) {
				t.Fatalf("%s fixture contains %q", id, banned)
			}
		}
	}
}

func TestScreenPageMapping(t *testing.T) {
	for _, s := range []Screen{ScreenOverview, ScreenNodes, ScreenSubscriptions, ScreenAddForm, ScreenLogs, ScreenSettingsDiagnostics} {
		if ScreenPage(s) < 0 {
			t.Fatalf("screen %s has no page", s)
		}
	}
}
