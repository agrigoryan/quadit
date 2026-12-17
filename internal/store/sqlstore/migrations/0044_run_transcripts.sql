-- A run's transcript: one row per thing its program did, which the
-- computer holding the run writes and writes again as it goes on, keyed
-- by the order things began (ordinal); and one row per run that has any,
-- its head. Each write takes the run's next rev, so that a reader asks for
-- what came after the rev it has. They stand beside the workspace's feed:
-- no event, no change record, and no reference to the workspace's row,
-- which on Postgres would lock it against the workspace's own writes (a
-- reference takes a share of the row it names): the run's names it.
CREATE TABLE run_items (
    workspace_id {{ID}} NOT NULL,
    run_id       {{ID}} NOT NULL REFERENCES runs (id),
    ordinal      {{BIGINT}} NOT NULL,
    rev          {{BIGINT}} NOT NULL,
    kind         TEXT NOT NULL,
    parent       {{BIGINT}},
    state        TEXT NOT NULL,
    tool         TEXT NOT NULL DEFAULT '',
    title        TEXT NOT NULL DEFAULT '',
    body         TEXT NOT NULL DEFAULT '',
    meta         {{JSON}},
    started_at   {{TS}},
    ended_at     {{TS}},
    PRIMARY KEY (run_id, ordinal)
);
CREATE INDEX run_items_rev ON run_items (run_id, rev);
CREATE TABLE run_transcripts (
    run_id       {{ID}} PRIMARY KEY REFERENCES runs (id),
    workspace_id {{ID}} NOT NULL,
    rev          {{BIGINT}} NOT NULL DEFAULT 0,
    usage        {{JSON}},
    stage        TEXT NOT NULL DEFAULT '',
    updated_at   {{TS}} NOT NULL DEFAULT 0
);
-- What a run's end says of it besides how it ended, and how a stop of it
-- went: forced_at is when a person asked it killed, which the clock counts
-- from; stop_confirmed, on a run that ended stopped (null on any other, and
-- on those stopped before), says its computer reported that end itself.
ALTER TABLE runs ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN files {{JSON}};
ALTER TABLE runs ADD COLUMN files_more {{INT}} NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN forced {{BOOL}} NOT NULL DEFAULT FALSE;
ALTER TABLE runs ADD COLUMN forced_at {{TS}};
ALTER TABLE runs ADD COLUMN stop_confirmed {{BOOL}};
