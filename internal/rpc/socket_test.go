package rpc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareSocketCreatesPrivateDirAndSocket(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "runtime", "kurcl")
	socketPath := filepath.Join(dir, "daemon.sock")

	listener, info, err := prepareSocket(socketPath, 0)
	if err != nil {
		t.Fatalf("prepareSocket: %v", err)
	}
	defer listener.Close()
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %04o, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("runtime dir = %v, %v", dirInfo, err)
	}
}

func TestClearStaleSocketErrors(t *testing.T) {
	if err := clearStaleSocket(filepath.Join(t.TempDir(), "absent.sock"), 0); err != nil {
		t.Fatalf("absent socket: %v", err)
	}
}

func TestPrepareSocketRejectsRelativePath(t *testing.T) {
	_, _, err := prepareSocket("relative.sock", 0)
	if !errors.Is(err, ErrUnsafeSocketPath) {
		t.Fatalf("error = %v, want ErrUnsafeSocketPath", err)
	}
}

func TestPrepareSocketLiveCollision(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "daemon.sock")
	listener, _, err := prepareSocket(socketPath, 0)
	if err != nil {
		t.Fatalf("prepareSocket: %v", err)
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(socketPath)
	}()
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	_, _, err = prepareSocket(socketPath, 0)
	if !errors.Is(err, ErrSocketInUse) {
		t.Fatalf("second prepareSocket error = %v, want ErrSocketInUse", err)
	}
}

func TestSanitizeMessage(t *testing.T) {
	tests := []struct {
		input    string
		unwanted []string
	}{
		{"fetch https://user:pass@example.com/sub?token=abc failed", []string{"user:pass", "token=abc"}},
		{"password=hunter2 rejected", []string{"hunter2"}},
		{"token: abcdef", []string{"abcdef"}},
	}
	for _, tt := range tests {
		got := sanitizeMessage(tt.input)
		for _, unwanted := range tt.unwanted {
			if strings.Contains(got, unwanted) {
				t.Errorf("sanitizeMessage(%q) = %q still contains %q", tt.input, got, unwanted)
			}
		}
	}
	if got := sanitizeMessage("connection refused"); got != "connection refused" {
		t.Errorf("benign message changed: %q", got)
	}
}

func TestClassifyError(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", context.Canceled), "Canceled"},
		{fmt.Errorf("x: %w", context.DeadlineExceeded), "DeadlineExceeded"},
		{fmt.Errorf("x: %w", ErrUnsafeSocketPath), "Internal"},
	}
	for _, tt := range tests {
		code, _, _ := classifyError(tt.err)
		if code.String() != tt.want {
			t.Errorf("classifyError(%v) = %v, want %v", tt.err, code, tt.want)
		}
	}
}
