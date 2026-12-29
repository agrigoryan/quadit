-- A chat belongs to one project or to one person, and each has one main
-- chat. SQLite cannot drop the columns its checks and keys name: remake
-- chats, copying its rows with REPLACE so UpgradeLoaded skips it on a
-- restore (backup's load gives an older archive's rows their owner).
-- The upgrade is refused before this when an owner has more than one chat
-- or a chat is in the trash, so every chat here is its owner's main one.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE chats_before AS SELECT * FROM chats;
DROP TABLE chats;
CREATE TABLE chats (
    id               {{ID}} PRIMARY KEY,
    workspace_id     {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id        {{ID}} NOT NULL UNIQUE,
    thread_kind      TEXT NOT NULL DEFAULT 'chat' CHECK (thread_kind = 'chat'),
    project_id       {{ID}} REFERENCES projects (id),
    person_id        {{ID}} REFERENCES users (id),
    main             {{BOOL}} NOT NULL CHECK (main IN (FALSE, TRUE)),
    number           {{BIGINT}} NOT NULL,
    agent_id         {{ID}} REFERENCES users (id),
    context_from_seq {{BIGINT}} NOT NULL DEFAULT 0 CHECK (context_from_seq >= 0),
    created_at       {{TS}} NOT NULL,
    created_seq      {{BIGINT}} NOT NULL,
    updated_seq      {{BIGINT}} NOT NULL,
    activity_seq     {{BIGINT}} NOT NULL,
    UNIQUE (workspace_id, number),
    FOREIGN KEY (thread_id, thread_kind, workspace_id) REFERENCES threads (id, kind, workspace_id),
    FOREIGN KEY (thread_id, project_id) REFERENCES threads (id, project_id) DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT chats_one_owner CHECK ((project_id IS NULL) <> (person_id IS NULL))
);
REPLACE INTO chats (id, workspace_id, thread_id, project_id, person_id, main, number, agent_id, created_at, created_seq, updated_seq, activity_seq)
    SELECT id, workspace_id, thread_id, project_id, CASE WHEN project_id IS NULL THEN created_by END, TRUE, number, agent_id,
        created_at, created_seq, updated_seq, activity_seq FROM chats_before;
DROP TABLE chats_before;
CREATE INDEX chats_activity ON chats (workspace_id, activity_seq);
