-- The program a piece of work is done with, where one was chosen for it; ''
-- leaves it to the agent. A model is always one of a program: one chosen
-- before was of the agent's own.
ALTER TABLE tasks ADD COLUMN program TEXT NOT NULL DEFAULT '';
ALTER TABLE chats ADD COLUMN program TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN program TEXT NOT NULL DEFAULT '';
UPDATE chats SET program = COALESCE((SELECT m.program FROM members m WHERE m.user_id = chats.agent_id AND m.workspace_id = chats.workspace_id), '')
WHERE model <> '';
UPDATE schedules SET program = COALESCE((SELECT m.program FROM chats c JOIN members m ON m.user_id = c.agent_id AND m.workspace_id = c.workspace_id
    WHERE c.id = schedules.chat_id), '')
WHERE model <> '';
UPDATE tasks SET program = COALESCE((SELECT m.program FROM members m WHERE m.user_id = tasks.assignee_id AND m.workspace_id = tasks.workspace_id), '')
WHERE model <> '';
-- One whose agent is gone, or is of no program, says nothing any more.
UPDATE chats SET model = '' WHERE program = '';
UPDATE schedules SET model = '' WHERE program = '';
UPDATE tasks SET model = '' WHERE program = '';
UPDATE tasks SET model_by = NULL WHERE program = '' AND effort = '';

-- The sessions a conversation has with other programs than the one it goes
-- on with now (agent_sessions): each is gone on in when its program is
-- chosen again.
CREATE TABLE parked_sessions (
    session_id     {{ID}} NOT NULL REFERENCES agent_sessions (id),
    workspace_id   {{ID}} NOT NULL REFERENCES workspaces (id),
    thread_id      {{ID}} NOT NULL,
    program        TEXT NOT NULL CHECK (program <> ''),
    native_session TEXT NOT NULL CHECK (native_session <> ''),
    folder         TEXT NOT NULL,
    binding        {{BIGINT}} NOT NULL,
    file_mark      TEXT NOT NULL DEFAULT '',
    plan           {{JSON}},
    seen_seq       {{BIGINT}} NOT NULL DEFAULT 0,
    PRIMARY KEY (session_id, program),
    FOREIGN KEY (thread_id, workspace_id) REFERENCES threads (id, workspace_id)
);
CREATE INDEX parked_sessions_thread ON parked_sessions (thread_id);

-- Which program goes on with the work of one at its usage limit, by
-- program, as the workspace's admins set it; none: it waits.
ALTER TABLE workspace_agents ADD COLUMN at_limit {{JSON}};
