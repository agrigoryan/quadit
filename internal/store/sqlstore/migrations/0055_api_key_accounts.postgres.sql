-- Postgres: extend accounts for install-level and workspace-owned API-key
-- accounts, and link members.account_id to (accounts.id, accounts.program).
ALTER TABLE accounts DROP CONSTRAINT accounts_kind_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_kind_check CHECK (kind IN ('host_login', 'api_key'));
ALTER TABLE accounts ADD COLUMN workspace_id UUID REFERENCES workspaces (id);
ALTER TABLE accounts ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE accounts ADD COLUMN removed_at BIGINT;
ALTER TABLE accounts ADD CONSTRAINT accounts_host_login_shape CHECK (kind <> 'host_login' OR (workspace_id IS NULL AND name = '' AND removed_at IS NULL));
ALTER TABLE accounts ADD CONSTRAINT accounts_api_key_name CHECK (kind <> 'api_key' OR name <> '');
CREATE UNIQUE INDEX accounts_ws_name ON accounts (workspace_id, name) WHERE workspace_id IS NOT NULL AND kind = 'api_key' AND removed_at IS NULL;
CREATE UNIQUE INDEX accounts_install_name ON accounts (name) WHERE workspace_id IS NULL AND kind = 'api_key' AND removed_at IS NULL;

ALTER TABLE members ADD COLUMN account_id UUID;
ALTER TABLE members ADD CONSTRAINT members_account_fkey FOREIGN KEY (account_id, program) REFERENCES accounts (id, program);
