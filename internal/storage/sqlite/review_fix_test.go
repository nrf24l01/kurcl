package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
	"github.com/Technik12345/kurcl/migrations"
)

// P1-4: a pre-0004 database must be backfilled so a legacy fallback "not
// needed" row is NOT_NEEDED, a failed row keeps a typed failure code, and a
// genuinely healthy row becomes PASS without inventing an expected status.
func TestLegacyHealthRowsAreBackfilledOnUpgrade(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	path := filepath.Join(dir, "legacy.db")
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	if err := raw.PingContext(ctx); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if _, err := raw.ExecContext(ctx, `CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for _, name := range []string{"0001_initial.sql", "0002_health.sql", "0003_health_in_progress.sql"} {
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err := raw.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("exec %s: %v", name, err)
		}
		version := 0
		if _, err := fmt.Sscanf(name, "%d_", &version); err != nil {
			t.Fatalf("parse version from %s: %v", name, err)
		}
		if _, err := raw.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`,
			version, name, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatalf("record migration %s: %v", name, err)
		}
	}

	// Insert a legacy node and legacy health rows before 0004/0005 exist.
	conn, err := json.Marshal(node.Connection{Protocol: node.ProtocolVLESS, Server: "a.example", Port: 443})
	if err != nil {
		t.Fatalf("marshal node: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := raw.ExecContext(ctx, `INSERT INTO nodes
		(id, name, enabled, manual, imported_from, connection_json, created_at, updated_at)
		VALUES(?, ?, 1, 0, 'subscription', ?, ?, ?)`,
		"n1", "N1", conn, now, now); err != nil {
		t.Fatalf("insert legacy node: %v", err)
	}
	legacy := []struct {
		check, state, category, target, reason string
		latency                                int64
	}{
		{"fallback_connect", "UNKNOWN", "", "https://cp.cloudflare.com/generate_204", "not_run: primary connectivity succeeded", 0},
		{"vpn_connect", "UNHEALTHY", "timeout", "https://www.gstatic.com/generate_204", "vpn_connect=timeout", 0},
		{"ping", "HEALTHY", "", "https://www.gstatic.com/generate_204", "", int64(24 * time.Millisecond)},
	}
	for _, row := range legacy {
		if _, err := raw.ExecContext(ctx, `INSERT INTO health_results
			(node_id, check_type, state, at, duration_ns, latency_ns, status_code, error_category, target,
			 in_progress, samples_total, samples_failed, failure_reason)
			VALUES(?, ?, ?, ?, 0, ?, 204, ?, ?, 0, 1, 0, ?)`,
			"n1", row.check, row.state, now, nullableInt(row.latency), row.category, row.target, row.reason); err != nil {
			t.Fatalf("insert legacy health %s: %v", row.check, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod db: %v", err)
	}

	db, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Open(legacy) error = %v", err)
	}
	defer db.Close()

	records, err := db.ListHealth(ctx, node.ID("n1"))
	if err != nil {
		t.Fatalf("ListHealth() error = %v", err)
	}
	byCheck := make(map[string]storage.HealthRecord, len(records))
	for _, record := range records {
		byCheck[record.CheckType] = record
	}
	fallback := byCheck["fallback_connect"]
	if fallback.Outcome != "NOT_NEEDED" {
		t.Fatalf("fallback outcome = %q, want NOT_NEEDED", fallback.Outcome)
	}
	if fallback.FailureCode != "PRIMARY_SUCCEEDED" {
		t.Fatalf("fallback failure code = %q, want PRIMARY_SUCCEEDED", fallback.FailureCode)
	}
	failed := byCheck["vpn_connect"]
	if failed.Outcome != "FAIL" {
		t.Fatalf("vpn outcome = %q, want FAIL", failed.Outcome)
	}
	if failed.FailureCode != "PROBE_UNAVAILABLE" {
		t.Fatalf("vpn failure code = %q, want PROBE_UNAVAILABLE", failed.FailureCode)
	}
	ping := byCheck["ping"]
	if ping.Outcome != "PASS" {
		t.Fatalf("ping outcome = %q, want PASS", ping.Outcome)
	}
	if ping.FailureCode != "NONE" {
		t.Fatalf("ping failure code = %q, want NONE", ping.FailureCode)
	}
	for _, record := range records {
		if record.ExpectedStatus != 0 {
			t.Fatalf("%s expected_status = %d, want 0 (not invented)", record.CheckType, record.ExpectedStatus)
		}
	}
}

func nullableInt(value int64) any {
	if value == 0 {
		return nil
	}
	return value
}

// P2-5: concurrent edits with the same expected revision yield exactly one
// success and one typed revision conflict, never INTERNAL.
func TestConcurrentSubscriptionEditConflictsAreTyped(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	created, err := db.CreateSubscription(ctx, testSubscription("s1", "Provider", "https://provider.example/sub"))
	if err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}

	nameA, nameB := "A", "B"
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errs[0] = db.UpdateSubscription(ctx, "s1", storage.SubscriptionPatch{
			ExpectedRevision: created.Revision, Name: &nameA,
		})
	}()
	go func() {
		defer wg.Done()
		_, errs[1] = db.UpdateSubscription(ctx, "s1", storage.SubscriptionPatch{
			ExpectedRevision: created.Revision, Name: &nameB,
		})
	}()
	wg.Wait()

	success, conflicts := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, storage.ErrRevisionConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent edit error = %v", err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d, want 1/1", success, conflicts)
	}
}

// A no-op edit must not bump the revision and invalidate other editors.
func TestNoOpSubscriptionEditDoesNotBumpRevision(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	created, err := db.CreateSubscription(ctx, testSubscription("s1", "Provider", "https://provider.example/sub"))
	if err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	unchanged, err := db.UpdateSubscription(ctx, "s1", storage.SubscriptionPatch{ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatalf("no-op UpdateSubscription() error = %v", err)
	}
	if unchanged.Revision != created.Revision {
		t.Fatalf("no-op edit bumped revision %d -> %d", created.Revision, unchanged.Revision)
	}
}
