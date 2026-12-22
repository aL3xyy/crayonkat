-- What the spikes of a game looked like, as JSON: {"wifi":3,"provider":1}. It's
-- only ever read as a whole. '' for a game from before this.
ALTER TABLE net_games ADD COLUMN causes TEXT NOT NULL DEFAULT '';
