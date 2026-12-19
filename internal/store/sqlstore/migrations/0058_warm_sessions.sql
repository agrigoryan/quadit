-- Warm sessions (Phase 5E): allow keeping idle agent CLI processes alive
-- across follow-up turns in host mode for faster response times.
ALTER TABLE agent_settings ADD COLUMN warm_sessions {{BOOL}} NOT NULL DEFAULT FALSE CHECK (warm_sessions IN (FALSE, TRUE));
