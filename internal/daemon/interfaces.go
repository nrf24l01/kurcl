package daemon

import (
	"context"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
)

// SubscriptionManager is the narrow neutral surface the daemon needs from the
// subscription service. *subscription.Manager satisfies it directly; tests can
// supply a deterministic fake without importing the concrete implementation.
type SubscriptionManager interface {
	ListSubscriptions(ctx context.Context) ([]subscription.SubscriptionView, error)
	Refresh(ctx context.Context, id string) (subscription.RefreshResult, error)
	AddManualNode(ctx context.Context, uri string) (storage.NodeRecord, bool, error)
	SetNodeEnabled(ctx context.Context, id node.ID, enabled bool) error
}

var _ SubscriptionManager = (*subscription.Manager)(nil)
