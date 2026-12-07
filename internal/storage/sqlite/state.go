package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

const (
	keyDesiredConnectivity = "desired_connectivity"
	keyLastSelectedNode    = "last_selected_node"
	keyRoutingMode         = "routing_mode"
	keyRoutingPinnedNode   = "routing_pinned_node"
	keyRoutingGeneration   = "routing_generation"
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

func (db *DB) RoutingState(ctx context.Context) (storage.RoutingState, bool, error) {
	state := storage.RoutingState{}
	var mode, generation string
	err := db.sql.QueryRowContext(ctx, `SELECT value FROM daemon_state WHERE key = ?`, keyRoutingMode).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return state, false, nil
	}
	if err != nil {
		return state, false, fmt.Errorf("sqlite: read routing mode: %w", err)
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT value FROM daemon_state WHERE key = ?`, keyRoutingGeneration).Scan(&generation); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return state, false, fmt.Errorf("%w: persisted routing state has no generation", storage.ErrInvalid)
		}
		return state, false, fmt.Errorf("sqlite: read routing generation: %w", err)
	}
	parsed, err := strconv.ParseUint(generation, 10, 64)
	if err != nil || parsed == 0 {
		return state, false, fmt.Errorf("%w: persisted routing generation is invalid", storage.ErrInvalid)
	}
	state.Mode = mode
	state.Generation = parsed
	var pinned string
	err = db.sql.QueryRowContext(ctx, `SELECT value FROM daemon_state WHERE key = ?`, keyRoutingPinnedNode).Scan(&pinned)
	if err == nil {
		state.PinnedID = node.ID(pinned)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return state, false, fmt.Errorf("sqlite: read routing pin: %w", err)
	}
	if err := validateRoutingState(state); err != nil {
		return state, false, err
	}
	return state, true, nil
}

func (db *DB) SetRoutingState(ctx context.Context, state storage.RoutingState) error {
	if err := validateRoutingState(state); err != nil {
		return err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin routing state write: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := formatTime(time.Now())
	upsert := func(key, value string) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO daemon_state(key, value, updated_at) VALUES(?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, value, now); err != nil {
			return fmt.Errorf("sqlite: write routing state %s: %w", key, err)
		}
		return nil
	}
	if err := upsert(keyRoutingMode, state.Mode); err != nil {
		return err
	}
	if err := upsert(keyRoutingGeneration, strconv.FormatUint(state.Generation, 10)); err != nil {
		return err
	}
	if state.Mode == "single" && state.PinnedID != "" {
		if err := upsert(keyRoutingPinnedNode, string(state.PinnedID)); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `DELETE FROM daemon_state WHERE key = ?`, keyRoutingPinnedNode); err != nil {
			return fmt.Errorf("sqlite: clear routing pin: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit routing state: %w", err)
	}
	return nil
}

func validateRoutingState(state storage.RoutingState) error {
	if state.Generation == 0 {
		return fmt.Errorf("%w: routing generation must be nonzero", storage.ErrInvalid)
	}
	switch state.Mode {
	case "sticky", "round-robin":
		if state.PinnedID != "" {
			return fmt.Errorf("%w: routing mode %q must not carry a pin", storage.ErrInvalid, state.Mode)
		}
	case "single":
		if state.PinnedID == "" {
			return fmt.Errorf("%w: single routing requires a pinned node", storage.ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown routing mode %q", storage.ErrInvalid, state.Mode)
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
