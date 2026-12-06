package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
	sqlitedriver "modernc.org/sqlite"
)

const subscriptionSelect = `SELECT s.id, s.name, s.url, s.enabled, s.refresh_interval_ns, s.fetch_mode,
	s.revision, s.last_refresh, s.last_attempt_at, s.last_success_at, s.last_error, s.created_at, s.updated_at,
	(SELECT COUNT(*) FROM node_sources ns WHERE ns.subscription_id = s.id),
	(SELECT COUNT(*) FROM node_sources ns1 WHERE ns1.subscription_id = s.id AND EXISTS
		(SELECT 1 FROM node_sources ns2 WHERE ns2.node_id = ns1.node_id AND ns2.subscription_id <> s.id))
	FROM subscriptions s`

func (db *DB) CreateSubscription(ctx context.Context, sub storage.Subscription) (storage.Subscription, error) {
	if strings.TrimSpace(sub.ID) == "" {
		return storage.Subscription{}, fmt.Errorf("%w: subscription id is required", storage.ErrInvalid)
	}
	if err := validateSubscriptionURL(sub.URL); err != nil {
		return storage.Subscription{}, err
	}
	if sub.RefreshInterval <= 0 {
		return storage.Subscription{}, fmt.Errorf("%w: refresh interval must be positive", storage.ErrInvalid)
	}
	if sub.FetchMode == "" {
		sub.FetchMode = "direct"
	}
	if err := validateFetchMode(sub.FetchMode); err != nil {
		return storage.Subscription{}, err
	}
	now := time.Now()
	if sub.CreatedAt.IsZero() {
		sub.CreatedAt = now
	}
	if sub.Revision == 0 {
		sub.Revision = 1
	}
	sub.UpdatedAt = now
	_, err := db.sql.ExecContext(ctx, `INSERT INTO subscriptions
		(id, name, url, url_hash, enabled, refresh_interval_ns, fetch_mode, revision,
		 last_refresh, last_attempt_at, last_success_at, last_error, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sub.ID, sub.Name, sub.URL, urlHash(sub.URL), boolInt(sub.Enabled), sub.RefreshInterval.Nanoseconds(),
		sub.FetchMode, sub.Revision, formatTime(sub.LastRefresh), formatTime(sub.LastAttempt),
		formatTime(sub.LastSuccess), sub.LastError, formatTime(sub.CreatedAt), formatTime(sub.UpdatedAt))
	if err != nil {
		if isUniqueViolation(err) {
			return storage.Subscription{}, fmt.Errorf("%w: subscription already exists", storage.ErrConflict)
		}
		return storage.Subscription{}, fmt.Errorf("sqlite: create subscription: %w", err)
	}
	return db.GetSubscription(ctx, sub.ID)
}

func (db *DB) GetSubscription(ctx context.Context, id string) (storage.Subscription, error) {
	row := db.sql.QueryRowContext(ctx, subscriptionSelect+` WHERE s.id = ?`, id)
	sub, err := scanSubscription(row)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.Subscription{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: get subscription: %w", err)
	}
	return sub, nil
}

func (db *DB) ListSubscriptions(ctx context.Context) ([]storage.Subscription, error) {
	rows, err := db.sql.QueryContext(ctx, subscriptionSelect+` ORDER BY s.created_at, s.id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list subscriptions: %w", err)
	}
	defer rows.Close()
	var subscriptions []storage.Subscription
	for rows.Next() {
		sub, err := scanSubscription(rows)
		if err != nil {
			return nil, fmt.Errorf("sqlite: list subscriptions: %w", err)
		}
		subscriptions = append(subscriptions, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: list subscriptions: %w", err)
	}
	return subscriptions, nil
}

func (db *DB) SetSubscriptionEnabled(ctx context.Context, id string, enabled bool) (storage.Subscription, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: begin subscription enable: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE subscriptions SET enabled = ?, revision = revision + 1, updated_at = ? WHERE id = ?`,
		boolInt(enabled), formatTime(time.Now()), id)
	if err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: set subscription enabled: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: set subscription enabled: %w", err)
	}
	if affected == 0 {
		return storage.Subscription{}, storage.ErrNotFound
	}
	if _, err := clearLastSelectedIfNotInPool(ctx, tx); err != nil {
		return storage.Subscription{}, err
	}
	if err := tx.Commit(); err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: commit subscription enable: %w", err)
	}
	return db.GetSubscription(ctx, id)
}

// UpdateSubscription applies an editable metadata patch only when the caller's
// expected revision still matches. A URL replacement is explicit; an empty or
// nil URL retains the stored secret. The revision is bumped on success.
func (db *DB) UpdateSubscription(ctx context.Context, id string, patch storage.SubscriptionPatch) (storage.Subscription, error) {
	if patch.ExpectedRevision == 0 {
		return storage.Subscription{}, fmt.Errorf("%w: expected revision is required", storage.ErrInvalid)
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: begin subscription edit: %w", err)
	}
	defer tx.Rollback()

	var currentRevision uint64
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM subscriptions WHERE id = ?`, id).Scan(&currentRevision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.Subscription{}, storage.ErrNotFound
		}
		return storage.Subscription{}, fmt.Errorf("sqlite: read subscription edit target: %w", err)
	}
	if currentRevision != patch.ExpectedRevision {
		return storage.Subscription{}, fmt.Errorf("%w: subscription revision is %d, expected %d",
			storage.ErrRevisionConflict, currentRevision, patch.ExpectedRevision)
	}

	sets := []string{"revision = revision + 1", "updated_at = ?"}
	args := []any{formatTime(time.Now())}
	editable := false
	if patch.Name != nil {
		editable = true
		sets = append(sets, "name = ?")
		args = append(args, strings.TrimSpace(*patch.Name))
	}
	if patch.ReplaceURL {
		if patch.URL == nil || strings.TrimSpace(*patch.URL) == "" {
			return storage.Subscription{}, fmt.Errorf("%w: replacement URL is required", storage.ErrInvalid)
		}
		if err := validateSubscriptionURL(*patch.URL); err != nil {
			return storage.Subscription{}, err
		}
		editable = true
		sets = append(sets, "url = ?", "url_hash = ?")
		args = append(args, strings.TrimSpace(*patch.URL), urlHash(strings.TrimSpace(*patch.URL)))
	}
	if patch.Enabled != nil {
		editable = true
		sets = append(sets, "enabled = ?")
		args = append(args, boolInt(*patch.Enabled))
	}
	if patch.RefreshInterval != nil {
		if *patch.RefreshInterval <= 0 {
			return storage.Subscription{}, fmt.Errorf("%w: refresh interval must be positive", storage.ErrInvalid)
		}
		editable = true
		sets = append(sets, "refresh_interval_ns = ?")
		args = append(args, patch.RefreshInterval.Nanoseconds())
	}
	if patch.FetchMode != nil {
		if err := validateFetchMode(*patch.FetchMode); err != nil {
			return storage.Subscription{}, err
		}
		editable = true
		sets = append(sets, "fetch_mode = ?")
		args = append(args, *patch.FetchMode)
	}
	if !editable {
		// A no-op edit must not invalidate other editors by bumping the revision.
		_ = tx.Rollback()
		return db.GetSubscription(ctx, id)
	}
	args = append(args, id, patch.ExpectedRevision)
	query := `UPDATE subscriptions SET ` + strings.Join(sets, ", ") + ` WHERE id = ? AND revision = ?`
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		if isUniqueViolation(err) {
			return storage.Subscription{}, fmt.Errorf("%w: subscription URL already exists", storage.ErrConflict)
		}
		return storage.Subscription{}, fmt.Errorf("sqlite: edit subscription: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: edit subscription rows: %w", err)
	}
	if affected == 0 {
		// The row was changed concurrently between the read and the CAS update.
		return storage.Subscription{}, fmt.Errorf("%w: subscription revision changed concurrently", storage.ErrRevisionConflict)
	}
	if patch.Enabled != nil {
		if _, err := clearLastSelectedIfNotInPool(ctx, tx); err != nil {
			return storage.Subscription{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return storage.Subscription{}, fmt.Errorf("sqlite: commit subscription edit: %w", err)
	}
	return db.GetSubscription(ctx, id)
}

func (db *DB) DeleteSubscription(ctx context.Context, id string, keepManual bool) (storage.DeleteSubscriptionResult, error) {
	_ = keepManual // Manual nodes are preserved by their manual flag, not by associations.
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.DeleteSubscriptionResult{}, fmt.Errorf("sqlite: begin subscription delete: %w", err)
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM subscriptions WHERE id = ?`, id).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.DeleteSubscriptionResult{}, storage.ErrNotFound
		}
		return storage.DeleteSubscriptionResult{}, fmt.Errorf("sqlite: find subscription: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscriptions WHERE id = ?`, id); err != nil {
		return storage.DeleteSubscriptionResult{}, fmt.Errorf("sqlite: delete subscription: %w", err)
	}
	removed, err := gcOrphanNodes(ctx, tx)
	if err != nil {
		return storage.DeleteSubscriptionResult{}, err
	}
	if _, err := clearLastSelectedIfNotInPool(ctx, tx); err != nil {
		return storage.DeleteSubscriptionResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return storage.DeleteSubscriptionResult{}, fmt.Errorf("sqlite: commit subscription delete: %w", err)
	}
	return storage.DeleteSubscriptionResult{Removed: true, RemovedNodes: removed}, nil
}

func (db *DB) RecordSubscriptionRefresh(ctx context.Context, id string, at time.Time, lastErr string) error {
	// A zero at means "failed attempt": record the attempt time and sanitized
	// error, preserve last successful refresh/success timestamps.
	result, err := db.sql.ExecContext(ctx, `UPDATE subscriptions SET
		last_attempt_at = ?, last_refresh = COALESCE(?, last_refresh),
		last_success_at = COALESCE(?, last_success_at), last_error = ?, updated_at = ? WHERE id = ?`,
		formatTime(time.Now()), formatTime(at), formatTime(at), lastErr, formatTime(time.Now()), id)
	if err != nil {
		return fmt.Errorf("sqlite: record subscription refresh: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: record subscription refresh: %w", err)
	}
	if affected == 0 {
		return storage.ErrNotFound
	}
	return nil
}

func (db *DB) ApplySubscriptionRefresh(ctx context.Context, id string, nodes []node.Node, at time.Time) (storage.RefreshCommit, error) {
	if at.IsZero() {
		at = time.Now()
	}
	unique, err := validateAndDedup(nodes)
	if err != nil {
		return storage.RefreshCommit{}, err
	}
	// Deterministic order keeps tests and logs reproducible.
	sort.Slice(unique, func(i, j int) bool { return unique[i].ID < unique[j].ID })

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: begin subscription refresh: %w", err)
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM subscriptions WHERE id = ?`, id).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.RefreshCommit{}, storage.ErrNotFound
		}
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: find subscription: %w", err)
	}

	previous := make(map[node.ID]struct{})
	rows, err := tx.QueryContext(ctx, `SELECT node_id FROM node_sources WHERE subscription_id = ?`, id)
	if err != nil {
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: read subscription associations: %w", err)
	}
	for rows.Next() {
		var nodeID string
		if err := rows.Scan(&nodeID); err != nil {
			rows.Close()
			return storage.RefreshCommit{}, fmt.Errorf("sqlite: read subscription associations: %w", err)
		}
		previous[node.ID(nodeID)] = struct{}{}
	}
	if err := rows.Close(); err != nil {
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: read subscription associations: %w", err)
	}
	if err := rows.Err(); err != nil {
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: read subscription associations: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM node_sources WHERE subscription_id = ?`, id); err != nil {
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: replace subscription associations: %w", err)
	}

	now := time.Now()
	commit := storage.RefreshCommit{Total: len(unique)}
	incoming := make(map[node.ID]struct{}, len(unique))
	for _, n := range unique {
		incoming[n.ID] = struct{}{}
		var existing int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM nodes WHERE id = ?`, string(n.ID)).Scan(&existing)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			commit.Added++
		case err != nil:
			return storage.RefreshCommit{}, fmt.Errorf("sqlite: check existing node: %w", err)
		default:
			commit.Updated++
		}

		connection, err := json.Marshal(n.Connection)
		if err != nil {
			return storage.RefreshCommit{}, fmt.Errorf("%w: encode node connection: %v", storage.ErrInvalid, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO nodes
			(id, name, enabled, manual, imported_from, connection_json, created_at, updated_at)
			VALUES(?, ?, ?, 0, 'subscription', ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				name = CASE WHEN nodes.manual = 1 THEN nodes.name ELSE excluded.name END,
				imported_from = CASE WHEN nodes.manual = 1 THEN nodes.imported_from ELSE 'subscription' END,
				connection_json = excluded.connection_json,
				updated_at = excluded.updated_at`,
			string(n.ID), n.Name, boolInt(n.Enabled), connection, formatTime(now), formatTime(now)); err != nil {
			return storage.RefreshCommit{}, fmt.Errorf("sqlite: upsert refreshed node: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO node_sources(subscription_id, node_id, display_name) VALUES(?, ?, ?)`,
			id, string(n.ID), n.Name); err != nil {
			return storage.RefreshCommit{}, fmt.Errorf("sqlite: associate refreshed node: %w", err)
		}
	}
	for old := range previous {
		if _, still := incoming[old]; !still {
			commit.Removed++
		}
	}
	if _, err := gcOrphanNodes(ctx, tx); err != nil {
		return storage.RefreshCommit{}, err
	}
	cleared, err := clearLastSelectedIfNotInPool(ctx, tx)
	if err != nil {
		return storage.RefreshCommit{}, err
	}
	commit.LastSelectedCleared = cleared
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET last_refresh = ?, last_attempt_at = ?,
		last_success_at = ?, last_error = '', updated_at = ? WHERE id = ?`,
		formatTime(at), formatTime(at), formatTime(at), formatTime(now), id); err != nil {
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: update refreshed subscription: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return storage.RefreshCommit{}, fmt.Errorf("sqlite: commit subscription refresh: %w", err)
	}
	return commit, nil
}

func (db *DB) AddManualNode(ctx context.Context, n node.Node) (bool, error) {
	if err := n.Validate(); err != nil {
		return false, fmt.Errorf("%w: %v", storage.ErrInvalid, err)
	}
	connection, err := json.Marshal(n.Connection)
	if err != nil {
		return false, fmt.Errorf("%w: encode manual node: %v", storage.ErrInvalid, err)
	}
	now := time.Now()
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("sqlite: begin manual node: %w", err)
	}
	defer tx.Rollback()
	var existing int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM nodes WHERE id = ?`, string(n.ID)).Scan(&existing)
	created := errors.Is(err, sql.ErrNoRows)
	if err != nil && !created {
		return false, fmt.Errorf("sqlite: check manual node: %w", err)
	}
	if created {
		_, err = tx.ExecContext(ctx, `INSERT INTO nodes
			(id, name, enabled, manual, imported_from, connection_json, created_at, updated_at)
			VALUES(?, ?, 1, 1, 'manual', ?, ?, ?)`,
			string(n.ID), n.Name, connection, formatTime(now), formatTime(now))
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE nodes SET manual = 1, imported_from = 'manual', updated_at = ? WHERE id = ?`,
			formatTime(now), string(n.ID))
	}
	if err != nil {
		return false, fmt.Errorf("sqlite: save manual node: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("sqlite: commit manual node: %w", err)
	}
	return created, nil
}

func scanSubscription(scanner interface{ Scan(...any) error }) (storage.Subscription, error) {
	var sub storage.Subscription
	var enabled int
	var refreshNS int64
	var revision int64
	var lastRefresh, lastAttempt, lastSuccess sql.NullString
	var created, updated string
	if err := scanner.Scan(&sub.ID, &sub.Name, &sub.URL, &enabled, &refreshNS, &sub.FetchMode,
		&revision, &lastRefresh, &lastAttempt, &lastSuccess, &sub.LastError, &created, &updated,
		&sub.NodeCount, &sub.SharedNodeCount); err != nil {
		return storage.Subscription{}, err
	}
	sub.Enabled = enabled == 1
	sub.RefreshInterval = time.Duration(refreshNS)
	if revision < 0 {
		revision = 0
	}
	sub.Revision = uint64(revision)
	var err error
	if sub.LastRefresh, err = parseTime(lastRefresh); err != nil {
		return storage.Subscription{}, err
	}
	if sub.LastAttempt, err = parseTime(lastAttempt); err != nil {
		return storage.Subscription{}, err
	}
	if sub.LastSuccess, err = parseTime(lastSuccess); err != nil {
		return storage.Subscription{}, err
	}
	if sub.CreatedAt, err = parseTime(sql.NullString{String: created, Valid: created != ""}); err != nil {
		return storage.Subscription{}, err
	}
	if sub.UpdatedAt, err = parseTime(sql.NullString{String: updated, Valid: updated != ""}); err != nil {
		return storage.Subscription{}, err
	}
	return sub, nil
}

func validateFetchMode(mode string) error {
	switch mode {
	case "", "direct", "proxy":
		return nil
	default:
		return fmt.Errorf("%w: fetch mode must be direct or proxy", storage.ErrInvalid)
	}
}

func validateSubscriptionURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("%w: subscription URL must be an absolute http(s) URL", storage.ErrInvalid)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%w: subscription URL must use http or https", storage.ErrInvalid)
	}
	return nil
}

func urlHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func validateAndDedup(nodes []node.Node) ([]node.Node, error) {
	seen := make(map[node.ID]struct{}, len(nodes))
	unique := make([]node.Node, 0, len(nodes))
	for _, n := range nodes {
		if err := n.Validate(); err != nil {
			return nil, fmt.Errorf("%w: %v", storage.ErrInvalid, err)
		}
		if _, exists := seen[n.ID]; exists {
			continue
		}
		seen[n.ID] = struct{}{}
		unique = append(unique, n.Clone())
	}
	return unique, nil
}

func gcOrphanNodes(ctx context.Context, tx *sql.Tx) (int, error) {
	result, err := tx.ExecContext(ctx, `DELETE FROM nodes
		WHERE manual = 0 AND NOT EXISTS (SELECT 1 FROM node_sources ns WHERE ns.node_id = nodes.id)`)
	if err != nil {
		return 0, fmt.Errorf("sqlite: collect orphan nodes: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("sqlite: collect orphan nodes: %w", err)
	}
	return int(affected), nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func isUniqueViolation(err error) bool {
	var sqliteErr *sqlitedriver.Error
	if errors.As(err, &sqliteErr) {
		// SQLITE_CONSTRAINT is 19; extended UNIQUE codes share the low byte.
		if sqliteErr.Code()&0xff == 19 {
			return strings.Contains(strings.ToLower(sqliteErr.Error()), "unique")
		}
	}
	return strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}
