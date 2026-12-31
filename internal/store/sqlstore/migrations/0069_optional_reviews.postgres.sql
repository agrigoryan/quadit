-- A review is a conversation of its own: the reviewer starts fresh, and the
-- agent's own work on the task keeps its session.
ALTER TABLE agent_sessions DROP CONSTRAINT agent_sessions_thread_id_agent_id_key;
ALTER TABLE agent_sessions ADD COLUMN review_id {{ID}} REFERENCES reviews (id);
CREATE UNIQUE INDEX agent_sessions_own ON agent_sessions (thread_id, agent_id) WHERE review_id IS NULL;
CREATE UNIQUE INDEX agent_sessions_review ON agent_sessions (review_id) WHERE review_id IS NOT NULL;

-- What a review found goes to the agent that made the change.
ALTER TABLE notifications DROP CONSTRAINT notifications_type_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_type_check CHECK (type IN ('assigned', 'mentioned', 'waiting_on', 'decision_asked', 'picked', 'unclear',
    'replied', 'comment', 'result', 'status', 'not_needed', 'epic_changed', 'handoff', 'schedule_paused', 'interrupted', 'review'));
