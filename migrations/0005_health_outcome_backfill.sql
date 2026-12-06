-- Backfill the 0004 projection fields for databases created before it and
-- persist the typed check failure code.

ALTER TABLE health_results ADD COLUMN failure_code TEXT NOT NULL DEFAULT '';
ALTER TABLE health_in_progress ADD COLUMN failure_code TEXT NOT NULL DEFAULT '';

-- Outcome backfill. Existing rows carry the aggregate check state and, for the
-- legacy fallback "not needed" row, a failure_reason beginning with
-- "not_run:"/"not needed:". Never invent PASS: only a stored HEALTHY state maps
-- to PASS.
UPDATE health_results SET outcome = CASE
    WHEN state = 'HEALTHY' THEN 'PASS'
    WHEN state = 'UNHEALTHY' THEN 'FAIL'
    WHEN state = 'DISABLED' THEN 'SKIPPED'
    WHEN state = 'INCOMPATIBLE' THEN 'UNSUPPORTED'
    WHEN state = 'UNKNOWN' AND (
        failure_reason LIKE 'not_run:%' OR
        failure_reason LIKE 'not needed:%' OR
        failure_reason LIKE 'not run:%'
    ) THEN 'NOT_NEEDED'
    WHEN state = 'UNKNOWN' AND failure_reason = '' THEN 'NOT_RUN'
    ELSE 'FAIL'
END
WHERE outcome = '';

UPDATE health_in_progress SET outcome = 'CHECKING' WHERE outcome = '';

-- Failure-code backfill from the stored outcome and probe failure category.
UPDATE health_results SET failure_code = CASE
    WHEN outcome = 'NOT_NEEDED' THEN 'PRIMARY_SUCCEEDED'
    WHEN outcome = 'PASS' THEN 'NONE'
    WHEN outcome IN ('NOT_RUN', 'SKIPPED', 'UNSUPPORTED', 'CHECKING') THEN 'CHECK_NOT_RUN'
    WHEN error_category IN ('timeout', 'network', 'dns', 'tls', 'http_status', 'core') THEN 'PROBE_UNAVAILABLE'
    WHEN error_category = 'rejected' THEN 'PROBE_UNSUPPORTED'
    WHEN error_category = 'canceled' THEN 'CHECK_NOT_RUN'
    ELSE 'PROBE_UNAVAILABLE'
END
WHERE failure_code = '';

UPDATE health_in_progress SET failure_code = 'CHECK_NOT_RUN' WHERE failure_code = '';
