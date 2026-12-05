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

	ownership, err := prepareSocket(socketPath, 0)
	if err != nil {
		t.Fatalf("prepareSocket: %v", err)
	}
	defer ownership.release()
	if ownership.info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %04o, want 0600", ownership.info.Mode().Perm())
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
	_, err := prepareSocket("relative.sock", 0)
	if !errors.Is(err, ErrUnsafeSocketPath) {
		t.Fatalf("error = %v, want ErrUnsafeSocketPath", err)
	}
}

func TestPrepareSocketLiveCollision(t *testing.T) {
	dir := t.TempDir()
	socketPath := filepath.Join(dir, "daemon.sock")
	ownership, err := prepareSocket(socketPath, 0)
	if err != nil {
		t.Fatalf("prepareSocket: %v", err)
	}
	listener := ownership.listener
	defer ownership.release()
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	if _, err := prepareSocket(socketPath, 0); !errors.Is(err, ErrSocketInUse) {
		t.Fatalf("second prepareSocket error = %v, want ErrSocketInUse", err)
	}
}

func TestSanitizeMessage(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		unwanted []string
		kept     []string
	}{
		{
			name:     "url with userinfo and token",
			input:    "fetch https://user:pass@example.com/sub?token=abc failed",
			unwanted: []string{"user:pass", "token=abc"},
		},
		{
			name:     "password key",
			input:    "password=hunter2 rejected",
			unwanted: []string{"hunter2"},
		},
		{
			name:     "token key",
			input:    "token: abcdef",
			unwanted: []string{"abcdef"},
		},
		{
			name:     "authorization bearer whole value",
			input:    "Authorization: Bearer super-secret-token",
			unwanted: []string{"super-secret-token", "Bearer"},
			kept:     []string{"Authorization"},
		},
		{
			name:     "proxy authorization bearer",
			input:    "Proxy-Authorization: Bearer abc.def",
			unwanted: []string{"abc.def", "Bearer"},
			kept:     []string{"Proxy-Authorization"},
		},
		{
			name:     "cookie whole value",
			input:    "Cookie: session=abc; other=def",
			unwanted: []string{"session=abc", "other=def", "abc", "def"},
			kept:     []string{"Cookie"},
		},
		{
			name:     "set-cookie whole value",
			input:    "Set-Cookie: sid=zzz; HttpOnly",
			unwanted: []string{"sid=zzz", "zzz"},
			kept:     []string{"Set-Cookie"},
		},
		{
			name:     "multiline auth header",
			input:    "request failed\nAuthorization: Bearer tok123\nretrying",
			unwanted: []string{"tok123", "Bearer"},
			kept:     []string{"request failed", "retrying"},
		},
		{
			name:     "api key equals",
			input:    "api_key=topsecret",
			unwanted: []string{"topsecret"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sanitizeMessage(tt.input)
			for _, unwanted := range tt.unwanted {
				if strings.Contains(got, unwanted) {
					t.Errorf("sanitizeMessage(%q) = %q still contains %q", tt.input, got, unwanted)
				}
			}
			for _, kept := range tt.kept {
				if !strings.Contains(got, kept) {
					t.Errorf("sanitizeMessage(%q) = %q dropped %q", tt.input, got, kept)
				}
			}
		})
	}
}

func TestSanitizeMessageKeepsBenignText(t *testing.T) {
	for _, benign := range []string{
		"connection refused",
		"bearer of good news",
		"the token bucket is full",
		"no authorization is required for loopback",
	} {
		if got := sanitizeMessage(benign); got != benign {
			t.Errorf("sanitizeMessage(%q) = %q, want unchanged", benign, got)
		}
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
