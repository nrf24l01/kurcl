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

// socketOwnership is the exclusive, locked ownership of a daemon Unix socket.
//
// The sibling lock file is held with an exclusive flock for the whole server
// lifetime. That serializes the entire probe -> unlink -> listen sequence so
// two daemons can never both start and one can never delete the other's live
// socket. The socket is unlinked only by release, only while the lock is held,
// and only when os.SameFile confirms the path still refers to the socket this
// ownership created.
type socketOwnership struct {
	path     string
	lock     *os.File
	listener *net.UnixListener
	info     os.FileInfo
}

// prepareSocket creates the private runtime directory, acquires exclusive
// ownership of the socket lock and returns the listening socket. It never
// unlinks a live socket, a regular file or a symlink.
func prepareSocket(path string, probeTimeout time.Duration) (*socketOwnership, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: empty socket path", ErrUnsafeSocketPath)
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%w: socket path must be absolute: %s", ErrUnsafeSocketPath, path)
	}
	if probeTimeout <= 0 {
		probeTimeout = 300 * time.Millisecond
	}
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}

	// Hold the lock across probe/unlink/listen. Any other daemon using this
	// runtime directory fails here instead of racing on the socket path.
	lock, err := acquireSocketLock(lockPathFor(path))
	if err != nil {
		return nil, err
	}

	if err := clearStaleSocket(path, probeTimeout); err != nil {
		releaseLock(lock)
		return nil, err
	}

	listener, err := net.Listen("unix", path)
	if err != nil {
		releaseLock(lock)
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	unixListener, ok := listener.(*net.UnixListener)
	if !ok {
		_ = listener.Close()
		releaseLock(lock)
		return nil, fmt.Errorf("rpc: unexpected listener type %T for %s", listener, path)
	}
	// Disable Go's unconditional unlink-on-close immediately. Otherwise closing
	// the listener deletes whatever is at path, which defeats the SameFile guard
	// and lets a replacement socket be removed on shutdown.
	unixListener.SetUnlinkOnClose(false)

	// Record the socket we just created so error-path cleanup is SameFile-guarded
	// (not merely owner-checked) and cannot remove a same-uid replacement.
	createdInfo, statErr := os.Lstat(path)
	if statErr != nil {
		_ = unixListener.Close()
		releaseLock(lock)
		return nil, fmt.Errorf("inspect created socket %s: %w", path, statErr)
	}

	if err := os.Chmod(path, 0o600); err != nil {
		_ = unixListener.Close()
		removeIfOwned(path, createdInfo)
		releaseLock(lock)
		return nil, fmt.Errorf("set socket permissions: %w", err)
	}
	info, err := verifySocket(path)
	if err != nil {
		_ = unixListener.Close()
		removeIfOwned(path, createdInfo)
		releaseLock(lock)
		return nil, err
	}
	return &socketOwnership{path: path, lock: lock, listener: unixListener, info: info}, nil
}

// release closes the listener, removes the socket only if it is still the one
// this ownership created, and finally releases the lock. The lock is held
// through removal so a new daemon cannot bind between unlink and unlock.
func (o *socketOwnership) release() {
	if o == nil {
		return
	}
	if o.listener != nil {
		// Unlink-on-close is disabled, so this does not touch the path.
		_ = o.listener.Close()
		o.listener = nil
	}
	removeOwnedSocket(o.path, o.info)
	if o.lock != nil {
		releaseLock(o.lock)
		o.lock = nil
	}
}

func lockPathFor(socketPath string) string {
	return socketPath + ".lock"
}

func acquireSocketLock(lockPath string) (*os.File, error) {
	// Reject a symlink at the lock path before opening. The runtime dir is
	// already forced 0700 and current-uid-owned, so only the same uid could plant
	// one; this is defense-in-depth. O_NOFOLLOW then closes the Lstat->open race.
	if existing, lstatErr := os.Lstat(lockPath); lstatErr == nil {
		if existing.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: lock path is a symlink: %s", ErrUnsafeSocketPath, lockPath)
		}
		if !existing.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: lock path is not a regular file: %s", ErrUnsafeSocketPath, lockPath)
		}
		if err := requireCurrentOwner(existing, lockPath); err != nil {
			return nil, err
		}
	} else if !errors.Is(lstatErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect socket lock %s: %w", lockPath, lstatErr)
	}

	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open socket lock %s: %w", lockPath, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("stat lock %s: %w", lockPath, err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("%w: lock is not a regular file: %s", ErrUnsafeSocketPath, lockPath)
	}
	if err := requireCurrentOwner(info, lockPath); err != nil {
		_ = file.Close()
		return nil, err
	}
	// 0600 is created by O_CREATE; tighten a pre-existing wider file. Never widen.
	if info.Mode().Perm() != 0o600 {
		if chmodErr := file.Chmod(0o600); chmodErr != nil {
			_ = file.Close()
			return nil, fmt.Errorf("secure socket lock %s: %w", lockPath, chmodErr)
		}
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: lock held: %s", ErrSocketInUse, lockPath)
		}
		return nil, fmt.Errorf("lock socket %s: %w", lockPath, err)
	}
	return file, nil
}

func releaseLock(file *os.File) {
	if file == nil {
		return
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	_ = file.Close()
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

// clearStaleSocket removes a stale socket. It is only called while holding the
// ownership lock, so no cooperating daemon can race between the probe and the
// unlink.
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
		// Re-validate identity immediately before unlinking so a foreign
		// replacement is never removed even if it appeared after the probe.
		current, statErr := os.Lstat(path)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("reinspect socket %s: %w", path, statErr)
		}
		if current.Mode()&os.ModeSocket == 0 || !os.SameFile(info, current) {
			return fmt.Errorf("%w: socket changed during stale probe: %s", ErrUnsafeSocketPath, path)
		}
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

// removeIfOwned removes a socket the current process just created, but only when
// it is still the same socket file (os.SameFile) as recorded, a same-owned Unix
// socket. Used only on prepare error paths while the ownership lock is held, so
// a non-cooperating same-uid replacement at the path is never removed.
func removeIfOwned(path string, original os.FileInfo) {
	if original == nil {
		return
	}
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSocket == 0 {
		return
	}
	if err := requireCurrentOwner(info, path); err != nil {
		return
	}
	if !os.SameFile(original, info) {
		return
	}
	_ = os.Remove(path)
}

// removeOwnedSocket removes path only when it is still the same socket file as
// original and remains a same-owned Unix socket. The caller must hold the
// ownership lock.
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
	if err := requireCurrentOwner(current, path); err != nil {
		return
	}
	if !os.SameFile(original, current) {
		return
	}
	_ = os.Remove(path)
}
