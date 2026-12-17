-- What a chat's agent does with a worktree folder's finished branches: it
-- merges them into the base by itself (auto) or asks first (ask); then
-- pushes the base (after_merge) or leaves that to the person (never). A
-- worktree folder told before has the defaults, auto and after_merge; a
-- folder in place has neither.
ALTER TABLE runner_folders ADD COLUMN merge_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE runner_folders ADD COLUMN push_mode TEXT NOT NULL DEFAULT '';
UPDATE runner_folders SET merge_mode = 'auto', push_mode = 'after_merge' WHERE mode = 'worktree';
