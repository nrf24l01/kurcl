package rpc

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

var (
	// ErrSocketInUse means another live process owns the daemon socket.
	ErrSocketInUse = errors.New("rpc: daemon socket is already in use")
	// ErrUnsafeSocketPath means the path is not a private, owned Unix socket
	// and must not be unlinked automatically.
	ErrUnsafeSocketPath = errors.New("rpc: unsafe daemon socket path")
	// ErrSocketProbeFailed means liveness could not be determined. The socket
	// is deliberately left in place.
	ErrSocketProbeFailed = errors.New("rpc: could not determine daemon socket liveness")
)

// prepareSocket creates the private runtime directory and returns a listening
// Unix socket. It never unlinks a live socket, a regular file or a symlink.
func prepareSocket(path string, probeTimeout time.Duration) (net.Listener, os.FileInfo, error) {
	if path == "" {
		return nil, nil, fmt.Errorf("%w: empty socket path", ErrUnsafeSocketPath)
	}
	if !filepath.IsAbs(path) {
		return nil, nil, fmt.Errorf("%w: socket path must be absolute: %s", ErrUnsafeSocketPath, path)
	}
	if probeTimeout <= 0 {
		probeTimeout = 300 * time.Millisecond
	}
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, nil, err
	}
	if err := clearStaleSocket(path, probeTimeout); err != nil {
		return nil, nil, err
	}

	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		_ = os.Remove(path)
		return nil, nil, fmt.Errorf("set socket permissions: %w", err)
	}
	info, err := verifySocket(path)
	if err != nil {
		_ = listener.Close()
		_ = os.Remove(path)
		return nil, nil, err
	}
	return listener, info, nil
}

func ensurePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
			return fmt.Errorf("create runtime directory %s: %w", dir, mkErr)
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return fmt.Errorf("inspect runtime directory %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: runtime directory is a symlink: %s", ErrUnsafeSocketPath, dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: runtime path is not a directory: %s", ErrUnsafeSocketPath, dir)
	}
	if err := requireCurrentOwner(info, dir); err != nil {
		return err
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("secure runtime directory %s: %w", dir, err)
		}
	}
	info, err = os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("reinspect runtime directory %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return fmt.Errorf("%w: runtime directory is not private: %s", ErrUnsafeSocketPath, dir)
	}
	return requireCurrentOwner(info, dir)
}

func clearStaleSocket(path string, probeTimeout time.Duration) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect socket %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: socket path is a symlink: %s", ErrUnsafeSocketPath, path)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: path exists and is not a Unix socket: %s", ErrUnsafeSocketPath, path)
	}
	if err := requireCurrentOwner(info, path); err != nil {
		return err
	}

	conn, dialErr := net.DialTimeout("unix", path, probeTimeout)
	if dialErr == nil {
		_ = conn.Close()
		return fmt.Errorf("%w: %s", ErrSocketInUse, path)
	}
	if errors.Is(dialErr, syscall.ECONNREFUSED) || errors.Is(dialErr, syscall.ENOENT) {
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			return fmt.Errorf("remove stale socket %s: %w", path, removeErr)
		}
		return nil
	}
	return fmt.Errorf("%w: %s: %v", ErrSocketProbeFailed, path, dialErr)
}

func verifySocket(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("inspect created socket %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: created socket is a symlink: %s", ErrUnsafeSocketPath, path)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("%w: created path is not a Unix socket: %s", ErrUnsafeSocketPath, path)
	}
	if info.Mode().Perm() != 0o600 {
		return nil, fmt.Errorf("%w: socket permissions are %04o, want 0600", ErrUnsafeSocketPath, info.Mode().Perm())
	}
	if err := requireCurrentOwner(info, path); err != nil {
		return nil, err
	}
	return info, nil
}

func requireCurrentOwner(info os.FileInfo, path string) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%w: %s is owned by uid %d, current uid is %d",
			ErrUnsafeSocketPath, path, stat.Uid, os.Getuid())
	}
	return nil
}

func removeOwnedSocket(path string, original os.FileInfo) {
	if original == nil {
		return
	}
	current, err := os.Lstat(path)
	if err != nil {
		return
	}
	if current.Mode()&os.ModeSocket == 0 {
		return
	}
	if !os.SameFile(original, current) {
		return
	}
	_ = os.Remove(path)
}
