-- SQLite cannot change a table's CHECK constraint in place: remake accounts
-- with api_key, workspace_id, name and removed_at, copying rows back with
-- REPLACE so UpgradeLoaded skips it on a restore.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE accounts_before AS SELECT * FROM accounts;
DROP TABLE accounts;
CREATE TABLE accounts (
    id            {{ID}} PRIMARY KEY,
    kind          TEXT NOT NULL CHECK (kind IN ('host_login', 'api_key')),
    program       TEXT NOT NULL REFERENCES programs (program),
    workspace_id  {{ID}} REFERENCES workspaces (id),
    name          TEXT NOT NULL DEFAULT '',
    held_until    {{TS}},
    held_reason   TEXT CHECK (held_reason IN ('usage_limit')),
    limit_streak  {{INT}} NOT NULL DEFAULT 0 CHECK (limit_streak >= 0),
    limit_seq     {{BIGINT}} NOT NULL DEFAULT 0 CHECK (limit_seq >= 0),
    created_at    {{TS}} NOT NULL,
    removed_at    {{TS}},
    UNIQUE (id, program),
    CHECK (kind <> 'host_login' OR (workspace_id IS NULL AND name = '' AND removed_at IS NULL)),
    CHECK (kind <> 'api_key' OR name <> ''),
    CHECK ((held_until IS NULL) = (held_reason IS NULL)),
    CHECK (held_until IS NULL OR limit_streak >= 1)
);
CREATE UNIQUE INDEX accounts_ws_name ON accounts (workspace_id, name) WHERE workspace_id IS NOT NULL AND kind = 'api_key' AND removed_at IS NULL;
CREATE UNIQUE INDEX accounts_install_name ON accounts (name) WHERE workspace_id IS NULL AND kind = 'api_key' AND removed_at IS NULL;
REPLACE INTO accounts (id, kind, program, workspace_id, name, held_until, held_reason, limit_streak, limit_seq, created_at, removed_at)
SELECT id, kind, program, NULL, '', held_until, held_reason, limit_streak, limit_seq, created_at, NULL
FROM accounts_before;
DROP TABLE accounts_before;

ALTER TABLE members ADD COLUMN account_id {{ID}} REFERENCES accounts (id);
