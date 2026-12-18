package postgres

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3/lock"

	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestTheHoldsLockIsItsOwn: the agents' hold's lock is taken on a
// connection of its own, beside goose's migration lock (each is taken
// while the other is held), by one process at a time, and is free again
// once its connection is closed; in another database it is another lock.
func TestTheHoldsLockIsItsOwn(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	name := s.database()
	st, err := Open(ctx, s.url(name))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// goose's lock, held on a pool connection as a migration holds it.
	pool, err := openPool(s.url(name))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	gooseConn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gooseConn.Close()
	goose, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if err := goose.SessionLock(ctx, gooseConn); err != nil {
		t.Fatalf("goose's lock: %v", err)
	}

	first, taken, err := st.HoldLock(ctx)
	if err != nil || !taken {
		t.Fatalf("the hold's lock beside goose's: %v %v", taken, err)
	}
	if err := first.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if _, taken, err := st.HoldLock(ctx); err != nil || taken {
		t.Fatalf("a second take of the hold's lock: %v %v", taken, err)
	}
	if err := goose.SessionUnlock(ctx, gooseConn); err != nil {
		t.Fatal(err)
	}
	if err := goose.SessionLock(ctx, gooseConn); err != nil {
		t.Fatalf("goose's lock taken while the hold's is held: %v", err)
	}
	if err := goose.SessionUnlock(ctx, gooseConn); err != nil {
		t.Fatal(err)
	}

	other, err := Open(ctx, s.url(s.database()))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if l, taken, err := other.HoldLock(ctx); err != nil || !taken {
		t.Fatalf("the hold's lock of another database: %v %v", taken, err)
	} else {
		l.Close()
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Ping(ctx); err == nil {
		t.Error("a closed lock answers a ping")
	}
	second, taken, err := st.HoldLock(ctx)
	if err != nil || !taken {
		t.Fatalf("the hold's lock after its connection closed: %v %v", taken, err)
	}
	defer second.Close()

	// Its connection ended from the server's side, as a lost network
	// would: the next ping fails, and the lock is free.
	if _, err := s.admin.Exec(`SELECT pg_terminate_backend(l.pid) FROM pg_locks l JOIN pg_database d ON d.oid = l.database
		WHERE l.locktype = 'advisory' AND l.classid = $1 AND l.objsubid = 2 AND d.datname = $2`, sqlstore.HoldLockClass, name); err != nil {
		t.Fatal(err)
	}
	if err := second.Ping(ctx); err == nil {
		t.Error("a ping on a connection the server ended")
	}
	third, taken, err := st.HoldLock(ctx)
	if err != nil || !taken {
		t.Fatalf("the hold's lock after its connection was ended: %v %v", taken, err)
	}
	third.Close()
}
