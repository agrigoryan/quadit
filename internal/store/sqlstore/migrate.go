// Bringing a database's schema up to date, with goose.

package sqlstore

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/pressly/goose/v3"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// Migrate brings the schema up to date. goose runs each version in its own
// transaction and records it there, so a failed upgrade leaves the last
// good version in place; on a database several servers share it holds a
// lock meanwhile, so servers starting together take turns.
func (s *Store) Migrate(ctx context.Context) error { return s.MigrateTo(ctx, 0) }

// MigrateTo brings the schema up to a version, or to the newest when upTo
// is 0. Stopping short stands in for an older binary, to try an upgrade.
// It takes a database of any version: the tests of old upgrades start
// from one. A database opened to be used goes through Upgrade.
func (s *Store) MigrateTo(ctx context.Context, upTo int) error { return s.migrate(ctx, upTo, 0) }

// Upgrade brings the schema of a database opened to be used up to the
// newest. One at a version before store.OldestSchema is refused
// (store.ErrOldDatabase) from the very version the migration starts from,
// and nothing in it is changed.
func (s *Store) Upgrade(ctx context.Context) error { return s.migrate(ctx, 0, store.OldestSchema) }

// nextForTests adds a version after the newest that changes nothing: a
// test of an upgrade has one to make while no version newer than
// store.OldestSchema exists. Off in a running Quadit.
var nextForTests atomic.Bool

// NextVersionForTests makes this binary know one more schema version than
// it has, one that changes nothing, until the returned func is called.
// For tests only: a test that calls it must not run in parallel.
func NextVersionForTests() (undo func()) {
	nextForTests.Store(true)
	return func() { nextForTests.Store(false) }
}

// migrate is MigrateTo refusing a database at a version before oldest
// (0: none is refused).
func (s *Store) migrate(ctx context.Context, upTo, oldest int) error {
	current, latest, err := s.Pending(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if current < oldest {
		if err := s.RefuseOld(ctx, current); err != nil {
			return err
		}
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
	if current >= store.OldestSchema && current < chatOwnersSchema && target >= chatOwnersSchema {
		if err := s.refuseManyChats(ctx); err != nil {
			return err
		}
	}
	if err := s.adopt(ctx); err != nil {
		return fmt.Errorf("migrate: taking over the record of applied versions: %w", err)
	}
	provider, err := s.migrator()
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	applied, err := provider.UpTo(ctx, int64(target))
	if len(applied) > 0 {
		// Nothing prepared over the schema of before is used over this one.
		s.forgetStatements()
	}
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// RefuseOld is the refusal of a database at schema version current, read
// by Pending, when it is before store.OldestSchema and holds a workspace or
// a person (store.TooOld); nil for any other. A database below it that
// holds neither is a fresh install stopped between two versions (goose
// commits each by itself), and goes on migrating.
func (s *Store) RefuseOld(ctx context.Context, current int) error {
	if current == 0 || current >= store.OldestSchema {
		return nil
	}
	for _, table := range []string{"workspaces", "users"} {
		var held int
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT 1 FROM "+table+" LIMIT 1) t").Scan(&held); err != nil {
			return fmt.Errorf("the database is at schema version %d: reading whether it holds anything: %w", current, err)
		}
		if held > 0 {
			return fmt.Errorf("the database is at schema version %d: %w", current, store.TooOld(int64(current)))
		}
	}
	return nil
}

// chatOwnersSchema is the version that gives each chat one owner, a
// project or a person, as that owner's main chat (0060_chat_owners).
const chatOwnersSchema = 60

// refuseManyChats refuses the upgrade to chatOwnersSchema while an owner
// has more than one chat, or a chat is in the trash: which one goes on is
// a person's choice, and no conversation is dropped or brought back
// without it. Nothing in the database is changed.
func (s *Store) refuseManyChats(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT w.slug, COALESCE(p.key, u.name), c.number, c.deleted_at IS NOT NULL
		FROM (SELECT ch.*, COUNT(*) OVER (PARTITION BY ch.workspace_id, ch.project_id, CASE WHEN ch.project_id IS NULL THEN ch.created_by END) AS together
			FROM chats ch) c
		JOIN workspaces w ON w.id = c.workspace_id JOIN users u ON u.id = c.created_by LEFT JOIN projects p ON p.id = c.project_id
		WHERE c.together > 1 OR c.deleted_at IS NOT NULL ORDER BY w.slug, c.number`)
	if err != nil {
		return fmt.Errorf("migrate: reading the chats there are: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var found []string
	for rows.Next() {
		var workspace, owner string
		var number int64
		var trashed bool
		if err := rows.Scan(&workspace, &owner, &number, &trashed); err != nil {
			return fmt.Errorf("migrate: reading the chats there are: %w", err)
		}
		where := ""
		if trashed {
			where = ", in the trash"
		}
		found = append(found, fmt.Sprintf("%s (%s, workspace %s%s)", core.ChatKey(number), owner, workspace, where))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("migrate: reading the chats there are: %w", err)
	}
	if len(found) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s. Nothing was changed: open it with the version of Quadit it is from, and keep one chat for each project and one for each person, with none in the trash",
		store.ErrManyChats, strings.Join(found, "; "))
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
			// The file's SQL as goose runs it: there are no placeholders to rebind.
			if _, err := c.handle.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("version %d: %w", v.number, err)
			}
		}
	}
	return nil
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
