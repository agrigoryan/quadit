-- A listener gets an id of its own (a table needs a key for Postgres to
-- replicate it), and an agent has one listener of each project and one of
-- everything else, which the database now keeps to. Where two rows were
-- the same listener, the one heard from last stays. The id's default gives
-- the rows there are one, and the rows of an archive from before listeners
-- had ids, which version 25 makes again on a restore.
ALTER TABLE listeners ADD COLUMN id {{ID}} NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE listeners ADD PRIMARY KEY (id);
DELETE FROM listeners WHERE id IN (SELECT id FROM (SELECT id, row_number() OVER (
    PARTITION BY workspace_id, agent_id, project_id ORDER BY heard_at DESC, id) AS nth FROM listeners) AS ranked WHERE nth > 1);
CREATE UNIQUE INDEX listeners_project ON listeners (workspace_id, agent_id, project_id) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX listeners_everything ON listeners (workspace_id, agent_id) WHERE project_id IS NULL;
-- Search finds a word whatever its accents, as SQLite's index does
-- (remove_diacritics): "cafe" finds "café", and "café" finds "cafe".
-- unaccent ships with Postgres; since version 13 the owner of a database
-- may add it. It is put in the public schema, or used where an admin put
-- it already: it is the database's, not one schema's.
CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;
CREATE TEXT SEARCH CONFIGURATION quadit_text (COPY = simple);
DO $$ BEGIN EXECUTE format('ALTER TEXT SEARCH CONFIGURATION quadit_text ALTER MAPPING FOR asciiword, asciihword, hword_asciipart, word, hword, hword_part WITH %I.unaccent, simple', (SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'unaccent')); END $$;
-- The words of every entry are made again with it.
ALTER TABLE search_index DROP COLUMN tsv;
ALTER TABLE search_index ADD COLUMN tsv tsvector GENERATED ALWAYS AS (
    setweight(to_tsvector('quadit_text', title), 'A') || setweight(to_tsvector('quadit_text', body), 'B')) STORED;
CREATE INDEX search_index_tsv ON search_index USING GIN (tsv);
-- A page named by its title in double brackets, in any case. A hash
-- index, as a B-tree's entries have a size limit that one long title
-- would pass, failing this upgrade and then the page's every save; a
-- title is only ever looked up whole.
CREATE INDEX docs_title ON docs USING HASH (lower(title));
