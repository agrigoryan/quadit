-- Whose settings the agents' programs work with: what Quadit gives them
-- (clean), or the computer's own, as in its person's terminal (personal).
ALTER TABLE agent_settings ADD COLUMN setup TEXT NOT NULL DEFAULT 'clean' CHECK (setup IN ('clean', 'personal'));
