-- A client let in as an agent keeps no token: OAuth works as the person
-- only. A helper made for one task ended with its task; with the mark of
-- that task gone it would never end, so each helper still standing is
-- suspended now and every token of a helper revoked, before the marks go.
UPDATE api_tokens SET revoked_at = (EXTRACT(EPOCH FROM now()) * 1000)::BIGINT
WHERE revoked_at IS NULL AND kind = 'oauth' AND user_id IN (SELECT id FROM users WHERE kind = 'agent');
UPDATE api_tokens SET revoked_at = (EXTRACT(EPOCH FROM now()) * 1000)::BIGINT
WHERE revoked_at IS NULL AND EXISTS (SELECT 1 FROM members m
    WHERE m.workspace_id = api_tokens.workspace_id AND m.user_id = api_tokens.user_id AND m.delegated_task IS NOT NULL);
UPDATE members SET suspended_at = (EXTRACT(EPOCH FROM now()) * 1000)::BIGINT
WHERE delegated_task IS NOT NULL AND suspended_at IS NULL AND removed_at IS NULL;
ALTER TABLE members DROP COLUMN delegated_by;
ALTER TABLE members DROP COLUMN delegated_task;
-- The person responsible for an agent goes, with the check that required
-- one (the table's first unnamed check, which Postgres named users_check).
-- An agent still belongs to one workspace.
ALTER TABLE users DROP CONSTRAINT users_check;
ALTER TABLE users DROP COLUMN responsible_id;
ALTER TABLE users ADD CONSTRAINT users_agent_workspace CHECK (kind = 'person' OR workspace_id IS NOT NULL);
