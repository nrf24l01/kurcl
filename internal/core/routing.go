package core

import (
	"context"
	"fmt"

	"github.com/Technik12345/kurcl/internal/node"
)

// RouteMode is a neutral production routing policy. The zero value means the
// caller has not configured routing yet and the existing sticky-selection
// contract applies.
type RouteMode string

const (
	// RouteModeSticky preserves the existing behavior: the daemon selects the
	// lowest comparable healthy node and changes selection on failure or
	// explicit invalidation.
	RouteModeSticky RouteMode = "sticky"
	// RouteModeSingle pins one eligible node. Failures reject production
	// traffic instead of falling back to another node.
	RouteModeSingle RouteMode = "single"
	// RouteModeRoundRobin distributes new connections across the supplied
	// verified eligible members. Existing connections are not rotated.
	RouteModeRoundRobin RouteMode = "round-robin"
)

// RoutePolicy is the neutral routing policy exchanged with an optional
// RoutingController. Generation orders concurrent applies; adapters must never
// let an older generation overwrite a newer verified policy.
//
// For RouteModeSingle, PinnedID is the pinned node and Members must be empty.
// For RouteModeRoundRobin, Members lists eligible nodes and PinnedID must be
// empty. For RouteModeSticky both are empty.
type RoutePolicy struct {
	Mode       RouteMode
	PinnedID   node.ID
	Members    []node.ID
	Generation uint64
}

// IsZero reports whether no policy has been configured. It preserves sticky
// compatibility for existing callers.
func (p RoutePolicy) IsZero() bool {
	return p.Mode == "" && p.PinnedID == "" && len(p.Members) == 0 && p.Generation == 0
}

// Normalized returns a copy with the zero mode interpreted as sticky. It does
// not mutate the receiver.
func (p RoutePolicy) Normalized() RoutePolicy {
	clone := p.Clone()
	if clone.Mode == "" {
		clone.Mode = RouteModeSticky
	}
	return clone
}

// Clone returns a deep copy, including the membership slice.
func (p RoutePolicy) Clone() RoutePolicy {
	if p.Members != nil {
		p.Members = append(make([]node.ID, 0, len(p.Members)), p.Members...)
	}
	return p
}

// Validate checks the neutral policy shape. Backend membership and capability
// checks belong to the adapter, which has the loaded node pool.
func (p RoutePolicy) Validate() error {
	mode := p.Mode
	if mode == "" {
		mode = RouteModeSticky
	}
	switch mode {
	case RouteModeSticky:
		if p.PinnedID != "" || len(p.Members) != 0 {
			return NewError(ErrorKindInvalidConfig, "RoutePolicy.Validate", nil,
				"sticky routing must not pin a node or list members")
		}
	case RouteModeSingle:
		if p.PinnedID == "" {
			return NewError(ErrorKindInvalidConfig, "RoutePolicy.Validate", nil,
				"single routing requires a pinned node id")
		}
		if len(p.Members) != 0 {
			return NewError(ErrorKindInvalidConfig, "RoutePolicy.Validate", nil,
				"single routing must not list members")
		}
	case RouteModeRoundRobin:
		if p.PinnedID != "" {
			return NewError(ErrorKindInvalidConfig, "RoutePolicy.Validate", nil,
				"round-robin routing must not pin a single node")
		}
		seen := make(map[node.ID]struct{}, len(p.Members))
		for _, id := range p.Members {
			if id == "" {
				return NewError(ErrorKindInvalidConfig, "RoutePolicy.Validate", nil,
					"round-robin member id must not be empty")
			}
			if _, ok := seen[id]; ok {
				return NewError(ErrorKindInvalidConfig, "RoutePolicy.Validate", nil,
					fmt.Sprintf("duplicate round-robin member %q", id))
			}
			seen[id] = struct{}{}
		}
	default:
		return NewError(ErrorKindInvalidConfig, "RoutePolicy.Validate", nil,
			fmt.Sprintf("unknown routing mode %q", p.Mode))
	}
	return nil
}

// RoutingCapability describes verified adapter routing support. LiveMembership
// means add/remove applies without a core reload or restart.
type RoutingCapability struct {
	Supported      bool
	LiveMembership bool
	Modes          []RouteMode
	Reason         string
}

// ModeSupported reports whether mode appears in the advertised mode list.
func (c RoutingCapability) ModeSupported(mode RouteMode) bool {
	if mode == "" {
		mode = RouteModeSticky
	}
	for _, supported := range c.Modes {
		if supported == mode {
			return true
		}
	}
	return false
}

// RoutingController is an optional extension implemented by cores that can
// apply and read back a neutral routing policy. Adapters that cannot apply a
// change live must return a typed unsupported error and leave it unapplied;
// they must never reload or restart the core to simulate live routing.
type RoutingController interface {
	SetRoutePolicy(ctx context.Context, policy RoutePolicy) error
	RoutePolicy(ctx context.Context) (RoutePolicy, error)
}
