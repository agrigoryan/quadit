-- Agents belong to the workspace: nobody answers for one, and none listens
-- or connects. What served listening goes: the listeners, the connect
-- codes, the listeners' cursors, and the marks on members of a listener's
-- lease, of an agent's first connection and of a helper made for one task.
DROP TABLE listeners;
DROP TABLE connect_codes;
-- The listeners' cursors are named exactly listen, or listen: and a
-- project's id; the test is exact, in case, on both databases.
DELETE FROM cursors WHERE name = 'listen' OR substr(name, 1, 7) = 'listen:';
ALTER TABLE members DROP COLUMN listening_until;
ALTER TABLE members DROP COLUMN listen_lease;
ALTER TABLE members DROP COLUMN listen_heard_at;
ALTER TABLE members DROP COLUMN listen_by;
ALTER TABLE members DROP COLUMN connected_at;
-- No OAuth client is let in as an agent any more. A code given for one
-- and not yet redeemed would be redeemed as the person who approved it:
-- every outstanding authorization code goes (a client asks again). The
-- tokens a client holds as an agent, and helpers' credentials, end in the
-- file of each database, which knows the time.
DELETE FROM one_time_tokens WHERE kind = 'oauth_code';
