package engine_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// passes is a recovery pass that counts the holds it was run for.
type passes struct {
	mu    sync.Mutex
	holds []*engine.Hold
	fail  error
}

func (p *passes) Recover(_ context.Context, h *engine.Hold) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.holds = append(p.holds, h)
	return p.fail
}

// TestTheHoldIsTakenFencedAndRebound: the first take binds this machine
// (fence 1, binding 1) and runs the pass, with no quiet (no one held them
// before); another machine takes nothing; a take again on this machine
// raises the fence, and the old hold's fenced writes are refused and lose
// it; a rebind moves the hold under a new binding, and a stale one is
// refused.
func TestTheHoldIsTakenFencedAndRebound(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ctx := w.ctx()
		here, there := id.New(), id.New()
		p := &passes{}
		h, err := w.e.TakeHold(ctx, engine.HoldOptions{Host: here, Recovery: p})
		if err != nil {
			t.Fatal(err)
		}
		if h.Fence() != 1 || h.Binding() != 1 || len(p.holds) != 1 || p.holds[0] != h {
			t.Fatalf("the first take: fence %d, binding %d, passes %d", h.Fence(), h.Binding(), len(p.holds))
		}
		now := time.Now()
		if !h.Admitting(now) {
			t.Error("the install's first take waits a quiet")
		}
		wrote := false
		if err := h.Write(ctx, w.ws.ID, func(store.Tx) error { wrote = true; return nil }); err != nil || !wrote {
			t.Fatalf("a fenced write of the holder: %v %v", wrote, err)
		}
		if _, err := w.e.TakeHold(ctx, engine.HoldOptions{Host: there}); !errors.Is(err, engine.ErrHeldElsewhere) {
			t.Fatalf("another machine's take: %v", err)
		}

		// A take again on this machine: on Postgres only once the old
		// process's lock is gone.
		if st.Dialect() == "postgres" {
			if _, err := w.e.TakeHold(ctx, engine.HoldOptions{Host: here}); !errors.Is(err, engine.ErrLockBusy) {
				t.Fatalf("a take while the lock is held: %v", err)
			}
			// The old hold, closed, still writes through the pool, as a
			// process that lost its lock might.
			old := h
			old.Close()
			h, err = w.e.TakeHold(ctx, engine.HoldOptions{Host: here})
			if err != nil {
				t.Fatal(err)
			}
			if err := old.Write(ctx, w.ws.ID, func(store.Tx) error { return nil }); !errors.Is(err, engine.ErrNotHolder) {
				t.Fatalf("the old hold's write: %v", err)
			}
		} else {
			old := h
			h, err = w.e.TakeHold(ctx, engine.HoldOptions{Host: here})
			if err != nil {
				t.Fatal(err)
			}
			wrote = false
			if err := old.Write(ctx, w.ws.ID, func(store.Tx) error { wrote = true; return nil }); !errors.Is(err, engine.ErrNotHolder) || wrote {
				t.Fatalf("the old hold's write: %v %v", wrote, err)
			}
			select {
			case <-old.Lost():
			default:
				t.Fatal("a refused fenced write did not lose the hold")
			}
			if old.Admitting(now.Add(time.Hour)) {
				t.Error("a lost hold admits")
			}
			old.Close()
		}
		if h.Fence() != 2 || h.Binding() != 1 {
			t.Fatalf("a take again: fence %d, binding %d", h.Fence(), h.Binding())
		}
		if !h.Admitting(time.Now()) {
			t.Error("a restart under the same binding waits a quiet")
		}
		if err := h.Scan(ctx); err != nil {
			t.Fatalf("the scan of the holder: %v", err)
		}

		// "Run agents here", on the other machine, once this one's lock
		// is gone.
		h.Close()
		if _, err := w.e.RebindHold(ctx, engine.HoldOptions{Host: there}, here, 1); !errors.Is(err, engine.ErrHoldChanged) {
			t.Fatalf("a rebind of a hold seen before it moved: %v", err)
		}
		h, err = w.e.RebindHold(ctx, engine.HoldOptions{Host: there, Recovery: p}, here, 2)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		if h.Fence() != 3 || h.Binding() != 2 || h.Host() != there {
			t.Fatalf("the rebind: fence %d, binding %d", h.Fence(), h.Binding())
		}
		var hold core.AgentHold
		if hold, err = st.Install().HoldRead(ctx, false); err != nil || hold.HostID != there || hold.Fence != 3 || hold.Binding != 2 {
			t.Fatalf("the hold after the rebind: %+v %v", hold, err)
		}
		if h.Admitting(time.Now()) {
			t.Error("a rebind admits within its quiet")
		}
	})
}

// TestAFenceReadByAnotherTakeIsLost: the scan and an install write of a
// hold whose fence moved under it are refused, and lose it.
func TestAFenceReadByAnotherTakeIsLost(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ctx := w.ctx()
		here := id.New()
		h, err := w.e.TakeHold(ctx, engine.HoldOptions{Host: here})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		if err := st.Atomic(ctx, func(db store.DB) error {
			_, _, err := db.Install().HoldTake(ctx, here, func() int64 { return 5 })
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := h.Install(ctx, func(store.DB) error { return nil }); !errors.Is(err, engine.ErrNotHolder) {
			t.Fatalf("an install write: %v", err)
		}
		if err := h.Scan(ctx); !errors.Is(err, engine.ErrNotHolder) || !errors.Is(h.Why(), engine.ErrNotHolder) {
			t.Fatalf("the scan: %v, lost for %v", err, h.Why())
		}
	})
}

// flakyLock is a hold's lock whose connection can be made to fail.
type flakyLock struct {
	mu     sync.Mutex
	broken bool
	closed bool
}

func (l *flakyLock) Ping(context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.broken {
		return errors.New("connection reset")
	}
	return nil
}

func (l *flakyLock) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	return nil
}

func (l *flakyLock) state() (broken, closed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.broken, l.closed
}

// lockedStore is a store whose hold's lock is lock.
type lockedStore struct {
	store.Store
	lock *flakyLock
}

func (s lockedStore) HoldLock(context.Context) (store.HoldLock, bool, error) {
	return s.lock, true, nil
}

// TestALostLockFailStopsWithinTheBound: a hold whose lock's connection
// stops answering is lost by the next ping and its timeout, and a pass
// that fails gives the lock back and takes nothing.
func TestALostLockFailStopsWithinTheBound(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		lock := &flakyLock{}
		e := engine.New(lockedStore{st, lock}, nil)
		ctx := context.Background()
		o := engine.HoldOptions{Host: id.New(), PingEvery: 20 * time.Millisecond, PingTimeout: 40 * time.Millisecond}
		h, err := e.TakeHold(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		if h.Why() != nil {
			t.Fatalf("lost while its lock answers: %v", h.Why())
		}
		lock.mu.Lock()
		lock.broken = true
		lock.mu.Unlock()
		broke := time.Now()
		select {
		case <-h.Lost():
			if took := time.Since(broke); took > o.PingEvery+o.PingTimeout+50*time.Millisecond {
				t.Errorf("lost after %v", took)
			}
		case <-time.After(time.Second):
			t.Fatal("a broken lock was not noticed")
		}
		h.Close()
		if _, closed := lock.state(); !closed {
			t.Error("a lost hold's lock was not closed")
		}

		lock2 := &flakyLock{}
		e = engine.New(lockedStore{st, lock2}, nil)
		o.Recovery = &passes{fail: errors.New("a proof could not be read")}
		if _, err := e.TakeHold(ctx, o); err == nil {
			t.Fatal("a take whose pass failed")
		}
		if _, closed := lock2.state(); !closed {
			t.Error("a failed pass kept the lock")
		}
	})
}
