-- What a reviewer saw beside what holds a change up: kept apart from it, as
-- nobody has to work on it.
ALTER TABLE reviews ADD COLUMN notes {{JSON}};
