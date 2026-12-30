-- How many runs the agents take at once is kept only when an install admin
-- chose it; none is the code's default (core.AgentsParallelDefault), so a
-- new default reaches every install that never chose. SQLite cannot drop a
-- column's NOT NULL in place: remake agent_settings, copying its row with
-- REPLACE so UpgradeLoaded skips it on a restore.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE agent_settings_before AS SELECT * FROM agent_settings;
DROP TABLE agent_settings;
CREATE TABLE agent_settings (
    id                     INTEGER PRIMARY KEY CHECK (id = 1),
    enabled                {{BOOL}} NOT NULL CHECK (enabled IN (FALSE, TRUE)),
    parallel               {{INT}} CHECK (parallel BETWEEN 1 AND 16),
    paused                 {{BOOL}} NOT NULL DEFAULT FALSE CHECK (paused IN (FALSE, TRUE)),
    updated_at             {{TS}} NOT NULL,
    updated_by             {{ID}} REFERENCES users (id),
    new_workspaces_allowed {{BOOL}} NOT NULL DEFAULT TRUE CHECK (new_workspaces_allowed IN (FALSE, TRUE)),
    isolation              TEXT NOT NULL DEFAULT 'host' CHECK (isolation IN ('host', 'container')),
    container_image        TEXT NOT NULL DEFAULT ''
);
REPLACE INTO agent_settings (id, enabled, parallel, paused, updated_at, updated_by, new_workspaces_allowed, isolation, container_image)
    SELECT id, enabled, parallel, paused, updated_at, updated_by, new_workspaces_allowed, isolation, container_image FROM agent_settings_before;
DROP TABLE agent_settings_before;
-- Until now every install kept a number, the default of 2 as well. A 2 no
-- admin ever sent, as the audit log tells, was that default.
UPDATE agent_settings SET parallel = NULL WHERE parallel = 2 AND NOT EXISTS (
    SELECT 1 FROM audit_log WHERE action = 'agents.updated' AND json_extract(data, '$.parallel') IS NOT NULL);
