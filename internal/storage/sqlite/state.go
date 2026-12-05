package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

const (
	keyDesiredConnectivity = "desired_connectivity"
	keyLastSelectedNode    = "last_selected_node"
)

func (db *DB) InitDesiredConnectivity(ctx context.Context, autoConnect bool) (storage.DesiredConnectivity, bool, error) {
	desired := storage.DesiredDisconnected
	if autoConnect {
		desired = storage.DesiredConnected
	}
	result, err := db.sql.ExecContext(ctx, `INSERT OR IGNORE INTO daemon_state(key, value, updated_at) VALUES(?, ?, ?)`,
		keyDesiredConnectivity, string(desired), formatTime(time.Now()))
	if err != nil {
		return "", false, fmt.Errorf("sqlite: initialize desired connectivity: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return "", false, fmt.Errorf("sqlite: initialize desired connectivity: %w", err)
	}
	got, err := db.DesiredConnectivity(ctx)
	if err != nil {
		return "", false, err
	}
	return got, affected > 0, nil
}

func (db *DB) DesiredConnectivity(ctx context.Context) (storage.DesiredConnectivity, error) {
	var raw string
	err := db.sql.QueryRowContext(ctx, `SELECT value FROM daemon_state WHERE key = ?`, keyDesiredConnectivity).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", storage.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("sqlite: read desired connectivity: %w", err)
	}
	desired := storage.DesiredConnectivity(raw)
	if !desired.Valid() {
		return "", fmt.Errorf("%w: persisted desired connectivity is invalid", storage.ErrInvalid)
	}
	return desired, nil
}

func (db *DB) SetDesiredConnectivity(ctx context.Context, desired storage.DesiredConnectivity) error {
	if !desired.Valid() {
		return fmt.Errorf("%w: unknown desired connectivity %q", storage.ErrInvalid, desired)
	}
	_, err := db.sql.ExecContext(ctx, `INSERT INTO daemon_state(key, value, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		keyDesiredConnectivity, string(desired), formatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("sqlite: set desired connectivity: %w", err)
	}
	return nil
}

func (db *DB) LastSelectedNode(ctx context.Context) (node.ID, error) {
	var raw string
	err := db.sql.QueryRowContext(ctx, `SELECT value FROM daemon_state WHERE key = ?`, keyLastSelectedNode).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("sqlite: read last selected node: %w", err)
	}
	return node.ID(raw), nil
}

func (db *DB) SetLastSelectedNode(ctx context.Context, id node.ID) error {
	if id == "" {
		_, err := db.sql.ExecContext(ctx, `DELETE FROM daemon_state WHERE key = ?`, keyLastSelectedNode)
		if err != nil {
			return fmt.Errorf("sqlite: clear last selected node: %w", err)
		}
		return nil
	}
	inPool, err := nodeInEffectivePool(ctx, db.sql, id)
	if err != nil {
		return err
	}
	if !inPool {
		return fmt.Errorf("%w: selected node is not in the effective pool", storage.ErrInvalid)
	}
	_, err = db.sql.ExecContext(ctx, `INSERT INTO daemon_state(key, value, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		keyLastSelectedNode, string(id), formatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("sqlite: set last selected node: %w", err)
	}
	return nil
}

const effectivePoolPredicate = `n.enabled = 1 AND (n.manual = 1 OR EXISTS (
	SELECT 1 FROM node_sources ns
	JOIN subscriptions s ON s.id = ns.subscription_id
	WHERE ns.node_id = n.id AND s.enabled = 1
))`

func nodeInEffectivePool(ctx context.Context, q queryer, id node.ID) (bool, error) {
	var exists int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM nodes n WHERE n.id = ? AND `+effectivePoolPredicate, string(id)).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sqlite: evaluate pool membership: %w", err)
	}
	return true, nil
}

func clearLastSelectedIfNotInPool(ctx context.Context, tx *sql.Tx) (bool, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT value FROM daemon_state WHERE key = ?`, keyLastSelectedNode).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sqlite: read last selected node: %w", err)
	}
	if id == "" {
		return false, nil
	}
	inPool, err := nodeInEffectivePool(ctx, tx, node.ID(id))
	if err != nil {
		return false, err
	}
	if inPool {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM daemon_state WHERE key = ?`, keyLastSelectedNode); err != nil {
		return false, fmt.Errorf("sqlite: clear invalidated selection: %w", err)
	}
	return true, nil
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
