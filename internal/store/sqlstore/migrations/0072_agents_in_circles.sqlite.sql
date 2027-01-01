-- A person is told that agents go in circles, and an item an agent's work made
-- keeps which line of work it is of. SQLite cannot change a table's CHECK:
-- remake notifications, copying its rows with REPLACE so UpgradeLoaded skips
-- it on a restore.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE notifications_before AS SELECT * FROM notifications;
DROP TABLE notifications;
CREATE TABLE notifications (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    user_id      {{ID}} NOT NULL REFERENCES users (id),
    seq          {{BIGINT}} NOT NULL,
    type         TEXT NOT NULL CHECK (type IN ('assigned', 'mentioned', 'waiting_on', 'decision_asked', 'picked', 'unclear',
        'replied', 'comment', 'result', 'status', 'not_needed', 'epic_changed', 'handoff', 'schedule_paused', 'interrupted', 'review', 'circles')),
    actor_id     {{ID}} NOT NULL REFERENCES users (id),
    thread_id    {{ID}} REFERENCES threads (id),
    entity_type  TEXT NOT NULL DEFAULT '',
    entity_id    {{ID}},
    title        TEXT NOT NULL DEFAULT '',
    snippet      TEXT NOT NULL DEFAULT '',
    addressed    {{BOOL}} NOT NULL DEFAULT FALSE,
    asked_by     {{ID}} REFERENCES users (id),
    run_id       {{ID}} REFERENCES runs (id) DEFERRABLE INITIALLY DEFERRED,
    created_at   {{TS}} NOT NULL,
    read_at      {{TS}},
    archived_at  {{TS}},
    given_at     {{TS}},
    root         {{ID}}
);
REPLACE INTO notifications (id, workspace_id, user_id, seq, type, actor_id, thread_id, entity_type, entity_id, title, snippet, addressed, asked_by, run_id, created_at, read_at, archived_at, given_at)
    SELECT id, workspace_id, user_id, seq, type, actor_id, thread_id, entity_type, entity_id, title, snippet, addressed, asked_by, run_id, created_at, read_at, archived_at, given_at
    FROM notifications_before;
DROP TABLE notifications_before;
CREATE INDEX notifications_pending ON notifications (user_id, thread_id) WHERE run_id IS NULL AND asked_by IS NOT NULL;
CREATE INDEX notifications_run ON notifications (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX notifications_thread ON notifications (workspace_id, thread_id);
CREATE INDEX notifications_unread ON notifications (user_id, read_at);
CREATE INDEX notifications_user ON notifications (workspace_id, user_id, seq);
