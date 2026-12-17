-- A computer's folder works in place or in a worktree of its repository
-- for each task, made from a base branch when one was given.
ALTER TABLE runner_folders ADD COLUMN base TEXT NOT NULL DEFAULT '';
-- Where a run works in its folder: the folder's mode, and in a worktree
-- the task's branch and its base. A conversation's session is resumed
-- only in a folder of the mode it was made in; every one made before was
-- made in place.
ALTER TABLE runs ADD COLUMN place {{JSON}};
ALTER TABLE conversations ADD COLUMN folder_mode TEXT NOT NULL DEFAULT 'in_place';
-- A task's own worktree on a computer, as the computer's reports tell it:
-- one per computer, task and branch (a task has one branch a folder).
CREATE TABLE worktrees (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    runner_id     {{ID}} NOT NULL REFERENCES runners (id),
    project_id    {{ID}} NOT NULL,
    task_id       {{ID}} NOT NULL,
    path          TEXT NOT NULL DEFAULT '',
    branch        TEXT NOT NULL,
    base          TEXT NOT NULL DEFAULT '',
    base_commit   TEXT NOT NULL DEFAULT '',
    head          TEXT NOT NULL DEFAULT '',
    ahead         INTEGER NOT NULL DEFAULT 0,
    behind        INTEGER NOT NULL DEFAULT 0,
    dirty         INTEGER NOT NULL DEFAULT 0,
    pushed        {{BOOL}} NOT NULL DEFAULT FALSE,
    merged        {{BOOL}} NOT NULL DEFAULT FALSE,
    bytes         {{BIGINT}} NOT NULL DEFAULT 0,
    kept          TEXT NOT NULL DEFAULT '',
    told_at       {{TS}},
    created_at    {{TS}} NOT NULL,
    removed_at    {{TS}},
    updated_seq   {{BIGINT}} NOT NULL
);
CREATE UNIQUE INDEX worktrees_branch ON worktrees (runner_id, task_id, branch);
CREATE INDEX worktrees_task ON worktrees (workspace_id, task_id);
