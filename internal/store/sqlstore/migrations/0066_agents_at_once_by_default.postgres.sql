-- How many runs the agents take at once is kept only when an install admin
-- chose it; none is the code's default (core.AgentsParallelDefault), so a
-- new default reaches every install that never chose.
ALTER TABLE agent_settings ALTER COLUMN parallel DROP NOT NULL;
-- Until now every install kept a number, the default of 2 as well. A 2 no
-- admin ever sent, as the audit log tells, was that default.
UPDATE agent_settings SET parallel = NULL WHERE parallel = 2 AND NOT EXISTS (
    SELECT 1 FROM audit_log WHERE action = 'agents.updated' AND data ->> 'parallel' IS NOT NULL);
