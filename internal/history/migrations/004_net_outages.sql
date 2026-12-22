-- Times without internet on this machine, from the Connection page.
CREATE TABLE net_outages (
    started_at INTEGER PRIMARY KEY,  -- the first ping without an answer, Unix seconds
    ended_at   INTEGER NOT NULL,     -- the first answer after it, or the last ping known to be lost
    state      TEXT NOT NULL,        -- 'going', 'over', or 'unseen' if nobody measured the end
    cause      TEXT NOT NULL         -- 'provider', 'home', 'home or provider' or 'pc'
) STRICT;
