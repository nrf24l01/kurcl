package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

func (db *DB) RecordHealth(ctx context.Context, record storage.HealthRecord) error {
	if record.NodeID == "" || record.CheckType == "" {
		return fmt.Errorf("%w: health node id and check type are required", storage.ErrInvalid)
	}
	if record.At.IsZero() {
		record.At = time.Now()
	}
	var latency any
	if record.HasLatency {
		latency = record.Latency.Nanoseconds()
	}
	_, err := db.sql.ExecContext(ctx, `INSERT INTO health_results
		(node_id, check_type, state, at, duration_ns, latency_ns, status_code, error_category, target,
		 in_progress, samples_total, samples_failed, failure_reason)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, check_type) DO UPDATE SET
			state = excluded.state,
			at = excluded.at,
			duration_ns = excluded.duration_ns,
			latency_ns = excluded.latency_ns,
			status_code = excluded.status_code,
			error_category = excluded.error_category,
			target = excluded.target,
			in_progress = excluded.in_progress,
			samples_total = excluded.samples_total,
			samples_failed = excluded.samples_failed,
			failure_reason = excluded.failure_reason`,
		string(record.NodeID), record.CheckType, record.State, formatTime(record.At),
		record.Duration.Nanoseconds(), latency, record.StatusCode, record.ErrorCategory, record.Target,
		boolInt(record.InProgress), record.SamplesTotal, record.SamplesFailed, record.FailureReason)
	if err != nil {
		if isForeignKeyViolation(err) {
			return storage.ErrNotFound
		}
		return fmt.Errorf("sqlite: record health: %w", err)
	}
	return nil
}

func (db *DB) ListHealth(ctx context.Context, nodeID node.ID) ([]storage.HealthRecord, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT node_id, check_type, state, at, duration_ns, latency_ns,
		status_code, error_category, target, in_progress, samples_total, samples_failed, failure_reason
		FROM health_results WHERE node_id = ? ORDER BY check_type`, string(nodeID))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list health: %w", err)
	}
	defer rows.Close()
	var records []storage.HealthRecord
	for rows.Next() {
		var record storage.HealthRecord
		var id string
		var at string
		var durationNS int64
		var latencyNS sql.NullInt64
		var inProgress int
		if err := rows.Scan(&id, &record.CheckType, &record.State, &at, &durationNS, &latencyNS,
			&record.StatusCode, &record.ErrorCategory, &record.Target, &inProgress,
			&record.SamplesTotal, &record.SamplesFailed, &record.FailureReason); err != nil {
			return nil, fmt.Errorf("sqlite: list health: %w", err)
		}
		record.NodeID = node.ID(id)
		record.Duration = time.Duration(durationNS)
		if latencyNS.Valid {
			record.HasLatency = true
			record.Latency = time.Duration(latencyNS.Int64)
		}
		record.InProgress = inProgress == 1
		parsed, err := parseTime(sql.NullString{String: at, Valid: at != ""})
		if err != nil {
			return nil, fmt.Errorf("sqlite: list health: %w", err)
		}
		record.At = parsed
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: list health: %w", err)
	}
	return records, nil
}

func isForeignKeyViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "foreign key constraint failed")
}
