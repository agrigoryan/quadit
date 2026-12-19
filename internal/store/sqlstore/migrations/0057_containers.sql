-- Container isolation (Phase 5D, runners design v3.2 §7): run agents in
-- isolated OCI/Docker containers with API-key accounts only, using --shared
-- clones at <data>/agents/work/<id> and host-side merge fetches.
ALTER TABLE agent_settings ADD COLUMN isolation TEXT NOT NULL DEFAULT 'host' CHECK (isolation IN ('host', 'container'));
ALTER TABLE agent_settings ADD COLUMN container_image TEXT NOT NULL DEFAULT '';
ALTER TABLE accounts ADD COLUMN container_image TEXT NOT NULL DEFAULT '';
ALTER TABLE worktrees ADD COLUMN isolation TEXT NOT NULL DEFAULT 'host' CHECK (isolation IN ('host', 'container'));
