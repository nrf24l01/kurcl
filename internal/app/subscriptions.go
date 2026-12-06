package app

import (
	"context"
	"errors"
	"strings"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/daemon"
	"github.com/Technik12345/kurcl/internal/node"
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
		Enabled:         req.Enabled,
		FetchMode:       req.FetchMode,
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

// EditSubscription applies a revision-checked update. It never logs or returns
// the raw URL; an unchanged URL retains the server-side secret.
func (r *Runtime) EditSubscription(ctx context.Context, req contract.EditSubscriptionRequest) (subscription.SubscriptionView, error) {
	view, err := r.manager.EditSubscription(ctx, req.SubscriptionID, subscription.EditRequest{
		ExpectedRevision: req.ExpectedRevision,
		Name:             req.Name,
		URL:              req.URL,
		ReplaceURL:       req.ReplaceURL,
		Enabled:          req.Enabled,
		RefreshInterval:  req.RefreshInterval,
		FetchMode:        req.FetchMode,
	})
	if err != nil {
		return subscription.SubscriptionView{}, err
	}
	r.service.NotifyPoolChanged()
	return view, nil
}

// RemoveSubscription removes a source and notifies the daemon. Manual nodes
// remain per TASK pool semantics. It reports the actual post-removal impact on
// the active node (not a pre-removal guess): a node still referenced by a
// manual import or an enabled source remains; otherwise it is invalidated.
func (r *Runtime) RemoveSubscription(ctx context.Context, id string, keepManual bool) (contract.RemoveSubscriptionResult, error) {
	activeID := ""
	if status, statusErr := r.service.Status(ctx); statusErr == nil && status.Selection != nil {
		activeID = string(status.Selection.NodeID)
	}
	result, err := r.manager.RemoveSubscription(ctx, id, keepManual)
	if err != nil {
		return contract.RemoveSubscriptionResult{}, err
	}
	affected := false
	known := true
	if activeID != "" {
		record, getErr := r.store.GetNode(ctx, node.ID(activeID))
		switch {
		case getErr == nil:
			// InPool is the effective membership after the removal: manual or at
			// least one enabled source. A disabled remaining source does not keep
			// the node in the pool, so the active node is invalidated.
			affected = !record.InPool
		case errors.Is(getErr, storage.ErrNotFound):
			affected = true
		default:
			known = false
		}
	}
	r.service.NotifyPoolChanged()
	return contract.RemoveSubscriptionResult{
		Removed:               result.Removed,
		RemovedNodes:          uint32(result.RemovedNodes),
		ActiveNodeAffected:    affected,
		ActiveNodeImpactKnown: known,
		ActiveNodeID:          activeID,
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

// RefreshSubscriptions streams real progress. Per-source result events are
// progress-only (Done=false); the stream always ends with one Done event whose
// operation carries the terminal SUCCEEDED/FAILED/CANCELED state and the real
// completed/total count. Partial failures report the actual completed count, not
// a fabricated 100%.
func (r *Runtime) RefreshSubscriptions(ctx context.Context, req contract.RefreshRequest, emit func(contract.RefreshEvent) error) error {
	if !req.All && strings.TrimSpace(req.SubscriptionID) == "" {
		// Validate before creating an operation: an invalid request must not
		// leave an ACCEPTED entry that is never emitted or completed.
		return storage.ErrInvalid
	}
	entities := []string{req.SubscriptionID}
	if req.All {
		entities = []string{"all"}
	}
	operation := r.beginAppOperation(daemon.OperationRefresh, entities, req.OperationID)
	emitOp := func(event contract.RefreshEvent, op daemon.Operation) error {
		copied := operationFromDaemon(op)
		event.Operation = &copied
		return emit(event)
	}

	if req.All {
		views, err := r.manager.ListSubscriptions(ctx)
		if err != nil {
			state := daemon.OperationFailed
			if ctx.Err() != nil {
				state = daemon.OperationCanceled
			}
			final := r.updateAppOperation(operation.ID, state, daemon.Progress{}, core.Reason{Message: err.Error()})
			_ = emitOp(contract.RefreshEvent{Error: err.Error(), Done: true}, final)
			return err
		}
		var total uint32
		for _, view := range views {
			if view.Enabled {
				total++
			}
		}
		operation = r.updateAppOperation(operation.ID, daemon.OperationAccepted, daemon.Progress{Total: total}, core.Reason{})
		if emitErr := emitOp(contract.RefreshEvent{Progress: contract.Progress{Total: total}}, operation); emitErr != nil {
			r.updateAppOperation(operation.ID, daemon.OperationCanceled, daemon.Progress{Total: total}, core.Reason{Message: emitErr.Error()})
			return emitErr
		}
		operation = r.updateAppOperation(operation.ID, daemon.OperationRunning, daemon.Progress{Total: total}, core.Reason{})

		var completed uint32
		result, refreshErr := r.manager.RefreshAll(ctx, func(progress subscription.RefreshProgress) {
			completed = uint32(progress.Completed)
			operation = r.updateAppOperation(operation.ID, daemon.OperationRunning,
				daemon.Progress{Completed: completed, Total: uint32(progress.Total)}, core.Reason{})
			_ = emitOp(contract.RefreshEvent{
				SubscriptionID: progress.SubscriptionID,
				Progress:       contract.Progress{Completed: uint32(progress.Completed), Total: uint32(progress.Total)},
			}, operation)
		})

		state := daemon.OperationSucceeded
		aggregateErr := ""
		finalReason := core.Reason{Code: core.ReasonNone}
		switch {
		case refreshErr != nil && ctx.Err() != nil:
			state = daemon.OperationCanceled
			aggregateErr = ctx.Err().Error()
			finalReason = core.Reason{Message: aggregateErr}
		case refreshErr != nil:
			state = daemon.OperationFailed
			aggregateErr = refreshErr.Error()
			finalReason = core.Reason{Message: aggregateErr}
		case len(result.Failures) > 0:
			state = daemon.OperationFailed
			aggregateErr = result.Failures[0].Error
			finalReason = core.Reason{Message: aggregateErr}
		}

		for _, item := range result.Results {
			view := item.Subscription
			_ = emitOp(contract.RefreshEvent{
				SubscriptionID: view.ID,
				Progress:       contract.Progress{Completed: completed, Total: total},
				Subscription:   &view,
			}, operation)
		}
		for _, failure := range result.Failures {
			view, _ := r.manager.GetSubscription(ctx, failure.SubscriptionID)
			_ = emitOp(contract.RefreshEvent{
				SubscriptionID: failure.SubscriptionID,
				Progress:       contract.Progress{Completed: completed, Total: total},
				Subscription:   &view,
				Error:          failure.Error,
			}, operation)
		}

		final := r.updateAppOperation(operation.ID, state, daemon.Progress{Completed: completed, Total: total}, finalReason)
		_ = emitOp(contract.RefreshEvent{
			Progress: contract.Progress{Completed: completed, Total: total},
			Error:    aggregateErr,
			Done:     true,
		}, final)
	} else {
		operation = r.updateAppOperation(operation.ID, daemon.OperationAccepted, daemon.Progress{Total: 1}, core.Reason{})
		if emitErr := emitOp(contract.RefreshEvent{SubscriptionID: req.SubscriptionID, Progress: contract.Progress{Total: 1}}, operation); emitErr != nil {
			r.updateAppOperation(operation.ID, daemon.OperationCanceled, daemon.Progress{Total: 1}, core.Reason{Message: emitErr.Error()})
			return emitErr
		}
		operation = r.updateAppOperation(operation.ID, daemon.OperationRunning, daemon.Progress{Total: 1}, core.Reason{})
		result, err := r.manager.Refresh(ctx, req.SubscriptionID)
		if err != nil {
			view, _ := r.manager.GetSubscription(ctx, req.SubscriptionID)
			state := daemon.OperationFailed
			message := sanitizeSubscriptionError(err)
			if ctx.Err() != nil {
				state = daemon.OperationCanceled
				message = ctx.Err().Error()
			}
			final := r.updateAppOperation(operation.ID, state,
				daemon.Progress{Completed: 1, Total: 1}, core.Reason{Message: message})
			_ = emitOp(contract.RefreshEvent{
				SubscriptionID: req.SubscriptionID,
				Progress:       contract.Progress{Completed: 1, Total: 1},
				Subscription:   &view,
				Error:          message,
				Done:           true,
			}, final)
			r.service.NotifyPoolChanged()
			return nil
		}
		view := result.Subscription
		operation = r.updateAppOperation(operation.ID, daemon.OperationSucceeded, daemon.Progress{Completed: 1, Total: 1}, core.Reason{Code: core.ReasonNone})
		_ = emitOp(contract.RefreshEvent{
			SubscriptionID: req.SubscriptionID,
			Progress:       contract.Progress{Completed: 1, Total: 1},
			Subscription:   &view,
			Done:           true,
		}, operation)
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
