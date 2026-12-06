package rpc

import (
	"context"
	"time"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/internal/rpc/contract"
)

type subscriptionServer struct {
	kurclv1.UnimplementedSubscriptionServiceServer
	deps contract.Dependencies
}

func (s *subscriptionServer) List(ctx context.Context, _ *kurclv1.ListSubscriptionsRequest) (*kurclv1.ListSubscriptionsResponse, error) {
	views, err := s.deps.Subscriptions.ListSubscriptions(ctx)
	if err != nil {
		return nil, statusError(ctx, "SubscriptionService.List", err)
	}
	response := &kurclv1.ListSubscriptionsResponse{Subscriptions: make([]*kurclv1.Subscription, 0, len(views))}
	for _, view := range views {
		response.Subscriptions = append(response.Subscriptions, subscriptionToProto(view))
	}
	return response, nil
}

func (s *subscriptionServer) Add(ctx context.Context, req *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error) {
	if req.GetUrl() == "" {
		return nil, invalidArgument(ctx, "SubscriptionService.Add", "url is required")
	}
	var interval time.Duration
	if req.GetRefreshInterval() != nil {
		interval = req.GetRefreshInterval().AsDuration()
	}
	view, imported, err := s.deps.Subscriptions.AddSubscription(ctx, contract.AddSubscriptionRequest{
		URL:             req.GetUrl(),
		Name:            req.GetName(),
		RefreshInterval: interval,
		Enabled:         req.Enabled,
		FetchMode:       req.GetFetchMode(),
	})
	if err != nil {
		return nil, statusError(ctx, "SubscriptionService.Add", err)
	}
	return &kurclv1.AddSubscriptionResponse{
		Subscription:  subscriptionToProto(view),
		ImportedNodes: imported,
	}, nil
}

func (s *subscriptionServer) Edit(ctx context.Context, req *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error) {
	if req.GetSubscriptionId() == "" {
		return nil, invalidArgument(ctx, "SubscriptionService.Edit", "subscription_id is required")
	}
	if req.GetExpectedRevision() == 0 {
		return nil, invalidArgument(ctx, "SubscriptionService.Edit", "expected_revision is required")
	}
	var interval *time.Duration
	if req.RefreshInterval != nil {
		value := req.GetRefreshInterval().AsDuration()
		interval = &value
	}
	view, err := s.deps.Subscriptions.EditSubscription(ctx, contract.EditSubscriptionRequest{
		SubscriptionID:   req.GetSubscriptionId(),
		ExpectedRevision: req.GetExpectedRevision(),
		Name:             req.Name,
		Enabled:          req.Enabled,
		RefreshInterval:  interval,
		FetchMode:        req.FetchMode,
		URL:              req.Url,
		ReplaceURL:       req.GetReplaceUrl(),
	})
	if err != nil {
		return nil, statusError(ctx, "SubscriptionService.Edit", err)
	}
	return &kurclv1.EditSubscriptionResponse{Subscription: subscriptionToProto(view)}, nil
}

func (s *subscriptionServer) Remove(ctx context.Context, req *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error) {
	if req.GetSubscriptionId() == "" {
		return nil, invalidArgument(ctx, "SubscriptionService.Remove", "subscription_id is required")
	}
	result, err := s.deps.Subscriptions.RemoveSubscription(ctx, req.GetSubscriptionId(), req.GetKeepManualNodes())
	if err != nil {
		return nil, statusError(ctx, "SubscriptionService.Remove", err)
	}
	return &kurclv1.RemoveSubscriptionResponse{
		Removed:               result.Removed,
		RemovedNodes:          result.RemovedNodes,
		ActiveNodeAffected:    result.ActiveNodeAffected,
		ActiveNodeId:          result.ActiveNodeID,
		ActiveNodeImpactKnown: result.ActiveNodeImpactKnown,
	}, nil
}

func (s *subscriptionServer) Enable(ctx context.Context, req *kurclv1.EnableSubscriptionRequest) (*kurclv1.EnableSubscriptionResponse, error) {
	if req.GetSubscriptionId() == "" {
		return nil, invalidArgument(ctx, "SubscriptionService.Enable", "subscription_id is required")
	}
	view, err := s.deps.Subscriptions.EnableSubscription(ctx, req.GetSubscriptionId())
	if err != nil {
		return nil, statusError(ctx, "SubscriptionService.Enable", err)
	}
	return &kurclv1.EnableSubscriptionResponse{Subscription: subscriptionToProto(view)}, nil
}

func (s *subscriptionServer) Disable(ctx context.Context, req *kurclv1.DisableSubscriptionRequest) (*kurclv1.DisableSubscriptionResponse, error) {
	if req.GetSubscriptionId() == "" {
		return nil, invalidArgument(ctx, "SubscriptionService.Disable", "subscription_id is required")
	}
	view, err := s.deps.Subscriptions.DisableSubscription(ctx, req.GetSubscriptionId())
	if err != nil {
		return nil, statusError(ctx, "SubscriptionService.Disable", err)
	}
	return &kurclv1.DisableSubscriptionResponse{Subscription: subscriptionToProto(view)}, nil
}

func (s *subscriptionServer) Refresh(req *kurclv1.RefreshSubscriptionsRequest, stream kurclv1.SubscriptionService_RefreshServer) error {
	ctx := stream.Context()
	if req.GetSubscriptionId() == "" && !req.GetAll() {
		return invalidArgument(ctx, "SubscriptionService.Refresh", "one of subscription_id or all is required")
	}
	request := contract.RefreshRequest{SubscriptionID: req.GetSubscriptionId(), All: req.GetAll(), OperationID: req.GetOperationId()}
	var lastProgress contract.Progress
	done := false
	emit := func(event contract.RefreshEvent) error {
		if event.Progress.Completed > lastProgress.Completed || event.Progress.Total > lastProgress.Total {
			lastProgress = event.Progress
		}
		if event.Done {
			done = true
		}
		return stream.Send(refreshEventToProto(event))
	}
	if err := s.deps.Subscriptions.RefreshSubscriptions(ctx, request, emit); err != nil {
		return statusError(ctx, "SubscriptionService.Refresh", err)
	}
	if !done {
		return emit(contract.RefreshEvent{Progress: lastProgress, Done: true})
	}
	return nil
}
