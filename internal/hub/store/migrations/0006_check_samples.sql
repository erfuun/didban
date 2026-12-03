-- One row per run of an agent check, for latency percentiles and availability.
-- ts is the hub time the run started (Unix nanoseconds): the poll time minus
-- the age the agent reported, so a result that is fetched twice is stored once.
-- latency_ms is NULL when the run reported none (a failed connection has no
-- latency, but still counts against availability).
CREATE TABLE check_samples (
    host       TEXT    NOT NULL,
    check_id   TEXT    NOT NULL,
    ts         INTEGER NOT NULL,
    status     TEXT    NOT NULL,
    latency_ms REAL,
    PRIMARY KEY (host, check_id, ts)
) WITHOUT ROWID;
