-- The last warning that went out about a certificate. A renewed one has a new
-- expiry date, so its warnings start over.
CREATE TABLE cert_warnings (
    monitor_id INTEGER NOT NULL REFERENCES monitors(id),
    expiry     INTEGER NOT NULL,   -- Unix seconds
    days       INTEGER NOT NULL,   -- the limit it was about: 14, 7, 3 or 1
    PRIMARY KEY (monitor_id, expiry)
) STRICT, WITHOUT ROWID;
