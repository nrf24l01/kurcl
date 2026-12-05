CREATE TABLE health_results (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    check_type TEXT NOT NULL,
    state TEXT NOT NULL,
    at TEXT NOT NULL,
    duration_ns INTEGER NOT NULL,
    latency_ns INTEGER,
    status_code INTEGER NOT NULL DEFAULT 0,
    error_category TEXT NOT NULL DEFAULT '',
    target TEXT NOT NULL DEFAULT '',
    in_progress INTEGER NOT NULL DEFAULT 0 CHECK (in_progress IN (0, 1)),
    samples_total INTEGER NOT NULL DEFAULT 0,
    samples_failed INTEGER NOT NULL DEFAULT 0,
    failure_reason TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (node_id, check_type)
);
