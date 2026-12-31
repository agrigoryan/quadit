-- An agent gone quiet tells its person in their inbox.
ALTER TABLE notifications DROP CONSTRAINT notifications_type_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_type_check CHECK (type IN ('assigned', 'mentioned', 'waiting_on', 'decision_asked', 'picked', 'unclear',
    'replied', 'comment', 'result', 'status', 'not_needed', 'epic_changed', 'handoff', 'schedule_paused', 'interrupted', 'review', 'circles', 'quiet'));
