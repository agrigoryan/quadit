-- Since when nothing came of a run's agent, which was asked to look at what
-- it waits for and did not answer.
ALTER TABLE runs ADD COLUMN quiet_since {{TS}};
