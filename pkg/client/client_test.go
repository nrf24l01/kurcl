package client_test

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"

	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
	"github.com/Technik12345/kurcl/pkg/client"
)

func TestDefaultConfigUsesXDGRuntime(t *testing.T) {
	runtimeDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")

	cfg, err := client.DefaultConfig()
	if err != nil {
		t.Fatalf("DefaultConfig: %v", err)
	}
	want := filepath.Join(runtimeDir, "kurcl", "daemon.sock")
	if cfg.SocketPath != want {
		t.Fatalf("SocketPath = %q, want %q", cfg.SocketPath, want)
	}
	if cfg.DialTimeout <= 0 || cfg.CallTimeout <= 0 || cfg.MaxRecvMsgSize <= 0 {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
}

func TestNewMissingDaemonIsDaemonUnavailable(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "missing.sock")
	_, err := client.New(context.Background(), client.Config{
		SocketPath:  socketPath,
		DialTimeout: 300 * time.Millisecond,
	})
	if !client.IsDaemonUnavailable(err) {
		t.Fatalf("New error = %v, want ErrDaemonUnavailable", err)
	}
}

func TestNewRespectsCancelledContext(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.New(ctx, client.Config{SocketPath: filepath.Join(dir, "missing.sock")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("New error = %v, want context.Canceled", err)
	}
}

func TestCallTimeoutIsBounded(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "slow.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := grpc.NewServer()
	kurclv1.RegisterDaemonServiceServer(server, slowDaemon{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	cl, err := client.New(context.Background(), client.Config{
		SocketPath:  socketPath,
		DialTimeout: time.Second,
		CallTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	defer cl.Close()

	started := time.Now()
	_, err = cl.Status(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Status error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("call was not bounded: %v", elapsed)
	}
}

func TestCallerDeadlineWins(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "slow.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := grpc.NewServer()
	kurclv1.RegisterDaemonServiceServer(server, slowDaemon{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	cl, err := client.New(context.Background(), client.Config{
		SocketPath:  socketPath,
		DialTimeout: time.Second,
		CallTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	defer cl.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = cl.Status(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Status error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("caller deadline was ignored: %v", elapsed)
	}
}

type slowDaemon struct {
	kurclv1.UnimplementedDaemonServiceServer
}

func (slowDaemon) GetStatus(ctx context.Context, _ *kurclv1.GetStatusRequest) (*kurclv1.GetStatusResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(2 * time.Second):
		return &kurclv1.GetStatusResponse{}, nil
	}
}
