-- Git sources (Phase 5C, runners design v3.2 §7): server-managed git clones
-- under <data>/agents/clones/<source-id>. Always worktree mode with push
-- policy after_merge; retiring is refused while done merges have unpushed
-- commits.
ALTER TABLE project_sources ADD COLUMN kind TEXT NOT NULL DEFAULT 'local' CHECK (kind IN ('local', 'git'));

CREATE TABLE source_git (
    source_id    {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    url          TEXT   NOT NULL CHECK (url <> ''),
    secret_id    {{ID}} REFERENCES secrets (id),
    subfolder    TEXT   NOT NULL DEFAULT '',
    FOREIGN KEY (source_id, workspace_id) REFERENCES project_sources (id, workspace_id)
);
CREATE INDEX source_git_secret ON source_git (secret_id) WHERE secret_id IS NOT NULL;
