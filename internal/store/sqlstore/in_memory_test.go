package sqlstore_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestAnInMemoryStoreKeepsItsRowsThroughAMigration: an in-memory SQLite
// database lives as long as its one connection, so a migration keeps that
// connection open (only Postgres's are closed after one, for the
// statements they prepared): the schema and the rows written before are
// there after it.
func TestAnInMemoryStoreKeepsItsRowsThroughAMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	st := sqlstore.New(db, sqlstore.SQLite)
	_, latest, err := st.Pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.MigrateTo(ctx, latest-1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE kept (note TEXT); INSERT INTO kept VALUES ('written before')`); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if current, _, err := st.Pending(ctx); err != nil || current != latest {
		t.Fatalf("at version %d (%v), want %d", current, err, latest)
	}
	var note string
	if err := db.QueryRowContext(ctx, `SELECT note FROM kept`).Scan(&note); err != nil || note != "written before" {
		t.Fatalf("the row written before: %q, %v", note, err)
	}
}
