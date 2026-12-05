package mihomo

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"

	"github.com/Technik12345/kurcl/internal/core"
	"github.com/Technik12345/kurcl/internal/node"
)

func TestStaleControllerSocketRemovedWhenDead(t *testing.T) {
	dir := t.TempDir()
	coreImpl, err := New(Config{BinaryPath: "mihomo", RuntimeDir: dir})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: coreImpl.socketPath(), Net: "unix"})
	if err != nil {
		t.Fatalf("ListenUnix() error = %v", err)
	}
	listener.SetUnlinkOnClose(false)
	_ = listener.Close()
	if _, err := os.Stat(coreImpl.socketPath()); err != nil {
		t.Fatalf("socket file missing after close: %v", err)
	}
	if err := coreImpl.checkStaleControllerSocket(); err != nil {
		t.Fatalf("checkStaleControllerSocket() error = %v", err)
	}
	if _, err := os.Stat(coreImpl.socketPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale socket not removed: %v", err)
	}
}

func TestStartWithLiveControllerSocketDoesNotUnlink(t *testing.T) {
	binary := writeVersionScript(t, "Mihomo Meta v1.19.34 linux amd64")
	dir := t.TempDir()
	coreImpl, err := New(Config{BinaryPath: binary, RuntimeDir: dir})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	listener, err := net.Listen("unix", coreImpl.socketPath())
	if err != nil {
		t.Fatalf("Listen(unix) error = %v", err)
	}
	defer listener.Close()
	n := baseVLESS(t, "A", "203.0.113.10", "/x")
	err = coreImpl.Start(context.Background(), core.RuntimeConfig{
		Nodes:    []node.Node{n},
		Listener: core.ListenerConfig{Socks5Address: "127.0.0.1:1080"},
	})
	if !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("Start(live socket) error = %v, want ErrUnavailable", err)
	}
	if _, err := os.Stat(coreImpl.socketPath()); err != nil {
		t.Fatalf("live controller socket was unlinked: %v", err)
	}
}

func TestLiveControllerSocketIsNotUnlinked(t *testing.T) {
	dir := t.TempDir()
	coreImpl, err := New(Config{BinaryPath: "mihomo", RuntimeDir: dir})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	listener, err := net.Listen("unix", coreImpl.socketPath())
	if err != nil {
		t.Fatalf("Listen(unix) error = %v", err)
	}
	defer listener.Close()
	if err := coreImpl.checkStaleControllerSocket(); !errors.Is(err, core.ErrUnavailable) {
		t.Fatalf("checkStaleControllerSocket() error = %v, want ErrUnavailable", err)
	}
	if _, err := os.Stat(coreImpl.socketPath()); err != nil {
		t.Fatalf("live socket was removed: %v", err)
	}
}
