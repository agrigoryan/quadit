package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// The hold's timings (design note v3.2, 3.1): the lock's connection is
// pinged every HoldPingEvery, each ping given HoldPingTimeout, so a lost
// lock is known within their sum (15 s); nothing is admitted for HoldQuiet
// after the hold is bound.
const (
	HoldPingEvery   = 5 * time.Second
	HoldPingTimeout = 10 * time.Second
	HoldQuiet       = 30 * time.Second
)

// The hold's refusals.
var (
	// ErrHeldElsewhere: the hold is another host's; this server serves
	// people only (agents_elsewhere).
	ErrHeldElsewhere = errors.New("the agents run on another machine")
	// ErrLockBusy: another process holds the database's lock of the hold
	// (holder_alive, for a rebind).
	ErrLockBusy = errors.New("another process holds the agents' lock on the database")
	// ErrHoldChanged: the hold moved since it was seen (a rebind's
	// hold_changed).
	ErrHoldChanged = errors.New("the agents' hold changed since it was seen")
	// ErrNotHolder: a fenced write met a fence other than its hold's. The
	// write changed nothing and the hold is lost.
	ErrNotHolder = errors.New("this process no longer holds the agents")
)

// Recovery is the recovery pass of a take (3.1 steps 1 to 5: proofs,
// Settle, Reaped, the running operations and trees, the probe), which the
// runner's component fills. Admission stays closed until it returns nil.
type Recovery interface {
	Recover(ctx context.Context, h *Hold) error
}

// HoldOptions are what a take or a rebind needs: this machine's host id
// (<data>/agents/host), the pass, and the timings (zero: the constants).
type HoldOptions struct {
	Host     string
	Recovery Recovery
	// PingEvery and PingTimeout stand in for HoldPingEvery and
	// HoldPingTimeout, for tests.
	PingEvery, PingTimeout time.Duration
	// Quiet stands in for HoldQuiet, for tests: negative, none.
	Quiet time.Duration
}

// Hold is this process's hold on the agents, once taken: its fence and
// binding, the lock that keeps it, and whether it is lost. A lost hold is
// never found again: the runner fail-stops and takes a new one.
type Hold struct {
	e       *Engine
	lock    store.HoldLock
	host    string
	fence   int64
	binding int64
	boundAt int64
	quiet   time.Duration // HoldQuiet, or what stands in for it

	mu        sync.Mutex
	recovered bool
	opened    bool // opened_fence written: the reads know admission opened
	lost      chan struct{}
	why       error
	stop      context.CancelFunc
	done      chan struct{}
}

// TakeHold takes the hold for this machine (3.1 steps 3 to 6): it reads
// the hold, takes the database's lock of it, takes it by the statement its
// row chooses, runs the pass, and watches the lock. A hold of another
// machine is ErrHeldElsewhere; a lock another process has is ErrLockBusy,
// to be tried again in 5 s.
func (e *Engine) TakeHold(ctx context.Context, o HoldOptions) (*Hold, error) {
	if err := e.ensureHold(ctx); err != nil {
		return nil, err
	}
	seen, err := e.st.Install().HoldRead(ctx, false)
	if err != nil {
		return nil, err
	}
	if seen.HostID != "" && seen.HostID != o.Host {
		return nil, ErrHeldElsewhere
	}
	return e.holdWith(ctx, o, func(in store.Install, now func() int64) (core.AgentHold, bool, error) {
		return in.HoldTake(ctx, o.Host, now)
	},
		ErrHeldElsewhere)
}

// RebindHold is "run agents here" (3.1): the hold seen as seenHost's at
// seenFence becomes this machine's, under a new binding, once the lock is
// free. A lock another process has is ErrLockBusy; a hold that moved is
// ErrHoldChanged.
func (e *Engine) RebindHold(ctx context.Context, o HoldOptions, seenHost string, seenFence int64) (*Hold, error) {
	if err := e.ensureHold(ctx); err != nil {
		return nil, err
	}
	return e.holdWith(ctx, o, func(in store.Install, now func() int64) (core.AgentHold, bool, error) {
		return in.HoldRebind(ctx, seenHost, seenFence, o.Host, now)
	}, ErrHoldChanged)
}

// ensureHold makes the hold's row when the install has none yet.
func (e *Engine) ensureHold(ctx context.Context) error {
	if _, err := e.st.Install().HoldRead(ctx, false); err == nil || !errors.As(err, new(*store.NotFoundError)) {
		return err
	}
	return e.st.Atomic(ctx, func(db store.DB) error { return db.Install().EnsureInstallRows(ctx, false, e.now().UnixMilli()) })
}

// holdWith takes the lock, then the hold by write (one install write, the
// hold locked first), then runs the pass and starts the watch. With the
// hold taken, the install has a row for each program this version knows:
// one that first ran agents under an earlier version lacks the later ones',
// and what a probe finds is written only in rows that are there.
func (e *Engine) holdWith(ctx context.Context, o HoldOptions, write func(store.Install, func() int64) (core.AgentHold, bool, error), refused error) (*Hold, error) {
	lock, taken, err := e.st.HoldLock(ctx)
	if err != nil {
		return nil, err
	}
	if !taken {
		return nil, ErrLockBusy
	}
	var hold core.AgentHold
	var took bool
	err = e.st.Atomic(ctx, func(db store.DB) (err error) {
		now := func() int64 { return e.now().UnixMilli() }
		if hold, took, err = write(db.Install(), now); err != nil || !took {
			return err
		}
		return db.Install().EnsureInstallRows(ctx, false, now())
	})
	if err == nil && !took {
		err = refused
	}
	if err != nil {
		_ = lock.Close() // the refusal is what matters; a lock in doubt is closed for real
		return nil, err
	}
	h := &Hold{e: e, lock: lock, host: o.Host, fence: hold.Fence, binding: hold.Binding, boundAt: hold.BoundAt, lost: make(chan struct{}),
		done: make(chan struct{}), quiet: quietOf(o.Quiet)}
	watch, stop := context.WithCancel(context.WithoutCancel(ctx))
	h.stop = stop
	go h.watch(watch, cmpOr(o.PingEvery, HoldPingEvery), cmpOr(o.PingTimeout, HoldPingTimeout))
	if o.Recovery != nil {
		if err := o.Recovery.Recover(ctx, h); err != nil {
			h.Lose(fmt.Errorf("the recovery pass: %w", err))
			h.Close()
			return nil, err
		}
	}
	h.mu.Lock()
	h.recovered = true
	h.mu.Unlock()
	return h, nil
}

// quietOf is the quiet a hold waits out after its bind: HoldQuiet, or
// what a test has stand in for it (negative: none).
func quietOf(d time.Duration) time.Duration {
	switch {
	case d < 0:
		return 0
	case d > 0:
		return d
	}
	return HoldQuiet
}

func cmpOr(d, or time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return or
}

// watch pings the lock's connection every every, each ping given
// timeout; a failed ping loses the hold.
func (h *Hold) watch(ctx context.Context, every, timeout time.Duration) {
	defer close(h.done)
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.lost:
			return
		case <-tick.C:
		}
		pctx, cancel := context.WithTimeout(ctx, timeout)
		err := h.lock.Ping(pctx)
		cancel()
		if err != nil && ctx.Err() == nil {
			h.Lose(fmt.Errorf("the agents' lock on the database: %w", err))
			return
		}
	}
}

// Fence is the fence this hold was taken at.
func (h *Hold) Fence() int64 { return h.fence }

// Binding is the binding this hold was taken under.
func (h *Hold) Binding() int64 { return h.binding }

// Host is this machine's id.
func (h *Hold) Host() string { return h.host }

// Lost is closed when the hold is lost: the runner fail-stops.
func (h *Hold) Lost() <-chan struct{} { return h.lost }

// Why is what lost the hold; nil while it is held.
func (h *Hold) Why() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.why
}

// Lose marks the hold lost, for why: by a failed ping, a fenced write
// refused, or the scan reading another fence. The first why is kept.
func (h *Hold) Lose(why error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.why != nil {
		return
	}
	h.why = why
	close(h.lost)
}

// Admitting is whether a grant or an operation start may be admitted at
// now: the pass is done, the hold not lost, and HoldQuiet has gone by
// since the hold was bound, so an old holder still writing through a
// pooled connection meets the fence first.
func (h *Hold) Admitting(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.recovered && h.why == nil && now.UnixMilli() >= h.boundAt+h.quiet.Milliseconds()
}

// Open writes, once, that this hold's runner ended its pass and admits
// work (opened_fence), so the reads stop saying quiet for the pass. The
// runner's first Grant calls it (it asks for none before).
func (h *Hold) Open(ctx context.Context) error {
	h.mu.Lock()
	opened := h.opened
	h.mu.Unlock()
	if opened {
		return nil
	}
	if err := h.Install(ctx, func(db store.DB) error { return db.Install().HoldOpened(ctx, h.fence) }); err != nil {
		return err
	}
	h.mu.Lock()
	h.opened = true
	h.mu.Unlock()
	return nil
}

// quietLeft is how long the quiet after the bind still lasts at now (0:
// over, or still in the recovery pass).
func (h *Hold) quietLeft(now time.Time) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	return max(time.Duration(h.boundAt+h.quiet.Milliseconds()-now.UnixMilli())*time.Millisecond, 0)
}

// Close lets the hold go: the watch stops and the lock's connection is
// closed. The hold's row is not written: there is no release.
func (h *Hold) Close() {
	h.stop()
	<-h.done
	h.Lose(errors.New("closed"))
	_ = h.lock.Close() // nothing is left to do with an error closing the lock
}

// same compares the hold's row with this handle: host, fence and binding
// all (a restore moves the binding alone). Any other is ErrNotHolder, and
// the hold is lost.
func (h *Hold) same(row core.AgentHold) error {
	if row.Fence != h.fence || row.HostID != h.host || row.Binding != h.binding {
		h.Lose(ErrNotHolder)
		return ErrNotHolder
	}
	return nil
}

// Fenced compares the hold with the row, read FOR SHARE, in the write's
// own transaction db: every agent-side write calls it first. A row other
// than its own is ErrNotHolder, and the hold is lost.
func (h *Hold) Fenced(ctx context.Context, db store.DB) error {
	row, err := db.Install().HoldRead(ctx, true)
	if err != nil {
		return err
	}
	return h.same(row)
}

// Write is a fenced write to a workspace: fn runs after the fence is
// compared in the same transaction (the workspace's row, then the hold's,
// in the order of 3.13).
func (h *Hold) Write(ctx context.Context, workspaceID string, fn func(store.Tx) error) error {
	return h.e.st.Write(ctx, workspaceID, func(tx store.Tx) error {
		if err := h.Fenced(ctx, tx); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Install is a fenced write of the install's rows (no workspace).
func (h *Hold) Install(ctx context.Context, fn func(store.DB) error) error {
	return h.e.st.Atomic(ctx, func(db store.DB) error {
		if err := h.Fenced(ctx, db); err != nil {
			return err
		}
		return fn(db)
	})
}

// Scan compares the fence read by the holder's 5 s scan: another one loses
// the hold.
func (h *Hold) Scan(ctx context.Context) error {
	row, err := h.e.st.Install().HoldRead(ctx, false)
	if err != nil {
		return err
	}
	return h.same(row)
}
