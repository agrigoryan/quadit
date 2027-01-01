-- A person is told that agents go in circles, and an item an agent's work made
-- keeps which line of work it is of.
ALTER TABLE notifications ADD COLUMN root {{ID}};
ALTER TABLE notifications DROP CONSTRAINT notifications_type_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_type_check CHECK (type IN ('assigned', 'mentioned', 'waiting_on', 'decision_asked', 'picked', 'unclear',
    'replied', 'comment', 'result', 'status', 'not_needed', 'epic_changed', 'handoff', 'schedule_paused', 'interrupted', 'review', 'circles'));
