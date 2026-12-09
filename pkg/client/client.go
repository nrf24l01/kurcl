package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	kurclconfig "github.com/nrf24l01/kurcl/internal/config"
)

// Config configures the shared RPC client.
type Config struct {
	// SocketPath defaults to $XDG_RUNTIME_DIR/kurcl/daemon.sock.
	SocketPath string
	// DialTimeout bounds the initial connection attempt.
	DialTimeout time.Duration
	// CallTimeout bounds unary calls that do not already carry a deadline.
	CallTimeout time.Duration
	// MaxRecvMsgSize bounds stream/unary response messages.
	MaxRecvMsgSize int
}

// DefaultConfig resolves the default XDG runtime socket and timeouts.
func DefaultConfig() (Config, error) {
	paths, err := kurclconfig.DefaultPaths()
	if err != nil {
		return Config{}, err
	}
	return Config{
		SocketPath:     paths.DaemonSocket,
		DialTimeout:    3 * time.Second,
		CallTimeout:    15 * time.Second,
		MaxRecvMsgSize: 16 << 20,
	}, nil
}

func (c Config) withDefaults() (Config, error) {
	if c.SocketPath == "" {
		paths, err := kurclconfig.DefaultPaths()
		if err != nil {
			return Config{}, err
		}
		c.SocketPath = paths.DaemonSocket
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = 3 * time.Second
	}
	if c.CallTimeout <= 0 {
		c.CallTimeout = 15 * time.Second
	}
	if c.MaxRecvMsgSize <= 0 {
		c.MaxRecvMsgSize = 16 << 20
	}
	return c, nil
}

// Client is a typed client for the kurcl.v1 services.
type Client struct {
	cfg  Config
	conn *grpc.ClientConn

	daemon        kurclv1.DaemonServiceClient
	nodes         kurclv1.NodeServiceClient
	subscriptions kurclv1.SubscriptionServiceClient
	core          kurclv1.CoreServiceClient
	config        kurclv1.ConfigServiceClient
	monitor       kurclv1.MonitorServiceClient
}

// New dials the daemon Unix socket. A missing or dead daemon yields an error
// wrapping ErrDaemonUnavailable.
func New(ctx context.Context, cfg Config) (*Client, error) {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx := ctx
	cancel := func() {}
	if _, ok := ctx.Deadline(); !ok {
		dialCtx, cancel = context.WithTimeout(ctx, cfg.DialTimeout)
	}
	defer cancel()

	conn, err := grpc.DialContext(dialCtx, "unix:"+cfg.SocketPath,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(cfg.MaxRecvMsgSize)),
	)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrDaemonUnavailable, cfg.SocketPath, err)
	}
	return newClient(cfg, conn), nil
}

func newClient(cfg Config, conn *grpc.ClientConn) *Client {
	return &Client{
		cfg:           cfg,
		conn:          conn,
		daemon:        kurclv1.NewDaemonServiceClient(conn),
		nodes:         kurclv1.NewNodeServiceClient(conn),
		subscriptions: kurclv1.NewSubscriptionServiceClient(conn),
		core:          kurclv1.NewCoreServiceClient(conn),
		config:        kurclv1.NewConfigServiceClient(conn),
		monitor:       kurclv1.NewMonitorServiceClient(conn),
	}
}

// SocketPath returns the connected daemon socket path.
func (c *Client) SocketPath() string { return c.cfg.SocketPath }

// Close closes the underlying gRPC connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *Client) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, c.cfg.CallTimeout)
}

func (c *Client) Status(ctx context.Context) (*kurclv1.DaemonStatus, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.daemon.GetStatus(callCtx, &kurclv1.GetStatusRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response.GetStatus(), nil
}

func (c *Client) Snapshot(ctx context.Context) (*kurclv1.GetSnapshotResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.daemon.GetSnapshot(callCtx, &kurclv1.GetSnapshotRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) Connect(ctx context.Context) (*kurclv1.ConnectResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.daemon.Connect(callCtx, &kurclv1.ConnectRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) Disconnect(ctx context.Context) (*kurclv1.DisconnectResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.daemon.Disconnect(callCtx, &kurclv1.DisconnectRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) Reconnect(ctx context.Context, nodeID string) (*kurclv1.ReconnectResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.daemon.Reconnect(callCtx, &kurclv1.ReconnectRequest{NodeId: nodeID})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) SetRoutingPolicy(ctx context.Context, req *kurclv1.SetRoutingPolicyRequest) (*kurclv1.SetRoutingPolicyResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.daemon.SetRoutingPolicy(callCtx, req)
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) ListNodes(ctx context.Context, req *kurclv1.ListNodesRequest) (*kurclv1.ListNodesResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.nodes.List(callCtx, req)
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) GetNode(ctx context.Context, id string) (*kurclv1.GetNodeResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.nodes.Get(callCtx, &kurclv1.GetNodeRequest{NodeId: id})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) AddNode(ctx context.Context, uri string) (*kurclv1.AddNodeResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.nodes.Add(callCtx, &kurclv1.AddNodeRequest{Uri: uri})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) SelectNode(ctx context.Context, id string) (*kurclv1.SelectNodeResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.nodes.Select(callCtx, &kurclv1.SelectNodeRequest{NodeId: id})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) EnableNode(ctx context.Context, id string) (*kurclv1.EnableNodeResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.nodes.Enable(callCtx, &kurclv1.EnableNodeRequest{NodeId: id})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) DisableNode(ctx context.Context, id string) (*kurclv1.DisableNodeResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.nodes.Disable(callCtx, &kurclv1.DisableNodeRequest{NodeId: id})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) TestNodes(ctx context.Context, req *kurclv1.TestNodesRequest) (Stream[*kurclv1.TestEvent], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := c.nodes.Test(streamCtx, req)
	if err != nil {
		cancel()
		return nil, wrapError(err)
	}
	return &recvStream[kurclv1.TestEvent]{inner: stream, cancel: cancel}, nil
}

// DiagnoseEndpoint opens the direct endpoint/SNI diagnostic stream. The request
// carries only a stored node ID; the daemon owns executable, address and flags.
func (c *Client) DiagnoseEndpoint(ctx context.Context, req *kurclv1.DiagnoseEndpointRequest) (Stream[*kurclv1.EndpointDiagnosticEvent], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := c.nodes.Diagnose(streamCtx, req)
	if err != nil {
		cancel()
		return nil, wrapError(err)
	}
	return &recvStream[kurclv1.EndpointDiagnosticEvent]{inner: stream, cancel: cancel}, nil
}

func (c *Client) ListSubscriptions(ctx context.Context) (*kurclv1.ListSubscriptionsResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.subscriptions.List(callCtx, &kurclv1.ListSubscriptionsRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) AddSubscription(ctx context.Context, req *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.subscriptions.Add(callCtx, req)
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) EditSubscription(ctx context.Context, req *kurclv1.EditSubscriptionRequest) (*kurclv1.EditSubscriptionResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.subscriptions.Edit(callCtx, req)
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) RemoveSubscription(ctx context.Context, req *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.subscriptions.Remove(callCtx, req)
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) EnableSubscription(ctx context.Context, id string) (*kurclv1.EnableSubscriptionResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.subscriptions.Enable(callCtx, &kurclv1.EnableSubscriptionRequest{SubscriptionId: id})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) DisableSubscription(ctx context.Context, id string) (*kurclv1.DisableSubscriptionResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.subscriptions.Disable(callCtx, &kurclv1.DisableSubscriptionRequest{SubscriptionId: id})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) RefreshSubscriptions(ctx context.Context, req *kurclv1.RefreshSubscriptionsRequest) (Stream[*kurclv1.RefreshEvent], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := c.subscriptions.Refresh(streamCtx, req)
	if err != nil {
		cancel()
		return nil, wrapError(err)
	}
	return &recvStream[kurclv1.RefreshEvent]{inner: stream, cancel: cancel}, nil
}

func (c *Client) CoreStatus(ctx context.Context) (*kurclv1.GetCoreStatusResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.core.Status(callCtx, &kurclv1.GetCoreStatusRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) CoreVersion(ctx context.Context) (*kurclv1.GetCoreVersionResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.core.Version(callCtx, &kurclv1.GetCoreVersionRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) CoreCapabilities(ctx context.Context) (*kurclv1.GetCoreCapabilitiesResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.core.Capabilities(callCtx, &kurclv1.GetCoreCapabilitiesRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) CoreDiagnostics(ctx context.Context) (*kurclv1.GetCoreDiagnosticsResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.core.GetDiagnostics(callCtx, &kurclv1.GetCoreDiagnosticsRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) RestartCore(ctx context.Context, restoreConnectivity bool) (*kurclv1.RestartCoreResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.core.Restart(callCtx, &kurclv1.RestartCoreRequest{RestoreConnectivity: restoreConnectivity})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) GetConfig(ctx context.Context) (*kurclv1.GetConfigResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.config.GetConfig(callCtx, &kurclv1.GetConfigRequest{})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

// ReloadConfig validates and applies a configuration. confirm authorises changes
// that break live connections or replace the core process.
func (c *Client) ReloadConfig(ctx context.Context, yaml string, confirm bool) (*kurclv1.ReloadConfigResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.config.Reload(callCtx, &kurclv1.ReloadConfigRequest{
		Yaml:              yaml,
		ConfirmDisruptive: confirm,
	})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

// UpdateConfig validates and persists edited settings. expectedRevision is the
// revision the editor read; the daemon rejects a mismatch.
func (c *Client) UpdateConfig(ctx context.Context, expectedRevision uint64, updates []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error) {
	callCtx, cancel := c.callContext(ctx)
	defer cancel()
	response, err := c.config.Update(callCtx, &kurclv1.UpdateConfigRequest{
		ExpectedRevision: expectedRevision,
		Updates:          updates,
	})
	if err != nil {
		return nil, wrapError(err)
	}
	return response, nil
}

func (c *Client) WatchEvents(ctx context.Context, req *kurclv1.WatchEventsRequest) (Stream[*kurclv1.Event], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := c.monitor.WatchEvents(streamCtx, req)
	if err != nil {
		cancel()
		return nil, wrapError(err)
	}
	return &recvStream[kurclv1.Event]{inner: stream, cancel: cancel}, nil
}

func (c *Client) WatchTraffic(ctx context.Context, req *kurclv1.WatchTrafficRequest) (Stream[*kurclv1.TrafficSample], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := c.monitor.WatchTraffic(streamCtx, req)
	if err != nil {
		cancel()
		return nil, wrapError(err)
	}
	return &recvStream[kurclv1.TrafficSample]{inner: stream, cancel: cancel}, nil
}

func (c *Client) WatchLogs(ctx context.Context, req *kurclv1.WatchLogsRequest) (Stream[*kurclv1.LogEntry], error) {
	if ctx == nil {
		ctx = context.Background()
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := c.monitor.WatchLogs(streamCtx, req)
	if err != nil {
		cancel()
		return nil, wrapError(err)
	}
	return &recvStream[kurclv1.LogEntry]{inner: stream, cancel: cancel}, nil
}

type recvStream[T any] struct {
	inner  grpc.ServerStreamingClient[T]
	cancel context.CancelFunc
}

func (s *recvStream[T]) Recv() (*T, error) {
	value, err := s.inner.Recv()
	if err != nil {
		return nil, wrapStreamError(err)
	}
	return value, nil
}

// Close cancels this stream's own receive context and then closes the send
// side. Canceling the derived context propagates to the server handler even
// when the caller's parent context is still alive, so a stream never lingers
// after the CLI/TUI is done with it.
func (s *recvStream[T]) Close() error {
	if s.cancel != nil {
		s.cancel()
	}
	return s.inner.CloseSend()
}
