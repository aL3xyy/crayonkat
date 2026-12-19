-- When the alerts about an outage went out, Unix milliseconds. NULL means
-- nobody was told.
ALTER TABLE incidents ADD COLUMN down_sent_at INTEGER;
ALTER TABLE incidents ADD COLUMN recovered_sent_at INTEGER;
