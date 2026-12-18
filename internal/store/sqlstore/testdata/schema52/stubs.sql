-- Today's parents of the design's tables, cut to the columns and keys
-- 0052 adds or relies on (design.sql).
CREATE TABLE workspaces (id {{ID}} PRIMARY KEY, deleted_at {{TS}});
CREATE TABLE users (id {{ID}} PRIMARY KEY);
CREATE TABLE projects (id {{ID}} PRIMARY KEY, workspace_id {{ID}} NOT NULL REFERENCES workspaces (id));
CREATE UNIQUE INDEX projects_ws ON projects (id, workspace_id);
CREATE TABLE threads (
    id {{ID}} PRIMARY KEY, workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    project_id {{ID}} REFERENCES projects (id),
    kind TEXT NOT NULL CHECK (kind IN ('task', 'chat', 'epic', 'doc')),
    UNIQUE (id, kind, workspace_id), UNIQUE (id, project_id));
CREATE UNIQUE INDEX threads_ws ON threads (id, workspace_id);   -- 0052: an index, so threads is not made again (6a)
CREATE TABLE tasks (id {{ID}} PRIMARY KEY, workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id {{ID}} NOT NULL UNIQUE, project_id {{ID}} NOT NULL REFERENCES projects (id));
CREATE UNIQUE INDEX tasks_ws ON tasks (id, workspace_id);       -- 0052: an index, so tasks is not made again (6a)
CREATE TABLE chats (id {{ID}} PRIMARY KEY, workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id {{ID}} NOT NULL UNIQUE, project_id {{ID}} REFERENCES projects (id),
    agent_id {{ID}} NOT NULL REFERENCES users (id), created_by {{ID}} NOT NULL REFERENCES users (id),
    archived_at {{TS}}, deleted_at {{TS}},
    standing {{BOOL}} NOT NULL DEFAULT FALSE,
    CHECK (NOT standing OR project_id IS NULL));
CREATE UNIQUE INDEX chats_standing ON chats (workspace_id, created_by, agent_id) WHERE standing AND deleted_at IS NULL;
CREATE TABLE decisions (
    id {{ID}} PRIMARY KEY, workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id {{ID}} NOT NULL REFERENCES threads (id),
    kind TEXT NOT NULL CHECK (kind IN ('choice', 'approval', 'merge')),
    action TEXT NOT NULL DEFAULT '', action_args {{JSON}}, approver_projects {{JSON}},
    state TEXT NOT NULL CHECK (state IN ('open', 'picked', 'sent_back', 'not_needed')),
    outcome TEXT CHECK (outcome IN ('as_is', 'with_changes', 'none', 'approved', 'declined')),
    asked_id {{ID}} REFERENCES users (id), decided_by {{ID}} REFERENCES users (id), decided_at {{TS}},
    created_by {{ID}} NOT NULL REFERENCES users (id), deleted_at {{TS}},
    UNIQUE (id, thread_id),
    UNIQUE (id, kind, thread_id),
    UNIQUE (id, kind, thread_id, workspace_id),
    CHECK (kind <> 'merge' OR (action = '' AND action_args IS NULL AND approver_projects IS NULL)),
    CHECK (kind <> 'merge' OR state IN ('open', 'picked', 'not_needed')),
    CHECK (kind <> 'merge' OR state <> 'picked' OR (outcome IS NOT NULL AND outcome IN ('approved', 'declined'))),
    CHECK (kind <> 'merge' OR deleted_at IS NULL)
);
