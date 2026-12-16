-- The person responsible for an agent goes, with the check that required
-- one (the table's first unnamed check, which Postgres named users_check).
-- An agent still belongs to one workspace.
ALTER TABLE users DROP CONSTRAINT users_check;
ALTER TABLE users DROP COLUMN responsible_id;
ALTER TABLE users ADD CONSTRAINT users_agent_workspace CHECK (kind = 'person' OR workspace_id IS NOT NULL);
