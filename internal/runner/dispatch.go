// The dispatcher: one on the holder runs every operation (§6.3). Each is
// registered in memory as its own before anything else, its locks taken
// (§6.2: one wait, then tries; busy lets everything go and it stays
// queued), then Start, its steps, Finish (retried until it commits or
// the hold is lost), and only then are its lock references let go. A held
// call waits for its outcome in Await.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// opLockWait is how long an operation's first lock may be waited for
// (§6.5).
const opLockWait = 2 * time.Minute

// The bounds of a clean-up's backoff, per tree: one that did not end done
// is not started again for its tree before the backoff, doubling.
const (
	cleanupFirst = time.Minute
	cleanupMost  = time.Hour
)

// opWait is a held call's wait on an operation's outcome in memory.
type opWait struct {
	done    chan struct{}
	outcome seam.Outcome
	err     error
	at      time.Time // when it was answered
}

// keptAnswers is how long an answered wait stays, for a duplicate call
// that comes after the answer.
const keptAnswers = 10 * time.Minute

// Await waits for op's outcome, as the dispatcher gives it; a duplicate
// call joins the same wait. It acts on nothing. A call that ends early
// leaves the operation as it is: the handler cancels it while it is
// queued (§6.4).
func (r *Runner) Await(ctx context.Context, op string) (seam.Outcome, error) {
	r.mu.Lock()
	w := r.waits[op]
	if w == nil {
		w = &opWait{done: make(chan struct{})}
		r.waits[op] = w
		if r.closed && !r.owned[op] {
			r.answerLocked(op, interruptedOutcome(), nil)
		}
	}
	r.mu.Unlock()
	select {
	case <-w.done:
		return w.outcome, w.err
	case <-ctx.Done():
		return seam.Outcome{}, ctx.Err()
	}
}

// interruptedOutcome is a held call's answer once the holder stops with
// its operation still queued: the operation is canceled (§4.3).
func interruptedOutcome() seam.Outcome {
	return seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonInterrupted, Words: "Quadit stopped before the operation started"}
}

// answer gives op's held calls their outcome, once.
func (r *Runner) answer(op string, o seam.Outcome, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.waits[op] == nil {
		r.waits[op] = &opWait{done: make(chan struct{})}
	}
	r.answerLocked(op, o, err)
}

func (r *Runner) answerLocked(op string, o seam.Outcome, err error) {
	w := r.waits[op]
	if isClosed(w.done) {
		return
	}
	w.outcome, w.err, w.at = o, err, r.d.Clock.Now()
	close(w.done)
}

// pruneAnswers lets go of answers kept past keptAnswers.
func (r *Runner) pruneAnswers() {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.d.Clock.Now()
	for op, w := range r.waits {
		if isClosed(w.done) && now.Sub(w.at) > keptAnswers {
			delete(r.waits, op)
		}
	}
}

// interruptQueued answers every held call whose operation is not the
// dispatcher's: admission is closed, it will not start here (§4.3).
func (r *Runner) interruptQueued() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for op := range r.waits {
		if !r.owned[op] {
			r.answerLocked(op, interruptedOutcome(), nil)
		}
	}
}

// own registers op as the dispatcher's, while admission is open: false
// when it is owned already, or admission is closed.
func (r *Runner) own(op string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.admit || r.owned[op] {
		return false
	}
	r.owned[op] = true
	r.ops.Add(1)
	return true
}

// disown lets go of op: its Finish committed, or it never started.
func (r *Runner) disown(op string) {
	r.mu.Lock()
	delete(r.owned, op)
	r.mu.Unlock()
	r.ops.Done()
}

// dispatch takes what Pending lists: each queued operation not owned yet,
// and a clean-up for each due tree past its backoff, each on its own.
func (r *Runner) dispatch(work context.Context, queued []seam.QueuedOp, due []seam.DueTree) {
	for _, q := range queued {
		if r.own(q.ID) {
			r.goSafe("operation "+q.ID, func() {
				defer r.disown(q.ID)
				r.runOp(work, q)
			})
		}
	}
	for _, d := range due {
		if !r.cleanupDue(d.Tree) {
			continue
		}
		q := seam.QueuedOp{ID: id.New(), Kind: seam.OpCleanup, Tree: d.Tree, Version: d.Version, Source: d.Source, Branch: d.Branch, Isolation: d.Isolation, Made: true}
		if r.own(q.ID) {
			r.goSafe("clean-up "+q.ID, func() {
				defer r.disown(q.ID)
				done := false
				defer func() { r.cleaned(d.Tree, done) }()
				done = r.runOp(work, q)
			})
		}
	}
}

// cleanupDue says whether a clean-up of tree may start now: none runs
// for it, and its backoff is over. It marks one as running.
func (r *Runner) cleanupDue(tree string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.cleanups[tree]
	if b != nil && (b.running || r.d.Clock.Now().Before(b.after)) {
		return false
	}
	if b == nil {
		b = &cleanupBackoff{}
		r.cleanups[tree] = b
	}
	b.running = true
	return true
}

// cleaned ends a clean-up's run for tree: done, its backoff goes; not,
// it doubles.
func (r *Runner) cleaned(tree string, done bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.cleanups[tree]
	if b == nil {
		return
	}
	b.running = false
	if done {
		delete(r.cleanups, tree)
		return
	}
	b.wait = min(max(2*b.wait, cleanupFirst), cleanupMost)
	b.after = r.d.Clock.Now().Add(b.wait)
}

// cleanupBackoff is a tree's clean-ups: one running, and when the next may
// start.
type cleanupBackoff struct {
	running bool
	wait    time.Duration
	after   time.Time
}

// opRun is an operation the dispatcher runs.
type opRun struct {
	r      *Runner
	q      seam.QueuedOp
	action action
	writes context.Context
	after  context.Context // its letting go, in this round or a later one: no stop ends it
	holds  []*locks.Hold   // the repository's first, then the rest (lock)
	lent   *locks.Hold     // a claim's checkout references, lent to what it asked
	held   []system.HeldLock
	apart  []string // the folders of its own it asked where to make (ownFolder)
}

func (o *opRun) owner() string { return "op/" + o.q.ID }

// runOp runs q: its locks, Start, its steps, Finish, its locks let go. It
// says whether q ended done.
func (r *Runner) runOp(work context.Context, q seam.QueuedOp) (done bool) {
	action, there := actions[q.Kind]
	if !there {
		r.log.Error("an operation is of no kind there is: it stays queued", "op", q.ID, "kind", q.Kind)
		return false
	}
	writes, cancel := context.WithCancel(context.WithoutCancel(work))
	defer cancel()
	stopWrites := context.AfterFunc(work, func() { time.AfterFunc(r.t.writesAfter, cancel) })
	defer stopWrites()
	o := &opRun{r: r, q: q, action: action, writes: writes, after: context.WithoutCancel(work)}
	if err := o.lock(work); err != nil {
		// Busy, or its place not the one recorded: nothing started, it
		// stays queued and is tried again (a clean-up: after its backoff).
		level := slog.LevelInfo
		if errors.Is(err, locks.ErrBusy) {
			level = slog.LevelDebug // it may be so every round while a chat works
		}
		r.log.Log(work, level, "an operation did not take its locks: it stays queued", "op", q.ID, "err", err)
		return false
	}
	kept := false // its locks stay held: something of it may still run
	defer func() {
		if !kept {
			o.release()
		}
	}()
	start := seam.OpStart{ID: q.ID, Kind: q.Kind, Tree: q.Tree, Version: q.Version}
	err := r.retry(writes, "start", func() error { return r.eng.Start(r.d.Fence, start) })
	if refusal, refused := seam.AsRefused(err); refused {
		// The guards refused it: the engine ends it with the refusal.
		r.answer(q.ID, seam.Outcome{State: seam.OpFailed, Reason: refusal.Reason, Words: refusal.Words}, nil)
		return false
	}
	if err != nil {
		// Not known to have started: the next pass classifies it.
		return false
	}
	began := r.d.Clock.Awake()
	out, err := action.run(work, o, r.gitRun(o.owner(), o.held))
	if errors.Is(err, seam.ErrFence) {
		r.failStop()
		return false
	}
	out.Words = r.d.Masker.Text(out.Words) // a git's or a hook's words may carry a secret
	out.WorkedMS = (r.d.Clock.Awake() - began).Milliseconds()
	// Its groups proven gone before anything of it is let go; one that is
	// not is quarantined first, and the locks stay held here until a
	// later round proves it gone (retain.go).
	k := &retained{key: o.owner(), owns: ownedBy(o.owner()), release: o.release}
	if !r.settle(writes, k) {
		kept = true
		r.retain(k)
	}
	if r.holdLost() {
		return false
	}
	err = r.retry(writes, "finish", func() error { return r.eng.Finish(r.d.Fence, q.ID, out) })
	if r.holdLost() {
		return false
	}
	if err != nil {
		r.log.Warn("an operation's finish was not written: the next pass classifies it", "op", q.ID, "err", err)
		return false
	}
	r.answer(q.ID, out, nil)
	return out.State == seam.OpDone
}

// lock takes the operation's locks in §6.2's order, or none of them. Only
// the first may be waited for; every later one is a try, so nothing is
// held while waiting: an operation that kept its repository's lock while
// it waited for a checkout would hold up the chat working there, whose
// own merge needs that lock. Busy, it is read again from Pending and
// tried in a later round. Which it takes besides the repository's, its
// action says (needs). One asked by a claim that holds turn(main) takes its
// own references on the claim's turn(main) and presence(main); any other
// takes them.
func (o *opRun) lock(ctx context.Context) error {
	r, q := o.r, o.q
	check := opSourceCheck(q.Source)
	var wants []locks.Want
	var held []system.HeldLock
	src := system.Place{Source: q.Source.ID}
	wt := system.Place{Source: q.Source.ID, Tree: q.Tree}
	wait := r.t.opLockWait
	if wait == 0 {
		wait = opLockWait
	}
	if q.Source.Common != "" {
		// The repository's lock first, alone: the tree's registration is
		// read under it, so the tree's locks asked for are those of the
		// registration that stands (R16).
		h, err := r.locks.Acquire(ctx, wait, locks.Want{Path: locks.Repository(q.Source.Common), Mode: locks.Exclusive, Check: check})
		if err != nil {
			return err
		}
		o.holds = append(o.holds, h)
		wait = 0 // the one wait is over
		held = append(held, system.HeldLock{Path: locks.Repository(q.Source.Common), Mode: system.LockExclusive, Place: src})
	}
	var treeTurn, treePresence string
	if q.Isolation == "container" {
		treeTurn, treePresence = locks.ContainerTree(r.path(dirLocks), q.Tree)
	} else {
		treeAdmin, err := o.treeAdmin()
		if err != nil {
			o.release()
			o.holds = nil
			return err
		}
		if treeAdmin != "" {
			treeTurn, treePresence = locks.Turn(treeAdmin), locks.Presence(treeAdmin)
		}
	}
	if o.action.needs.checkout {
		mainGit, err := r.gitRun(o.owner(), held).In(q.Source.Path, r.env).Line(ctx, "rev-parse", "--absolute-git-dir")
		if err != nil {
			o.release()
			o.holds = nil
			return err
		}
		turn, presence := locks.Turn(mainGit), locks.Presence(mainGit)
		if lent := o.borrow(turn, presence); lent != nil {
			o.lent = lent
		} else {
			wants = append(wants, locks.Want{Path: turn, Mode: locks.Exclusive, Check: check}, locks.Want{Path: presence, Mode: locks.Shared})
		}
		held = append(held, system.HeldLock{Path: turn, Mode: system.LockExclusive, Place: src}, system.HeldLock{Path: presence, Mode: system.LockShared, Place: src})
	}
	if treeTurn != "" {
		wants = append(wants, locks.Want{Path: treeTurn, Mode: locks.Exclusive})
		held = append(held, system.HeldLock{Path: treeTurn, Mode: system.LockExclusive, Place: wt})
		if o.action.needs.treeAlone {
			wants = append(wants, locks.Want{Path: treePresence, Mode: locks.Exclusive})
			held = append(held, system.HeldLock{Path: treePresence, Mode: system.LockExclusive, Place: wt})
		}
	}
	if name := o.action.needs.oneAtATime; name != "" {
		path := r.path(dirLocks, name+".lock")
		wants = append(wants, locks.Want{Path: path, Mode: locks.Exclusive})
		held = append(held, system.HeldLock{Path: path, Mode: system.LockExclusive})
	}
	if len(wants) == 0 {
		o.held = held
		return nil
	}
	h, err := r.locks.Acquire(ctx, wait, wants...)
	if err != nil {
		o.release()
		o.holds, o.lent = nil, nil
		return err
	}
	o.holds, o.held = append(o.holds, h), held
	if o.action.needs.repositoryShortly && q.Source.Common != "" {
		o.holds[0].Release()
		o.holds, o.held = o.holds[1:], held[1:]
	}
	return nil
}

// inRepository does act with the repository's lock held, for an operation
// that let it go (needs.repositoryShortly). It waits for the lock with the
// tree's turn held, which holds nobody up: who has the repository's lock
// only tries for a tree's.
func (o *opRun) inRepository(ctx context.Context, act func(git place.GitRun) error) error {
	r, q := o.r, o.q
	wait := r.t.opLockWait
	if wait == 0 {
		wait = opLockWait
	}
	path := locks.Repository(q.Source.Common)
	h, err := r.locks.Acquire(ctx, wait, locks.Want{Path: path, Mode: locks.Exclusive, Check: opSourceCheck(q.Source)})
	if err != nil {
		return err
	}
	defer h.Release()
	held := append([]system.HeldLock{{Path: path, Mode: system.LockExclusive, Place: system.Place{Source: q.Source.ID}}}, o.held...)
	return act(r.gitRun(o.owner(), held))
}

// ownFolder is where the operation makes a folder of its own, which its
// release removes: name tells several apart, "" when it makes one.
func (o *opRun) ownFolder(name string) string {
	dir := o.r.path(dirApart, o.q.ID)
	if name != "" {
		dir += "-" + name
	}
	if !slices.Contains(o.apart, dir) {
		o.apart = append(o.apart, dir)
	}
	return dir
}

// release removes the operation's own folders, if it made any, and lets go of
// its references.
func (o *opRun) release() {
	remove := func(git place.GitRun) error {
		for _, dir := range o.apart {
			o.r.removeApart(o.after, git, dir, o.q.Source)
		}
		return nil
	}
	switch {
	case len(o.apart) == 0:
	case o.action.needs.repositoryShortly:
		if err := o.inRepository(o.after, remove); err != nil {
			o.r.log.Warn("an operation's own folders stay: its repository is busy", "op", o.q.ID, "err", err)
		}
	default:
		_ = remove(o.r.gitRun(o.owner(), nil)) // it says itself what it could not remove
	}
	for _, h := range slices.Backward(o.holds) {
		h.Release()
	}
	if o.lent != nil {
		o.lent.Release()
	}
}

// removeApart removes the folder dir an operation made for itself. One that
// stays is among the leftovers.
func (r *Runner) removeApart(ctx context.Context, git place.GitRun, dir string, src seam.OpSource) {
	if src.Common == "" {
		return
	}
	if err := place.RemoveApart(ctx, git.In(src.Path, place.GitEnv(r.env)), dir); err != nil {
		r.log.Warn("an operation's own folder was not removed", "folder", dir, "err", err)
	}
}

// removeAparts removes the folders operation op made for itself, found left
// by a holder that stopped.
func (r *Runner) removeAparts(ctx context.Context, op string, src seam.OpSource) {
	entries, err := os.ReadDir(r.path(dirApart))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.log.Warn("the operations' own folders could not be listed", "err", err)
	}
	names := []string{op} // git may note one that is gone
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), op+"-") {
			names = append(names, e.Name())
		}
	}
	for _, name := range names {
		r.removeApart(ctx, r.gitRun("op/"+op, nil), r.path(dirApart, name), src)
	}
}

// treeAdmin is the operation's tree's admin dir (adminOf).
func (o *opRun) treeAdmin() (string, error) { return o.r.adminOf(o.q.Tree, o.q.Source.Common) }

// errRegistrationUnreadable is a tree's .git that is there and cannot be
// read: which admin dir it names, and so which locks are the tree's, is
// not known.
var errRegistrationUnreadable = errors.New("the tree's .git cannot be read: its locks are not known")

// adminOf is the admin dir tree's .git names under the repository at
// common, at work/<id> or at removed/<id> (an earlier removal moved it);
// "" when neither names one, or the one named is gone (a plain folder:
// no lock of its can be taken there, and none is needed, the
// repository's lock keeps git from making it again meanwhile).
func (r *Runner) adminOf(tree, common string) (string, error) {
	if common == "" || tree == "" {
		return "", nil
	}
	for _, dir := range []string{r.path(dirWork, tree), r.path(dirRemoved, tree)} {
		named, err := place.GitFileNames(dir)
		if err != nil {
			return "", errors.Join(errRegistrationUnreadable, err) // absent is no error; unreadable is
		}
		if named == "" || !place.WithinRoot(filepath.Join(common, "worktrees"), named) {
			continue
		}
		switch st, err := os.Lstat(named); {
		case errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir():
			continue
		case err != nil:
			return "", errors.Join(errRegistrationUnreadable, err)
		}
		return filepath.Clean(named), nil
	}
	return "", nil
}

// borrow is a claim's references on turn and presence, lent to the
// operation, when its action names one that runs here and holds them.
func (o *opRun) borrow(turn, presence string) *locks.Hold {
	if o.action.lender == nil {
		return nil
	}
	o.r.mu.Lock()
	c := o.r.reserved[o.action.lender(o.q)]
	o.r.mu.Unlock()
	if c == nil {
		return nil
	}
	return c.lend(turn, presence)
}

// opSourceCheck reads an operation's source's pinned identities again,
// under its first lock (§6.2).
func opSourceCheck(s seam.OpSource) func() error {
	return func() error {
		if now, err := system.FolderIdentity(s.Path); err != nil || now != s.FolderID {
			return fmt.Errorf("the folder %s is not the one pinned (moved or replaced)", s.Path)
		}
		if s.CommonID != "" {
			if now, err := system.FolderIdentity(s.Common); err != nil || now != s.CommonID {
				return errors.New("its repository is not the one pinned (moved or replaced)")
			}
			if err := checkoutInRepository(s.Path, s.CommonID); err != nil {
				return fmt.Errorf("the folder %s %w", s.Path, err)
			}
		}
		return nil
	}
}

// dirThere is whether a folder, not a link, is at path.
func dirThere(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir()
}
