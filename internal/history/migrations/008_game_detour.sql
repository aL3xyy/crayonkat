-- The detour the traffic to the game server took, as JSON with both pings in
-- nanoseconds: {"ping":138000000,"near_ping":64000000}. '' if there was none.
ALTER TABLE net_games ADD COLUMN detour TEXT NOT NULL DEFAULT '';
