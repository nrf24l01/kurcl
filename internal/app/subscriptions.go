package app

import (
	"context"
	"strings"

	"github.com/Technik12345/kurcl/internal/rpc/contract"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/internal/subscription"
)

// Subscriptions are owned by the composition root, not the neutral daemon. The
// manager performs bounded fetching/parsing/transactional persistence; after any
// membership change we notify the daemon so it reconciles without a latency-only
// reselection.

// ListSubscriptions returns redacted subscription views.
func (r *Runtime) ListSubscriptions(ctx context.Context) ([]subscription.SubscriptionView, error) {
	return r.manager.ListSubscriptions(ctx)
}

// AddSubscription persists a source, refreshes it immediately and notifies the
// daemon. A failed initial refresh is reported in the view's LastError and does
// not roll back the stored source.
func (r *Runtime) AddSubscription(ctx context.Context, req contract.AddSubscriptionRequest) (subscription.SubscriptionView, uint32, error) {
	view, err := r.manager.AddSubscription(ctx, subscription.AddRequest{
		URL:             req.URL,
		Name:            req.Name,
		RefreshInterval: req.RefreshInterval,
	})
	if err != nil {
		return subscription.SubscriptionView{}, 0, err
	}
	result, refreshErr := r.manager.Refresh(ctx, view.ID)
	if refreshErr != nil {
		updated, getErr := r.manager.GetSubscription(ctx, view.ID)
		if getErr == nil {
			view = updated
		}
		r.service.NotifyPoolChanged()
		return view, 0, nil
	}
	view = result.Subscription
	imported := uint32(result.Total)
	r.service.NotifyPoolChanged()
	return view, imported, nil
}

// RemoveSubscription removes a source and notifies the daemon. Manual nodes
// remain per TASK pool semantics.
func (r *Runtime) RemoveSubscription(ctx context.Context, id string, keepManual bool) (contract.RemoveSubscriptionResult, error) {
	result, err := r.manager.RemoveSubscription(ctx, id, keepManual)
	if err != nil {
		return contract.RemoveSubscriptionResult{}, err
	}
	r.service.NotifyPoolChanged()
	return contract.RemoveSubscriptionResult{
		Removed:      result.Removed,
		RemovedNodes: uint32(result.RemovedNodes),
	}, nil
}

// EnableSubscription enables a source and notifies the daemon.
func (r *Runtime) EnableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error) {
	view, err := r.manager.SetSubscriptionEnabled(ctx, id, true)
	if err != nil {
		return subscription.SubscriptionView{}, err
	}
	r.service.NotifyPoolChanged()
	return view, nil
}

// DisableSubscription disables a source and notifies the daemon.
func (r *Runtime) DisableSubscription(ctx context.Context, id string) (subscription.SubscriptionView, error) {
	view, err := r.manager.SetSubscriptionEnabled(ctx, id, false)
	if err != nil {
		return subscription.SubscriptionView{}, err
	}
	r.service.NotifyPoolChanged()
	return view, nil
}

// RefreshSubscriptions streams real progress. Per-source failures are reported
// in Done events with sanitized messages; successful sources still commit.
func (r *Runtime) RefreshSubscriptions(ctx context.Context, req contract.RefreshRequest, emit func(contract.RefreshEvent) error) error {
	if req.All {
		views, err := r.manager.ListSubscriptions(ctx)
		if err != nil {
			return err
		}
		var total uint32
		for _, view := range views {
			if view.Enabled {
				total++
			}
		}
		var completed uint32
		result, err := r.manager.RefreshAll(ctx, func(progress subscription.RefreshProgress) {
			completed = uint32(progress.Completed)
			_ = emit(contract.RefreshEvent{
				SubscriptionID: progress.SubscriptionID,
				Progress:       contract.Progress{Completed: uint32(progress.Completed), Total: uint32(progress.Total)},
			})
		})
		if err != nil {
			_ = emit(contract.RefreshEvent{Progress: contract.Progress{Completed: completed, Total: total}, Error: err.Error(), Done: true})
			return nil
		}
		for _, item := range result.Results {
			view := item.Subscription
			_ = emit(contract.RefreshEvent{
				SubscriptionID: view.ID,
				Progress:       contract.Progress{Completed: completed, Total: total},
				Subscription:   &view,
				Done:           true,
			})
		}
		for _, failure := range result.Failures {
			view, _ := r.manager.GetSubscription(ctx, failure.SubscriptionID)
			_ = emit(contract.RefreshEvent{
				SubscriptionID: failure.SubscriptionID,
				Progress:       contract.Progress{Completed: completed, Total: total},
				Subscription:   &view,
				Error:          failure.Error,
				Done:           true,
			})
		}
		if len(result.Results) == 0 && len(result.Failures) == 0 {
			_ = emit(contract.RefreshEvent{Progress: contract.Progress{Completed: 0, Total: total}, Done: true})
		}
	} else {
		if strings.TrimSpace(req.SubscriptionID) == "" {
			return storage.ErrInvalid
		}
		result, err := r.manager.Refresh(ctx, req.SubscriptionID)
		if err != nil {
			view, _ := r.manager.GetSubscription(ctx, req.SubscriptionID)
			_ = emit(contract.RefreshEvent{
				SubscriptionID: req.SubscriptionID,
				Progress:       contract.Progress{Completed: 1, Total: 1},
				Subscription:   &view,
				Error:          sanitizeSubscriptionError(err),
				Done:           true,
			})
			r.service.NotifyPoolChanged()
			return nil
		}
		view := result.Subscription
		_ = emit(contract.RefreshEvent{
			SubscriptionID: req.SubscriptionID,
			Progress:       contract.Progress{Completed: 1, Total: 1},
			Subscription:   &view,
			Done:           true,
		})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.service.NotifyPoolChanged()
	return nil
}

func sanitizeSubscriptionError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if strings.Contains(message, "://") {
		return "subscription refresh failed"
	}
	return message
}
