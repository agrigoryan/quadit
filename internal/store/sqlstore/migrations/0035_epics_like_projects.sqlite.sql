-- A comment may be on an epic, and a link may be from one instead of a
-- task. SQLite cannot change a CHECK or a NOT NULL in place, so both
-- tables are made again and their rows copied over. The comments are
-- renamed out of the way first: their replies point at them, and a rename
-- carries that along, where dropping them under a copy would break it.
-- The copies are REPLACE, not INSERT: they are part of making the tables
-- again, and a restore, which runs again only the statements that change
-- rows (UpgradeLoaded), has the new tables already.
ALTER TABLE comments RENAME TO comments_old;
CREATE TABLE comments (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    task_id       {{ID}} REFERENCES tasks (id),
    doc_id        {{ID}},
    subject_type  TEXT NOT NULL CHECK (subject_type IN ('task', 'decision', 'decision_option', 'doc', 'doc_block', 'epic')),
    subject_id    {{ID}} NOT NULL,
    kind          TEXT NOT NULL DEFAULT 'comment',
    evidence      {{JSON}},
    resolved_at   {{TS}},
    parent_id     {{ID}} REFERENCES comments (id),
    author_id     {{ID}} NOT NULL REFERENCES users (id),
    body          TEXT NOT NULL,
    created_at    {{TS}} NOT NULL,
    edited_at     {{TS}},
    created_seq   {{BIGINT}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}},
    quote         TEXT,
    detached_at   {{TS}},
    session_id    {{ID}},
    epic_id       {{ID}} REFERENCES epics (id)
);
REPLACE INTO comments (id, workspace_id, task_id, doc_id, subject_type, subject_id, kind, evidence, resolved_at, parent_id, author_id, body,
    created_at, edited_at, created_seq, updated_seq, deleted_at, quote, detached_at, session_id)
SELECT id, workspace_id, task_id, doc_id, subject_type, subject_id, kind, evidence, resolved_at, parent_id, author_id, body,
    created_at, edited_at, created_seq, updated_seq, deleted_at, quote, detached_at, session_id FROM comments_old;
DROP TABLE comments_old;
CREATE INDEX comments_task ON comments (task_id, created_seq);
CREATE INDEX comments_subject ON comments (subject_type, subject_id, created_seq);
CREATE INDEX comments_epic ON comments (epic_id, created_seq);
CREATE TABLE task_links_new (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    task_id       {{ID}} REFERENCES tasks (id),
    kind          TEXT NOT NULL CHECK (kind IN ('branch', 'commit', 'pr', 'issue', 'url', 'doc')),
    url           TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    repo          TEXT NOT NULL DEFAULT '',
    ref           TEXT NOT NULL DEFAULT '',
    state         TEXT NOT NULL DEFAULT '',
    checks        TEXT NOT NULL DEFAULT '',
    data          {{JSON}},
    created_by    {{ID}} NOT NULL REFERENCES users (id),
    created_at    {{TS}} NOT NULL,
    updated_at    {{TS}} NOT NULL,
    updated_seq   {{BIGINT}} NOT NULL,
    deleted_at    {{TS}},
    epic_id       {{ID}} REFERENCES epics (id),
    -- A link is from a task or from an epic: one of them, never both.
    CHECK ((task_id IS NULL) <> (epic_id IS NULL))
);
REPLACE INTO task_links_new (id, workspace_id, task_id, kind, url, title, repo, ref, state, checks, data, created_by, created_at, updated_at, updated_seq, deleted_at)
SELECT id, workspace_id, task_id, kind, url, title, repo, ref, state, checks, data, created_by, created_at, updated_at, updated_seq, deleted_at FROM task_links;
DROP TABLE task_links;
ALTER TABLE task_links_new RENAME TO task_links;
CREATE INDEX task_links_task ON task_links (task_id);
CREATE INDEX task_links_ref ON task_links (workspace_id, kind, repo, ref);
CREATE INDEX task_links_epic ON task_links (epic_id);
