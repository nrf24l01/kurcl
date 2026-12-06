package sqlite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

func openTestDB(t *testing.T) (*DB, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	path := filepath.Join(dir, "state.db")
	db, err := Open(context.Background(), path, Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func testNode(t *testing.T, name, server, uuid string) node.Node {
	t.Helper()
	n, err := node.New(name, node.Connection{
		Protocol: node.ProtocolVLESS,
		Server:   server,
		Port:     443,
		Credential: node.Credential{
			UUID: uuid,
		},
		Transport: node.TransportOptions{Type: node.TransportTCP},
		Security:  node.SecurityOptions{Mode: node.SecurityTLS, ServerName: server},
	})
	if err != nil {
		t.Fatalf("node.New() error = %v", err)
	}
	return n
}

func testSubscription(id, name, rawURL string) storage.Subscription {
	return storage.Subscription{
		ID:              id,
		Name:            name,
		URL:             rawURL,
		Enabled:         true,
		RefreshInterval: 6 * time.Hour,
	}
}

func TestMigrationsAreVersionedAndIdempotent(t *testing.T) {
	db, path := openTestDB(t)
	ctx := context.Background()

	version, err := db.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion() error = %v", err)
	}
	if version != LatestSchemaVersion {
		t.Fatalf("SchemaVersion() = %d, want %d", version, LatestSchemaVersion)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	defer reopened.Close()
	version, err = reopened.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion(reopen) error = %v", err)
	}
	if version != LatestSchemaVersion {
		t.Fatalf("SchemaVersion(reopen) = %d, want %d", version, LatestSchemaVersion)
	}
}

func TestSchemaContainsDocumentedTables(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	for _, table := range []string{
		"schema_migrations", "subscriptions", "nodes", "node_sources", "daemon_state", "health_results",
	} {
		var name string
		err := db.sql.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}
}

func TestOpenRejectsNewerSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	path := filepath.Join(dir, "state.db")
	db, err := Open(context.Background(), path, Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if _, err := db.sql.ExecContext(context.Background(), `INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`,
		LatestSchemaVersion+1, "future.sql", "2026-12-05T00:00:00Z"); err != nil {
		t.Fatalf("insert future migration error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := Open(context.Background(), path, Options{}); err == nil {
		t.Fatalf("Open(newer schema) error = nil")
	}
}

func TestOpenRejectsEmptyPath(t *testing.T) {
	if _, err := Open(context.Background(), " ", Options{}); err == nil {
		t.Fatalf("Open(empty) error = nil")
	}
}

func TestDatabaseAndWALArePrivate(t *testing.T) {
	db, path := openTestDB(t)
	ctx := context.Background()
	if _, _, err := db.InitDesiredConnectivity(ctx, true); err != nil {
		t.Fatalf("InitDesiredConnectivity() error = %v", err)
	}
	selected := testNode(t, "A", "198.51.100.1", "11111111-2222-3333-4444-555555555555")
	if _, err := db.AddManualNode(ctx, selected); err != nil {
		t.Fatalf("AddManualNode() error = %v", err)
	}
	if err := db.SetLastSelectedNode(ctx, selected.ID); err != nil {
		t.Fatalf("SetLastSelectedNode() error = %v", err)
	}

	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("Stat(dir) error = %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("dir mode = %o, want 700", got)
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

func TestDesiredConnectivityInitializesAutoConnectOnce(t *testing.T) {
	db, path := openTestDB(t)
	ctx := context.Background()

	got, created, err := db.InitDesiredConnectivity(ctx, true)
	if err != nil {
		t.Fatalf("InitDesiredConnectivity() error = %v", err)
	}
	if got != storage.DesiredConnected || !created {
		t.Fatalf("InitDesiredConnectivity() = %q created=%v", got, created)
	}

	got, created, err = db.InitDesiredConnectivity(ctx, false)
	if err != nil {
		t.Fatalf("InitDesiredConnectivity(second) error = %v", err)
	}
	if got != storage.DesiredConnected || created {
		t.Fatalf("second init = %q created=%v, want existing connected", got, created)
	}

	if err := db.SetDesiredConnectivity(ctx, storage.DesiredDisconnected); err != nil {
		t.Fatalf("SetDesiredConnectivity() error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	defer reopened.Close()
	got, created, err = reopened.InitDesiredConnectivity(ctx, true)
	if err != nil {
		t.Fatalf("InitDesiredConnectivity(reopen) error = %v", err)
	}
	if got != storage.DesiredDisconnected || created {
		t.Fatalf("reopen init = %q created=%v, want persisted disconnect", got, created)
	}
}

func TestSubscriptionRefreshDeduplicatesAndPreservesSourceAssociations(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	subA := testSubscription("sub-a", "A", "https://provider-a.example/sub")
	subB := testSubscription("sub-b", "B", "https://provider-b.example/sub")
	for _, sub := range []storage.Subscription{subA, subB} {
		if _, err := db.CreateSubscription(ctx, sub); err != nil {
			t.Fatalf("CreateSubscription(%s) error = %v", sub.ID, err)
		}
	}

	shared := testNode(t, "Shared", "198.51.100.2", "11111111-2222-3333-4444-666666666666")
	onlyA := testNode(t, "Only A", "198.51.100.3", "11111111-2222-3333-4444-777777777777")
	onlyB := testNode(t, "Only B", "198.51.100.4", "11111111-2222-3333-4444-888888888888")

	if _, err := db.ApplySubscriptionRefresh(ctx, subA.ID, []node.Node{shared, onlyA}, now); err != nil {
		t.Fatalf("ApplySubscriptionRefresh(A) error = %v", err)
	}
	if _, err := db.ApplySubscriptionRefresh(ctx, subB.ID, []node.Node{shared, onlyB}, now); err != nil {
		t.Fatalf("ApplySubscriptionRefresh(B) error = %v", err)
	}

	all, err := db.ListNodes(ctx, true)
	if err != nil {
		t.Fatalf("ListNodes() error = %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("ListNodes() = %d, want 3 deduplicated nodes", len(all))
	}
	sharedRecord, err := db.GetNode(ctx, shared.ID)
	if err != nil {
		t.Fatalf("GetNode(shared) error = %v", err)
	}
	if len(sharedRecord.Node.Metadata.SubscriptionIDs) != 2 {
		t.Fatalf("shared subscriptions = %v", sharedRecord.Node.Metadata.SubscriptionIDs)
	}

	if _, err := db.DeleteSubscription(ctx, subA.ID, true); err != nil {
		t.Fatalf("DeleteSubscription(A) error = %v", err)
	}
	pool, err := db.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 2 {
		t.Fatalf("Pool() = %d, want shared+onlyB", len(pool))
	}
	if _, err := db.GetNode(ctx, onlyA.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("GetNode(onlyA) error = %v, want not found after orphan GC", err)
	}
}

func TestSourceEnableAndRemovalAffectPoolButKeepManualNodes(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	sub := testSubscription("sub", "Sub", "https://provider.example/sub")
	if _, err := db.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	fromSub := testNode(t, "From Sub", "198.51.100.5", "11111111-2222-3333-4444-999999999999")
	manual := testNode(t, "Manual", "198.51.100.6", "11111111-2222-3333-4444-aaaaaaaaaaaa")
	if _, err := db.ApplySubscriptionRefresh(ctx, sub.ID, []node.Node{fromSub}, now); err != nil {
		t.Fatalf("ApplySubscriptionRefresh() error = %v", err)
	}
	if created, err := db.AddManualNode(ctx, manual); err != nil || !created {
		t.Fatalf("AddManualNode() = %v, %v", created, err)
	}

	pool, err := db.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 2 {
		t.Fatalf("Pool() = %d, want 2", len(pool))
	}

	if _, err := db.SetSubscriptionEnabled(ctx, sub.ID, false); err != nil {
		t.Fatalf("SetSubscriptionEnabled(false) error = %v", err)
	}
	pool, err = db.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 1 || pool[0].ID != manual.ID {
		t.Fatalf("Pool() after disable = %+v", pool)
	}

	if _, err := db.SetSubscriptionEnabled(ctx, sub.ID, true); err != nil {
		t.Fatalf("SetSubscriptionEnabled(true) error = %v", err)
	}
	if err := db.SetNodeEnabled(ctx, fromSub.ID, false); err != nil {
		t.Fatalf("SetNodeEnabled(false) error = %v", err)
	}
	pool, err = db.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 1 || pool[0].ID != manual.ID {
		t.Fatalf("Pool() after node disable = %+v", pool)
	}
}

func TestRemovingLastSourcePreservesManualNode(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	sub := testSubscription("sub", "Sub", "https://provider.example/sub")
	if _, err := db.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	manual := testNode(t, "Manual", "198.51.100.20", "11111111-2222-3333-4444-101010101010")
	fromSub := testNode(t, "From Sub", "198.51.100.21", "11111111-2222-3333-4444-202020202020")
	if _, err := db.AddManualNode(ctx, manual); err != nil {
		t.Fatalf("AddManualNode() error = %v", err)
	}
	if _, err := db.ApplySubscriptionRefresh(ctx, sub.ID, []node.Node{fromSub}, now); err != nil {
		t.Fatalf("ApplySubscriptionRefresh() error = %v", err)
	}
	result, err := db.DeleteSubscription(ctx, sub.ID, true)
	if err != nil {
		t.Fatalf("DeleteSubscription() error = %v", err)
	}
	if !result.Removed || result.RemovedNodes != 1 {
		t.Fatalf("result = %+v", result)
	}
	pool, err := db.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 1 || pool[0].ID != manual.ID {
		t.Fatalf("Pool() = %+v, want only the manual node", pool)
	}
}

func TestDisablingNodeClearsLastSelected(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	n := testNode(t, "Node", "198.51.100.22", "11111111-2222-3333-4444-303030303030")
	if _, err := db.AddManualNode(ctx, n); err != nil {
		t.Fatalf("AddManualNode() error = %v", err)
	}
	if err := db.SetLastSelectedNode(ctx, n.ID); err != nil {
		t.Fatalf("SetLastSelectedNode() error = %v", err)
	}
	if err := db.SetNodeEnabled(ctx, n.ID, false); err != nil {
		t.Fatalf("SetNodeEnabled() error = %v", err)
	}
	got, err := db.LastSelectedNode(ctx)
	if err != nil {
		t.Fatalf("LastSelectedNode() error = %v", err)
	}
	if got != "" {
		t.Fatalf("LastSelectedNode() = %q, want cleared when disabled", got)
	}
}

func TestRefreshRollsBackOnFailureAndRetainsLastKnownGood(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	sub := testSubscription("sub", "Sub", "https://provider.example/sub")
	if _, err := db.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	good := testNode(t, "Good", "198.51.100.7", "11111111-2222-3333-4444-bbbbbbbbbbbb")
	if _, err := db.ApplySubscriptionRefresh(ctx, sub.ID, []node.Node{good}, now); err != nil {
		t.Fatalf("ApplySubscriptionRefresh(good) error = %v", err)
	}

	invalid := good
	invalid.ID = "not-a-canonical-id"
	if _, err := db.ApplySubscriptionRefresh(ctx, sub.ID, []node.Node{invalid}, now.Add(time.Hour)); err == nil {
		t.Fatalf("ApplySubscriptionRefresh(invalid) error = nil, want validation failure")
	}
	pool, err := db.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 1 || pool[0].ID != good.ID {
		t.Fatalf("Pool() after invalid refresh = %+v, want last known good", pool)
	}

	// Force a failure after the transaction has started writing. The trigger
	// aborts the new association insert; the old membership must survive.
	newNode := testNode(t, "New", "198.51.100.8", "11111111-2222-3333-4444-cccccccccccc")
	trigger := fmt.Sprintf(`CREATE TRIGGER fail_assoc BEFORE INSERT ON node_sources
		WHEN NEW.node_id = '%s' BEGIN SELECT RAISE(ABORT, 'injected failure'); END;`, newNode.ID)
	if _, err := db.sql.ExecContext(ctx, trigger); err != nil {
		t.Fatalf("create trigger error = %v", err)
	}
	if _, err := db.ApplySubscriptionRefresh(ctx, sub.ID, []node.Node{newNode}, now.Add(2*time.Hour)); err == nil {
		t.Fatalf("ApplySubscriptionRefresh(trigger) error = nil, want rollback")
	}
	pool, err = db.Pool(ctx)
	if err != nil {
		t.Fatalf("Pool() error = %v", err)
	}
	if len(pool) != 1 || pool[0].ID != good.ID {
		t.Fatalf("Pool() after failed transaction = %+v, want old membership", pool)
	}
	if _, err := db.GetNode(ctx, newNode.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("new node survived rollback: %v", err)
	}
}

func TestLastSelectedPersistsAndClearsWhenInvalidated(t *testing.T) {
	db, path := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	sub := testSubscription("sub", "Sub", "https://provider.example/sub")
	if _, err := db.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	n := testNode(t, "Selected", "198.51.100.9", "11111111-2222-3333-4444-dddddddddddd")
	if _, err := db.ApplySubscriptionRefresh(ctx, sub.ID, []node.Node{n}, now); err != nil {
		t.Fatalf("ApplySubscriptionRefresh() error = %v", err)
	}
	if err := db.SetLastSelectedNode(ctx, n.ID); err != nil {
		t.Fatalf("SetLastSelectedNode() error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	reopened, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	defer reopened.Close()
	got, err := reopened.LastSelectedNode(ctx)
	if err != nil {
		t.Fatalf("LastSelectedNode() error = %v", err)
	}
	if got != n.ID {
		t.Fatalf("LastSelectedNode() = %q, want %q", got, n.ID)
	}

	commit, err := reopened.ApplySubscriptionRefresh(ctx, sub.ID, nil, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("ApplySubscriptionRefresh(empty membership) error = %v", err)
	}
	if !commit.LastSelectedCleared {
		t.Fatalf("LastSelectedCleared = false, want true")
	}
	got, err = reopened.LastSelectedNode(ctx)
	if err != nil {
		t.Fatalf("LastSelectedNode(after) error = %v", err)
	}
	if got != "" {
		t.Fatalf("LastSelectedNode(after) = %q, want cleared", got)
	}
}

func TestHealthResultsPersistLatestPerCheck(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	n := testNode(t, "Health", "198.51.100.10", "11111111-2222-3333-4444-eeeeeeeeeeee")
	if created, err := db.AddManualNode(ctx, n); err != nil || !created {
		t.Fatalf("AddManualNode() = %v, %v", created, err)
	}

	first := storage.HealthRecord{
		NodeID: n.ID, CheckType: "vpn_connect", State: "HEALTHY", At: now,
		Duration: 150 * time.Millisecond, Latency: 120 * time.Millisecond, HasLatency: true,
		StatusCode: 204, Target: "https://www.gstatic.com/generate_204",
	}
	if err := db.RecordHealth(ctx, first); err != nil {
		t.Fatalf("RecordHealth() error = %v", err)
	}
	second := first
	second.At = now.Add(time.Minute)
	second.State = "UNHEALTHY"
	second.HasLatency = false
	second.Latency = 0
	second.ErrorCategory = "timeout"
	second.SamplesTotal = 3
	second.SamplesFailed = 3
	if err := db.RecordHealth(ctx, second); err != nil {
		t.Fatalf("RecordHealth(second) error = %v", err)
	}

	records, err := db.ListHealth(ctx, n.ID)
	if err != nil {
		t.Fatalf("ListHealth() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("ListHealth() = %d, want latest only", len(records))
	}
	if records[0].State != "UNHEALTHY" || records[0].HasLatency {
		t.Fatalf("health = %+v", records[0])
	}
}

func TestSubscriptionValidationAndRedaction(t *testing.T) {
	db, _ := openTestDB(t)
	ctx := context.Background()

	if _, err := db.CreateSubscription(ctx, testSubscription("bad", "Bad", "file:///tmp/sub")); !errors.Is(err, storage.ErrInvalid) {
		t.Fatalf("CreateSubscription(file) error = %v, want ErrInvalid", err)
	}
	sub := testSubscription("dup", "Dup", "https://provider.example/sub?token=secret")
	if _, err := db.CreateSubscription(ctx, sub); err != nil {
		t.Fatalf("CreateSubscription() error = %v", err)
	}
	dup := testSubscription("dup2", "Dup2", sub.URL)
	if _, err := db.CreateSubscription(ctx, dup); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("CreateSubscription(duplicate URL) error = %v, want ErrConflict", err)
	}
	got, err := db.GetSubscription(ctx, sub.ID)
	if err != nil {
		t.Fatalf("GetSubscription() error = %v", err)
	}
	if strings.Contains(got.RedactedURL(), "secret") || !strings.Contains(got.RedactedURL(), "provider.example") {
		t.Fatalf("RedactedURL() = %q", got.RedactedURL())
	}
}
