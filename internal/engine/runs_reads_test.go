package engine_test

// How much the claim and the clock read: a few reads for a queue of any
// length, and a run that is no one's to take hides none behind it.

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"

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
		w.ready("SVA")
		w.install("programs", map[string]any{"found": false, "version": "", "path": ""}, store.Eq("program", core.ProgramCodex))
		for range 200 {
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Port a level", "assignee": "@codie"})
		}
		last := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		reads.Store(0)
		w.expire()
		swept := reads.Load()
		reads.Store(0)
		c, err := w.e.ClaimRun(w.ctx(), w.ws.ID, 1, 1)
		claimed := reads.Load()
		t.Logf("for 201 runs waiting: the clock read %d times, the claim %d", swept, claimed)
		if err != nil || c == nil || c.Owner().Key != last {
			t.Fatalf("the claim behind 200 runs the agents cannot take: %s, %v", seen(c), err)
		}
		if swept > 40 || claimed > 60 {
			t.Errorf("the clock read %d times and the claim %d, for 201 runs waiting", swept, claimed)
		}
	})
}

// failingStore fails, once armed, the first list of members read outside a
// write: the clock's first batch of runs.
type failingStore struct {
	store.Store
	armed *atomic.Bool
}

type failingDB struct {
	store.DB
	armed *atomic.Bool
}

func (s failingStore) In(ws string) store.DB { return failingDB{s.Store.In(ws), s.armed} }
func (d failingDB) List(ctx context.Context, dst any, q store.Q) error {
	if _, members := dst.(*[]core.Member); members && d.armed.CompareAndSwap(true, false) {
		return errors.New("the database did not answer")
	}
	return d.DB.List(ctx, dst, q)
}

// TestTheClockGoesOnPastABatchThatFails: the clock reads the open runs a
// batch at a time, and a batch it cannot read keeps none of the others
// from their steps: behind 600 runs the agents cannot take, a claim that lapsed
// is still put back.
func TestTheClockGoesOnPastABatchThatFails(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		armed := &atomic.Bool{}
		w := newWorld(t, failingStore{st, armed})
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "agent.create", M{"program": "codex", "name": "Codie", "handle": "codie"})
		w.agent("alpha")
		laptop := w.ready("SVA")
		w.install("programs", map[string]any{"found": false, "version": "", "path": ""}, store.Eq("program", core.ProgramCodex))
		for range 600 {
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Port a level", "assignee": "@codie"})
		}
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		k.pass(11 * time.Minute)
		armed.Store(true)
		if err := w.e.ExpireAndReap(w.ctx()); err == nil {
			t.Fatal("the clock says nothing of the batch it could not read")
		}
		if r := w.run(c.Run.ID); r.State != core.RunRequested {
			t.Fatalf("a lapsed claim behind a batch that failed: %s", r.State)
		}
	})
}
