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
// the grants find that one, a page of the queue each, and each grant and
// the clock read a bounded few times, not some for every run.
func TestTheQueueReadsAFewTimesWhateverItsLength(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		reads := &atomic.Int64{}
		counted := countedStore{st, reads}
		w := newWorld(t, counted)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "agent.create", M{"program": "codex", "name": "Codie", "handle": "codie"})
		w.agent("alpha")
		w.ready("SVA")
		w.install("programs", map[string]any{"found": false, "version": "", "path": ""}, store.Eq("program", core.ProgramCodex))
		for range 200 {
			k.pass(time.Millisecond)
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Port a level", "assignee": "@codie"})
		}
		last := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		w.agentsHold()
		reads.Store(0)
		w.expire()
		swept := reads.Load()
		var c *claimed
		claimed, grants := int64(0), 0
		for ; c == nil && grants < 15; grants++ {
			reads.Store(0)
			c, _ = w.grant()
			claimed = max(claimed, reads.Load())
		}
		t.Logf("for 201 runs waiting: the clock read %d times, %d grants at most %d each", swept, grants, claimed)
		if c == nil || c.Owner().Key != last {
			t.Fatalf("the claim behind 200 runs the agents cannot take: %s", seen(c))
		}
		if swept > 40 || claimed > 60 {
			t.Errorf("the clock read %d times and a grant %d, for 201 runs waiting", swept, claimed)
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
			k.pass(time.Millisecond)
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Port a level", "assignee": "@codie"})
		}
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		var c *claimed
		for grants := 0; c == nil && grants < 40; grants++ {
			c, _ = w.grant()
		}
		if c == nil {
			w.claim(laptop)
		}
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
