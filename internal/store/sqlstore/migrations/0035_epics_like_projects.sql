-- An epic is a place of its own: it has a priority like a task's (0 none,
-- 1 urgent … 4 low), comments and links can be on it (the dialect files
-- make room for those), and an inbox item can be about it.
ALTER TABLE epics ADD COLUMN priority INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notifications ADD COLUMN epic_id {{ID}};
-- An epic's events, and its milestones', are its own timeline (scope
-- epic), as a task's are the task's: they were the project's.
UPDATE events SET scope_type = 'epic', scope_id = entity_id
WHERE entity_type = 'epic' AND scope_type = 'project';
UPDATE events SET scope_type = 'epic', scope_id = (SELECT m.epic_id FROM milestones m WHERE m.id = events.entity_id)
WHERE entity_type = 'milestone' AND scope_type = 'project' AND EXISTS (SELECT 1 FROM milestones m WHERE m.id = events.entity_id);
