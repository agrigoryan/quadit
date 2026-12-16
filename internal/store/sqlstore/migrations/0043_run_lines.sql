-- A run knows its line: the first run of a chain of continuations, each
-- going on after a usage limit or a missing sign-in from the one before;
-- an ordinary run is its own line. What a line was asked is then read by
-- the line at once, however long it grew. The runs made before take theirs
-- from the runs they go on from.
ALTER TABLE runs ADD COLUMN line {{ID}};
WITH RECURSIVE line_of (id, line) AS (
    SELECT id, id FROM runs WHERE continues_run IS NULL
    UNION
    SELECT r.id, l.line FROM runs r JOIN line_of l ON l.id = r.continues_run
)
UPDATE runs SET line = (SELECT l.line FROM line_of l WHERE l.id = runs.id);
UPDATE runs SET line = id WHERE line IS NULL;
CREATE INDEX runs_line ON runs (workspace_id, line);
