CREATE TABLE error_groups (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    key              TEXT    NOT NULL UNIQUE,
    title            TEXT    NOT NULL,
    project          TEXT    NOT NULL,
    first_seen       INTEGER NOT NULL,
    last_seen        INTEGER NOT NULL,
    count            INTEGER NOT NULL,
    status           TEXT    NOT NULL CHECK (status IN ('new', 'seen', 'resolved', 'ignored')),
    sample_host      TEXT    NOT NULL,
    sample_container TEXT    NOT NULL,
    sample_time      INTEGER NOT NULL
);
CREATE INDEX error_groups_last_seen ON error_groups (last_seen);

CREATE TABLE error_group_services (
    group_id INTEGER NOT NULL REFERENCES error_groups (id) ON DELETE CASCADE,
    service  TEXT    NOT NULL,
    PRIMARY KEY (group_id, service)
);

-- One counter per group and UTC hour; hour_unix is in Unix seconds.
CREATE TABLE error_group_hours (
    group_id  INTEGER NOT NULL REFERENCES error_groups (id) ON DELETE CASCADE,
    hour_unix INTEGER NOT NULL,
    count     INTEGER NOT NULL,
    PRIMARY KEY (group_id, hour_unix)
);
