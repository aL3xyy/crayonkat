-- What the Connection page measured. A router, the internet or a game server.
CREATE TABLE net_places (
    id   INTEGER PRIMARY KEY,
    name TEXT NOT NULL UNIQUE  -- 'router', 'internet' or the ID of a game server
) STRICT;

-- One minute of one place, summed up.
CREATE TABLE net_minutes (
    place_id  INTEGER NOT NULL REFERENCES net_places(id),
    minute    INTEGER NOT NULL,  -- its start, Unix seconds
    sent      INTEGER NOT NULL,  -- fewer than 60 if part of it wasn't measured
    lost      INTEGER NOT NULL,
    avg_us    INTEGER,           -- NULL if nothing came back
    worst_us  INTEGER,
    jitter_us INTEGER,
    PRIMARY KEY (place_id, minute)
) STRICT, WITHOUT ROWID;

-- The same minute second by second, kept for a shorter time.
CREATE TABLE net_seconds (
    place_id INTEGER NOT NULL REFERENCES net_places(id),
    minute   INTEGER NOT NULL,
    pings    BLOB NOT NULL,  -- 60 connection.Ping, 2 bytes each, low byte first
    PRIMARY KEY (place_id, minute)
) STRICT, WITHOUT ROWID;
