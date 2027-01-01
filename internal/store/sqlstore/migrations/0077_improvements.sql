-- A task whose agent makes a number better, try by try (core.Improvement).
CREATE TABLE improvements (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    task_id      {{ID}} NOT NULL,
    person_id    {{ID}} NOT NULL REFERENCES users (id),
    state        TEXT NOT NULL CHECK (state IN ('preparing', 'asked', 'running', 'finishing', 'ended')),
    ended_for    TEXT NOT NULL DEFAULT '' CHECK (ended_for IN ('', 'target', 'tries', 'time', 'no_gain', 'person', 'unusable', 'failed')),
    measure      {{JSON}},
    asked        {{JSON}},
    limits       {{JSON}} NOT NULL,
    start_head   TEXT NOT NULL DEFAULT '',
    start_values {{JSON}},
    slowest_ms   {{BIGINT}} NOT NULL DEFAULT 0 CHECK (slowest_ms >= 0),
    end_values   {{JSON}},
    start_again  {{JSON}},
    best_try_id  {{ID}},                                  -- a value, no key: tries refer to this table
    worked_ms    {{BIGINT}} NOT NULL DEFAULT 0 CHECK (worked_ms >= 0),
    failures     {{INT}} NOT NULL DEFAULT 0 CHECK (failures >= 0),
    created_at   {{TS}} NOT NULL,
    started_at   {{TS}},
    ended_at     {{TS}},
    updated_seq  {{BIGINT}} NOT NULL,
    FOREIGN KEY (task_id, workspace_id) REFERENCES tasks (id, workspace_id),
    UNIQUE (task_id),
    UNIQUE (id, task_id, workspace_id),
    CHECK ((state = 'ended') = (ended_at IS NOT NULL)),
    CHECK ((state IN ('finishing', 'ended')) = (ended_for <> '')),
    CHECK (state NOT IN ('running', 'finishing') OR (measure IS NOT NULL AND started_at IS NOT NULL))
);

-- One idea of an improvement: changed, measured, then kept or undone.
CREATE TABLE tries (
    id             {{ID}} PRIMARY KEY,
    workspace_id   {{ID}} NOT NULL REFERENCES workspaces (id),
    improvement_id {{ID}} NOT NULL,
    task_id        {{ID}} NOT NULL,
    n              {{INT}} NOT NULL CHECK (n >= 1),
    agent_id       {{ID}} NOT NULL REFERENCES users (id),
    state          TEXT NOT NULL CHECK (state IN ('changing', 'measuring', 'kept', 'undone', 'broken', 'cut_off')),
    idea           TEXT NOT NULL DEFAULT '',
    lesson         TEXT NOT NULL DEFAULT '',
    head           TEXT NOT NULL DEFAULT '',
    measured       {{JSON}},
    best_measured  {{JSON}},
    note           TEXT NOT NULL DEFAULT '',
    created_at     {{TS}} NOT NULL,
    ended_at       {{TS}},
    updated_seq    {{BIGINT}} NOT NULL,
    FOREIGN KEY (improvement_id, task_id, workspace_id) REFERENCES improvements (id, task_id, workspace_id),
    UNIQUE (improvement_id, n),
    CHECK ((state IN ('changing', 'measuring')) = (ended_at IS NULL)),
    CHECK (state NOT IN ('kept', 'undone') OR head <> '')
);
CREATE UNIQUE INDEX tries_open ON tries (improvement_id) WHERE state IN ('changing', 'measuring');
CREATE INDEX tries_task ON tries (workspace_id, task_id, created_at);

-- What an operation that measures is about: the start, a try, or the end.
CREATE TABLE operation_measures (
    operation_id   {{ID}} PRIMARY KEY REFERENCES operations (id),
    workspace_id   {{ID}} NOT NULL REFERENCES workspaces (id),
    improvement_id {{ID}} NOT NULL REFERENCES improvements (id),
    try_id         {{ID}} REFERENCES tries (id),
    of_what        TEXT NOT NULL CHECK (of_what IN ('start', 'try', 'end')),
    CHECK ((of_what = 'try') = (try_id IS NOT NULL))
);
CREATE INDEX operation_measures_improvement ON operation_measures (improvement_id);
