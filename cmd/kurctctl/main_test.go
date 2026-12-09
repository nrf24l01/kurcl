package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	kurclv1 "github.com/nrf24l01/kurcl/api/gen/kurcl/v1"
	"github.com/nrf24l01/kurcl/internal/cli"
	"github.com/nrf24l01/kurcl/pkg/client"
)

// fakeAPI is a minimal pkg/client.API used only to prove command wiring. It is
// not a daemon; unstubbed calls fail loudly.
type fakeAPI struct{}

func (f *fakeAPI) Close() error { return nil }
func (f *fakeAPI) Status(context.Context) (*kurclv1.DaemonStatus, error) {
	return &kurclv1.DaemonStatus{}, nil
}
func (f *fakeAPI) Snapshot(context.Context) (*kurclv1.GetSnapshotResponse, error) {
	return &kurclv1.GetSnapshotResponse{Status: &kurclv1.DaemonStatus{}}, nil
}
func (f *fakeAPI) Connect(context.Context) (*kurclv1.ConnectResponse, error) {
	return &kurclv1.ConnectResponse{Status: &kurclv1.DaemonStatus{}}, nil
}
func (f *fakeAPI) Disconnect(context.Context) (*kurclv1.DisconnectResponse, error) {
	return &kurclv1.DisconnectResponse{Status: &kurclv1.DaemonStatus{}}, nil
}
func (f *fakeAPI) Reconnect(context.Context, string) (*kurclv1.ReconnectResponse, error) {
	return &kurclv1.ReconnectResponse{Status: &kurclv1.DaemonStatus{}}, nil
}
func (f *fakeAPI) ListNodes(context.Context, *kurclv1.ListNodesRequest) (*kurclv1.ListNodesResponse, error) {
	return &kurclv1.ListNodesResponse{}, nil
}
func (f *fakeAPI) GetNode(context.Context, string) (*kurclv1.GetNodeResponse, error) {
	return &kurclv1.GetNodeResponse{}, nil
}
func (f *fakeAPI) AddNode(context.Context, string) (*kurclv1.AddNodeResponse, error) {
	return &kurclv1.AddNodeResponse{}, nil
}
func (f *fakeAPI) SelectNode(context.Context, string) (*kurclv1.SelectNodeResponse, error) {
	return &kurclv1.SelectNodeResponse{}, nil
}
func (f *fakeAPI) EnableNode(context.Context, string) (*kurclv1.EnableNodeResponse, error) {
	return &kurclv1.EnableNodeResponse{}, nil
}
func (f *fakeAPI) DisableNode(context.Context, string) (*kurclv1.DisableNodeResponse, error) {
	return &kurclv1.DisableNodeResponse{}, nil
}
func (f *fakeAPI) TestNodes(context.Context, *kurclv1.TestNodesRequest) (client.Stream[*kurclv1.TestEvent], error) {
	return nil, errors.New("not used")
}
func (f *fakeAPI) ListSubscriptions(context.Context) (*kurclv1.ListSubscriptionsResponse, error) {
	return &kurclv1.ListSubscriptionsResponse{}, nil
}
func (f *fakeAPI) AddSubscription(context.Context, *kurclv1.AddSubscriptionRequest) (*kurclv1.AddSubscriptionResponse, error) {
	return &kurclv1.AddSubscriptionResponse{}, nil
}
func (f *fakeAPI) RemoveSubscription(context.Context, *kurclv1.RemoveSubscriptionRequest) (*kurclv1.RemoveSubscriptionResponse, error) {
	return &kurclv1.RemoveSubscriptionResponse{}, nil
}
func (f *fakeAPI) EnableSubscription(context.Context, string) (*kurclv1.EnableSubscriptionResponse, error) {
	return &kurclv1.EnableSubscriptionResponse{}, nil
}
func (f *fakeAPI) DisableSubscription(context.Context, string) (*kurclv1.DisableSubscriptionResponse, error) {
	return &kurclv1.DisableSubscriptionResponse{}, nil
}
func (f *fakeAPI) RefreshSubscriptions(context.Context, *kurclv1.RefreshSubscriptionsRequest) (client.Stream[*kurclv1.RefreshEvent], error) {
	return nil, errors.New("not used")
}
func (f *fakeAPI) CoreStatus(context.Context) (*kurclv1.GetCoreStatusResponse, error) {
	return &kurclv1.GetCoreStatusResponse{}, nil
}
func (f *fakeAPI) CoreVersion(context.Context) (*kurclv1.GetCoreVersionResponse, error) {
	return &kurclv1.GetCoreVersionResponse{}, nil
}
func (f *fakeAPI) CoreCapabilities(context.Context) (*kurclv1.GetCoreCapabilitiesResponse, error) {
	return &kurclv1.GetCoreCapabilitiesResponse{}, nil
}
func (f *fakeAPI) RestartCore(context.Context, bool) (*kurclv1.RestartCoreResponse, error) {
	return &kurclv1.RestartCoreResponse{}, nil
}
func (f *fakeAPI) GetConfig(context.Context) (*kurclv1.GetConfigResponse, error) {
	return &kurclv1.GetConfigResponse{}, nil
}
func (f *fakeAPI) UpdateConfig(context.Context, uint64, []*kurclv1.ConfigFieldUpdate) (*kurclv1.UpdateConfigResponse, error) {
	return &kurclv1.UpdateConfigResponse{}, nil
}

func (f *fakeAPI) ReloadConfig(context.Context, string, bool) (*kurclv1.ReloadConfigResponse, error) {
	return &kurclv1.ReloadConfigResponse{}, nil
}
func (f *fakeAPI) WatchEvents(context.Context, *kurclv1.WatchEventsRequest) (client.Stream[*kurclv1.Event], error) {
	return nil, errors.New("not used")
}
func (f *fakeAPI) WatchTraffic(context.Context, *kurclv1.WatchTrafficRequest) (client.Stream[*kurclv1.TrafficSample], error) {
	return nil, errors.New("not used")
}
func (f *fakeAPI) WatchLogs(context.Context, *kurclv1.WatchLogsRequest) (client.Stream[*kurclv1.LogEntry], error) {
	return nil, errors.New("not used")
}

func TestRootInstallsTUICallback(t *testing.T) {
	root := newRoot(cli.Options{Client: &fakeAPI{}})
	if root == nil {
		t.Fatal("newRoot returned nil")
	}
	tuiCmd, remaining, err := root.Find([]string{"tui"})
	if err != nil || tuiCmd == nil || len(remaining) != 0 || tuiCmd.Name() != "tui" {
		t.Fatalf("tui command not found: cmd=%v remaining=%v err=%v", tuiCmd, remaining, err)
	}
}

func TestTUICommandInvokesCallbackWithClient(t *testing.T) {
	fake := &fakeAPI{}
	var gotAPI client.API
	tuiInvoked := false
	opts := cli.Options{
		Client:  fake,
		Version: "test",
		TUI: func(_ context.Context, api client.API) error {
			tuiInvoked = true
			gotAPI = api
			return nil
		},
	}
	root := newRoot(opts)
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"tui"})
	if code := cli.Execute(context.Background(), root); code != 0 {
		t.Fatalf("exit = %d, stderr=%s", code, stderr.String())
	}
	if !tuiInvoked {
		t.Fatal("TUI callback was not invoked")
	}
	if gotAPI != fake {
		t.Fatalf("TUI received %T, want injected fake client", gotAPI)
	}
}

func TestTUICommandPropagatesCallbackError(t *testing.T) {
	root := newRoot(cli.Options{
		Client: &fakeAPI{},
		TUI: func(context.Context, client.API) error {
			return errors.New("tui exploded")
		},
	})
	var stderr bytes.Buffer
	root.SetErr(&stderr)
	root.SetArgs([]string{"tui"})
	if code := cli.Execute(context.Background(), root); code == 0 {
		t.Fatal("expected non-zero exit when TUI callback errors")
	}
	if !strings.Contains(stderr.String(), "tui exploded") {
		t.Fatalf("stderr missing callback error: %s", stderr.String())
	}
}

func TestProductionTUICallbackIsInstalled(t *testing.T) {
	// newRoot must not leave TUI nil, otherwise `kurctctl tui` would print the
	// "not available in this build" placeholder instead of launching the TUI.
	callback := newTUICallback()
	if callback == nil {
		t.Fatal("newTUICallback returned nil")
	}
	// Sanity: a nil client is a programming error the TUI reports, proving the
	// callback actually delegates to tui.Run rather than returning success.
	if err := callback(context.Background(), nil); err == nil {
		t.Fatal("production TUI callback accepted a nil client; wiring is wrong")
	}
}

func TestTUIWithoutCallbackStillReportsUnavailable(t *testing.T) {
	// internal/cli keeps the placeholder for embedders that opt out of the TUI.
	root := cli.New(cli.Options{Client: &fakeAPI{}})
	var stderr bytes.Buffer
	root.SetErr(&stderr)
	root.SetArgs([]string{"tui"})
	if code := cli.Execute(context.Background(), root); code == 0 {
		t.Fatal("expected non-zero exit when no TUI callback is configured")
	}
	if !strings.Contains(stderr.String(), "TUI") {
		t.Fatalf("stderr missing TUI diagnostic: %s", stderr.String())
	}
}

// TestBinaryNameIsKurctctl pins the required executable/command spelling. The
// client binary must be `kurctctl` (not `curclctl`); Cobra derives the command
// name, help usage and completion function names from root.Use.
func TestBinaryNameIsKurctctl(t *testing.T) {
	root := newRoot(cli.Options{Client: &fakeAPI{}, Version: "test"})
	if got := root.Name(); got != "kurctctl" {
		t.Fatalf("root command name = %q, want kurctctl", got)
	}
	if got := root.Use; got != "kurctctl" {
		t.Fatalf("root Use = %q, want kurctctl", got)
	}

	t.Run("help usage", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		root := newRoot(cli.Options{Client: &fakeAPI{}, Version: "test"})
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		root.SetArgs([]string{"--help"})
		if code := cli.Execute(context.Background(), root); code != 0 {
			t.Fatalf("help exit = %d, stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "kurctctl") {
			t.Fatalf("help usage missing kurctctl: %s", stdout.String())
		}
		if strings.Contains(stdout.String(), "curclctl") {
			t.Fatalf("help usage still mentions curclctl: %s", stdout.String())
		}
	})

	t.Run("bash completion function", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		root := newRoot(cli.Options{Client: &fakeAPI{}, Version: "test"})
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		root.SetArgs([]string{"completion", "bash"})
		if code := cli.Execute(context.Background(), root); code != 0 {
			t.Fatalf("completion exit = %d, stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "__start_kurctctl") {
			t.Fatalf("bash completion missing __start_kurctctl")
		}
		if strings.Contains(stdout.String(), "__start_curclctl") {
			t.Fatalf("bash completion still uses __start_curclctl")
		}
	})

	t.Run("version output", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		root := newRoot(cli.Options{Client: &fakeAPI{}, Version: "1.2.3"})
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		root.SetArgs([]string{"version"})
		if code := cli.Execute(context.Background(), root); code != 0 {
			t.Fatalf("version exit = %d, stderr=%s", code, stderr.String())
		}
		if !strings.HasPrefix(stdout.String(), "kurctctl 1.2.3") {
			t.Fatalf("version output = %q, want prefix 'kurctctl 1.2.3'", stdout.String())
		}
	})
}
