-- Agents bound to their workspace (C19am): the install admin grants each
-- workspace its use of the install's agents (allowed, a ceiling on its
-- runs at once, the folders its admins may point projects into), and the
-- workspace's admins run them within that grant (their own switch and
-- runs at once). One row per workspace, made with it.
CREATE TABLE workspace_agents (
    workspace_id {{ID}} PRIMARY KEY REFERENCES workspaces (id),
    allowed      {{BOOL}} NOT NULL CHECK (allowed IN (FALSE, TRUE)),           -- the install admin's: it may run agents here
    ceiling      {{INT}} CHECK (ceiling BETWEEN 1 AND 16),                     -- the install admin's: its most runs at once; NULL: the install's
    roots        {{JSON}},                                                     -- the install admin's: folders, in the system's form; NULL: none
    enabled      {{BOOL}} NOT NULL DEFAULT TRUE CHECK (enabled IN (FALSE, TRUE)), -- its admins' switch
    parallel     {{INT}} CHECK (parallel BETWEEN 1 AND 16),                    -- its admins' runs at once; NULL: the ceiling
    updated_seq  {{BIGINT}} NOT NULL DEFAULT 0
);

-- What a workspace made from now on is: allowed, or not until the install
-- admin allows it (a host of several tenants). Every workspace there is
-- ran the install's agents: it is allowed. The UPDATE and INSERT follow a
-- statement at once, with no comment ahead of them, so that they are run
-- again on the rows of an archive made before this version (UpgradeLoaded).
ALTER TABLE agent_settings ADD COLUMN new_workspaces_allowed {{BOOL}} NOT NULL DEFAULT TRUE CHECK (new_workspaces_allowed IN (FALSE, TRUE));
UPDATE agent_settings SET new_workspaces_allowed = TRUE;
INSERT INTO workspace_agents (workspace_id, allowed, enabled) SELECT id, TRUE, TRUE FROM workspaces WHERE TRUE ON CONFLICT DO NOTHING;

-- Whose a merge commit Quadit makes in a worktree source is (C19an): the
-- repository's own git identity, or Quadit <quadit@localhost>, stored at
-- every check; empty when not checked or in place. set_by_install_admin
-- records whether the write that set the source carried install-admin
-- authority (so a scoped token of an install admin cannot later bypass
-- workspace roots in SourceChecked).
ALTER TABLE project_sources ADD COLUMN merge_identity TEXT NOT NULL DEFAULT '' CHECK (merge_identity IN ('', 'repository', 'quadit'));
ALTER TABLE project_sources ADD COLUMN set_by_install_admin {{BOOL}} NOT NULL DEFAULT FALSE CHECK (set_by_install_admin IN (FALSE, TRUE));
UPDATE project_sources SET set_by_install_admin = TRUE WHERE set_by IN (SELECT id FROM users WHERE is_admin);
