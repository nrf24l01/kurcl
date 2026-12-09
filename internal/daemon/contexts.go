package daemon

import (
	"context"
	"sort"
	"strings"

	"github.com/nrf24l01/kurcl/internal/node"
)

// detachedOp returns a bounded context that is not tied to caller cancellation.
// It is used for fail-closed cleanup and durable state persistence so a canceled
// RPC cannot skip a safety-critical transition.
func (s *Service) detachedOp() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), s.config().CoreOpTimeout)
}

// persistCtx returns a bounded context that survives cancellation of parent.
func (s *Service) persistCtx(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(parent), s.config().CoreOpTimeout)
}

// membershipSignature is a stable signature of the eligible node set. Node IDs
// are derived from effective connection settings, so any membership or settings
// change produces a different signature; an unchanged signature lets the daemon
// skip a disruptive reload and avoid cancelling scheduler work.
func membershipSignature(nodes []node.Node) string {
	if len(nodes) == 0 {
		return ""
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = string(n.ID)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}
