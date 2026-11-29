-- Timestamps are Unix nanoseconds taken from the hub clock. Rollup ts is the
-- start of a 5-minute window.
CREATE TABLE host_samples (
    host     TEXT    NOT NULL,
    ts       INTEGER NOT NULL,
    cpu      REAL    NOT NULL,
    load1    REAL    NOT NULL,
    mem_pct  REAL    NOT NULL,
    disk_max REAL    NOT NULL,
    PRIMARY KEY (host, ts)
) WITHOUT ROWID;

CREATE TABLE container_samples (
    host          TEXT    NOT NULL,
    container     TEXT    NOT NULL,
    ts            INTEGER NOT NULL,
    cpu           REAL    NOT NULL,
    mem_bytes     INTEGER NOT NULL,
    restart_count INTEGER NOT NULL,
    PRIMARY KEY (host, container, ts)
) WITHOUT ROWID;

CREATE TABLE host_rollups (
    host         TEXT    NOT NULL,
    ts           INTEGER NOT NULL,
    avg_cpu      REAL    NOT NULL,
    max_cpu      REAL    NOT NULL,
    avg_load1    REAL    NOT NULL,
    max_load1    REAL    NOT NULL,
    avg_mem_pct  REAL    NOT NULL,
    max_mem_pct  REAL    NOT NULL,
    avg_disk_max REAL    NOT NULL,
    max_disk_max REAL    NOT NULL,
    PRIMARY KEY (host, ts)
) WITHOUT ROWID;

CREATE TABLE container_rollups (
    host          TEXT    NOT NULL,
    container     TEXT    NOT NULL,
    ts            INTEGER NOT NULL,
    avg_cpu       REAL    NOT NULL,
    max_cpu       REAL    NOT NULL,
    avg_mem_bytes REAL    NOT NULL,
    max_mem_bytes INTEGER NOT NULL,
    restart_count INTEGER NOT NULL,
    PRIMARY KEY (host, container, ts)
) WITHOUT ROWID;
