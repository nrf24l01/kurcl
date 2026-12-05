package rpc_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/rpc"
	"github.com/Technik12345/kurcl/internal/rpc/rpctest"
	"github.com/Technik12345/kurcl/pkg/client"
)

func startServer(t *testing.T, socketPath string, fake *rpctest.Fake) *rpc.Server {
	t.Helper()
	server, err := rpc.New(rpc.Config{
		SocketPath:   socketPath,
		Dependencies: fake.Dependencies(),
	})
	if err != nil {
		t.Fatalf("rpc.New: %v", err)
	}
	if err := server.Start(); err != nil {
		t.Fatalf("server.Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Stop(ctx)
	})
	return server
}

func startClient(t *testing.T, socketPath string) *client.Client {
	t.Helper()
	cl, err := client.New(context.Background(), client.Config{
		SocketPath:  socketPath,
		DialTimeout: 2 * time.Second,
		CallTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func TestServerSocketPrivacyLiveCollisionAndCleanup(t *testing.T) {
	base := t.TempDir()
	runtimeDir := filepath.Join(base, "runtime")
	if err := os.Mkdir(runtimeDir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	socketPath := filepath.Join(runtimeDir, "daemon.sock")

	fake := rpctest.New()
	first := startServer(t, socketPath, fake)
	cl := startClient(t, socketPath)

	dirInfo, err := os.Stat(runtimeDir)
	if err != nil {
		t.Fatalf("stat runtime dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("runtime dir mode = %04o, want 0700", got)
	}
	socketInfo, err := os.Lstat(socketPath)
	if err != nil {
		t.Fatalf("lstat socket: %v", err)
	}
	if socketInfo.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket path is not a Unix socket: %v", socketInfo.Mode())
	}
	if got := socketInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("socket mode = %04o, want 0600", got)
	}

	second, err := rpc.New(rpc.Config{SocketPath: socketPath, Dependencies: rpctest.New().Dependencies()})
	if err != nil {
		t.Fatalf("rpc.New second: %v", err)
	}
	if err := second.Start(); !errors.Is(err, rpc.ErrSocketInUse) {
		t.Fatalf("second Start error = %v, want ErrSocketInUse", err)
	}
	if _, err := cl.Status(context.Background()); err != nil {
		t.Fatalf("first server stopped serving after collision: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := first.Stop(ctx); err != nil {
		t.Fatalf("first Stop: %v", err)
	}
	if _, err := os.Lstat(socketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket still exists after Stop: %v", err)
	}
	if err := second.Start(); err != nil {
		t.Fatalf("second Start after first stopped: %v", err)
	}
	if err := second.Stop(ctx); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestServerRemovesOnlyStaleSocket(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	socketPath := filepath.Join(dir, "daemon.sock")

	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen stale socket: %v", err)
	}
	if unixListener, ok := listener.(*net.UnixListener); ok {
		unixListener.SetUnlinkOnClose(false)
	}
	if err := listener.Close(); err != nil {
		t.Fatalf("close stale listener: %v", err)
	}
	if _, err := os.Lstat(socketPath); err != nil {
		t.Fatalf("stale socket missing: %v", err)
	}

	startServer(t, socketPath, rpctest.New())
	if _, err := os.Lstat(socketPath); err != nil {
		t.Fatalf("server did not replace stale socket: %v", err)
	}
}

func TestServerRefusesSymlinkAndRegularFile(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target")
		if err := os.WriteFile(target, []byte("not a socket"), 0o600); err != nil {
			t.Fatalf("write target: %v", err)
		}
		socketPath := filepath.Join(dir, "daemon.sock")
		if err := os.Symlink(target, socketPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		server, err := rpc.New(rpc.Config{SocketPath: socketPath, Dependencies: rpctest.New().Dependencies()})
		if err != nil {
			t.Fatalf("rpc.New: %v", err)
		}
		if err := server.Start(); !errors.Is(err, rpc.ErrUnsafeSocketPath) {
			t.Fatalf("Start error = %v, want ErrUnsafeSocketPath", err)
		}
		if _, err := os.Lstat(target); err != nil {
			t.Fatalf("symlink target was removed: %v", err)
		}
		if _, err := os.Lstat(socketPath); err != nil {
			t.Fatalf("symlink itself was removed: %v", err)
		}
	})

	t.Run("regular file", func(t *testing.T) {
		dir := t.TempDir()
		socketPath := filepath.Join(dir, "daemon.sock")
		if err := os.WriteFile(socketPath, []byte("keep me"), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}
		server, err := rpc.New(rpc.Config{SocketPath: socketPath, Dependencies: rpctest.New().Dependencies()})
		if err != nil {
			t.Fatalf("rpc.New: %v", err)
		}
		if err := server.Start(); !errors.Is(err, rpc.ErrUnsafeSocketPath) {
			t.Fatalf("Start error = %v, want ErrUnsafeSocketPath", err)
		}
		data, err := os.ReadFile(socketPath)
		if err != nil || string(data) != "keep me" {
			t.Fatalf("regular file changed: data=%q err=%v", data, err)
		}
	})
}

func TestServerRefusesSymlinkRuntimeDirectory(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	server, err := rpc.New(rpc.Config{SocketPath: filepath.Join(linkDir, "daemon.sock"), Dependencies: rpctest.New().Dependencies()})
	if err != nil {
		t.Fatalf("rpc.New: %v", err)
	}
	if err := server.Start(); !errors.Is(err, rpc.ErrUnsafeSocketPath) {
		t.Fatalf("Start error = %v, want ErrUnsafeSocketPath", err)
	}
}
