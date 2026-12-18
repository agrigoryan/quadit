package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// TestADatabaseFromBeforeTheOldestSchemaIsRefused: this binary does not
// upgrade a database of Quadit 0.12 or earlier. It says so and leaves the
// database as it was, with no copy made beside it.
func TestADatabaseFromBeforeTheOldestSchemaIsRefused(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	name := s.database()
	old, err := OpenAt(ctx, s.url(name), store.ReleasedSchema)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertWorkspace(ctx, old); err != nil {
		t.Fatal(err)
	}
	old.Close()

	if st, err := Open(ctx, s.url(name)); !errors.Is(err, store.ErrOldDatabase) {
		if st != nil {
			st.Close()
		}
		t.Fatalf("opened it: %v", err)
	}
	if all := s.databases(name); len(all) != 1 {
		t.Errorf("a copy was made: %v", all)
	}
	if got := s.column(name, `SELECT COALESCE(MAX(version), 0)::text FROM schema_migrations`); !slices.Equal(got, []string{fmt.Sprint(store.ReleasedSchema)}) {
		t.Errorf("the database is at version %v, want %d", got, store.ReleasedSchema)
	}
	if got := s.column(name, `SELECT slug FROM workspaces`); !slices.Equal(got, []string{"games"}) {
		t.Errorf("its data: %v", got)
	}

	// The migration itself refuses it, from the version it starts from.
	old, err = OpenAt(ctx, s.url(name), store.ReleasedSchema)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := old.Upgrade(ctx); !errors.Is(err, store.ErrOldDatabase) {
		t.Fatalf("upgrading it: %v", err)
	}
	if v, _ := old.SchemaVersion(ctx); v != store.ReleasedSchema {
		t.Fatalf("the upgrade moved it to version %d", v)
	}
}

// TestUpgradeAndBack upgrades a database made by an "older binary" (one
// that stops a schema version short), checks that a copy of it as it was
// is left beside it, and goes back to that copy.
func TestUpgradeAndBack(t *testing.T) {
	base := os.Getenv("QUADIT_TEST_POSTGRES")
	if base == "" {
		t.Skip("QUADIT_TEST_POSTGRES is not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run last first: the databases are dropped, then the
	// connection that drops them is closed.
	t.Cleanup(func() { admin.Close() })
	name := fmt.Sprintf("quadit_upg_%d", time.Now().UnixNano())
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Fatal(err)
	}
	latest := 0 // the newest schema version, once known: the copies are named after it
	t.Cleanup(func() {
		for _, d := range []string{name, Before(name, latest), fmt.Sprintf("%s_after_v%d", name, latest)} {
			if _, err := admin.Exec(`DROP DATABASE IF EXISTS ` + d + ` WITH (FORCE)`); err != nil {
				t.Logf("database %s is left behind: %v", d, err)
			}
		}
	})
	u, _ := url.Parse(base)
	u.Path = "/" + name
	dbURL := u.String()
	versionOf := func(database string) int {
		v := *u
		v.Path = "/" + database
		db, err := sql.Open("pgx", v.String())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var n int
		if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatalf("%s: %v", database, err)
		}
		return n
	}

	// The older binary: everything but the newest schema version, with data.
	old, err := OpenAt(ctx, dbURL, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, latest, _ = old.Pending(ctx)
	old.Close()
	skipWithoutAnUpgrade(t, latest)
	if old, err = OpenAt(ctx, dbURL, latest-1); err != nil {
		t.Fatal(err)
	}
	if err := insertWorkspace(ctx, old); err != nil {
		t.Fatal(err)
	}
	old.Close()

	// The new binary upgrades it, and leaves a copy as it was.
	st, err := Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	var got core.Workspace
	if err := st.Get(ctx, &got, store.Eq("slug", "games")); err != nil {
		t.Fatalf("the data after the upgrade: %v", err)
	}
	st.Close()
	if v := versionOf(name); v != latest {
		t.Fatalf("after the upgrade the database is at version %d, want %d", v, latest)
	}
	if v := versionOf(Before(name, latest)); v != latest-1 {
		t.Fatalf("the copy is at version %d, want %d", v, latest-1)
	}

	// Going back: the copy takes the database's place, the upgraded one is kept.
	from, aside, err := UndoUpgrade(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if v := versionOf(name); v != latest-1 {
		t.Fatalf("after going back (%s -> %s) the database is at version %d, want %d", from, aside, v, latest-1)
	}
	if v := versionOf(aside); v != latest {
		t.Fatalf("the upgraded database was not kept: version %d", v)
	}
	// And the older binary opens it as if nothing had happened.
	old, err = OpenAt(ctx, dbURL, latest-1)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := old.Get(ctx, &got, store.Eq("slug", "games")); err != nil {
		t.Fatalf("the data after going back: %v", err)
	}
}

// TestConnectionsAreKeptForTheNextBurst: connections a burst of requests
// opened stay open for the next, up to idleConns.
func TestConnectionsAreKeptForTheNextBurst(t *testing.T) {
	base := os.Getenv("QUADIT_TEST_POSTGRES")
	if base == "" {
		t.Skip("QUADIT_TEST_POSTGRES is not set")
	}
	ctx := context.Background()
	db, err := openPool(base)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var held []*sql.Conn
	for range idleConns {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	for _, c := range held {
		c.Close()
	}
	if s := db.Stats(); s.Idle != idleConns || s.MaxOpenConnections != 0 {
		t.Fatalf("%d kept idle, open limit %d", s.Idle, s.MaxOpenConnections)
	}
}

// insertWorkspace writes a workspace in the columns every schema version
// has, to a database at a version older than today's rows.
func insertWorkspace(ctx context.Context, db interface {
	Exec(context.Context, string) error
}) error {
	return db.Exec(ctx, "INSERT INTO workspaces (id, slug, name, created_at, updated_at) VALUES ('"+id.New()+"', 'games', 'Games', 1, 1)")
}

// skipWithoutAnUpgrade skips a test of an upgrade until this binary
// upgrades from a version older than its newest: version 51 recreated what
// is said on a task, and the versions before it were never released.
func skipWithoutAnUpgrade(t *testing.T, latest int) {
	t.Helper()
	if latest-1 < store.OldestSchema {
		t.Skipf("no version this Quadit upgrades from is older than the newest (%d): it upgrades from %d on", latest, store.OldestSchema)
	}
}
