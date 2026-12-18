-- Postgres's part of 0051.
--
-- The case-insensitive lookup of a page by its title (0038), lost when
-- docs was made again.
CREATE INDEX docs_title ON docs USING HASH (lower(title));

-- A watcher is of a subject of one kind in one workspace: a chat, a task,
-- a page or an epic may have the same id (the client chooses it), and the
-- watchers of one are not the other's.
ALTER TABLE watchers DROP CONSTRAINT watchers_pkey;
ALTER TABLE watchers ADD PRIMARY KEY (workspace_id, subject_type, subject_id, user_id);
