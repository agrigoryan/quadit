-- The server owns the queue of agents' work. A conversation is one agent
-- on one task, with the program's session its runs go on in; a run is one
-- turn of it, for one person, which a computer of that person's claims.
-- They replace the sessions agents and the old runner recorded, which go
-- with nothing carried over: their rows and what the feed said of them.
DROP TABLE agent_sessions;
DELETE FROM events WHERE entity_type = 'session';
CREATE TABLE conversations (
    id             {{ID}} PRIMARY KEY,
    workspace_id   {{ID}} NOT NULL REFERENCES workspaces (id),
    kind           TEXT NOT NULL,
    task_id        {{ID}} NOT NULL,
    agent_id       {{ID}} NOT NULL REFERENCES users (id),
    project_id     {{ID}} NOT NULL,
    program        TEXT NOT NULL DEFAULT '',
    native_session TEXT NOT NULL DEFAULT '',
    session_state  TEXT NOT NULL,
    runner_id      {{ID}},
    folder_label   TEXT NOT NULL DEFAULT '',
    generation     {{INT}} NOT NULL DEFAULT 0,
    created_at     {{TS}} NOT NULL,
    updated_seq    {{BIGINT}} NOT NULL
);
CREATE UNIQUE INDEX conversations_task ON conversations (task_id, agent_id);
-- A computer and its account are removed for good with it, so a run names
-- them by id alone and keeps the machine's name and the folder's label.
CREATE TABLE runs (
    id                {{ID}} PRIMARY KEY,
    workspace_id      {{ID}} NOT NULL REFERENCES workspaces (id),
    conversation_id   {{ID}} NOT NULL REFERENCES conversations (id),
    agent_id          {{ID}} NOT NULL REFERENCES users (id),
    task_id           {{ID}} NOT NULL,
    project_id        {{ID}} NOT NULL,
    state             TEXT NOT NULL,
    reason            TEXT NOT NULL DEFAULT '',
    cause_seq         {{BIGINT}} NOT NULL DEFAULT 0,
    cause_type        TEXT NOT NULL DEFAULT '',
    by_agent          {{BOOL}} NOT NULL DEFAULT FALSE,
    asked_by          {{ID}},
    continues_run     {{ID}},
    generation        {{INT}} NOT NULL DEFAULT 0,
    runner_id         {{ID}},
    account_id        {{ID}},
    claim_id          {{ID}},
    claimed_until     {{TS}},
    attempt           {{INT}} NOT NULL DEFAULT 1,
    program           TEXT NOT NULL DEFAULT '',
    program_session   TEXT NOT NULL DEFAULT '',
    changes           {{INT}} NOT NULL DEFAULT 0,
    requested_at      {{TS}} NOT NULL,
    claimed_at        {{TS}},
    accepted_at       {{TS}},
    ended_at          {{TS}},
    stop_requested_at {{TS}},
    stop_requested_by {{ID}},
    resets_at         {{TS}},
    machine_name      TEXT NOT NULL DEFAULT '',
    folder_label      TEXT NOT NULL DEFAULT '',
    steps             {{JSON}},
    steps_dropped     {{INT}} NOT NULL DEFAULT 0,
    summary           TEXT NOT NULL DEFAULT '',
    usage             {{JSON}},
    updated_seq       {{BIGINT}} NOT NULL
);
-- One open run per conversation.
CREATE UNIQUE INDEX runs_open ON runs (conversation_id) WHERE state IN ('requested', 'claimed', 'running');
-- The caps count an agent's runs of the last hour, on a task and in all.
CREATE INDEX runs_guards ON runs (agent_id, task_id, requested_at);
CREATE INDEX runs_agent ON runs (agent_id, requested_at);
-- A computer looks for the requested runs of its owner, and at its own
-- open runs; a task lists its runs; the server's clock reads open claims.
CREATE INDEX runs_claims ON runs (workspace_id, state, asked_by);
CREATE INDEX runs_runner ON runs (runner_id, state);
CREATE INDEX runs_task ON runs (task_id, requested_at);
CREATE INDEX runs_clock ON runs (state, claimed_until) WHERE state IN ('claimed', 'running');
-- An agent's inbox item that asks it to work is for a person (asked_by)
-- and ends up attached to one run (run_id); until then it is pending.
ALTER TABLE notifications ADD COLUMN asked_by {{ID}};
ALTER TABLE notifications ADD COLUMN run_id {{ID}};
CREATE INDEX notifications_pending ON notifications (user_id, task_id) WHERE run_id IS NULL AND asked_by IS NOT NULL;
CREATE INDEX notifications_run ON notifications (run_id) WHERE run_id IS NOT NULL;
-- A run's reply is a comment that names it.
ALTER TABLE comments DROP COLUMN session_id;
ALTER TABLE comments ADD COLUMN run_id {{ID}};
-- A run's own token names it.
ALTER TABLE api_tokens ADD COLUMN run_id {{ID}};
CREATE INDEX api_tokens_run ON api_tokens (run_id);
