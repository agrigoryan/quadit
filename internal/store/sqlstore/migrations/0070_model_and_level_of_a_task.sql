-- What the assignee's agent works with on this task, where it is not what the
-- agent is set to, and who chose it last. '' leaves it to the agent.
ALTER TABLE tasks ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN model_by {{ID}} REFERENCES users (id);

-- What a chat's replies work with, and those to a schedule's messages; ''
-- leaves a chat's to the agent, and a schedule's to the chat.
ALTER TABLE chats ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE chats ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN effort TEXT NOT NULL DEFAULT '';
