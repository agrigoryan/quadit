package sqlstore

import (
	"context"
	"errors"

	"github.com/agrigoryan/quadit/internal/store"
)

// HoldLockClass is the first key of the agents' hold's advisory lock on
// Postgres (design note v3.2, 3.1 step 4). The lock is taken in the
// two-key form, (HoldLockClass, the schema's hash): a space of its own,
// which goose's one-key migration lock (postgresMigrationLock) never
// meets, and one lock per schema, so that installs in schemas of one
// database (and tests) do not take each other's.
const HoldLockClass = 0x51414748 // "QAGH"

// HoldLockSQL tries the hold's lock on the connection it runs on.
const HoldLockSQL = `SELECT pg_try_advisory_lock($1, hashtext(current_schema()))`

// SetHoldLock gives the store its way to take the agents' hold's lock: on
// Postgres, a connection of its own outside the pool (package postgres).
func (s *Store) SetHoldLock(fn func(ctx context.Context) (store.HoldLock, bool, error)) {
	s.holdLock = fn
}

// HoldLock tries the agents' hold's lock. On SQLite the data folder's lock
// is the lock: it is always taken here, and its Ping never fails.
func (s *Store) HoldLock(ctx context.Context) (store.HoldLock, bool, error) {
	if s.holdLock != nil {
		return s.holdLock(ctx)
	}
	if s.d.Name == "sqlite" {
		return dataLock{}, true, nil
	}
	return nil, false, errors.New("store: this database has no way to take the agents' lock")
}

// dataLock is the hold's lock on SQLite: the data folder's, held by the
// process.
type dataLock struct{}

func (dataLock) Ping(context.Context) error { return nil }
func (dataLock) Close() error               { return nil }
