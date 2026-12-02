package sqlstore

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/store"
)

// TestAWriteOutsideATransactionWaitsItsTurn: on SQLite, a write made
// outside a transaction while a write transaction runs waits for it, as
// another transaction does, however long it takes, instead of giving up
// when the database's own wait for its lock runs out.
func TestAWriteOutsideATransactionWaitsItsTurn(t *testing.T) {
	ctx := context.Background()
	// The database gives up on its lock after 50ms; the transaction below
	// holds it longer.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "quadit.sqlite")+"?_pragma=busy_timeout(50)&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, SQLite)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws := fillTasks(t, s, 1)
	running := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.Write(ctx, ws, func(tx store.Tx) error {
			close(running)
			time.Sleep(300 * time.Millisecond)
			return nil
		})
	}()
	<-running
	if _, err := s.Update(ctx, "workspaces", map[string]any{"name": "Renamed"}, store.Eq("id", ws)); err != nil {
		t.Fatalf("the write outside the transaction gave up: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
