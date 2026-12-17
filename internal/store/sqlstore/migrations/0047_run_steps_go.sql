-- A run's steps go: what a run did is its transcript (run_items, 0044).
-- The records of the steps reports its computer sent go with them.
ALTER TABLE runs DROP COLUMN steps;
ALTER TABLE runs DROP COLUMN steps_dropped;
DELETE FROM changes WHERE type = 'run.steps';
