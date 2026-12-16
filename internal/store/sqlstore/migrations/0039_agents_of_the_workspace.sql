-- Agents belong to the workspace: nobody answers for one, and none listens
-- or connects. What served listening goes: the listeners, the connect
-- codes, the listeners' cursors, and the marks on members of a listener's
-- lease, of an agent's first connection and of a helper made for one task.
DROP TABLE listeners;
DROP TABLE connect_codes;
DELETE FROM cursors WHERE name = 'listen' OR name LIKE 'listen:%';
ALTER TABLE members DROP COLUMN listening_until;
ALTER TABLE members DROP COLUMN listen_lease;
ALTER TABLE members DROP COLUMN listen_heard_at;
ALTER TABLE members DROP COLUMN listen_by;
ALTER TABLE members DROP COLUMN connected_at;
ALTER TABLE members DROP COLUMN delegated_by;
ALTER TABLE members DROP COLUMN delegated_task;
