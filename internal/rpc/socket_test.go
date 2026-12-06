package rpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

	// R-4: the lock file must be a private, current-uid regular file.
	lockInfo, err := os.Lstat(lockPathFor(socketPath))
	if err != nil {
		t.Fatalf("lstat lock file: %v", err)
	}
	if !lockInfo.Mode().IsRegular() {
		t.Fatalf("lock is not a regular file: %v", lockInfo.Mode())
	}
	if lockInfo.Mode().Perm() != 0o600 {
		t.Fatalf("lock mode = %04o, want 0600", lockInfo.Mode().Perm())
	}
	if stat, ok := lockInfo.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
		t.Fatalf("lock uid = %d, want %d", stat.Uid, os.Getuid())
	}
}

func TestAcquireSocketLockRejectsSymlinkAndNonRegular(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	t.Run("symlink", func(t *testing.T) {
		target := filepath.Join(dir, "target")
		if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
			t.Fatalf("write target: %v", err)
		}
		lockPath := filepath.Join(dir, "daemon.sock.lock")
		if err := os.Symlink(target, lockPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, err := acquireSocketLock(lockPath); !errors.Is(err, ErrUnsafeSocketPath) {
			t.Fatalf("acquireSocketLock error = %v, want ErrUnsafeSocketPath", err)
		}
		if _, err := os.Lstat(lockPath); err != nil {
			t.Fatalf("symlink lock was removed: %v", err)
		}
	})

	t.Run("directory", func(t *testing.T) {
		lockPath := filepath.Join(dir, "dir.lock")
		if err := os.Mkdir(lockPath, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if _, err := acquireSocketLock(lockPath); !errors.Is(err, ErrUnsafeSocketPath) {
			t.Fatalf("acquireSocketLock error = %v, want ErrUnsafeSocketPath", err)
		}
	})
}

func TestAcquireSocketLockTightensMode(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	lockPath := filepath.Join(dir, "daemon.sock.lock")
	if err := os.WriteFile(lockPath, nil, 0o644); err != nil {
		t.Fatalf("seed wide lock: %v", err)
	}
	file, err := acquireSocketLock(lockPath)
	if err != nil {
		t.Fatalf("acquireSocketLock: %v", err)
	}
	defer releaseLock(file)
	info, err := os.Lstat(lockPath)
	if err != nil {
		t.Fatalf("lstat lock: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("lock mode = %04o, want tightened 0600", info.Mode().Perm())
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
		{
			name:     "authorization bearer no separator",
			input:    "Authorization Bearer spaced-token-value",
			unwanted: []string{"spaced-token-value", "Bearer"},
			kept:     []string{"Authorization"},
		},
		{
			name:     "proxy authorization basic no separator",
			input:    "Proxy-Authorization Basic dXNlcjpwYXNz",
			unwanted: []string{"dXNlcjpwYXNz", "Basic"},
			kept:     []string{"Proxy-Authorization"},
		},
		{
			name:     "cookie boundary keeps suffix text",
			input:    "Cookie: sid=abc; theme=dark, then retrying",
			unwanted: []string{"sid=abc", "theme=dark", "abc", "dark"},
			kept:     []string{"Cookie"},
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

// TestRemoveIfOwnedRequiresSameFile proves error-path cleanup never removes a
// same-uid replacement socket: it only unlinks the exact inode it recorded.
func TestRemoveIfOwnedRequiresSameFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	path := filepath.Join(dir, "daemon.sock")

	original, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen original: %v", err)
	}
	if ul, ok := original.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	originalInfo, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat original: %v", err)
	}

	// Replace the path with a different socket at the same path.
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove original: %v", err)
	}
	replacement, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen replacement: %v", err)
	}
	if ul, ok := replacement.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	t.Cleanup(func() {
		_ = original.Close()
		_ = replacement.Close()
		_ = os.Remove(path)
	})

	// Cleanup for the original must not remove the replacement.
	removeIfOwned(path, originalInfo)
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("replacement socket was removed: %v", err)
	}

	// Cleanup with the replacement's own recorded info does remove it.
	replacementInfo, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat replacement: %v", err)
	}
	removeIfOwned(path, replacementInfo)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("matching socket not removed: %v", err)
	}
}
