-- Warm sessions are gone: every run starts its program afresh and goes on
-- in its session by id, so the switch for them has nothing left to set.
ALTER TABLE agent_settings DROP COLUMN warm_sessions;
