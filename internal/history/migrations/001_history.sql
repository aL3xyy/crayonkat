-- One row per site that was ever checked.
CREATE TABLE monitors (
    id     INTEGER PRIMARY KEY,
    name   TEXT NOT NULL,
    target TEXT NOT NULL,
    UNIQUE (name, target)
) STRICT;

-- Every check, kept for a short time.
CREATE TABLE checks (
    monitor_id  INTEGER NOT NULL REFERENCES monitors(id),
    at          INTEGER NOT NULL,  -- when it finished, Unix milliseconds
    status      TEXT NOT NULL,
    reason      TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    latency_us  INTEGER NOT NULL,
    cert_expiry INTEGER,           -- Unix seconds, NULL unless the check spoke TLS
    PRIMARY KEY (monitor_id, at)
) STRICT, WITHOUT ROWID;

-- Totals per hour, kept for longer.
CREATE TABLE hours (
    monitor_id INTEGER NOT NULL REFERENCES monitors(id),
    hour       INTEGER NOT NULL,   -- start of the hour in UTC, Unix seconds
    up         INTEGER NOT NULL,   -- UP and DEGRADED
    down       INTEGER NOT NULL,
    PRIMARY KEY (monitor_id, hour)
) STRICT, WITHOUT ROWID;

-- One row per outage.
CREATE TABLE incidents (
    id         INTEGER PRIMARY KEY,
    monitor_id INTEGER NOT NULL REFERENCES monitors(id),
    started_at INTEGER NOT NULL,   -- the first failed check, Unix milliseconds
    ended_at   INTEGER,            -- NULL while it's still down
    ended_by   TEXT,               -- 'recovered' or 'removed', NULL while it's still down
    reason     TEXT NOT NULL
) STRICT;

CREATE INDEX incidents_by_monitor ON incidents (monitor_id, started_at);
