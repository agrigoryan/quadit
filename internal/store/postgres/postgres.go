// Package postgres opens a Postgres database for larger installs. Everything
// is in postgres.go: opening (with a copy made before an upgrade), undoing
// the last upgrade from that copy, and hearing other servers' writes; the
// data layer itself is package sqlstore.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// Open connects to the database at url (postgres://user:pass@host/db) and
// brings its schema up to date. A database before store.OldestSchema that
// holds a workspace or a person is refused (store.ErrOldDatabase), as it is.
func Open(ctx context.Context, url string) (*sqlstore.Store, error) { return OpenAt(ctx, url, 0) }

// OpenToRead connects to the database at url to look at it as it is: its
// schema is not brought up to date, and what it is asked writes nothing.
func OpenToRead(ctx context.Context, url string) (*sqlstore.Store, error) {
	db, err := openPool(url)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	st := sqlstore.New(db, sqlstore.Postgres)
	st.SetMaxIdleConns(idleConns)
	if err := st.Ping(ctx); err != nil {
		_ = db.Close() // the error that matters is the one above
		return nil, fmt.Errorf("postgres: connect: %w", err)
	}
	return st, nil
}

// Before names the copy of a database made before it was upgraded to a
// schema version.
func Before(database string, version int) string {
	return fmt.Sprintf("%s_before_v%d", database, version)
}

// OpenAt is Open stopping at a schema version (0 = the newest), which
// stands in for an older binary.
func OpenAt(ctx context.Context, url string, upTo int) (*sqlstore.Store, error) {
	db, err := openPool(url)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	st := sqlstore.New(db, sqlstore.Postgres)
	st.SetMaxIdleConns(idleConns)
	if err := st.Ping(ctx); err != nil {
		_ = db.Close() // the error that matters is the one above
		return nil, fmt.Errorf("postgres: connect: %w", err)
	}
	// An upgrade that changes the schema first leaves a copy of the whole
	// database as it was, beside it on the same server. Going back is: stop,
	// "quadit upgrade --undo", run the old binary. A version that cannot be
	// read here is refused: the refusal of old data must not be passed by.
	cur, latest, err := st.Pending(ctx)
	if err != nil {
		_ = db.Close() // the error that matters is the one reading the version
		return nil, fmt.Errorf("postgres: %w", err)
	}
	if upTo == 0 {
		// A database before store.OldestSchema is refused, unless it holds
		// no workspace and no person: a fresh install stopped between two
		// versions.
		if err := st.RefuseOld(ctx, cur); err != nil {
			_ = db.Close() // the refusal is what matters
			return nil, fmt.Errorf("postgres: %w", err)
		}
	}
	if cur > 0 && cur < latest && upTo == 0 {
		// The copy needs the database to itself for a moment. A connection
		// left open makes the copy fail, which is reported.
		_ = db.Close()
		name, cerr := copyDatabase(ctx, url, latest)
		if cerr != nil && os.Getenv("QUADIT_UPGRADE_WITHOUT_COPY") == "" {
			return nil, fmt.Errorf("postgres: could not copy the database before upgrading it from version %d to %d (%w); nothing was changed. "+
				"Stop every other program using it and give the role CREATEDB, or take a backup yourself and set QUADIT_UPGRADE_WITHOUT_COPY=1", cur, latest, cerr)
		}
		if cerr == nil {
			fmt.Fprintf(os.Stderr, "quadit: upgrading the database from version %d to %d; a copy of it as it was is the database %q\n", cur, latest, name)
		}
		if db, err = openPool(url); err != nil {
			return nil, fmt.Errorf("postgres: %w", err)
		}
		st = sqlstore.New(db, sqlstore.Postgres)
		st.SetMaxIdleConns(idleConns)
	}
	migrate := st.Upgrade
	if upTo > 0 {
		migrate = func(ctx context.Context) error { return st.MigrateTo(ctx, upTo) }
	}
	if err := migrate(ctx); err != nil {
		_ = db.Close() // the error that matters is the migration's
		return nil, err
	}
	st.SetListen(func(ctx context.Context, feed func(workspaceID string, seq int64), transcript func(runID string)) error {
		return listen(ctx, url, feed, transcript)
	})
	st.SetHoldLock(func(ctx context.Context) (store.HoldLock, bool, error) { return holdLock(ctx, url) })
	return st, nil
}

// holdLock tries the agents' hold's lock on a connection of its own,
// outside the pool and never returned to it: the lock lasts as long as the
// connection (design note v3.2, 3.1 step 4).
func holdLock(ctx context.Context, url string) (store.HoldLock, bool, error) {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return nil, false, err
	}
	var taken bool
	if err := conn.QueryRow(ctx, sqlstore.HoldLockSQL, sqlstore.HoldLockClass).Scan(&taken); err != nil || !taken {
		closeConn(ctx, conn)
		return nil, false, err
	}
	return pgHoldLock{conn}, true, nil
}

// pgHoldLock is the hold's lock: its connection.
type pgHoldLock struct{ conn *pgx.Conn }

func (l pgHoldLock) Ping(ctx context.Context) error { return l.conn.Ping(ctx) }

// Close closes the connection, even when it is in doubt: it is never used again.
func (l pgHoldLock) Close() error { return l.conn.Close(context.Background()) }

// The connections kept open while idle, and how long one stays unused
// before it is closed. Go's default keeps 2: a server that answers a burst
// of requests would otherwise open and close a connection for most of
// them, each costing Postgres a process.
const (
	idleConns    = 20
	idleConnTime = 5 * time.Minute
)

// openPool opens the pool of connections to the database at url. It sets
// no limit on the connections open at once: each write holds one while it
// waits for its workspace's write lock, so a limit could be taken up
// entirely by waiting writes, and the code that holds the lock would wait
// for good for a connection to do anything outside its transaction.
// Postgres's own max_connections is the limit.
func openPool(url string) (*sql.DB, error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	// The store is told the same (sqlstore.Store.SetMaxIdleConns): it closes the idle connections after a
	// migration, then keeps this many again.
	db.SetMaxIdleConns(idleConns)
	db.SetConnMaxIdleTime(idleConnTime)
	return db, nil
}

// maintenance connects to the server's own "postgres" database, from where
// other databases can be copied and renamed, and returns the name of the
// database url points at.
func maintenance(ctx context.Context, url string) (*pgx.Conn, string, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, "", err
	}
	name := cfg.Database
	cfg.Database = "postgres"
	cfg.RuntimeParams = map[string]string{}
	admin, err := pgx.ConnectConfig(ctx, cfg)
	return admin, name, err
}

// closeConn ends a connection of ours, even when ctx has ended.
func closeConn(ctx context.Context, conn *pgx.Conn) {
	_ = conn.Close(context.WithoutCancel(ctx)) // the work on it is done, or failed with an error of its own
}

// quote makes a database name safe to put in a statement.
func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

// copyDatabase makes an exact copy of the database beside it, named for
// the schema version about to be applied. One that is already there stays.
func copyDatabase(ctx context.Context, url string, version int) (string, error) {
	admin, name, err := maintenance(ctx, url)
	if err != nil {
		return "", err
	}
	defer closeConn(ctx, admin)
	copyName := Before(name, version)
	var exists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, copyName).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return copyName, nil
	}
	_, err = admin.Exec(ctx, "CREATE DATABASE "+quote(copyName)+" TEMPLATE "+quote(name))
	return copyName, err
}

// UndoUpgrade puts back the copy made before the last upgrade: the upgraded
// database is kept under another name, and the copy takes its place. The
// older binary then runs as before.
func UndoUpgrade(ctx context.Context, url string) (from, to string, err error) {
	admin, name, err := maintenance(ctx, url)
	if err != nil {
		return "", "", err
	}
	defer closeConn(ctx, admin)
	newest, version, err := newestCopy(ctx, admin, name)
	if err != nil {
		return "", "", err
	}
	if newest == "" {
		return "", "", fmt.Errorf("there is no copy of %s from before an upgrade", name)
	}
	aside := fmt.Sprintf("%s_after_v%d", name, version)
	if err := rename(ctx, admin, name, aside); err != nil {
		return "", "", fmt.Errorf("could not move the upgraded database aside (is something still using it?): %w", err)
	}
	if err := rename(ctx, admin, newest, name); err != nil {
		return "", "", moveBack(ctx, admin, name, aside, newest, err)
	}
	return newest, aside, nil
}

// newestCopy finds the copy made before the last upgrade: of the databases
// "<name>_before_vN", the one with the largest N, and N. It returns "" when
// there is none.
func newestCopy(ctx context.Context, admin *pgx.Conn, name string) (string, int, error) {
	rows, err := admin.Query(ctx, `SELECT datname FROM pg_database WHERE datname LIKE $1`, strings.ReplaceAll(name, "_", `\_`)+`\_before\_v%`)
	if err != nil {
		return "", 0, err
	}
	defer rows.Close()
	newest, version := "", -1
	for rows.Next() {
		var database string
		if err := rows.Scan(&database); err != nil {
			return "", 0, err
		}
		// A name that does not end in a number is not a copy of ours.
		if v, err := strconv.Atoi(database[strings.LastIndex(database, "_v")+2:]); err == nil && v > version {
			newest, version = database, v
		}
	}
	return newest, version, rows.Err()
}

func rename(ctx context.Context, admin *pgx.Conn, from, to string) error {
	_, err := admin.Exec(ctx, "ALTER DATABASE "+quote(from)+" RENAME TO "+quote(to))
	return err
}

// moveBack gives the upgraded database, moved aside, its name back after
// the copy could not take it (cause). Its error says where each database
// now is. It runs even when ctx has ended, which may be why the copy could
// not move.
func moveBack(ctx context.Context, admin *pgx.Conn, name, aside, newest string, cause error) error {
	if err := rename(context.WithoutCancel(ctx), admin, aside, name); err != nil {
		return fmt.Errorf("could not put %s in place of %s, nor give the upgraded database its name back: "+
			"there is now no database %s; the upgraded one is %s, and the copy is still %s:\n%w",
			newest, name, name, aside, newest, errors.Join(cause, err))
	}
	return fmt.Errorf("could not put %s in place of %s (is something using it?); the upgraded database is %s again, nothing was changed: %w",
		newest, name, name, cause)
}

// listen holds one connection that hears every server's "the feed moved"
// and "a run's transcript moved", and passes each on. It returns when the
// connection breaks or ctx ends; the caller connects again.
func listen(ctx context.Context, url string, feed func(workspaceID string, seq int64), transcript func(runID string)) error {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer closeConn(ctx, conn)
	for _, channel := range []string{sqlstore.FeedChannel, sqlstore.TranscriptChannel} {
		if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
			return err
		}
	}
	for {
		note, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		switch {
		case note.Channel == sqlstore.TranscriptChannel:
			transcript(note.Payload)
		case note.Payload == "poke":
			feed("", -1) // no feed moved: wake everyone to look again
		default:
			// A payload that is not "<workspace>:<seq>" is not ours: skip it.
			if workspaceID, seq, ok := strings.Cut(note.Payload, ":"); ok {
				if n, err := strconv.ParseInt(seq, 10, 64); err == nil {
					feed(workspaceID, n)
				}
			}
		}
	}
}
