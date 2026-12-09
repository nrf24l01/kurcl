package contract_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nrf24l01/kurcl/internal/core"
	"github.com/nrf24l01/kurcl/internal/rpc/contract"
	"github.com/nrf24l01/kurcl/internal/subscription"
)

// minimalDaemon is a compile-time template for the Stage 4 composition root.
// It deliberately implements every required method with neutral values so the
// contract stays implementable and does not drift into gRPC or adapter types.
type minimalDaemon struct{}

var (
	_ contract.Daemon        = (*minimalDaemon)(nil)
	_ contract.Nodes         = (*minimalDaemon)(nil)
	_ contract.Subscriptions = (*minimalDaemon)(nil)
	_ contract.Core          = (*minimalDaemon)(nil)
	_ contract.Config        = (*minimalDaemon)(nil)
	_ contract.Monitor       = (*minimalDaemon)(nil)
)

func (d *minimalDaemon) Status(context.Context) (contract.Status, error) {
	return contract.Status{State: contract.DaemonIdle}, nil
}

func (d *minimalDaemon) Snapshot(context.Context) (contract.Snapshot, error) {
	return contract.Snapshot{Status: contract.Status{State: contract.DaemonIdle}}, nil
}

func (d *minimalDaemon) Connect(context.Context) (contract.Status, error) {
	return contract.Status{State: contract.DaemonConnecting}, nil
}

func (d *minimalDaemon) Disconnect(context.Context) (contract.Status, error) {
	return contract.Status{State: contract.DaemonIdle}, nil
}

func (d *minimalDaemon) Reconnect(context.Context, string) (contract.Status, error) {
	return contract.Status{State: contract.DaemonConnecting}, nil
}

func (d *minimalDaemon) ListNodes(context.Context, contract.ListNodesOptions) ([]contract.Node, error) {
	return nil, nil
}

func (d *minimalDaemon) GetNode(context.Context, string) (contract.Node, error) {
	return contract.Node{}, contract.ErrUnsupported
}

func (d *minimalDaemon) AddNode(context.Context, string) (contract.Node, bool, error) {
	return contract.Node{}, false, contract.ErrUnsupported
}

func (d *minimalDaemon) SelectNode(context.Context, string) (contract.Status, error) {
	return contract.Status{}, contract.ErrUnsupported
}

func (d *minimalDaemon) EnableNode(context.Context, string) (contract.Node, error) {
	return contract.Node{}, contract.ErrUnsupported
}

func (d *minimalDaemon) DisableNode(context.Context, string) (contract.Node, error) {
	return contract.Node{}, contract.ErrUnsupported
}

func (d *minimalDaemon) TestNodes(context.Context, contract.TestRequest, func(contract.TestEvent) error) error {
	return contract.ErrUnsupported
}

func (d *minimalDaemon) ListSubscriptions(context.Context) ([]subscription.SubscriptionView, error) {
	return nil, nil
}

func (d *minimalDaemon) AddSubscription(context.Context, contract.AddSubscriptionRequest) (subscription.SubscriptionView, uint32, error) {
	return subscription.SubscriptionView{}, 0, contract.ErrUnsupported
}

func (d *minimalDaemon) EditSubscription(context.Context, contract.EditSubscriptionRequest) (subscription.SubscriptionView, error) {
	return subscription.SubscriptionView{}, contract.ErrUnsupported
}

func (d *minimalDaemon) RemoveSubscription(context.Context, string, bool) (contract.RemoveSubscriptionResult, error) {
	return contract.RemoveSubscriptionResult{}, contract.ErrUnsupported
}

func (d *minimalDaemon) EnableSubscription(context.Context, string) (subscription.SubscriptionView, error) {
	return subscription.SubscriptionView{}, contract.ErrUnsupported
}

func (d *minimalDaemon) DisableSubscription(context.Context, string) (subscription.SubscriptionView, error) {
	return subscription.SubscriptionView{}, contract.ErrUnsupported
}

func (d *minimalDaemon) RefreshSubscriptions(context.Context, contract.RefreshRequest, func(contract.RefreshEvent) error) error {
	return contract.ErrUnsupported
}

func (d *minimalDaemon) GetCoreStatus(context.Context) (core.Status, core.Capabilities, error) {
	return core.Status{}, core.Capabilities{}, nil
}

func (d *minimalDaemon) GetCoreVersion(context.Context) (string, string, error) {
	return "fake", "0", nil
}

func (d *minimalDaemon) GetCoreCapabilities(context.Context) (string, string, core.Capabilities, error) {
	return "fake", "0", core.Capabilities{}, nil
}

func (d *minimalDaemon) GetCoreDiagnostics(context.Context) (core.Diagnostics, error) {
	return core.Diagnostics{CoreID: "fake"}, nil
}

func (d *minimalDaemon) RestartCore(context.Context, bool) (core.Status, contract.Status, error) {
	return core.Status{}, contract.Status{State: contract.DaemonIdle}, nil
}

func (d *minimalDaemon) GetConfig(context.Context) (contract.ConfigView, error) {
	return contract.ConfigView{}, nil
}

func (d *minimalDaemon) UpdateConfig(context.Context, uint64, []contract.ConfigUpdate) (contract.ConfigUpdateResult, error) {
	return contract.ConfigUpdateResult{}, nil
}

func (d *minimalDaemon) ReloadConfig(context.Context, string, bool) (contract.ReloadResult, error) {
	return contract.ReloadResult{Applied: true}, nil
}

func (d *minimalDaemon) MonitorCapabilities(context.Context) (contract.MonitorCapabilities, error) {
	return contract.MonitorCapabilities{}, nil
}

func (d *minimalDaemon) WatchEvents(context.Context, contract.EventCursor, uint32) (<-chan contract.Event, error) {
	ch := make(chan contract.Event)
	close(ch)
	return ch, nil
}

func (d *minimalDaemon) WatchTraffic(context.Context, time.Duration) (<-chan core.TrafficSample, error) {
	return nil, contract.ErrUnsupported
}

func (d *minimalDaemon) WatchLogs(context.Context, contract.EventCursor, core.LogLevel, string, bool, uint32) (<-chan contract.LogRecord, error) {
	return nil, contract.ErrUnsupported
}

func TestMinimalDaemonSatisfiesDependencies(t *testing.T) {
	d := &minimalDaemon{}
	deps := contract.Dependencies{
		Daemon:        d,
		Nodes:         d,
		Subscriptions: d,
		Core:          d,
		Config:        d,
		Monitor:       d,
	}
	if err := deps.Validate(); err != nil {
		t.Fatalf("Dependencies.Validate: %v", err)
	}
}

func TestDependenciesValidateRequiresEverySurface(t *testing.T) {
	d := &minimalDaemon{}
	tests := []struct {
		name string
		deps contract.Dependencies
	}{
		{"daemon", contract.Dependencies{Nodes: d, Subscriptions: d, Core: d, Config: d, Monitor: d}},
		{"nodes", contract.Dependencies{Daemon: d, Subscriptions: d, Core: d, Config: d, Monitor: d}},
		{"subscriptions", contract.Dependencies{Daemon: d, Nodes: d, Core: d, Config: d, Monitor: d}},
		{"core", contract.Dependencies{Daemon: d, Nodes: d, Subscriptions: d, Config: d, Monitor: d}},
		{"config", contract.Dependencies{Daemon: d, Nodes: d, Subscriptions: d, Core: d, Monitor: d}},
		{"monitor", contract.Dependencies{Daemon: d, Nodes: d, Subscriptions: d, Core: d, Config: d}},
	}
	for _, tt := range tests {
		if err := tt.deps.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, want error", tt.name)
		}
	}
}

func TestErrUnsupportedIsDistinct(t *testing.T) {
	if errors.Is(contract.ErrUnsupported, context.Canceled) {
		t.Fatal("ErrUnsupported must not alias unrelated errors")
	}
}
