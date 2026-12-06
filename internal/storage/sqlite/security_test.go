package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

func TestOpenRejectsSharedParentWithoutChmod(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	if _, err := Open(context.Background(), filepath.Join(parent, "state.db"), Options{}); err == nil {
		t.Fatalf("Open(shared parent) error = nil, want rejection")
	}
	info, err := os.Stat(parent)
	if err != nil {
		t.Fatalf("Stat(parent) error = %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("shared parent mode = %o, want unchanged 755", info.Mode().Perm())
	}
}

func TestOpenCreatesMissingPrivateParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "kurcl", "state.db")
	db, err := Open(context.Background(), path, Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("created dir mode = %o, want 700", info.Mode().Perm())
	}
}

func TestOpenRequiresAbsolutePath(t *testing.T) {
	if _, err := Open(context.Background(), "state.db", Options{}); err == nil {
		t.Fatalf("Open(relative) error = nil, want rejection")
	}
}

func TestOpenRejectsSymlinkDatabase(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	target := filepath.Join(dir, "real.db")
	file, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	_ = file.Close()
	link := filepath.Join(dir, "state.db")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if _, err := Open(context.Background(), link, Options{}); err == nil {
		t.Fatalf("Open(symlink) error = nil, want rejection")
	}
}

func TestOpenTightensExistingDatabaseBeforeSchemaChecks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	path := filepath.Join(dir, "state.db")
	db, err := Open(context.Background(), path, Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if _, err := db.sql.ExecContext(context.Background(),
		`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`,
		LatestSchemaVersion+1, "future.sql", "2026-12-05T00:00:00Z"); err != nil {
		t.Fatalf("insert future migration error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	if _, err := Open(context.Background(), path, Options{}); err == nil {
		t.Fatalf("Open(newer schema) error = nil")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("database mode = %o, want 600 even when migration is refused", info.Mode().Perm())
	}
}

func TestOpenCreatesPrivateWALFiles(t *testing.T) {
	db, path := openTestDB(t)
	ctx := context.Background()
	sub := testSubscription("sub", "Sub", "https://provider.example/sub")
	if _, err := db.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		if err != nil {
			if os.IsNotExist(err) && suffix != "" {
				continue
			}
			t.Fatalf("Stat(%s) error = %v", path+suffix, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("%s mode = %o, want 600", filepath.Base(path)+suffix, got)
		}
	}
}

func TestHealthInProgressIsIndependentOfLastCompleted(t *testing.T) {
	db, path := openTestDB(t)
	ctx := context.Background()
	n := testNode(t, "Health", "198.51.100.30", "11111111-2222-3333-4444-404040404040")
	if _, err := db.AddManualNode(ctx, n); err != nil {
		t.Fatalf("AddManualNode() error = %v", err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	completed := storage.HealthRecord{
		NodeID: n.ID, CheckType: "vpn_connect", State: "HEALTHY", At: now,
		Duration: 100 * time.Millisecond, Latency: 80 * time.Millisecond, HasLatency: true,
		StatusCode: 204, Target: "https://www.gstatic.com/generate_204",
	}
	if err := db.RecordHealth(ctx, completed); err != nil {
		t.Fatalf("RecordHealth(completed) error = %v", err)
	}
	inProgress := completed
	inProgress.State = "UNKNOWN"
	inProgress.InProgress = true
	inProgress.At = now.Add(time.Second)
	inProgress.HasLatency = false
	inProgress.Latency = 0
	if err := db.RecordHealth(ctx, inProgress); err != nil {
		t.Fatalf("RecordHealth(in-progress) error = %v", err)
	}

	records, err := db.ListHealth(ctx, n.ID)
	if err != nil {
		t.Fatalf("ListHealth() error = %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("ListHealth() = %+v, want completed and in-progress", records)
	}
	var sawCompleted, sawInProgress bool
	for _, record := range records {
		if record.InProgress {
			sawInProgress = true
			if record.State != "UNKNOWN" {
				t.Fatalf("in-progress state = %q", record.State)
			}
		} else {
			sawCompleted = true
			if record.State != "HEALTHY" || !record.HasLatency {
				t.Fatalf("completed record overwritten: %+v", record)
			}
		}
	}
	if !sawCompleted || !sawInProgress {
		t.Fatalf("records = %+v", records)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	reopened, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	defer reopened.Close()
	records, err = reopened.ListHealth(ctx, n.ID)
	if err != nil {
		t.Fatalf("ListHealth(reopen) error = %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("ListHealth(reopen) = %+v, want persisted in-progress state", records)
	}

	failed := completed
	failed.State = "UNHEALTHY"
	failed.At = now.Add(2 * time.Second)
	failed.HasLatency = false
	failed.Latency = 0
	failed.ErrorCategory = "timeout"
	if err := reopened.RecordHealth(ctx, failed); err != nil {
		t.Fatalf("RecordHealth(failed) error = %v", err)
	}
	records, err = reopened.ListHealth(ctx, n.ID)
	if err != nil {
		t.Fatalf("ListHealth(final) error = %v", err)
	}
	if len(records) != 1 || records[0].InProgress || records[0].State != "UNHEALTHY" {
		t.Fatalf("ListHealth(final) = %+v, want completed failure and cleared in-progress", records)
	}
}

func TestSetLastSelectedNodeRequiresPoolMember(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	if err := db.SetLastSelectedNode(ctx, node.ID("does-not-exist")); err == nil {
		t.Fatalf("SetLastSelectedNode(unknown) error = nil")
	}
	n := testNode(t, "Node", "198.51.100.31", "11111111-2222-3333-4444-505050505050")
	if _, err := db.AddManualNode(ctx, n); err != nil {
		t.Fatalf("AddManualNode() error = %v", err)
	}
	if err := db.SetNodeEnabled(ctx, n.ID, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	if err := db.SetLastSelectedNode(ctx, n.ID); err == nil {
		t.Fatalf("SetLastSelectedNode(disabled) error = nil")
	}
	if err := db.SetNodeEnabled(ctx, n.ID, true); err != nil {
		t.Fatalf("SetNodeEnabled(true) error = %v", err)
	}
	if err := db.SetLastSelectedNode(ctx, n.ID); err != nil {
		t.Fatalf("SetLastSelectedNode(pool) error = %v", err)
	}
}
