-- A claim looks at its owner's requested runs of the projects its computer
-- has a folder for, oldest first: the index serves that order, so that
-- runs of other projects, however many, are not read past.
DROP INDEX runs_claims;
CREATE INDEX runs_claims ON runs (workspace_id, state, asked_by, requested_at, id);
