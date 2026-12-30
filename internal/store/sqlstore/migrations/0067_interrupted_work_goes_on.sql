-- Work cut short as Quadit stopped under it goes on by itself, unless an
-- install admin turned that off. A run's restarts are how many times in a
-- row its work went on so.
ALTER TABLE agent_settings ADD COLUMN continue_interrupted {{BOOL}} NOT NULL DEFAULT TRUE;
ALTER TABLE runs ADD COLUMN restarts {{INT}} NOT NULL DEFAULT 0;
