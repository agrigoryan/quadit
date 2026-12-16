package engine_test

// How much the claim and the clock read: a few reads for a queue of any
// length, and a run that is no one's to take hides none behind it.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// countedStore counts the reads made through a store: of any workspace,
// in a write or out of one.
type countedStore struct {
	store.Store
	reads *atomic.Int64
}

type countedDB struct {
	store.DB
	reads *atomic.Int64
}

type countedTx struct {
	store.Tx
	reads *atomic.Int64
}

func (s countedStore) In(ws string) store.DB { return countedDB{s.Store.In(ws), s.reads} }
func (s countedStore) Get(ctx context.Context, dst any, where ...store.Cond) error {
	s.reads.Add(1)
	return s.Store.Get(ctx, dst, where...)
}
func (s countedStore) List(ctx context.Context, dst any, q store.Q) error {
	s.reads.Add(1)
	return s.Store.List(ctx, dst, q)
}
func (s countedStore) Write(ctx context.Context, ws string, fn func(store.Tx) error) error {
	return s.Store.Write(ctx, ws, func(tx store.Tx) error { return fn(countedTx{tx, s.reads}) })
}
func (d countedDB) Get(ctx context.Context, dst any, where ...store.Cond) error {
	d.reads.Add(1)
	return d.DB.Get(ctx, dst, where...)
}
func (d countedDB) List(ctx context.Context, dst any, q store.Q) error {
	d.reads.Add(1)
	return d.DB.List(ctx, dst, q)
}
func (t countedTx) Get(ctx context.Context, dst any, where ...store.Cond) error {
	t.reads.Add(1)
	return t.Tx.Get(ctx, dst, where...)
}
func (t countedTx) List(ctx context.Context, dst any, q store.Q) error {
	t.reads.Add(1)
	return t.Tx.List(ctx, dst, q)
}

// TestTheQueueReadsAFewTimesWhateverItsLength: with 200 runs waiting for a
// program no computer has, and one behind them that a computer may take,
// the claim finds that one, and the claim and the clock each read a
// bounded few times, not some for every run.
func TestTheQueueReadsAFewTimesWhateverItsLength(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		reads := &atomic.Int64{}
		counted := countedStore{st, reads}
		w := newWorld(t, counted)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "agent.create", M{"program": "codex", "name": "Codie", "handle": "codie"})
		w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		for range 200 {
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Port a level", "assignee": "@codie"})
		}
		last := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		reads.Store(0)
		w.expire()
		swept := reads.Load()
		reads.Store(0)
		c, err := w.e.ClaimRun(w.ctx(), w.ws.ID, comp.ID, nil)
		claimed := reads.Load()
		t.Logf("for 201 runs waiting: the clock read %d times, the claim %d", swept, claimed)
		if err != nil || c == nil || c.Task.Key != last {
			t.Fatalf("the claim behind 200 runs no computer takes: %s, %v", seen(c), err)
		}
		if swept > 40 || claimed > 60 {
			t.Errorf("the clock read %d times and the claim %d, for 201 runs waiting", swept, claimed)
		}
	})
}
