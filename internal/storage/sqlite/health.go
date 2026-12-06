package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
	"github.com/Technik12345/kurcl/internal/storage"
)

// RecordHealth stores a completed result separately from an in-progress marker.
// An in-progress record never overwrites the last known completed health state.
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
	if record.InProgress {
		_, err := db.sql.ExecContext(ctx, `INSERT INTO health_in_progress
			(node_id, check_type, state, outcome, at, duration_ns, latency_ns, status_code, expected_status, error_category, target,
			 failure_code, samples_total, samples_failed, failure_reason)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(node_id, check_type) DO UPDATE SET
				state = excluded.state,
				outcome = excluded.outcome,
				at = excluded.at,
				duration_ns = excluded.duration_ns,
				latency_ns = excluded.latency_ns,
				status_code = excluded.status_code,
				expected_status = excluded.expected_status,
				error_category = excluded.error_category,
				target = excluded.target,
				failure_code = excluded.failure_code,
				samples_total = excluded.samples_total,
				samples_failed = excluded.samples_failed,
				failure_reason = excluded.failure_reason`,
			string(record.NodeID), record.CheckType, record.State, record.Outcome, formatTime(record.At),
			record.Duration.Nanoseconds(), latency, record.StatusCode, record.ExpectedStatus,
			record.ErrorCategory, record.Target, record.FailureCode,
			record.SamplesTotal, record.SamplesFailed, record.FailureReason)
		if err != nil {
			if isForeignKeyViolation(err) {
				return storage.ErrNotFound
			}
			return fmt.Errorf("sqlite: record in-progress health: %w", err)
		}
		return nil
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin health record: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO health_results
		(node_id, check_type, state, outcome, at, duration_ns, latency_ns, status_code, expected_status, error_category, target,
		 failure_code, in_progress, samples_total, samples_failed, failure_reason)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)
		ON CONFLICT(node_id, check_type) DO UPDATE SET
			state = excluded.state,
			outcome = excluded.outcome,
			at = excluded.at,
			duration_ns = excluded.duration_ns,
			latency_ns = excluded.latency_ns,
			status_code = excluded.status_code,
			expected_status = excluded.expected_status,
			error_category = excluded.error_category,
			target = excluded.target,
			failure_code = excluded.failure_code,
			in_progress = 0,
			samples_total = excluded.samples_total,
			samples_failed = excluded.samples_failed,
			failure_reason = excluded.failure_reason`,
		string(record.NodeID), record.CheckType, record.State, record.Outcome, formatTime(record.At),
		record.Duration.Nanoseconds(), latency, record.StatusCode, record.ExpectedStatus,
		record.ErrorCategory, record.Target, record.FailureCode,
		record.SamplesTotal, record.SamplesFailed, record.FailureReason); err != nil {
		if isForeignKeyViolation(err) {
			return storage.ErrNotFound
		}
		return fmt.Errorf("sqlite: record health: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM health_in_progress WHERE node_id = ? AND check_type = ?`,
		string(record.NodeID), record.CheckType); err != nil {
		return fmt.Errorf("sqlite: clear in-progress health: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit health record: %w", err)
	}
	return nil
}

// ListHealth returns the last completed result and, when present, the current
// in-progress marker as separate records. A caller can distinguish them by
// InProgress.
func (db *DB) ListHealth(ctx context.Context, nodeID node.ID) ([]storage.HealthRecord, error) {
	completed, err := db.queryHealth(ctx, `SELECT node_id, check_type, state, outcome, at, duration_ns, latency_ns,
		status_code, expected_status, error_category, target, failure_code, 0, samples_total, samples_failed, failure_reason
		FROM health_results WHERE node_id = ? ORDER BY check_type`, nodeID)
	if err != nil {
		return nil, err
	}
	inProgress, err := db.queryHealth(ctx, `SELECT node_id, check_type, state, outcome, at, duration_ns, latency_ns,
		status_code, expected_status, error_category, target, failure_code, 1, samples_total, samples_failed, failure_reason
		FROM health_in_progress WHERE node_id = ? ORDER BY check_type`, nodeID)
	if err != nil {
		return nil, err
	}
	records := append(completed, inProgress...)
	sort.Slice(records, func(i, j int) bool {
		if records[i].CheckType != records[j].CheckType {
			return records[i].CheckType < records[j].CheckType
		}
		return !records[i].InProgress && records[j].InProgress
	})
	return records, nil
}

func (db *DB) queryHealth(ctx context.Context, query string, nodeID node.ID) ([]storage.HealthRecord, error) {
	rows, err := db.sql.QueryContext(ctx, query, string(nodeID))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list health: %w", err)
	}
	var records []storage.HealthRecord
	for rows.Next() {
		var record storage.HealthRecord
		var id string
		var at string
		var durationNS int64
		var latencyNS sql.NullInt64
		var inProgress int
		if err := rows.Scan(&id, &record.CheckType, &record.State, &record.Outcome, &at, &durationNS, &latencyNS,
			&record.StatusCode, &record.ExpectedStatus, &record.ErrorCategory, &record.Target, &record.FailureCode, &inProgress,
			&record.SamplesTotal, &record.SamplesFailed, &record.FailureReason); err != nil {
			rows.Close()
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
			rows.Close()
			return nil, fmt.Errorf("sqlite: list health: %w", err)
		}
		record.At = parsed
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("sqlite: list health: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("sqlite: list health: %w", err)
	}
	return records, nil
}

func isForeignKeyViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "foreign key constraint failed")
}
