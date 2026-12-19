-- API-key accounts (Phase 5B, runners design v3.2 §7): workspace-owned or
-- install-level API-key credentials, kept separate from host_logins.
-- Workspace-owned keys reference a row in secrets; install-level keys keep
-- their sealed value here. obs_seq increments at every grant so runs.login_seq
-- and per-account usage-limit holds work identically to host_logins.
CREATE TABLE account_api_keys (
    account_id   {{ID}} PRIMARY KEY,
    program      TEXT NOT NULL,
    workspace_id {{ID}} REFERENCES workspaces (id),
    secret_id    {{ID}} REFERENCES secrets (id),
    value        TEXT NOT NULL DEFAULT '',
    obs_seq      {{BIGINT}} NOT NULL DEFAULT 0 CHECK (obs_seq >= 0),
    created_by   {{ID}} REFERENCES users (id),
    updated_at   {{TS}} NOT NULL,
    FOREIGN KEY (account_id, program) REFERENCES accounts (id, program),
    CHECK ((workspace_id IS NULL) = (secret_id IS NULL)),
    CHECK ((workspace_id IS NULL) = (value <> ''))
);
CREATE INDEX account_api_keys_secret ON account_api_keys (secret_id) WHERE secret_id IS NOT NULL;
