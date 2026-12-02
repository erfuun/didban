-- Settings are JSON values by key; the Telegram bot token lives in one of them.
-- Timestamps are Unix nanoseconds from the hub clock, 0 meaning "never".
CREATE TABLE settings (
    key        TEXT    PRIMARY KEY,
    value      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
);

-- One row per alert that is firing right now, and per alert that has resolved
-- but whose "recovered" message is not sent yet (resolved_ns is not 0). It
-- survives a restart so the hub neither announces an alert twice nor loses a
-- recovery.
CREATE TABLE alert_state (
    key         TEXT    PRIMARY KEY,
    rule        TEXT    NOT NULL,
    title       TEXT    NOT NULL,
    link        TEXT    NOT NULL,
    severity    TEXT    NOT NULL,
    since_ns    INTEGER NOT NULL,
    notified_ns INTEGER NOT NULL DEFAULT 0,
    resolved_ns INTEGER NOT NULL DEFAULT 0,
    history_id  INTEGER NOT NULL DEFAULT 0
);

-- Every firing, and when it resolved (0 while firing, and for events that
-- have no resolution, such as a new error group).
CREATE TABLE alert_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    key         TEXT    NOT NULL,
    rule        TEXT    NOT NULL,
    title       TEXT    NOT NULL,
    link        TEXT    NOT NULL,
    severity    TEXT    NOT NULL,
    event       INTEGER NOT NULL DEFAULT 0,
    fired_ns    INTEGER NOT NULL,
    resolved_ns INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX alert_history_fired ON alert_history (fired_ns DESC);

-- A mute silences messages, not detection: the alert still shows as firing.
-- kind is 'rule' (target is a rule name) or 'alert' (target is an alert key).
-- until_resolved lasts until the alert it names stops firing.
CREATE TABLE alert_mutes (
    kind           TEXT    NOT NULL,
    target         TEXT    NOT NULL,
    until_ns       INTEGER NOT NULL DEFAULT 0,
    until_resolved INTEGER NOT NULL DEFAULT 0,
    created_ns     INTEGER NOT NULL,
    PRIMARY KEY (kind, target)
);
