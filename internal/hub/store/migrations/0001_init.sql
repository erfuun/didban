CREATE TABLE users (
    username      TEXT PRIMARY KEY,
    password_hash TEXT NOT NULL
);

-- Only the hash of the session token is stored, never the token itself.
CREATE TABLE sessions (
    token_hash BLOB PRIMARY KEY,
    csrf       TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL
);

CREATE TABLE cursors (
    host            TEXT    NOT NULL,
    stream          TEXT    NOT NULL,
    time_ns         INTEGER NOT NULL,
    same_time_count INTEGER NOT NULL,
    connected_at    INTEGER NOT NULL,
    PRIMARY KEY (host, stream)
);

CREATE TABLE outages (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    host    TEXT    NOT NULL,
    stream  TEXT    NOT NULL,
    from_ns INTEGER NOT NULL,
    to_ns   INTEGER NOT NULL
);
CREATE INDEX outages_host_from ON outages (host, from_ns);
