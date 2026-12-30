-- Which programs there are is the code's list alone (core.Programs), so
-- that one more needs no upgrade. SQLite cannot change a table's CHECK
-- constraint in place: remake programs, copying its rows with REPLACE so
-- UpgradeLoaded skips it on a restore.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE programs_before AS SELECT * FROM programs;
DROP TABLE programs;
CREATE TABLE programs (
    program         TEXT PRIMARY KEY CHECK (program <> ''),
    found           {{BOOL}} NOT NULL DEFAULT FALSE CHECK (found IN (FALSE, TRUE)),
    version         TEXT NOT NULL DEFAULT '',
    path            TEXT NOT NULL DEFAULT '',
    obs_seq         {{BIGINT}} NOT NULL DEFAULT 0 CHECK (obs_seq >= 0),
    seen_seq        {{BIGINT}} NOT NULL DEFAULT 0 CHECK (seen_seq >= 0),
    checked_at      {{TS}},
    sign_in_command TEXT NOT NULL DEFAULT '',
    CHECK (seen_seq <= obs_seq),
    CHECK ((seen_seq = 0) = (checked_at IS NULL)),
    CHECK (seen_seq > 0 OR (NOT found AND version = '' AND path = '')),
    CHECK (found OR (version = '' AND path = ''))
);
REPLACE INTO programs (program, found, version, path, obs_seq, seen_seq, checked_at, sign_in_command)
    SELECT program, found, version, path, obs_seq, seen_seq, checked_at, sign_in_command FROM programs_before;
DROP TABLE programs_before;
