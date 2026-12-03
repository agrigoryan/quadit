-- A listener gets an id of its own, and an agent has one listener of each
-- project and one of everything else, which the database now keeps to.
-- SQLite cannot add a primary key in place, so the table is made again
-- and its rows copied over, each given an id (a random UUID, as a listener
-- made from now on gets from the server). Where two rows were the same
-- listener, the one heard from last stays. The copy is REPLACE, not
-- INSERT: it is part of making the table again, and a restore, which runs
-- again only the statements that change rows (UpgradeLoaded), has the new
-- table already. The id's default is for the rows of an archive from
-- before listeners had ids, which version 25 makes again on a restore.
CREATE TABLE listeners_new (
    id                  {{ID}} PRIMARY KEY DEFAULT (lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' ||
                            substr('89ab', 1 + (abs(random()) % 4), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6)))),
    workspace_id        {{ID}} NOT NULL REFERENCES workspaces (id),
    agent_id            {{ID}} NOT NULL REFERENCES users (id),
    project_id          {{ID}} REFERENCES projects (id),
    lease               TEXT NOT NULL,
    lease_until         {{TS}} NOT NULL,
    heard_at            {{TS}} NOT NULL,
    held_by             TEXT NOT NULL,
    handed_seq          {{BIGINT}} NOT NULL DEFAULT 0,
    machine_id          TEXT,
    machine_name        TEXT NOT NULL DEFAULT '',
    runner_folder       TEXT NOT NULL DEFAULT '',
    runner_program      TEXT NOT NULL DEFAULT '',
    runner_version      TEXT NOT NULL DEFAULT '',
    runner_paused       TEXT NOT NULL DEFAULT '',
    runner_paused_until {{TS}},
    runner_seen_at      {{TS}},
    runner_holds        {{BOOL}} NOT NULL DEFAULT FALSE,
    runner_began_seq    {{BIGINT}} NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX listeners_project ON listeners_new (workspace_id, agent_id, project_id) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX listeners_everything ON listeners_new (workspace_id, agent_id) WHERE project_id IS NULL;
REPLACE INTO listeners_new (workspace_id, agent_id, project_id, lease, lease_until, heard_at, held_by, handed_seq, machine_id, machine_name,
    runner_folder, runner_program, runner_version, runner_paused, runner_paused_until, runner_seen_at, runner_holds, runner_began_seq)
SELECT workspace_id, agent_id, project_id, lease, lease_until, heard_at, held_by, handed_seq, machine_id, machine_name,
    runner_folder, runner_program, runner_version, runner_paused, runner_paused_until, runner_seen_at, runner_holds, runner_began_seq
FROM listeners ORDER BY heard_at;
DROP TABLE listeners;
ALTER TABLE listeners_new RENAME TO listeners;
CREATE INDEX listeners_agent ON listeners (workspace_id, agent_id);
-- A page named by its title in double brackets, in any case.
CREATE INDEX docs_title ON docs (workspace_id, lower(title));
-- Search orders by a word in the title counting ten times one in the
-- text, kept as the index's rank: ORDER BY rank lets FTS5 order the hits
-- itself.
INSERT INTO search_index (search_index, rank) VALUES ('rank', 'bm25(10.0, 1.0)');
