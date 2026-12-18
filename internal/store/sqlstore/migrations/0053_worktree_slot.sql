-- A worktree's slot: its number among its source's live trees, kept for
-- its life (a setup script derives ports from it, QUADIT_SLOT). The grant
-- takes the lowest one free when it makes the tree; the live trees of a
-- source each have their own. The live trees there are numbered in the
-- order they were made.
ALTER TABLE worktrees ADD COLUMN slot INTEGER NOT NULL DEFAULT 1 CHECK (slot >= 1);
UPDATE worktrees SET slot = (SELECT COUNT(*) FROM worktrees o WHERE o.source_id = worktrees.source_id AND o.end_state = ''
    AND (o.created_at < worktrees.created_at OR (o.created_at = worktrees.created_at AND o.id <= worktrees.id)))
 WHERE end_state = '';
CREATE UNIQUE INDEX worktrees_slot ON worktrees (source_id, slot) WHERE end_state = '';
