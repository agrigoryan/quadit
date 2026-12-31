-- A review is a conversation of its own: the reviewer starts fresh, and the
-- agent's own work on the task keeps its session. SQLite cannot drop a
-- table's UNIQUE: remake agent_sessions, copying its rows with REPLACE so
-- UpgradeLoaded skips it on a restore.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE agent_sessions_before AS SELECT * FROM agent_sessions;
DROP TABLE agent_sessions;
CREATE TABLE agent_sessions (
    id             {{ID}} PRIMARY KEY,
    workspace_id   {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id      {{ID}} NOT NULL,
    agent_id       {{ID}} NOT NULL REFERENCES users (id),
    program        TEXT NOT NULL DEFAULT '',
    native_session TEXT NOT NULL DEFAULT '',
    session_state  TEXT NOT NULL DEFAULT 'none' CHECK (session_state IN ('none', 'ok')),
    folder         TEXT NOT NULL DEFAULT '',
    binding        {{BIGINT}},                -- the binding whose program home keeps the native session; another's is not resumed
    file_mark      TEXT NOT NULL DEFAULT '',
    plan           {{JSON}},
    generation     {{INT}} NOT NULL DEFAULT 0 CHECK (generation >= 0),
    created_at     {{TS}} NOT NULL,
    updated_seq    {{BIGINT}} NOT NULL,
    seen_seq       {{BIGINT}} NOT NULL DEFAULT 0 CHECK (seen_seq >= 0),
    review_id      {{ID}} REFERENCES reviews (id),
    FOREIGN KEY (thread_id, workspace_id) REFERENCES threads (id, workspace_id),
    UNIQUE (id, thread_id, agent_id),
    CHECK ((session_state = 'none') = (native_session = '')),
    CHECK ((session_state = 'none') = (program = '')),
    CHECK ((session_state = 'none') = (folder = '')),
    CHECK ((session_state = 'none') = (binding IS NULL)),
    CHECK (session_state = 'ok' OR (file_mark = '' AND plan IS NULL))
);
REPLACE INTO agent_sessions (id, workspace_id, thread_id, agent_id, program, native_session, session_state, folder, binding, file_mark, plan, generation, created_at, updated_seq, seen_seq)
    SELECT id, workspace_id, thread_id, agent_id, program, native_session, session_state, folder, binding, file_mark, plan, generation, created_at, updated_seq, seen_seq
    FROM agent_sessions_before;
DROP TABLE agent_sessions_before;
CREATE UNIQUE INDEX agent_sessions_own ON agent_sessions (thread_id, agent_id) WHERE review_id IS NULL;
CREATE UNIQUE INDEX agent_sessions_review ON agent_sessions (review_id) WHERE review_id IS NOT NULL;

-- What a review found goes to the agent that made the change: remake
-- notifications for its type, the same way.
CREATE TABLE notifications_before AS SELECT * FROM notifications;
DROP TABLE notifications;
CREATE TABLE notifications (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    user_id      {{ID}} NOT NULL REFERENCES users (id),
    seq          {{BIGINT}} NOT NULL,
    type         TEXT NOT NULL CHECK (type IN ('assigned', 'mentioned', 'waiting_on', 'decision_asked', 'picked', 'unclear',
        'replied', 'comment', 'result', 'status', 'not_needed', 'epic_changed', 'handoff', 'schedule_paused', 'interrupted', 'review')),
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
    given_at     {{TS}}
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
