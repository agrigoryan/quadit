-- The run a line of work goes back to: the one a person's own words started
-- (core.Run.Root); and whether a run left something new on its branch. What
-- tells agents going in circles from a project at work.
ALTER TABLE runs ADD COLUMN root {{ID}};
ALTER TABLE runs ADD COLUMN moved {{BOOL}} NOT NULL DEFAULT FALSE;
CREATE INDEX runs_root ON runs (root, requested_at);
