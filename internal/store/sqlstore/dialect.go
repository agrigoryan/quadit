// What differs between SQLite and Postgres, in one value per
// database.

package sqlstore

import (
	"strconv"
	"strings"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Dialect holds what differs between the databases the SQL store runs on.
// Everything else (schema, queries, transactions) is shared.
type Dialect struct {
	// Name is "sqlite" or "postgres". Migration files with a
	// ".<name>.sql" suffix run only on that dialect.
	Name string

	// Types maps the type macros used in migrations ({{ID}}, {{TS}}, ...)
	// to this database's column types.
	Types map[string]string

	// newID is what {{NEW_ID}} is in a migration: an expression that makes
	// a random id (a version 4 UUID in the form package id writes) for each
	// row, for rows a migration adds.
	newID string

	// Numbered is true when placeholders are $1, $2, ... instead of ?.
	Numbered bool

	// NamesRepeats is true when a value a query uses more than once is
	// passed once and named by its number (?N) wherever it repeats. SQLite
	// reads "a < X OR (a = X AND b < Y)" as a range of an index on a only
	// when both X are the same parameter; Postgres plans it alike either way.
	NamesRepeats bool

	// SingleWriter is true when the database allows one write transaction
	// at a time. Writers then queue in this process instead of retrying
	// against the database's lock.
	SingleWriter bool

	// search is the database's full-text index.
	search searcher

	// notify tells other servers sharing the database that a feed moved;
	// nil when only one server uses the database.
	notify notifier

	// goose is goose's name for the database: it picks the SQL goose keeps
	// its record of applied schema versions with.
	goose goose.Dialect

	// hasTable counts the tables of a name in the schema in use (0 or 1).
	hasTable string

	// lockWorkspace is a write's first statement: it reads the last event
	// number of a workspace that is not deleted, and holds the workspace
	// until the write ends, so writers to it go one at a time.
	lockWorkspace string

	// migrationLock makes the lock a server holds on the database while it
	// brings the schema up to date, so that servers starting together take
	// turns; nil when only one server uses the database.
	migrationLock func() (lock.SessionLocker, error)
}

// SQLite is the dialect for the default single-file install.
var SQLite = Dialect{
	Name: "sqlite",
	Types: map[string]string{
		"ID":     "TEXT",    // canonical UUID text
		"TS":     "INTEGER", // Unix milliseconds, UTC
		"BIGINT": "INTEGER",
		"INT":    "INTEGER",
		"BOOL":   "INTEGER", // 0 or 1
		"JSON":   "TEXT",
		"BYTES":  "BLOB",
	},
	newID:        `lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-8' || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6)))`,
	NamesRepeats: true,
	SingleWriter: true,
	search:       ftsSearch{},
	goose:        goose.DialectSQLite3,
	hasTable:     `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`,
	// A write, so that the transaction holds the database's one write lock
	// from its start, not from its first change.
	lockWorkspace: `UPDATE workspaces SET seq = seq WHERE id = ? AND deleted_at IS NULL RETURNING seq`,
}

// Postgres is the dialect for larger installs.
var Postgres = Dialect{
	Name: "postgres",
	Types: map[string]string{
		"ID":     "UUID",
		"TS":     "BIGINT", // Unix milliseconds, UTC: same as SQLite, so queries are shared
		"BIGINT": "BIGINT",
		"INT":    "INTEGER",
		"BOOL":   "BOOLEAN",
		"JSON":   "JSONB",
		"BYTES":  "BYTEA",
	},
	newID:         `gen_random_uuid()`,
	Numbered:      true,
	search:        tsvSearch{},
	notify:        pgNotify{},
	goose:         goose.DialectPostgres,
	hasTable:      `SELECT COUNT(*) FROM pg_tables WHERE schemaname = current_schema() AND tablename = ?`,
	migrationLock: postgresMigrationLock,
	// The row's lock alone: an UPDATE that changes nothing would still
	// write a new version of the row each time, for vacuum to clear.
	lockWorkspace: `SELECT seq FROM workspaces WHERE id = ? AND deleted_at IS NULL FOR UPDATE`,
}

// postgresMigrationLock is goose's lock on a Postgres database (an advisory
// lock, which ends with the connection that took it). A server that finds
// it taken looks again every second, for up to five minutes.
func postgresMigrationLock() (lock.SessionLocker, error) {
	return lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 300))
}

// Rebind turns the ? placeholders every query is written with into the
// dialect's own form. Queries never contain a literal question mark.
func (d Dialect) Rebind(query string) string {
	if !d.Numbered || !strings.Contains(query, "?") {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for i := range len(query) {
		if query[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(query[i])
	}
	return b.String()
}

// expand replaces the {{MACRO}} names in a migration: the types, and
// {{NEW_ID}}.
func (d Dialect) expand(sqlText string) string {
	sqlText = strings.ReplaceAll(sqlText, "{{NEW_ID}}", d.newID)
	for k, v := range d.Types {
		sqlText = strings.ReplaceAll(sqlText, "{{"+k+"}}", v)
	}
	return sqlText
}
