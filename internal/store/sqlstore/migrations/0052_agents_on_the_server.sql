-- The server runs the agents itself (design note v3.2, section 6). No
-- computer registers any more: the server holds one hold (agent_hold),
-- probes its programs (programs, accounts, host_logins), and works in each
-- project's source (project_sources) and its tasks' worktrees, merging and
-- removing them by operations.
--
-- No row is carried: a database below 52 that holds a workspace or a
-- person is refused before any migration runs (store.OldestSchema), and
-- one that slipped past fails here, in this version's own transaction.
CREATE TEMPORARY TABLE quadit_0052_needs_an_empty_database (rows_found {{INT}} CHECK (rows_found IS NULL));
INSERT INTO quadit_0052_needs_an_empty_database SELECT 1 WHERE EXISTS (SELECT 1 FROM workspaces) OR EXISTS (SELECT 1 FROM users);
DROP TABLE quadit_0052_needs_an_empty_database;

-- The runner's last transcript writes, each by its batch id and a digest
-- of what it carried: a write sent again under its id is taken once, and
-- the id with other contents is refused.
ALTER TABLE run_transcripts ADD COLUMN batches {{JSON}};
