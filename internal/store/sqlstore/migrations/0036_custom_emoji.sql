-- A workspace's own emoji: images uploaded once, each under a name, and
-- used as an icon anywhere as "emoji:" and the id.
CREATE TABLE custom_emoji (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    name          TEXT NOT NULL,
    file_id       {{ID}} NOT NULL REFERENCES files (id),
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}}
);
-- A name is one emoji's while it is out of the trash.
CREATE UNIQUE INDEX custom_emoji_name ON custom_emoji (workspace_id, name) WHERE deleted_at IS NULL;
