// Package testdb opens every kind of database for tests, so one test body
// proves the same behavior on each.
//
// SQLite always runs, in a temporary file. Postgres runs when
// QUADIT_TEST_POSTGRES holds a connection URL, for example
//
//	QUADIT_TEST_POSTGRES=postgres://postgres:quadit@127.0.0.1:54329/quadit go test ./...
//
// Each Postgres test gets its own schema, dropped when the test ends, and
// one test at a time in a test binary has any (postgresTurn), though the
// tests themselves may run in parallel.
package testdb

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/postgres"
	"github.com/agrigoryan/quadit/internal/store/sqlite"
)

// Each runs fn once per database kind, as a subtest named after it.
func Each(t *testing.T, fn func(t *testing.T, st store.Store)) {
	t.Helper()
	EachAt(t, 0, fn)
}

// EachAt is Each with the schema at a version (0 = the newest), standing
// in for an older binary's database.
func EachAt(t *testing.T, version int, fn func(t *testing.T, st store.Store)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { fn(t, ownedThreads(t, version, sqliteAt(t, version))) })
	t.Run("postgres", func(t *testing.T) { fn(t, ownedThreads(t, version, postgresAt(t, version))) })
}

// ownedThreads checks, when the test is over, that every thread of st has
// its owner: a thread left behind is a fault no constraint catches (the
// purge removes both). Only at the newest schema, which has threads.
func ownedThreads(t *testing.T, version int, st store.Store) store.Store {
	if version != 0 {
		return st
	}
	t.Cleanup(func() {
		if n, err := st.Count(context.Background(), "threads", store.Unowned()); err != nil {
			t.Errorf("counting the threads without an owner: %v", err)
		} else if n > 0 {
			t.Errorf("%d threads are left without an owner", n)
		}
	})
	return st
}

// Postgres opens a fresh Postgres database (a schema of its own), and
// skips the test when QUADIT_TEST_POSTGRES is not set.
func Postgres(t *testing.T) store.Store {
	t.Helper()
	return postgresAt(t, 0)
}

// pgPoolLockBase is the 1-arg advisory-lock prefix for pooled test schemas.
// Quadit's runtime hold lock uses the 2-arg form (a separate Postgres lock
// namespace), so these keys never collide with HoldLockSQL.
const (
	pgPoolLockBase int64 = 0x7175616469740000 // "quadit\0\0"
	pgPoolMaxSlots int   = 128
)

// pgCachedSchema is a freshly migrated Postgres schema that can be reused
// across tests in the same test binary by truncating its user tables. Each
// pooled slot holds a Postgres session advisory lock on conn until the test
// binary exits (when Postgres releases it automatically), so repeated test
// runs reclaim qpool_0.. instead of accumulating schemas.
type pgCachedSchema struct {
	slot        int
	name        string
	truncateSQL string
	conn        *sql.Conn
	pooled      bool
}

type pgSchemaPool struct {
	mu     sync.Mutex
	admins map[string]*sql.DB
	byURL  map[string][]pgCachedSchema
}

func (p *pgSchemaPool) admin(url string) (*sql.DB, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.admins == nil {
		p.admins = map[string]*sql.DB{}
	}
	if db := p.admins[url]; db != nil {
		return db, nil
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	p.admins[url] = db
	return db, nil
}

func (p *pgSchemaPool) take(url string) (pgCachedSchema, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := p.byURL[url]
	if len(list) == 0 {
		return pgCachedSchema{}, false
	}
	last := list[len(list)-1]
	p.byURL[url] = list[:len(list)-1]
	return last, true
}

func (p *pgSchemaPool) put(url string, s pgCachedSchema) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byURL == nil {
		p.byURL = map[string][]pgCachedSchema{}
	}
	p.byURL[url] = append(p.byURL[url], s)
}

func (p *pgSchemaPool) acquireSlot(ctx context.Context, admin *sql.DB) (pgCachedSchema, error) {
	conn, err := admin.Conn(ctx)
	if err != nil {
		return pgCachedSchema{}, err
	}
	for slot := range pgPoolMaxSlots {
		var locked bool
		if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, pgPoolLockBase+int64(slot)).Scan(&locked); err != nil {
			_ = conn.Close()
			return pgCachedSchema{}, err
		}
		if locked {
			name := fmt.Sprintf("qpool_%d", slot)
			if _, err := conn.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+name+` CASCADE`); err != nil {
				_, _ = conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, pgPoolLockBase+int64(slot))
				_ = conn.Close()
				return pgCachedSchema{}, err
			}
			if _, err := conn.ExecContext(ctx, `CREATE SCHEMA `+name); err != nil {
				_, _ = conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, pgPoolLockBase+int64(slot))
				_ = conn.Close()
				return pgCachedSchema{}, err
			}
			return pgCachedSchema{slot: slot, name: name, conn: conn, pooled: true}, nil
		}
	}
	_ = conn.Close()
	return pgCachedSchema{}, nil
}

func (s *pgCachedSchema) release(ctx context.Context) {
	if s.conn == nil {
		return
	}
	_, _ = s.conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, pgPoolLockBase+int64(s.slot))
	_ = s.conn.Close()
	s.conn = nil
}

var pgPool pgSchemaPool

func pgTruncateSQL(ctx context.Context, conn *sql.Conn, schema string) (string, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT tablename
		FROM pg_tables
		WHERE schemaname = $1
		  AND tablename NOT IN ('goose_db_version', 'schema_migrations')
		ORDER BY tablename`, schema)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", err
		}
		tables = append(tables, schema+`."`+strings.ReplaceAll(name, `"`, `""`)+`"`)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(tables) == 0 {
		return "", nil
	}
	return "TRUNCATE TABLE " + strings.Join(tables, ", ") + " RESTART IDENTITY CASCADE", nil
}

// postgresAt is Postgres with the schema at a version (0 = the newest).
func postgresAt(t *testing.T, version int) store.Store {
	t.Helper()
	url := os.Getenv("QUADIT_TEST_POSTGRES")
	if url == "" {
		t.Skip("QUADIT_TEST_POSTGRES is not set")
	}
	giveBack := postgresTurn.take(topLevel(t))
	t.Cleanup(giveBack) // after the cleanup below: the last to run
	ctx := context.Background()
	admin, err := pgPool.admin(url)
	if err != nil {
		t.Fatal(err)
	}
	var cached pgCachedSchema
	var reused bool
	if version == 0 {
		cached, reused = pgPool.take(url)
		if !reused {
			cached, err = pgPool.acquireSlot(ctx, admin)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if cached.name == "" {
		// Versioned schema (or all pool slots busy): use an ephemeral schema.
		cached.name = fmt.Sprintf("t%d_%d", time.Now().UnixNano(), os.Getpid())
		if _, err := admin.ExecContext(ctx, `CREATE SCHEMA `+cached.name); err != nil {
			t.Fatal(err)
		}
	}
	dropSchema := func() {
		if cached.conn != nil {
			if _, err := cached.conn.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+cached.name+` CASCADE`); err != nil {
				t.Logf("schema %s is left behind: %v", cached.name, err)
			}
			cached.release(ctx)
			return
		}
		if _, err := admin.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+cached.name+` CASCADE`); err != nil {
			t.Logf("schema %s is left behind: %v", cached.name, err)
		}
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	st, err := postgres.OpenAt(ctx, url+sep+"search_path="+cached.name, version)
	if err != nil {
		dropSchema()
		t.Fatal(err)
	}
	if cached.pooled && !reused {
		truncSQL, err := pgTruncateSQL(ctx, cached.conn, cached.name)
		if err != nil {
			_ = st.Close()
			dropSchema()
			t.Fatal(err)
		}
		cached.truncateSQL = truncSQL
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Logf("closing the test database: %v", err)
		}
		if cached.pooled && !t.Failed() && cached.truncateSQL != "" {
			if _, err := cached.conn.ExecContext(ctx, cached.truncateSQL); err == nil {
				pgPool.put(url, cached)
				return
			}
		}
		dropSchema()
	})
	return st
}

// postgresTurn lets one test at a time in a test binary have Postgres
// databases, though the tests themselves run in parallel. Its databases are
// schemas of one database, and a server listening there hears every
// other's notifications: servers side by side would wake each other, and
// open more connections than the database takes.
var postgresTurn turn

// turn is had by one test at a time, for as long as it holds any of what
// it took the turn for.
type turn struct {
	mu     sync.Mutex
	holder string        // the test whose turn it is, or ""
	held   int           // how many times it took the turn without giving it back
	given  chan struct{} // closed when holder gives the turn back
}

// take waits until it is test's turn, and returns what gives it back. A
// test that has the turn may take it again: each take is given back.
func (q *turn) take(test string) (giveBack func()) {
	q.mu.Lock()
	for q.holder != "" && q.holder != test {
		given := q.given
		q.mu.Unlock()
		<-given
		q.mu.Lock()
	}
	if q.holder == "" {
		q.holder, q.given = test, make(chan struct{})
	}
	q.held++
	q.mu.Unlock()
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.held--
		if q.held == 0 {
			q.holder = ""
			close(q.given)
		}
	}
}

// topLevel is the name of the test t is, or is a subtest of.
func topLevel(t *testing.T) string {
	name, _, _ := strings.Cut(t.Name(), "/")
	return name
}

// SQLite opens a fresh SQLite database in a temporary directory.
func SQLite(t *testing.T) store.Store {
	t.Helper()
	return sqliteAt(t, 0)
}

// sqliteAt is SQLite with the schema at a version (0 = the newest).
func sqliteAt(t *testing.T, version int) store.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "quadit.sqlite")
	if version == 0 {
		// The newest schema starts as a copy of a database migrated once
		// per test binary: migrating takes a second under the race
		// detector, and leaves the same file every time. Opening it below
		// still goes the whole way a server's start does.
		fresh, err := newestSQLite()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, fresh, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := sqlite.OpenAt(context.Background(), path, version)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Logf("closing the test database: %v", err)
		}
	})
	return st
}

// newestSQLite is the file of a fresh SQLite database with the newest
// schema, made the first time it is asked for.
var newestSQLite = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "quadit-testdb-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(dir, "migrated.sqlite"))
	if err != nil {
		return nil, err
	}
	// VACUUM INTO writes the whole database to one file, with nothing left
	// in the write-ahead log beside it.
	fresh := filepath.Join(dir, "fresh.sqlite")
	err = st.Exec(ctx, "VACUUM INTO '"+strings.ReplaceAll(fresh, "'", "''")+"'")
	if cerr := st.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	return os.ReadFile(fresh)
})
