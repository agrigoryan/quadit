-- A client let in as an agent keeps no token: OAuth works as the person
-- only. A helper made for one task ended with its task; with the mark of
-- that task gone it would never end, so each helper still standing is
-- suspended now and every token of a helper revoked, before the marks go.
UPDATE api_tokens SET revoked_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
WHERE revoked_at IS NULL AND kind = 'oauth' AND user_id IN (SELECT id FROM users WHERE kind = 'agent');
UPDATE api_tokens SET revoked_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
WHERE revoked_at IS NULL AND EXISTS (SELECT 1 FROM members m
    WHERE m.workspace_id = api_tokens.workspace_id AND m.user_id = api_tokens.user_id AND m.delegated_task IS NOT NULL);
UPDATE members SET suspended_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
WHERE delegated_task IS NOT NULL AND suspended_at IS NULL AND removed_at IS NULL;
ALTER TABLE members DROP COLUMN delegated_by;
ALTER TABLE members DROP COLUMN delegated_task;
-- The person responsible for an agent goes, with the check that required
-- one. An agent still belongs to one workspace. SQLite cannot drop a
-- column a check names, so the table is made again without it and its rows
-- copied back, as version 20 did: the checks of the tables that point at
-- users wait for the end of the upgrade (defer_foreign_keys). The copy back
-- is REPLACE, not INSERT: a restore, which runs again only the statements
-- that change rows, has the new table already.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE users_before AS SELECT * FROM users;
DROP TABLE users;
CREATE TABLE users (
    id              {{ID}} PRIMARY KEY,
    kind            TEXT NOT NULL CHECK (kind IN ('person', 'agent')),
    name            TEXT NOT NULL,
    email           TEXT,
    avatar          TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    timezone        TEXT NOT NULL DEFAULT '',
    theme           TEXT NOT NULL DEFAULT '',
    locale          TEXT NOT NULL DEFAULT '',
    password_hash   TEXT,
    totp_secret     TEXT,
    totp_at         {{TS}},
    is_admin        {{BOOL}} NOT NULL DEFAULT FALSE,
    notify          {{JSON}},
    workspace_id    {{ID}} REFERENCES workspaces (id),
    created_by      {{ID}} REFERENCES users (id),
    created_at      {{TS}} NOT NULL,
    updated_at      {{TS}} NOT NULL,
    last_seen_at    {{TS}},
    disabled_at     {{TS}},
    deleted_at      {{TS}},
    CHECK (kind = 'person' OR workspace_id IS NOT NULL)
);
CREATE UNIQUE INDEX users_email ON users (email) WHERE email IS NOT NULL AND deleted_at IS NULL;
REPLACE INTO users (id, kind, name, email, avatar, description, timezone, theme, locale, password_hash, totp_secret, totp_at,
    is_admin, notify, workspace_id, created_by, created_at, updated_at, last_seen_at, disabled_at, deleted_at)
SELECT id, kind, name, email, avatar, description, timezone, theme, locale, password_hash, totp_secret, totp_at,
    is_admin, notify, workspace_id, created_by, created_at, updated_at, last_seen_at, disabled_at, deleted_at
FROM users_before;
DROP TABLE users_before;
