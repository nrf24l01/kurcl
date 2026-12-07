package core

import (
	"errors"
	"testing"

	"github.com/Technik12345/kurcl/internal/node"
)

func TestRoutePolicyValidate(t *testing.T) {
	tests := []struct {
		name    string
		policy  RoutePolicy
		wantErr bool
	}{
		{name: "zero defaults to sticky", policy: RoutePolicy{}},
		{name: "explicit sticky", policy: RoutePolicy{Mode: RouteModeSticky}},
		{name: "sticky with pin", policy: RoutePolicy{Mode: RouteModeSticky, PinnedID: "abc"}, wantErr: true},
		{name: "sticky with members", policy: RoutePolicy{Mode: RouteModeSticky, Members: []node.ID{"abc"}}, wantErr: true},
		{name: "single", policy: RoutePolicy{Mode: RouteModeSingle, PinnedID: "abc"}},
		{name: "single without pin", policy: RoutePolicy{Mode: RouteModeSingle}, wantErr: true},
		{name: "single with member", policy: RoutePolicy{Mode: RouteModeSingle, PinnedID: "abc", Members: []node.ID{"abc"}}, wantErr: true},
		{name: "round robin", policy: RoutePolicy{Mode: RouteModeRoundRobin, Members: []node.ID{"abc", "def"}}},
		{name: "round robin empty is fail closed", policy: RoutePolicy{Mode: RouteModeRoundRobin}},
		{name: "round robin with pin", policy: RoutePolicy{Mode: RouteModeRoundRobin, PinnedID: "abc"}, wantErr: true},
		{name: "round robin empty member", policy: RoutePolicy{Mode: RouteModeRoundRobin, Members: []node.ID{""}}, wantErr: true},
		{name: "round robin duplicate", policy: RoutePolicy{Mode: RouteModeRoundRobin, Members: []node.ID{"abc", "abc"}}, wantErr: true},
		{name: "unknown mode", policy: RoutePolicy{Mode: "random"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.Validate()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Validate() = nil, want error")
				}
				if !errors.Is(err, ErrInvalidConfig) {
					t.Fatalf("Validate() error = %v, want ErrInvalidConfig", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestRoutePolicyCloneAndNormalizeAreDeepCopies(t *testing.T) {
	members := []node.ID{"abc", "def"}
	policy := RoutePolicy{Mode: RouteModeRoundRobin, Members: members, Generation: 3}
	clone := policy.Clone()
	clone.Members[0] = "mutated"
	if policy.Members[0] != "abc" {
		t.Fatalf("Clone() shares membership: %v", policy.Members)
	}

	zero := RoutePolicy{Generation: 4}
	normalized := zero.Normalized()
	if normalized.Mode != RouteModeSticky {
		t.Fatalf("Normalized().Mode = %q, want sticky", normalized.Mode)
	}
	if zero.Mode != "" {
		t.Fatalf("Normalized() mutated receiver: %q", zero.Mode)
	}
}

func TestRuntimeConfigCloneCopiesRoute(t *testing.T) {
	cfg := RuntimeConfig{
		Route: RoutePolicy{Mode: RouteModeRoundRobin, Members: []node.ID{"abc"}},
	}
	clone := cfg.Clone()
	clone.Route.Members[0] = "mutated"
	if cfg.Route.Members[0] != "abc" {
		t.Fatalf("RuntimeConfig.Clone() shares route membership: %v", cfg.Route.Members)
	}
}

func TestRoutingCapabilityModeSupported(t *testing.T) {
	caps := RoutingCapability{
		Supported: true,
		Modes:     []RouteMode{RouteModeSticky, RouteModeRoundRobin},
	}
	if !caps.ModeSupported("") {
		t.Fatalf("zero mode should be reported as sticky")
	}
	if !caps.ModeSupported(RouteModeRoundRobin) {
		t.Fatalf("round-robin should be supported")
	}
	if caps.ModeSupported(RouteModeSingle) {
		t.Fatalf("single should not be supported")
	}
}
