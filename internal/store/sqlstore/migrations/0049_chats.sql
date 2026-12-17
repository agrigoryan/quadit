-- A chat is a task of kind 'chat': the agent's conversation with its
-- person about a project, above the project's tasks. Every task made
-- before is a task.
ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT 'task';
-- How many tasks a run made: a run makes at most 10, and then asks its
-- person before making more.
ALTER TABLE runs ADD COLUMN tasks_made INTEGER NOT NULL DEFAULT 0;
-- A task handed off by a chat: made, or assigned to someone, by a run of
-- the chat (or made by a run of a task handed off by it, one level down).
-- The chat is told how it turns out: the conditions told that still
-- stand (closed, waiting on a person, failed twice, left open), each
-- cleared by itself, and the last outcome told, and when.
CREATE TABLE handoffs (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    chat_id      {{ID}} NOT NULL,
    task_id      {{ID}} NOT NULL,
    run_id       {{ID}},
    how          TEXT NOT NULL,
    outcome      TEXT NOT NULL DEFAULT '',
    told         {{JSON}},
    told_at      {{TS}},
    created_at   {{TS}} NOT NULL,
    updated_seq  {{BIGINT}} NOT NULL
);
CREATE UNIQUE INDEX handoffs_pair ON handoffs (chat_id, task_id);
CREATE INDEX handoffs_task ON handoffs (workspace_id, task_id);
