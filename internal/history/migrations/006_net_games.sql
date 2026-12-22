-- Times a game was open on this machine, from the Connection page. Another
-- server of the same game starts another one.
CREATE TABLE net_games (
    started_at INTEGER PRIMARY KEY,  -- Unix seconds
    ended_at   INTEGER NOT NULL,     -- the last time it was seen running
    state      TEXT NOT NULL,        -- like in net_outages
    game       TEXT NOT NULL,
    server     TEXT NOT NULL,        -- the ID of the game server, '' if none was watched
    link       TEXT NOT NULL,        -- 'wifi', 'cable' or '' if it couldn't tell
    sent       INTEGER NOT NULL,
    lost       INTEGER NOT NULL,
    avg_us     INTEGER NOT NULL,     -- these three are 0 if nothing came back
    worst_us   INTEGER NOT NULL,
    jitter_us  INTEGER NOT NULL,
    spikes     INTEGER NOT NULL
) STRICT;
