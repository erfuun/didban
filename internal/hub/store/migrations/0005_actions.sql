-- The audit of named actions (design spec §7.5): one row per run, kept after
-- it finishes. state is running, ok, failed or lost (the hub could no longer
-- reach the agent that was running it). Timestamps are Unix nanoseconds from
-- the hub clock, 0 meaning "not yet".
CREATE TABLE action_runs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    host        TEXT    NOT NULL,
    action_id   TEXT    NOT NULL,
    label       TEXT    NOT NULL,
    project     TEXT    NOT NULL,
    service     TEXT    NOT NULL,
    kind        TEXT    NOT NULL,
    actor       TEXT    NOT NULL,
    agent_run   TEXT    NOT NULL,
    state       TEXT    NOT NULL,
    exit_code   INTEGER NOT NULL DEFAULT 0,
    error       TEXT    NOT NULL DEFAULT '',
    output      TEXT    NOT NULL DEFAULT '',
    started_ns  INTEGER NOT NULL,
    finished_ns INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX action_runs_started ON action_runs (started_ns DESC);
CREATE INDEX action_runs_open ON action_runs (state) WHERE state = 'running';
