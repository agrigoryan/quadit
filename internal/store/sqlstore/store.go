// Package sqlstore is the data layer for SQL databases. It holds the schema,
// the queries and the transaction rules once; the sqlite and postgres packages
// only open a connection and name their dialect.
//
// The files:
//
//	store.go            Store: the handle, transactions, the workspace write and its event numbers
//	record.go           the row mapper (structs <-> columns) and the generic operations of store.DB
//	clause.go           the WHERE builder and the placeholder helpers
//	queries.go          the task and event lists: task filters, keyset paging, the feed
//	search.go           full-text search; search_sqlite.go and search_postgres.go hold each index
//	dump.go             whole tables out and in, for backups
//	notify.go           telling other servers that a feed moved (Postgres)
//	dialect.go          what differs between the databases
//	migrate.go          bringing the schema up to date with goose
//	migration_files.go  the migration files as goose reads them
//	ledger.go           the record of applied schema versions, goose's and the older one
//	adopt.go            taking over a database migrated before goose
//
// A released migration file is never edited (TestMigrationsAreFrozen holds
// their checksums): a change to the schema, or a repair of rows already
// stored, is a new file with the next number. There is no way down; going
// back is the copy of the database made before an upgrade.
package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// Store is a database handle plus the dialect it speaks.
type Store struct {
	conn // bound to no workspace
	db   *sql.DB
	d    Dialect // the dialect the database speaks
	// writer queues write transactions on a single-writer database.
	writer sync.Mutex
	// listen hears of writes made through other servers; nil when the
	// database cannot tell.
	listen func(ctx context.Context, feed func(workspaceID string, seq int64), transcript func(runID string)) error
	// holdLock takes the agents' hold's lock; nil on SQLite (HoldLock).
	holdLock func(ctx context.Context) (store.HoldLock, bool, error)
	// idle is the most connections the pool keeps while idle (SetMaxIdleConns).
	idle int
}

var _ store.Store = (*Store)(nil)
var _ store.Tx = (*writeTx)(nil)

// New wraps an open database. Close closes it.
func New(db *sql.DB, d Dialect) *Store {
	s := &Store{db: db, d: d, idle: defaultIdleConns}
	s.conn = conn{runner: s.outsideTx()}
	return s
}

// defaultIdleConns is database/sql's own limit of idle connections.
const defaultIdleConns = 2

// SetMaxIdleConns sets the most connections the pool keeps open while
// idle (database/sql's SetMaxIdleConns), kept for forgetStatements.
func (s *Store) SetMaxIdleConns(n int) {
	s.idle = n
	s.db.SetMaxIdleConns(n)
}

// forgetStatements closes the pool's idle connections (all of them while
// a migration runs, which nothing else does on the store's pool at the
// same time): with them go the statements they prepared. After
// the schema changed, Postgres refuses a statement prepared before whose
// rows would now come out differently ("cached plan must not change
// result type"), and pgx keeps each statement it ran prepared on its
// connection. New connections are opened as they are needed. Postgres
// only: an in-memory SQLite database is gone with its last connection.
func (s *Store) forgetStatements() {
	if s.d.Name != Postgres.Name {
		return
	}
	s.db.SetMaxIdleConns(0)
	s.db.SetMaxIdleConns(s.idle)
}

// Dialect returns the name of the database kind, "sqlite" or "postgres".
func (s *Store) Dialect() string { return s.d.Name }

// Close closes the database: queries already under way finish, and any
// later one fails.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// In returns a DB bound to one workspace.
func (s *Store) In(workspaceID string) store.DB {
	return conn{runner: s.outsideTx(), workspaceID: workspaceID}
}

// outsideTx is the runner of statements made outside a transaction. On a
// single-writer database its writes wait for the write transaction under
// way, as another transaction does, instead of meeting the database's lock
// and retrying until it gives up. Code that holds a write transaction
// therefore writes through it, never around it: a write around it would
// wait for the transaction it is part of.
func (s *Store) outsideTx() runner {
	r := runner{handle: s.db, dialect: s.d}
	if s.d.SingleWriter {
		r.writer = &s.writer
	}
	return r
}

// querier is what both a database and a transaction can do.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// The Postgres notification channels: on FeedChannel a write says "this
// workspace's feed is now at N", on TranscriptChannel "this run's
// transcript moved".
const (
	FeedChannel       = "quadit_feed"
	TranscriptChannel = "quadit_transcript"
)

// Listen calls feed with every workspace whose feed moved, and transcript
// with every run whose transcript moved, on whichever server the write
// happened, until ctx ends. Only a database that can tell other servers
// has one; the Postgres opener sets it.
func (s *Store) Listen(ctx context.Context, feed func(workspaceID string, seq int64), transcript func(runID string)) error {
	if s.listen == nil {
		return store.ErrNoListen
	}
	return s.listen(ctx, feed, transcript)
}

// Poke tells every server sharing the database to wake its waiters with no
// news in the feed. It does nothing on a database only one server uses.
func (s *Store) Poke(ctx context.Context) error {
	if s.d.notify == nil {
		return nil
	}
	return s.d.notify.poke(ctx, s.db)
}

// SetListen gives the store its way to hear of other servers' writes.
func (s *Store) SetListen(fn func(ctx context.Context, feed func(workspaceID string, seq int64), transcript func(runID string)) error) {
	s.listen = fn
}

// runner runs statements on a database or on a transaction (its handle),
// rebinding their "?" placeholders to the dialect's on the way.
type runner struct {
	handle  querier // a *sql.DB or a *sql.Tx
	dialect Dialect
	// writer, when set, is the lock a write outside a transaction holds
	// while it runs (Store.outsideTx).
	writer *sync.Mutex
}

// exec runs a statement that returns no rows: a write.
func (r runner) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	defer r.writing()()
	return r.handle.ExecContext(ctx, r.dialect.Rebind(query), args...)
}

// writeRow runs a write that returns one row (RETURNING), scanned into dest.
func (r runner) writeRow(ctx context.Context, dest any, query string, args ...any) error {
	defer r.writing()()
	return r.handle.QueryRowContext(ctx, r.dialect.Rebind(query), args...).Scan(dest)
}

// writing takes the writer lock, when the runner has one, and returns what
// lets it go.
func (r runner) writing() func() {
	if r.writer == nil {
		return func() {}
	}
	r.writer.Lock()
	return r.writer.Unlock
}

func (r runner) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return r.handle.QueryContext(ctx, r.dialect.Rebind(query), args...)
}

func (r runner) row(ctx context.Context, query string, args ...any) *sql.Row {
	return r.handle.QueryRowContext(ctx, r.dialect.Rebind(query), args...)
}

// inTx runs fn in one transaction and commits when it returns nil. On a
// single-writer database it first waits for the write before it to end.
// When fn fails or panics, the transaction is rolled back.
func (s *Store) inTx(ctx context.Context, fn func(runner) error) (err error) {
	if s.d.SingleWriter {
		s.writer.Lock()
		defer s.writer.Unlock()
	}
	sqlTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = sqlTx.Rollback() // the panic goes on up, and is what is worth reporting
			panic(p)
		}
		if err != nil {
			if rbErr := sqlTx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				err = errors.Join(err, rbErr)
			}
		}
	}()
	if err = fn(runner{handle: sqlTx, dialect: s.d}); err != nil {
		return err
	}
	if err = sqlTx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Atomic runs fn in one transaction outside any workspace's sequence.
func (s *Store) Atomic(ctx context.Context, fn func(store.DB) error) error {
	return s.inTx(ctx, func(r runner) error { return fn(conn{runner: r}) })
}

// WriteTranscript runs fn in one transaction bound to the workspace but
// outside its sequence: no workspace lock, no event numbers (see
// store.Store). The notice that the transcript moved goes out inside the
// transaction, so the database delivers it when, and only if, it commits.
func (s *Store) WriteTranscript(ctx context.Context, workspaceID, runID string, fn func(store.DB) (bool, error)) error {
	if !looksUUID(workspaceID) {
		return fmt.Errorf("workspace %q: %w", workspaceID, store.ErrNotFound)
	}
	return s.inTx(ctx, func(r runner) error {
		moved, err := fn(conn{runner: r, workspaceID: workspaceID})
		if err != nil || !moved || s.d.notify == nil {
			return err
		}
		return s.d.notify.transcriptMoved(ctx, r, runID)
	})
}

// writeTx is the store.Tx of one write to one workspace: a conn bound to
// it, in the write's transaction, and the workspace's event numbers.
type writeTx struct {
	conn
	seq int64 // last number handed out
}

// Write runs fn in a transaction that holds the workspace's row lock from
// its first statement. On Postgres that lock is what makes writers to one
// workspace queue; on SQLite the write transaction already does. Either way
// event numbers are handed out in commit order, so a reader that has seen
// number N has seen everything before it.
func (s *Store) Write(ctx context.Context, workspaceID string, fn func(store.Tx) error) error {
	if !looksUUID(workspaceID) {
		return fmt.Errorf("workspace %q: %w", workspaceID, store.ErrNotFound)
	}
	return s.inTx(ctx, func(r runner) error {
		var seq int64
		err := r.writeRow(ctx, &seq, s.d.lockWorkspace, workspaceID)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("workspace %s: %w", workspaceID, store.ErrNotFound)
		}
		if err != nil {
			return err
		}
		return s.writeIn(ctx, r, workspaceID, seq, fn)
	})
}

// CreateWorkspace adds the workspace ws and writes to it in the same
// transaction. The new row holds the workspace's lock until the commit, as
// Write's first statement does.
func (s *Store) CreateWorkspace(ctx context.Context, ws core.Workspace, fn func(store.Tx) error) error {
	return s.inTx(ctx, func(r runner) error {
		if err := (conn{runner: r}).Insert(ctx, ws); err != nil {
			return err
		}
		return s.writeIn(ctx, r, ws.ID, ws.Seq, fn)
	})
}

// writeIn runs fn as a write to the workspace inside the transaction r,
// whose last event number is seq, and then records the numbers fn handed
// out.
func (s *Store) writeIn(ctx context.Context, r runner, workspaceID string, seq int64, fn func(store.Tx) error) error {
	write := &writeTx{conn: conn{runner: r, workspaceID: workspaceID}, seq: seq}
	if err := fn(write); err != nil {
		return err
	}
	if write.seq == seq {
		return nil
	}
	if _, err := r.exec(ctx, `UPDATE workspaces SET seq = ?, updated_at = ? WHERE id = ?`, write.seq, time.Now().UnixMilli(), workspaceID); err != nil {
		return err
	}
	if s.d.notify != nil {
		// Tell every server sharing this database that the feed moved.
		// The database delivers it when, and only if, this write commits.
		return s.d.notify.feedMoved(ctx, r, workspaceID, write.seq)
	}
	return nil
}

// WorkspaceID is the workspace the write is to.
func (tx *writeTx) WorkspaceID() string { return tx.workspaceID }

// Seq is the last event number handed out.
func (tx *writeTx) Seq() int64 { return tx.seq }

// NextSeq hands out the next event number.
func (tx *writeTx) NextSeq() int64 {
	tx.seq++
	return tx.seq
}

// Emit stores an event numbered by NextSeq in this write.
func (tx *writeTx) Emit(ctx context.Context, ev core.Event) error {
	if ev.Seq <= 0 || ev.Seq > tx.seq {
		return fmt.Errorf("emit %s: seq %d was not handed out by this write", ev.Type, ev.Seq)
	}
	ev.WorkspaceID = tx.workspaceID
	return tx.Insert(ctx, ev)
}
