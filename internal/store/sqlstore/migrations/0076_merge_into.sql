-- The branch a task's work is merged into, where that is not its project's.
ALTER TABLE tasks ADD COLUMN merge_into TEXT NOT NULL DEFAULT '';

-- The branches, besides its base, that a merged worktree's work was seen in.
ALTER TABLE worktrees ADD COLUMN reached {{JSON}};
