-- What an operation may be asked by, the steps it writes and how it ends are
-- its action's (engine.actionKinds), and hold before each write: a new kind
-- of operation no longer changes these tables, which keep what holds of an
-- operation of any kind. SQLite cannot drop a CHECK: remake both tables,
-- copying their rows with REPLACE so UpgradeLoaded skips it on a restore.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE operations_before AS SELECT * FROM operations;
DROP TABLE operations;
CREATE TABLE operations (
    id               {{ID}} PRIMARY KEY,
    workspace_id     {{ID}} NOT NULL REFERENCES workspaces (id),
    kind             TEXT NOT NULL CHECK (kind <> ''),
    origin           TEXT NOT NULL CHECK (origin IN ('run', 'approval', 'person', 'system')),
    source_id        {{ID}} NOT NULL,
    worktree_id      {{ID}} NOT NULL,
    task_id          {{ID}},                     -- a value, no key: NULL once the task is purged
    binding          {{BIGINT}} NOT NULL CHECK (binding >= 1),
    state            TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'unresolved',
                         'canceled', 'closed')),
    step             TEXT NOT NULL DEFAULT '',
    steps            {{INT}} NOT NULL DEFAULT 0 CHECK (steps >= 0),
    outcome          TEXT NOT NULL DEFAULT '',
    result           {{JSON}},
    diagnostics      TEXT NOT NULL DEFAULT '',
    asked_by         {{ID}} REFERENCES users (id),
    request_id       {{ID}} NOT NULL,
    intent           TEXT NOT NULL CHECK (length(intent) = 64),
    inventory_id     {{ID}},                     -- a confirming removal: the inventory its person confirmed
    ended_by         {{ID}} REFERENCES users (id),   -- a person's cancel of a queued one, or a person's close
    created_at       {{TS}} NOT NULL,
    started_at       {{TS}},
    ended_at         {{TS}},
    updated_seq      {{BIGINT}} NOT NULL,
    FOREIGN KEY (worktree_id, source_id, workspace_id) REFERENCES worktrees (id, source_id, workspace_id),
     FOREIGN KEY (inventory_id, worktree_id, workspace_id) REFERENCES inventories (id, worktree_id, workspace_id)
         DEFERRABLE INITIALLY DEFERRED,
    UNIQUE (id, workspace_id),
    UNIQUE (id, kind, worktree_id, workspace_id),
    UNIQUE (id, kind, origin, worktree_id, source_id, workspace_id),
    CHECK ((origin = 'system') = (asked_by IS NULL)),
    CHECK ((state IN ('queued', 'running', 'unresolved')) = (ended_at IS NULL)),
    CHECK (state NOT IN ('queued', 'canceled') OR (step = '' AND steps = 0 AND started_at IS NULL)),
    CHECK (state NOT IN ('running', 'done', 'failed', 'unresolved') OR started_at IS NOT NULL),
    CHECK ((step = '') = (steps = 0)),
    CHECK ((state = 'closed' OR outcome = 'by_person') = (ended_by IS NOT NULL)),
    CHECK (inventory_id IS NULL OR (kind = 'remove' AND origin = 'person')),
    CHECK (outcome <> 'asked' OR origin = 'run'),
    CHECK (
           (state IN ('queued', 'running', 'unresolved', 'closed') AND outcome = '')
        OR (state IN ('done', 'failed') AND outcome <> '')
        OR (state = 'canceled' AND outcome IN ('by_person', 'caller_left', 'run_ended', 'tree_ended', 'workspace_deleted',
               'expired'))
    )
);

REPLACE INTO operations (id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, step, steps, outcome, result, diagnostics, asked_by, request_id, intent, inventory_id, ended_by, created_at, started_at, ended_at, updated_seq)
    SELECT id, workspace_id, kind, origin, source_id, worktree_id, task_id, binding, state, step, steps, outcome, result, diagnostics, asked_by, request_id, intent, inventory_id, ended_by, created_at, started_at, ended_at, updated_seq
    FROM operations_before;
DROP TABLE operations_before;
CREATE UNIQUE INDEX operations_request ON operations (origin, asked_by, request_id);
CREATE UNIQUE INDEX operations_one_per_tree ON operations (worktree_id) WHERE state IN ('queued', 'running', 'unresolved');
CREATE UNIQUE INDEX operations_confirms ON operations (inventory_id) WHERE inventory_id IS NOT NULL;
CREATE INDEX operations_open ON operations (binding, state, created_at) WHERE state IN ('queued', 'running', 'unresolved');
CREATE INDEX operations_unresolved_merge ON operations (source_id) WHERE kind = 'merge' AND state = 'unresolved';
CREATE INDEX operations_source ON operations (source_id, created_at);
CREATE INDEX operations_tree_history ON operations (worktree_id, kind, origin, created_at);
CREATE INDEX operations_task ON operations (workspace_id, task_id, created_at) WHERE task_id IS NOT NULL;

CREATE TABLE operation_steps_before AS SELECT * FROM operation_steps;
DROP TABLE operation_steps;
CREATE TABLE operation_steps (
    operation_id  {{ID}} NOT NULL,
    workspace_id  {{ID}} NOT NULL,
    n             {{INT}} NOT NULL CHECK (n >= 1),
    step          TEXT NOT NULL CHECK (step <> ''),
    data          {{JSON}},
    at            {{TS}} NOT NULL,
    PRIMARY KEY (operation_id, n),
    FOREIGN KEY (operation_id, workspace_id) REFERENCES operations (id, workspace_id)
);

REPLACE INTO operation_steps (operation_id, workspace_id, n, step, data, at)
    SELECT operation_id, workspace_id, n, step, data, at
    FROM operation_steps_before;
DROP TABLE operation_steps_before;
