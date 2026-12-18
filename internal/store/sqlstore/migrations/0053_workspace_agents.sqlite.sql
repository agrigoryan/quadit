-- SQLite cannot change a table's CHECK constraint in place: remake
-- host_requests with outside_roots in reason's list, copying its rows back
-- with REPLACE so UpgradeLoaded skips it on a restore.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE host_requests_before AS SELECT * FROM host_requests;
DROP TABLE host_requests;
CREATE TABLE host_requests (
    id           {{ID}} PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('source_set', 'source_clear', 'source_repin', 'probe', 'quarantine_clear',
                     'leftovers', 'tree_inspect', 'op_close', 'chat_folder_remove')),
    args         {{JSON}} NOT NULL,
    asked_by     {{ID}} REFERENCES users (id),
    workspace_id {{ID}} REFERENCES workspaces (id),
    project_id   {{ID}},
    binding      {{BIGINT}} NOT NULL CHECK (binding >= 1),
    state        TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'done', 'refused')),
    reason       TEXT NOT NULL DEFAULT '' CHECK (reason IN ('', 'interrupted', 'in_use', 'source_changed', 'not_found',
                     'still_held', 'not_allowed', 'busy', 'bad_args', 'unreadable', 'path_taken', 'outside_roots')),
    taken_fence  {{BIGINT}} NOT NULL DEFAULT 0 CHECK (taken_fence >= 0),
    answer       {{JSON}},
    asked_at     {{TS}} NOT NULL,
    taken_at     {{TS}},
    answered_at  {{TS}},
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id),
    CHECK ((kind IN ('source_set', 'source_clear', 'source_repin')) = (project_id IS NOT NULL)),
    CHECK ((kind IN ('source_set', 'source_clear', 'source_repin', 'tree_inspect', 'op_close')) = (workspace_id IS NOT NULL)),
    CHECK ((asked_by IS NULL) = (kind = 'chat_folder_remove')),
    CHECK ((taken_fence = 0) = (taken_at IS NULL)),
    CHECK ((state = 'open') = (answered_at IS NULL)),
    CHECK (state = 'open' OR taken_fence >= 1),
    CHECK ((state = 'refused') = (reason <> '')),
    CHECK (state <> 'done' OR answer IS NOT NULL)
);
CREATE UNIQUE INDEX host_requests_source ON host_requests (project_id, binding) WHERE state = 'open' AND project_id IS NOT NULL;
CREATE INDEX host_requests_open ON host_requests (binding, asked_at) WHERE state = 'open';
REPLACE INTO host_requests (id, kind, args, asked_by, workspace_id, project_id, binding, state, reason, taken_fence, answer, asked_at, taken_at, answered_at)
SELECT id, kind, args, asked_by, workspace_id, project_id, binding, state, reason, taken_fence, answer, asked_at, taken_at, answered_at
FROM host_requests_before;
DROP TABLE host_requests_before;
