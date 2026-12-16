// Bringing a database's schema up to date, with goose.

package sqlstore

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/pressly/goose/v3"

	"github.com/agrigoryan/quadit/internal/store"
)

// Migrate brings the schema up to date. goose runs each version in its own
// transaction and records it there, so a failed upgrade leaves the last
// good version in place; on a database several servers share it holds a
// lock meanwhile, so servers starting together take turns.
func (s *Store) Migrate(ctx context.Context) error { return s.MigrateTo(ctx, 0) }

// MigrateTo brings the schema up to a version, or to the newest when upTo
// is 0. Stopping short stands in for an older binary, to try an upgrade.
func (s *Store) MigrateTo(ctx context.Context, upTo int) error {
	current, latest, err := s.Pending(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	target := latest
	if upTo > 0 && upTo < latest {
		target = upTo
	}
	if current > target {
		if upTo > 0 {
			return nil
		}
		return fmt.Errorf("migrate: database is at version %d, this binary knows %d: use a newer binary", current, latest)
	}
	if err := s.adopt(ctx); err != nil {
		return fmt.Errorf("migrate: taking over the record of applied versions: %w", err)
	}
	provider, err := s.migrator()
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if _, err := provider.UpTo(ctx, int64(target)); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// migrator is goose over this database: the schema files as goose reads
// them, the record of applied versions, and the lock.
func (s *Store) migrator(more ...goose.ProviderOption) (*goose.Provider, error) {
	files, versions, err := gooseFiles(s.d)
	if err != nil {
		return nil, err
	}
	record, err := newLedger(s.d, versions)
	if err != nil {
		return nil, err
	}
	// goose.DialectCustom: the record is ours to give, and it is goose's
	// own for this database with the old table kept beside it.
	opts := []goose.ProviderOption{goose.WithStore(record), goose.WithDisableGlobalRegistry(true)}
	if s.d.migrationLock != nil {
		l, err := s.d.migrationLock()
		if err != nil {
			return nil, err
		}
		opts = append(opts, goose.WithSessionLocker(l))
	}
	return goose.NewProvider(goose.DialectCustom, s.db, files, append(opts, more...)...)
}

// Pending reports the schema version the database is at and the one this
// binary brings it to. A fresh database is at 0. It writes nothing.
func (s *Store) Pending(ctx context.Context) (current, latest int, err error) {
	versions, err := schemaVersions(s.d)
	if err != nil {
		return 0, 0, err
	}
	current, err = s.SchemaVersion(ctx)
	return current, len(versions), err
}

// SchemaVersion returns the applied schema version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	v, err := appliedVersion(ctx, s.db, s.d)
	return int(v), err
}

// UpgradeLoaded does to rows loaded from an archive made at schema version
// from what the upgrades since then did to the rows of a database: it runs
// again, in order, every statement of the later versions that changes rows
// (UPDATE, INSERT, DELETE, or WITH ahead of one of those), and none of
// those that change the schema, which is already the newest. So restored
// rows read as an upgrade would have left them; 0008, for one, makes the
// pages under a private page private. Each statement is the migration's
// own: what a migration does to rows is written once. All of it is one
// transaction. From 0, for an archive that does not say its version, runs
// every one.
//
// A statement that names a table or a column a later version dropped is
// passed over (droppedSince): it ran on the schema of its own version, so
// what it cannot find on the newest one is gone, and what it wrote there
// with it. Version 39, for one, drops the listeners that 25 filled.
func (s *Store) UpgradeLoaded(ctx context.Context, from int) error {
	return s.Restore(ctx, func(l store.Loader) error { return l.UpgradeLoaded(ctx, from) })
}

// UpgradeLoaded is Store.UpgradeLoaded inside a transaction of Restore,
// with the rows it loaded.
func (c conn) UpgradeLoaded(ctx context.Context, from int) error {
	versions, err := schemaVersions(c.dialect)
	if err != nil {
		return err
	}
	for _, v := range versions[min(from, len(versions)):] {
		for _, stmt := range statements(v.sql) {
			if !changesRows(stmt) {
				continue
			}
			// The file's SQL as goose runs it: there are no placeholders to
			// rebind. Each in a savepoint, so that one passed over leaves the
			// transaction usable on Postgres.
			if _, err := c.handle.ExecContext(ctx, "SAVEPOINT upgrade_loaded"); err != nil {
				return err
			}
			if _, err := c.handle.ExecContext(ctx, stmt); err != nil {
				if !droppedSince(err) {
					return fmt.Errorf("version %d: %w", v.number, err)
				}
				if _, err := c.handle.ExecContext(ctx, "ROLLBACK TO SAVEPOINT upgrade_loaded"); err != nil {
					return err
				}
			}
			if _, err := c.handle.ExecContext(ctx, "RELEASE SAVEPOINT upgrade_loaded"); err != nil {
				return err
			}
		}
	}
	return nil
}

// droppedSince reports whether a statement failed for naming a table or a
// column that is not there, on either database.
func droppedSince(err error) bool {
	msg := err.Error()
	for _, gone := range []string{"no such table", "no such column", "SQLSTATE 42P01", "SQLSTATE 42703"} {
		if strings.Contains(msg, gone) {
			return true
		}
	}
	return false
}

// NewestRowChange is the newest schema version with a statement that
// changes rows (changesRows) of one of the tables: the table it writes,
// named after UPDATE, DELETE FROM or INSERT INTO. A WITH ahead of one of
// those only reads, so the first of those words is the one that writes.
func (s *Store) NewestRowChange(tables []string) (int, error) {
	versions, err := schemaVersions(s.d)
	if err != nil {
		return 0, err
	}
	newest := 0
	for _, v := range versions {
		for _, stmt := range statements(v.sql) {
			if !changesRows(stmt) {
				continue
			}
			if m := writesTo.FindStringSubmatch(stmt); m != nil && slices.Contains(tables, strings.ToLower(m[1])) {
				newest = v.number
			}
		}
	}
	return newest, nil
}

// writesTo finds the table a statement that changes rows writes.
var writesTo = regexp.MustCompile(`(?i)\b(?:UPDATE|DELETE\s+FROM|INSERT\s+INTO)\s+(\w+)`)

// statements cuts a version's SQL where goose does: at a semicolon that
// ends a line.
func statements(sqlText string) []string {
	var out []string
	var cur strings.Builder
	for line := range strings.SplitSeq(sqlText, "\n") {
		cur.WriteString(line + "\n")
		if strings.HasSuffix(strings.TrimSpace(line), ";") {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	return out
}

// changesRows reports whether a statement changes rows rather than the
// schema.
func changesRows(stmt string) bool {
	words := strings.Fields(stmt)
	if len(words) == 0 {
		return false
	}
	switch strings.ToUpper(words[0]) {
	case "UPDATE", "INSERT", "DELETE", "WITH":
		return true
	}
	return false
}

// Exec runs one statement outside the data layer, for the few things that
// are about the database file itself.
func (s *Store) Exec(ctx context.Context, query string) error {
	_, err := s.db.ExecContext(ctx, query)
	return err
}
