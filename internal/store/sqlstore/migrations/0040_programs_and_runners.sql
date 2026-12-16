-- An agent runs as a program a person's computer starts for it: which
-- program, the model and the effort it is given (empty for the program's
-- own), and the instructions a fresh session starts with. An agent made
-- before has no program, and nothing starts it until an admin picks one.
ALTER TABLE members ADD COLUMN program TEXT NOT NULL DEFAULT '';
ALTER TABLE members ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE members ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE members ADD COLUMN instructions TEXT NOT NULL DEFAULT '';
-- A person's computer that runs agents for them (a runner). Its machine id
-- is set when it first registers: a computer is one runner of a workspace
-- while that runner is not removed.
CREATE TABLE runners (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    owner_id      {{ID}} NOT NULL REFERENCES users (id),
    name          TEXT NOT NULL,
    machine_id    TEXT NOT NULL DEFAULT '',
    version       TEXT NOT NULL DEFAULT '',
    programs      {{JSON}},
    parallel      INTEGER NOT NULL DEFAULT 2,
    paused        {{BOOL}} NOT NULL DEFAULT FALSE,
    seen_at       {{TS}},
    created_at    {{TS}} NOT NULL,
    removed_at    {{TS}}
);
CREATE INDEX runners_owner ON runners (workspace_id, owner_id);
CREATE UNIQUE INDEX runners_machine ON runners (workspace_id, machine_id) WHERE machine_id <> '' AND removed_at IS NULL;
-- What one program on one computer works under, made when the computer
-- registers with the program found; a hold keeps runs off it for a while.
CREATE TABLE accounts (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    kind          TEXT NOT NULL,
    program       TEXT NOT NULL,
    runner_id     {{ID}} NOT NULL REFERENCES runners (id),
    owner_id      {{ID}} NOT NULL REFERENCES users (id),
    billing       TEXT NOT NULL,
    held_until    {{TS}},
    held_reason   TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX accounts_program ON accounts (runner_id, program);
-- The folder a computer works in for a project, by the label it shows
-- (~/devel/game); the path itself stays on the computer.
CREATE TABLE runner_folders (
    id            {{ID}} PRIMARY KEY,
    workspace_id  {{ID}} NOT NULL REFERENCES workspaces (id),
    runner_id     {{ID}} NOT NULL REFERENCES runners (id),
    project_id    {{ID}} NOT NULL REFERENCES projects (id),
    label         TEXT NOT NULL,
    mode          TEXT NOT NULL,
    created_at    {{TS}} NOT NULL
);
CREATE UNIQUE INDEX runner_folders_project ON runner_folders (runner_id, project_id);
-- A computer's own token names the computer.
ALTER TABLE api_tokens ADD COLUMN runner_id {{ID}} REFERENCES runners (id);
CREATE INDEX api_tokens_runner ON api_tokens (runner_id);
