-- Additive TUI/API projection fields.

ALTER TABLE subscriptions ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
ALTER TABLE subscriptions ADD COLUMN last_attempt_at TEXT;
ALTER TABLE subscriptions ADD COLUMN last_success_at TEXT;
ALTER TABLE subscriptions ADD COLUMN fetch_mode TEXT NOT NULL DEFAULT 'direct';

UPDATE subscriptions SET last_success_at = last_refresh WHERE last_refresh IS NOT NULL;
UPDATE subscriptions SET last_attempt_at = last_refresh WHERE last_refresh IS NOT NULL;

ALTER TABLE health_results ADD COLUMN outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE health_results ADD COLUMN expected_status INTEGER NOT NULL DEFAULT 0;

ALTER TABLE health_in_progress ADD COLUMN outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE health_in_progress ADD COLUMN expected_status INTEGER NOT NULL DEFAULT 0;
