-- A change can be reviewed by another agent before it merges: when a person
-- asks, or as the project is set. A review is of one version of a task's
-- branch (head); the next version is another review.
CREATE TABLE reviews (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    task_id      {{ID}} NOT NULL,
    worktree_id  {{ID}} NOT NULL,
    head         TEXT NOT NULL CHECK (head <> ''),
    round        {{INT}} NOT NULL CHECK (round >= 1),    -- 1, and one more for each fix reviewed after it
    reviewer_id  {{ID}} NOT NULL REFERENCES users (id),
    builder_id   {{ID}} NOT NULL REFERENCES users (id),
    asked_by     {{ID}} NOT NULL REFERENCES users (id),  -- the person its runs are for
    why          TEXT NOT NULL CHECK (why IN ('asked', 'goal', 'every', 'large', 'fix')),
    state        TEXT NOT NULL CHECK (state IN ('asked', 'passed', 'needs_fix', 'failed', 'superseded')),
    verdict      TEXT NOT NULL DEFAULT '' CHECK (verdict IN ('', 'pass', 'fix')),
    message_id   {{ID}},                                 -- what the reviewer wrote, on the task
    reason       TEXT NOT NULL DEFAULT '',
    created_at   {{TS}} NOT NULL,
    ended_at     {{TS}},
    updated_seq  {{BIGINT}} NOT NULL,
    FOREIGN KEY (task_id, workspace_id) REFERENCES tasks (id, workspace_id),
    FOREIGN KEY (worktree_id, workspace_id) REFERENCES worktrees (id, workspace_id),
    CHECK ((state = 'asked') = (ended_at IS NULL))
);
CREATE UNIQUE INDEX reviews_open ON reviews (task_id) WHERE state = 'asked';
CREATE INDEX reviews_task ON reviews (workspace_id, task_id, created_at);

-- What was said of this task alone, and by whom: it goes before the project.
ALTER TABLE tasks ADD COLUMN review TEXT NOT NULL DEFAULT '' CHECK (review IN ('', 'yes', 'no'));
ALTER TABLE tasks ADD COLUMN review_by {{ID}} REFERENCES users (id);

-- The lines a branch adds and removes, counted as a run ends in it.
ALTER TABLE worktrees ADD COLUMN lines {{INT}} CHECK (lines >= 0);

ALTER TABLE runs ADD COLUMN review_id {{ID}} REFERENCES reviews (id);

-- A person merged it though its review had not passed.
ALTER TABLE operation_merges ADD COLUMN unreviewed {{BOOL}} NOT NULL DEFAULT FALSE CHECK (unreviewed IN (FALSE, TRUE));
