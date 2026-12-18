-- SQLite's part of 0051.
--
-- The case-insensitive lookup of a page by its title (0038), lost when
-- docs was made again.
CREATE INDEX docs_title ON docs (workspace_id, lower(title));

-- A watcher is of a subject of one kind in one workspace: a chat, a task,
-- a page or an epic may have the same id (the client chooses it), and the
-- watchers of one are not the other's. SQLite changes a key by making
-- the table again.
CREATE TABLE watchers_by_kind (
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    user_id       {{ID}} NOT NULL REFERENCES users (id),
    subject_type  TEXT NOT NULL,
    subject_id    {{ID}} NOT NULL,
    created_at    {{TS}} NOT NULL,
    PRIMARY KEY (workspace_id, subject_type, subject_id, user_id)
);
INSERT INTO watchers_by_kind (workspace_id, user_id, subject_type, subject_id, created_at)
    SELECT workspace_id, user_id, subject_type, subject_id, created_at FROM watchers;
DROP TABLE watchers;
ALTER TABLE watchers_by_kind RENAME TO watchers;
CREATE INDEX watchers_user ON watchers (workspace_id, user_id);
