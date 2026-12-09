package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/tui/pages"
	"github.com/nrf24l01/kurcl/pkg/client"
	"google.golang.org/protobuf/types/known/durationpb"
)

// Every RPC happens inside a tea.Cmd. Update never blocks on the network.

func loadSnapshotCmd(ctx context.Context, c Client, req, epoch uint64) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.Snapshot(ctx)
		return snapshotMsg{req: req, epoch: epoch, resp: resp, err: err}
	}
}

func getNodeDetailCmd(ctx context.Context, c Client, id string, rev, epoch uint64) tea.Cmd {
	if id == "" {
		return nil
	}
	return func() tea.Msg {
		resp, err := c.GetNode(ctx, id)
		if err != nil {
			return detailMsg{id: id, rev: rev, epoch: epoch, err: err}
		}
		return detailMsg{id: id, rev: rev, epoch: epoch, detail: resp.GetNode()}
	}
}

func getConfigCmd(ctx context.Context, c Client) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.GetConfig(ctx)
		return configMsg{resp: resp, err: err}
	}
}

func connectCmd(ctx context.Context, c Client) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.Connect(ctx)
		return connectResultMsg{resp: resp, err: err}
	}
}

func disconnectCmd(ctx context.Context, c Client) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.Disconnect(ctx)
		return disconnectResultMsg{resp: resp, err: err}
	}
}

func reconnectCmd(ctx context.Context, c Client, nodeID string) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.Reconnect(ctx, nodeID)
		return reconnectResultMsg{resp: resp, err: err}
	}
}

func restartCoreCmd(ctx context.Context, c Client) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.RestartCore(ctx, true)
		return restartCoreResultMsg{resp: resp, err: err}
	}
}

func selectNodeCmd(ctx context.Context, c Client, id string) tea.Cmd {
	return func() tea.Msg {
		_, err := c.SelectNode(ctx, id)
		return selectNodeResultMsg{nodeID: id, err: err}
	}
}

func reloadConfigCmd(ctx context.Context, c Client, confirm bool) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.ReloadConfig(ctx, "", confirm)
		return reloadConfigResultMsg{resp: resp, err: err}
	}
}

// applyRoutingPolicyCmd calls the optional typed routing API. It is never
// invoked when the client does not implement it; the dialog shows an explicit
// unavailable refusal instead.
func applyRoutingPolicyCmd(ctx context.Context, c Client, id uint64, req *kurclv1.SetRoutingPolicyRequest) tea.Cmd {
	return func() tea.Msg {
		api, ok := c.(client.RoutingAPI)
		if !ok {
			return routingApplyMsg{id: id, err: errRoutingUnsupported}
		}
		resp, err := api.SetRoutingPolicy(ctx, req)
		return routingApplyMsg{id: id, resp: resp, err: err}
	}
}

func addNodeCmd(ctx context.Context, c Client, key, uri string) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.AddNode(ctx, uri)
		return mutationMsg{MutationResult: pages.MutationResult{
			Key: key, Kind: "node.add", EntityID: resp.GetNode().GetId(), Err: err,
		}}
	}
}

func setNodeEnabledCmd(ctx context.Context, c Client, key, id string, enabled bool) tea.Cmd {
	return func() tea.Msg {
		if enabled {
			_, err := c.EnableNode(ctx, id)
			return mutationMsg{MutationResult: pages.MutationResult{
				Key: key, Kind: "node.enable", EntityID: id, Err: err,
			}}
		}
		_, err := c.DisableNode(ctx, id)
		return mutationMsg{MutationResult: pages.MutationResult{
			Key: key, Kind: "node.disable", EntityID: id, Err: err,
		}}
	}
}

func addSubscriptionCmd(ctx context.Context, c Client, key string, req pages.AddSubscription) tea.Cmd {
	return func() tea.Msg {
		r := &kurclv1.AddSubscriptionRequest{
			Url:       req.URL,
			Name:      req.Name,
			Enabled:   &req.Enabled,
			FetchMode: req.FetchMode,
		}
		// Wire the real per-source interval only when the form supplied one.
		// Root never invents a fixed interval.
		if req.RefreshInterval > 0 {
			r.RefreshInterval = durationpb.New(req.RefreshInterval)
		}
		resp, err := c.AddSubscription(ctx, r)
		msg := pages.MutationResult{Key: key, Kind: "subscription.add", Err: err}
		if err == nil {
			msg.EntityID = resp.GetSubscription().GetId()
			msg.Message = fmt.Sprintf("imported %d nodes", resp.GetImportedNodes())
		}
		return mutationMsg{MutationResult: msg}
	}
}

func editSubscriptionCmd(ctx context.Context, c Client, key string, req pages.EditSubscription) tea.Cmd {
	return func() tea.Msg {
		ext, ok := pages.AsExtended(c)
		if !ok {
			return mutationMsg{MutationResult: pages.MutationResult{
				Key: key, Kind: "subscription.edit", EntityID: req.ID,
				Err: errors.New("daemon does not support subscription edit"),
			}}
		}
		r := &kurclv1.EditSubscriptionRequest{
			SubscriptionId:   req.ID,
			ExpectedRevision: req.ExpectedRevision,
			ReplaceUrl:       req.ReplaceURL,
		}
		if req.Name != nil {
			r.Name = req.Name
		}
		if req.Enabled != nil {
			r.Enabled = req.Enabled
		}
		if req.RefreshInterval != nil {
			r.RefreshInterval = durationpb.New(*req.RefreshInterval)
		}
		if req.FetchMode != nil {
			r.FetchMode = req.FetchMode
		}
		if req.ReplaceURL && req.URL != nil {
			r.Url = req.URL
		}
		resp, err := ext.EditSubscription(ctx, r)
		msg := pages.MutationResult{Key: key, Kind: "subscription.edit", EntityID: req.ID, Err: err}
		if err == nil {
			msg.EntityID = resp.GetSubscription().GetId()
		}
		return mutationMsg{MutationResult: msg}
	}
}

func removeSubscriptionCmd(ctx context.Context, c Client, key, id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.RemoveSubscription(ctx, &kurclv1.RemoveSubscriptionRequest{
			SubscriptionId:  id,
			KeepManualNodes: true,
		})
		msg := pages.MutationResult{Key: key, Kind: "subscription.remove", EntityID: id, Err: err}
		if err == nil {
			msg.Message = fmt.Sprintf("removed %d nodes", resp.GetRemovedNodes())
		}
		return mutationMsg{MutationResult: msg}
	}
}

func setSubscriptionEnabledCmd(ctx context.Context, c Client, key, id string, enabled bool) tea.Cmd {
	return func() tea.Msg {
		if enabled {
			_, err := c.EnableSubscription(ctx, id)
			return mutationMsg{MutationResult: pages.MutationResult{
				Key: key, Kind: "subscription.enable", EntityID: id, Err: err,
			}}
		}
		_, err := c.DisableSubscription(ctx, id)
		return mutationMsg{MutationResult: pages.MutationResult{
			Key: key, Kind: "subscription.disable", EntityID: id, Err: err,
		}}
	}
}

// startTestCmd opens a test stream. The operation ID is client-supplied so root
// can correlate accepted/running/completed events even before the first event.
func startTestCmd(ctx context.Context, c Client, op string, nodeIDs []string, all bool) tea.Cmd {
	return func() tea.Msg {
		req := &kurclv1.TestNodesRequest{OperationId: op}
		if all || len(nodeIDs) == 0 {
			req.Target = &kurclv1.TestNodesRequest_All{All: true}
		} else {
			req.Target = &kurclv1.TestNodesRequest_NodeId{NodeId: nodeIDs[0]}
		}
		stream, err := c.TestNodes(ctx, req)
		return testStreamReadyMsg{op: op, stream: stream, err: err}
	}
}

func recvTestEventCmd(op string, stream TestStream) tea.Cmd {
	return func() tea.Msg {
		ev, err := stream.Recv()
		return testEventMsg{op: op, stream: stream, event: ev, err: err}
	}
}

func startRefreshCmd(ctx context.Context, c Client, op string, ids []string, all bool) tea.Cmd {
	return func() tea.Msg {
		req := &kurclv1.RefreshSubscriptionsRequest{OperationId: op}
		if all || len(ids) == 0 {
			req.Target = &kurclv1.RefreshSubscriptionsRequest_All{All: true}
		} else {
			req.Target = &kurclv1.RefreshSubscriptionsRequest_SubscriptionId{SubscriptionId: ids[0]}
		}
		stream, err := c.RefreshSubscriptions(ctx, req)
		return refreshStreamReadyMsg{op: op, stream: stream, err: err}
	}
}

func recvRefreshEventCmd(op string, stream RefreshStream) tea.Cmd {
	return func() tea.Msg {
		ev, err := stream.Recv()
		return refreshEventMsg{op: op, stream: stream, event: ev, err: err}
	}
}

func watchEventsCmd(ctx context.Context, c Client, gen uint64, cursor *kurclv1.EventCursor) tea.Cmd {
	return func() tea.Msg {
		stream, err := c.WatchEvents(ctx, &kurclv1.WatchEventsRequest{After: cursor, MaxReplay: 100})
		return eventStreamReadyMsg{gen: gen, stream: stream, err: err}
	}
}

func recvEventCmd(gen uint64, stream EventStream) tea.Cmd {
	return func() tea.Msg {
		ev, err := stream.Recv()
		return eventMsg{gen: gen, stream: stream, event: ev, err: err}
	}
}

func watchLogsCmd(ctx context.Context, c Client, gen uint64, after uint64) tea.Cmd {
	return func() tea.Msg {
		stream, err := c.WatchLogs(ctx, &kurclv1.WatchLogsRequest{
			After:       &kurclv1.EventCursor{Sequence: after},
			Follow:      true,
			BufferLines: maxLogEntries,
		})
		return logStreamReadyMsg{gen: gen, stream: stream, err: err}
	}
}

func recvLogCmd(gen uint64, stream LogStream) tea.Cmd {
	return func() tea.Msg {
		entry, err := stream.Recv()
		return logEntryMsg{gen: gen, stream: stream, entry: entry, err: err}
	}
}

func watchTrafficCmd(ctx context.Context, c Client, gen uint64) tea.Cmd {
	return func() tea.Msg {
		stream, err := c.WatchTraffic(ctx, &kurclv1.WatchTrafficRequest{
			Interval: durationpb.New(time.Second),
		})
		return trafficStreamReadyMsg{gen: gen, stream: stream, err: err}
	}
}

func recvTrafficCmd(gen uint64, stream TrafficStream) tea.Cmd {
	return func() tea.Msg {
		sample, err := stream.Recv()
		return trafficSampleMsg{gen: gen, stream: stream, sample: sample, err: err}
	}
}

func reconnectTickCmd(attempt int) tea.Cmd {
	return tea.Tick(reconnectDelay(attempt), func(time.Time) tea.Msg {
		return reconnectTickMsg{attempt: attempt}
	})
}

func streamRetryCmd(which string, attempt int) tea.Cmd {
	return tea.Tick(reconnectDelay(attempt), func(time.Time) tea.Msg {
		return streamRetryMsg{which: which, attempt: attempt}
	})
}

func clockTickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return clockTickMsg{} })
}

func toastExpireCmd(seq uint64) tea.Cmd {
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg { return toastExpireMsg{seq: seq} })
}

// isResyncError reports a typed cursor/resync failure from the shared client.
// It never parses human-readable messages.
func isResyncError(err error) bool {
	return client.IsResyncRequired(err)
}

func reconnectDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := time.Second << min(attempt-1, 4)
	if d > 15*time.Second {
		d = 15 * time.Second
	}
	return d
}

// rpcErrorText returns a redacted, single-line display error. It never includes
// credentials; daemon messages are already redacted, but sanitization is
// applied again at render time.
func rpcErrorText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline exceeded"
	}
	if client.IsResyncRequired(err) {
		return "state changed; resynchronising"
	}
	var rpcErr *client.RPCError
	if errors.As(err, &rpcErr) && rpcErr.Message != "" {
		return rpcErr.Message
	}
	return err.Error()
}

// openSettingsEditorCmd is unused; root pushes the modal directly.

// saveSettingCmd calls the typed config.Update RPC with a single field update.
func saveSettingCmd(ctx context.Context, c Client, req settingsSaveRequest) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.UpdateConfig(ctx, req.revision, []*kurclv1.ConfigFieldUpdate{
			{Key: req.key, Value: req.value},
		})
		return settingsSavedMsg{id: req.id, resp: resp, err: err}
	}
}
