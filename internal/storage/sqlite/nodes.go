package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

func (db *DB) ListNodes(ctx context.Context, includeDisabled bool) ([]storage.NodeRecord, error) {
	query := `SELECT n.id, n.name, n.enabled, n.manual, n.imported_from, n.connection_json, n.created_at, n.updated_at,
		CASE WHEN ` + effectivePoolPredicate + ` THEN 1 ELSE 0 END
		FROM nodes n`
	if !includeDisabled {
		query += ` WHERE ` + effectivePoolPredicate
	}
	query += ` ORDER BY n.name, n.id`
	rows, err := db.sql.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list nodes: %w", err)
	}
	var records []storage.NodeRecord
	for rows.Next() {
		record, err := scanNode(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("sqlite: list nodes: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("sqlite: list nodes: %w", err)
	}
	// Close the result set before issuing per-node source queries. With a
	// single pooled connection, nesting queries inside rows.Next deadlocks.
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("sqlite: list nodes: %w", err)
	}
	for i := range records {
		if err := db.loadNodeSources(ctx, &records[i]); err != nil {
			return nil, err
		}
	}
	return records, nil
}

func (db *DB) Pool(ctx context.Context) ([]node.Node, error) {
	records, err := db.ListNodes(ctx, false)
	if err != nil {
		return nil, err
	}
	pool := make([]node.Node, len(records))
	for i, record := range records {
		pool[i] = record.Node
	}
	return pool, nil
}

func (db *DB) GetNode(ctx context.Context, id node.ID) (storage.NodeRecord, error) {
	row := db.sql.QueryRowContext(ctx, `SELECT n.id, n.name, n.enabled, n.manual, n.imported_from, n.connection_json, n.created_at, n.updated_at,
		CASE WHEN `+effectivePoolPredicate+` THEN 1 ELSE 0 END
		FROM nodes n WHERE n.id = ?`, string(id))
	record, err := scanNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.NodeRecord{}, storage.ErrNotFound
	}
	if err != nil {
		return storage.NodeRecord{}, fmt.Errorf("sqlite: get node: %w", err)
	}
	if err := db.loadNodeSources(ctx, &record); err != nil {
		return storage.NodeRecord{}, err
	}
	return record, nil
}

func (db *DB) SetNodeEnabled(ctx context.Context, id node.ID, enabled bool) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin node enable: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE nodes SET enabled = ?, updated_at = ? WHERE id = ?`,
		boolInt(enabled), formatTime(time.Now()), string(id))
	if err != nil {
		return fmt.Errorf("sqlite: set node enabled: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: set node enabled: %w", err)
	}
	if affected == 0 {
		return storage.ErrNotFound
	}
	if _, err := clearLastSelectedIfNotInPool(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit node enable: %w", err)
	}
	return nil
}

func (db *DB) DeleteNode(ctx context.Context, id node.ID) (bool, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("sqlite: begin node delete: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE id = ?`, string(id))
	if err != nil {
		return false, fmt.Errorf("sqlite: delete node: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("sqlite: delete node: %w", err)
	}
	if _, err := clearLastSelectedIfNotInPool(ctx, tx); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("sqlite: commit node delete: %w", err)
	}
	return affected > 0, nil
}

func scanNode(scanner interface{ Scan(...any) error }) (storage.NodeRecord, error) {
	var record storage.NodeRecord
	var id, name, importedFrom string
	var enabled, manual, inPool int
	var connection []byte
	var created, updated string
	if err := scanner.Scan(&id, &name, &enabled, &manual, &importedFrom, &connection, &created, &updated, &inPool); err != nil {
		return storage.NodeRecord{}, err
	}
	var conn node.Connection
	if err := json.Unmarshal(connection, &conn); err != nil {
		return storage.NodeRecord{}, fmt.Errorf("%w: decode stored node connection: %v", storage.ErrInvalid, err)
	}
	want, err := node.ComputeID(conn)
	if err != nil {
		return storage.NodeRecord{}, fmt.Errorf("%w: stored node is invalid: %v", storage.ErrInvalid, err)
	}
	if want != node.ID(id) {
		return storage.NodeRecord{}, fmt.Errorf("%w: stored node id does not match effective settings", storage.ErrInvalid)
	}
	record.Manual = manual == 1
	record.InPool = inPool == 1
	record.Node = node.Node{
		ID:         node.ID(id),
		Name:       name,
		Enabled:    enabled == 1,
		Connection: conn,
		Metadata: node.SourceMetadata{
			ImportedFrom: importedFrom,
		},
	}
	var parseErr error
	if record.CreatedAt, parseErr = parseTime(sql.NullString{String: created, Valid: created != ""}); parseErr != nil {
		return storage.NodeRecord{}, parseErr
	}
	if record.UpdatedAt, parseErr = parseTime(sql.NullString{String: updated, Valid: updated != ""}); parseErr != nil {
		return storage.NodeRecord{}, parseErr
	}
	return record, nil
}

func (db *DB) loadNodeSources(ctx context.Context, record *storage.NodeRecord) error {
	rows, err := db.sql.QueryContext(ctx, `SELECT subscription_id FROM node_sources WHERE node_id = ? ORDER BY subscription_id`, string(record.Node.ID))
	if err != nil {
		return fmt.Errorf("sqlite: load node sources: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("sqlite: load node sources: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: load node sources: %w", err)
	}
	record.Node.Metadata.SubscriptionIDs = ids
	if record.Manual {
		record.Node.Metadata.ImportedFrom = "manual"
	} else if len(ids) > 0 {
		record.Node.Metadata.ImportedFrom = "subscription"
	}
	return nil
}
