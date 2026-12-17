-- How much of an agent's work a person's timeline shows: all of it ('',
-- until they choose, or all), quiet (its words, work that went well only
-- counted) or messages (its words, questions and errors). Each person's
-- own, as theme is.
ALTER TABLE users ADD COLUMN transcript TEXT NOT NULL DEFAULT '';
