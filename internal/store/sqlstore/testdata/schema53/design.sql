-- The tables schema version 53 makes and edits, as the design of agents
-- bound to their workspace (2026-12-18) has them: TestSchema53IsTheDesign
-- compares the real migrations' schema with it, beside stubs of the
-- parents.
CREATE TABLE workspaces (id {{ID}} PRIMARY KEY);
CREATE TABLE users (id {{ID}} PRIMARY KEY);

CREATE TABLE agent_settings (
    id                      {{INT}} PRIMARY KEY CHECK (id = 1),
    enabled                 {{BOOL}} NOT NULL CHECK (enabled IN (FALSE, TRUE)),
    parallel                {{INT}} NOT NULL CHECK (parallel BETWEEN 1 AND 16),
    paused                  {{BOOL}} NOT NULL DEFAULT FALSE CHECK (paused IN (FALSE, TRUE)),
    updated_at              {{TS}} NOT NULL,
    updated_by              {{ID}} REFERENCES users (id),
    new_workspaces_allowed  {{BOOL}} NOT NULL DEFAULT TRUE CHECK (new_workspaces_allowed IN (FALSE, TRUE))
);

CREATE TABLE workspace_agents (
    workspace_id {{ID}} PRIMARY KEY REFERENCES workspaces (id),
    allowed      {{BOOL}} NOT NULL CHECK (allowed IN (FALSE, TRUE)),
    ceiling      {{INT}} CHECK (ceiling BETWEEN 1 AND 16),
    roots        {{JSON}},
    enabled      {{BOOL}} NOT NULL DEFAULT TRUE CHECK (enabled IN (FALSE, TRUE)),
    parallel     {{INT}} CHECK (parallel BETWEEN 1 AND 16),
    updated_seq  {{BIGINT}} NOT NULL DEFAULT 0
);
