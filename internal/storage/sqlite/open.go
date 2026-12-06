// Package sqlite implements Kurcl's persistence contracts with a pure-Go
// SQLite driver. It is the only package that knows SQL details.
package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Options controls database opening. The zero value uses safe defaults.
type Options struct {
	BusyTimeout  time.Duration
	MaxOpenConns int
}

// DB is a private SQLite store implementing storage.Store.
type DB struct {
	sql  *sql.DB
	path string
}

// Open opens (or creates) a SQLite database, ensures the parent directory is
// private, applies versioned migrations and tightens file permissions.
func Open(ctx context.Context, path string, opts Options) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("sqlite: database path must not be empty")
	}
	if opts.BusyTimeout <= 0 {
		opts.BusyTimeout = 5 * time.Second
	}
	if opts.MaxOpenConns <= 0 {
		opts.MaxOpenConns = 1
	}

	if path != ":memory:" {
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("sqlite: database path must be absolute")
		}
		if err := preparePrivateDatabase(path); err != nil {
			return nil, err
		}
	}

	dsn := buildDSN(path, opts)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open database: %w", err)
	}
	db.SetMaxOpenConns(opts.MaxOpenConns)
	db.SetMaxIdleConns(opts.MaxOpenConns)

	store := &DB{sql: db, path: path}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: ping database: %w", err)
	}
	// Ping opens the database and may create WAL/SHM. Tighten every file
	// before migrations so a crash or refused schema cannot leave secrets
	// readable.
	if err := store.enforcePrivateFiles(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.enforcePrivateFiles(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func preparePrivateDatabase(path string) error {
	dir, err := ensurePrivateDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	target := filepath.Join(dir, filepath.Base(path))
	if existing, err := os.Lstat(target); err == nil {
		if existing.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("sqlite: database path must not be a symlink")
		}
		if !existing.Mode().IsRegular() {
			return fmt.Errorf("sqlite: database path must be a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("sqlite: inspect database path: %w", err)
	} else {
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return fmt.Errorf("sqlite: create private database file: %w", err)
		}
		if err := file.Close(); err != nil {
			return fmt.Errorf("sqlite: close private database file: %w", err)
		}
	}
	if err := os.Chmod(target, 0o600); err != nil {
		return fmt.Errorf("sqlite: enforce private database file: %w", err)
	}
	return nil
}

// ensurePrivateDir creates dir if it does not exist, resolves symlinks and
// validates that an existing directory is already private. It never chmods an
// existing directory, so an absolute database path inside a shared directory
// such as /tmp or $HOME fails explicitly instead of changing that directory's
// permissions.
func ensurePrivateDir(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("sqlite: database directory must be absolute")
	}
	if filepath.Clean(dir) == string(filepath.Separator) {
		return "", fmt.Errorf("sqlite: database directory must not be the filesystem root")
	}
	info, statErr := os.Stat(dir)
	created := false
	switch {
	case statErr == nil:
		if !info.IsDir() {
			return "", fmt.Errorf("sqlite: database directory is not a directory")
		}
	case errors.Is(statErr, os.ErrNotExist):
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("sqlite: create database directory: %w", err)
		}
		created = true
	default:
		return "", fmt.Errorf("sqlite: inspect database directory: %w", statErr)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("sqlite: resolve database directory: %w", err)
	}
	resolvedInfo, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("sqlite: inspect database directory: %w", err)
	}
	if !resolvedInfo.IsDir() {
		return "", fmt.Errorf("sqlite: database directory is not a directory")
	}
	if resolvedInfo.Mode().Perm()&0o077 != 0 {
		if !created {
			return "", fmt.Errorf("sqlite: database directory %s has mode %04o and is not private; use a dedicated 0700 directory or fix its permissions", dir, resolvedInfo.Mode().Perm())
		}
		// Only tighten a directory this call just created.
		if err := os.Chmod(resolved, 0o700); err != nil {
			return "", fmt.Errorf("sqlite: enforce private database directory: %w", err)
		}
	}
	return resolved, nil
}

// Close closes the underlying database handle.
func (db *DB) Close() error {
	if db == nil || db.sql == nil {
		return nil
	}
	return db.sql.Close()
}

// SchemaVersion returns the highest applied migration version.
func (db *DB) SchemaVersion(ctx context.Context) (int, error) {
	var version int
	err := db.sql.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("sqlite: read schema version: %w", err)
	}
	return version, nil
}

func buildDSN(path string, opts Options) string {
	pragmas := []string{
		fmt.Sprintf("busy_timeout(%d)", opts.BusyTimeout.Milliseconds()),
		"foreign_keys(1)",
		"synchronous(NORMAL)",
		"secure_delete(ON)",
	}
	if path == ":memory:" {
		name := "kurcl-memory-" + randomHex(8)
		q := url.Values{}
		q.Set("mode", "memory")
		q.Set("cache", "shared")
		q.Set("_txlock", "immediate")
		for _, p := range pragmas {
			q.Add("_pragma", p)
		}
		return "file:" + name + "?" + q.Encode()
	}
	pragmas = append(pragmas, "journal_mode(WAL)")
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("_txlock", "immediate")
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (db *DB) enforcePrivateFiles() error {
	if db.path == ":memory:" {
		return nil
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		path := db.path + suffix
		if err := os.Chmod(path, 0o600); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("sqlite: enforce private database file %s: %w", filepath.Base(path), err)
		}
	}
	return nil
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
