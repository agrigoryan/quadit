-- Schedules: messages Quadit posts in a chat at set times, for a person. A
-- message a schedule posted names it.
CREATE TABLE schedules (
    id           {{ID}} PRIMARY KEY,
    workspace_id {{ID}} NOT NULL REFERENCES workspaces (id),
    chat_id      {{ID}} NOT NULL REFERENCES chats (id),
    person_id    {{ID}} NOT NULL REFERENCES users (id),
    created_by   {{ID}} NOT NULL REFERENCES users (id),
    body         TEXT NOT NULL,
    timing       {{JSON}} NOT NULL,
    next_at      {{TS}},
    paused_at    {{TS}},
    paused_for   TEXT NOT NULL DEFAULT '' CHECK (paused_for IN ('', 'failed')),
    posted_at    {{TS}},
    skipped_at   {{TS}},
    failures     {{INT}} NOT NULL DEFAULT 0 CHECK (failures >= 0),
    created_at   {{TS}} NOT NULL,
    updated_seq  {{BIGINT}} NOT NULL,
    deleted_at   {{TS}},
    CHECK (paused_at IS NULL OR next_at IS NULL)
);
CREATE INDEX schedules_due ON schedules (next_at) WHERE next_at IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX schedules_chat ON schedules (chat_id);
ALTER TABLE messages ADD COLUMN schedule_id {{ID}} REFERENCES schedules (id);
CREATE INDEX messages_schedule ON messages (schedule_id, created_seq) WHERE schedule_id IS NOT NULL;
