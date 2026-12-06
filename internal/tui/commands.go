package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
)

// isLogResyncError reports whether a log subscription failed because the
// requested cursor is outside the daemon's retained replay window. The client
// API has no dedicated sentinel (pkg/client does not export ErrResyncRequired),
// so the daemon's ErrResyncRequired arrives as an RPCError/status whose message
// contains "resync". This is a UI-only heuristic; the caller reacts by resetting
// the cursor to 0 and resubscribing once, not by changing protocol semantics.
func isLogResyncError(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *client.RPCError
	if errors.As(err, &rpcErr) && strings.Contains(strings.ToLower(rpcErr.Message), "resync") {
		return true
	}
	if st, ok := status.FromError(err); ok && strings.Contains(strings.ToLower(st.Message()), "resync") {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "resync")
}

func isUnimplemented(err error) bool {
	if err == nil {
		return false
	}
	st, ok := status.FromError(err)
	return ok && st.Code() == codes.Unimplemented
}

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
	if st, ok := status.FromError(err); ok {
		text := st.Code().String()
		if msg := st.Message(); msg != "" {
			text += ": " + msg
		}
		for _, detail := range st.Details() {
			if d, ok := detail.(*kurclv1.ErrorDetail); ok && d != nil {
				if d.GetTraceId() != "" {
					text += " (trace " + d.GetTraceId() + ")"
				}
				if d.GetRetryable() {
					text += " [retryable]"
				}
			}
		}
		if st.Code() == codes.Canceled {
			return "canceled"
		}
		return sanitizeLine(text)
	}
	return sanitizeLine(err.Error())
}

func loadSnapshotCmd(ctx context.Context, client Client, gen uint64) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.Snapshot(ctx)
		return snapshotMsg{gen: gen, resp: resp, err: err}
	}
}

func getNodeDetailCmd(ctx context.Context, client Client, id string) tea.Cmd {
	if id == "" {
		return nil
	}
	return func() tea.Msg {
		resp, err := client.GetNode(ctx, id)
		if err != nil {
			return nodeDetailMsg{id: id, err: err}
		}
		return nodeDetailMsg{id: id, detail: resp.GetNode()}
	}
}

func connectCmd(ctx context.Context, client Client, op uint64) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.Connect(ctx)
		return connectResultMsg{op: op, resp: resp, err: err}
	}
}

func disconnectCmd(ctx context.Context, client Client, op uint64) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.Disconnect(ctx)
		return disconnectResultMsg{op: op, resp: resp, err: err}
	}
}

func reconnectCmd(ctx context.Context, client Client, op uint64, nodeID string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.Reconnect(ctx, nodeID)
		return reconnectResultMsg{op: op, resp: resp, err: err}
	}
}

func restartCoreCmd(ctx context.Context, client Client, op uint64) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.RestartCore(ctx, true)
		return restartCoreResultMsg{op: op, resp: resp, err: err}
	}
}

func selectNodeCmd(ctx context.Context, client Client, op uint64, id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.SelectNode(ctx, id)
		return selectNodeResultMsg{op: op, resp: resp, err: err}
	}
}

func enableNodeCmd(ctx context.Context, client Client, op uint64, id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.EnableNode(ctx, id)
		return nodeUpdatedMsg{op: op, node: resp.GetNode(), err: err}
	}
}

func disableNodeCmd(ctx context.Context, client Client, op uint64, id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.DisableNode(ctx, id)
		return nodeUpdatedMsg{op: op, node: resp.GetNode(), err: err}
	}
}

func addNodeCmd(ctx context.Context, client Client, op uint64, uri string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.AddNode(ctx, uri)
		return addNodeResultMsg{op: op, resp: resp, err: err}
	}
}

func addSubscriptionCmd(ctx context.Context, client Client, op uint64, url, name string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.AddSubscription(ctx, &kurclv1.AddSubscriptionRequest{Url: url, Name: name})
		return addSubscriptionResultMsg{op: op, resp: resp, err: err}
	}
}

func removeSubscriptionCmd(ctx context.Context, client Client, op uint64, id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.RemoveSubscription(ctx, &kurclv1.RemoveSubscriptionRequest{
			SubscriptionId:  id,
			KeepManualNodes: true,
		})
		return removeSubscriptionResultMsg{op: op, resp: resp, err: err}
	}
}

func enableSubscriptionCmd(ctx context.Context, client Client, op uint64, id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.EnableSubscription(ctx, id)
		return subscriptionUpdatedMsg{op: op, sub: resp.GetSubscription(), err: err}
	}
}

func disableSubscriptionCmd(ctx context.Context, client Client, op uint64, id string) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.DisableSubscription(ctx, id)
		return subscriptionUpdatedMsg{op: op, sub: resp.GetSubscription(), err: err}
	}
}

func getConfigCmd(ctx context.Context, client Client) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.GetConfig(ctx)
		return configMsg{resp: resp, err: err}
	}
}

func reloadConfigCmd(ctx context.Context, client Client, op uint64) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.ReloadConfig(ctx, "")
		return reloadConfigResultMsg{op: op, resp: resp, err: err}
	}
}

func getCoreStatusCmd(ctx context.Context, client Client) tea.Cmd {
	return func() tea.Msg {
		resp, err := client.CoreStatus(ctx)
		return coreStatusMsg{resp: resp, err: err}
	}
}

func startTestCmd(ctx context.Context, client Client, op uint64, req *kurclv1.TestNodesRequest) tea.Cmd {
	return func() tea.Msg {
		stream, err := client.TestNodes(ctx, req)
		return testStreamReadyMsg{op: op, stream: stream, err: err}
	}
}

func recvTestEventCmd(op uint64, stream TestStream) tea.Cmd {
	return func() tea.Msg {
		ev, err := stream.Recv()
		return testEventMsg{op: op, stream: stream, event: ev, err: err}
	}
}

func startRefreshCmd(ctx context.Context, client Client, op uint64, req *kurclv1.RefreshSubscriptionsRequest) tea.Cmd {
	return func() tea.Msg {
		stream, err := client.RefreshSubscriptions(ctx, req)
		return refreshStreamReadyMsg{op: op, stream: stream, err: err}
	}
}

func recvRefreshEventCmd(op uint64, stream RefreshStream) tea.Cmd {
	return func() tea.Msg {
		ev, err := stream.Recv()
		return refreshEventMsg{op: op, stream: stream, event: ev, err: err}
	}
}

func watchEventsCmd(ctx context.Context, client Client, gen uint64, cursor *kurclv1.EventCursor) tea.Cmd {
	return func() tea.Msg {
		stream, err := client.WatchEvents(ctx, &kurclv1.WatchEventsRequest{After: cursor, MaxReplay: 100})
		return eventStreamReadyMsg{gen: gen, stream: stream, err: err}
	}
}

func recvEventCmd(gen uint64, stream EventStream) tea.Cmd {
	return func() tea.Msg {
		ev, err := stream.Recv()
		return eventMsg{gen: gen, stream: stream, event: ev, err: err}
	}
}

func watchLogsCmd(ctx context.Context, client Client, gen uint64, after uint64) tea.Cmd {
	return func() tea.Msg {
		stream, err := client.WatchLogs(ctx, &kurclv1.WatchLogsRequest{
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

func watchTrafficCmd(ctx context.Context, client Client, gen uint64) tea.Cmd {
	return func() tea.Msg {
		stream, err := client.WatchTraffic(ctx, &kurclv1.WatchTrafficRequest{
			Interval: durationProto(time.Second),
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

const healthRefreshInterval = 15 * time.Second

func refreshTickCmd() tea.Cmd {
	return tea.Tick(healthRefreshInterval, func(time.Time) tea.Msg {
		return refreshTickMsg{}
	})
}

func reconnectTickCmd(attempt int) tea.Cmd {
	return tea.Tick(reconnectDelay(attempt), func(time.Time) tea.Msg {
		return reconnectTickMsg{attempt: attempt}
	})
}

func logReconnectTickCmd(attempt int) tea.Cmd {
	return tea.Tick(reconnectDelay(attempt), func(time.Time) tea.Msg {
		return logReconnectTickMsg{attempt: attempt}
	})
}

func trafficReconnectTickCmd(attempt int) tea.Cmd {
	return tea.Tick(reconnectDelay(attempt), func(time.Time) tea.Msg {
		return trafficReconnectTickMsg{attempt: attempt}
	})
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

func durationProto(d time.Duration) *durationpb.Duration {
	return durationpb.New(d)
}
