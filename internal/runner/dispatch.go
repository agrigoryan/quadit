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
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/ops"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// opLockWait is how long an operation may wait for its locks (§6.5);
// opLockRetry is between two tries at them, nothing held.
const (
	opLockWait  = 2 * time.Minute
	opLockRetry = 500 * time.Millisecond
)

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
				defer r.cleaned(d.Tree)
				r.runOp(work, q)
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
func (r *Runner) cleaned(tree string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.cleanups[tree]
	if b == nil {
		return
	}
	b.running = false
	if b.done {
		delete(r.cleanups, tree)
		return
	}
	b.wait = min(max(2*b.wait, cleanupFirst), cleanupMost)
	b.after = r.d.Clock.Now().Add(b.wait)
}

// cleanupBackoff is a tree's clean-ups: one running, the last one done,
// and when the next may start.
type cleanupBackoff struct {
	running, done bool
	wait          time.Duration
	after         time.Time
}

// opRun is an operation the dispatcher runs.
type opRun struct {
	r      *Runner
	q      seam.QueuedOp
	writes context.Context
	holds  []*locks.Hold // the repository's first, then the rest (lock)
	lent   *locks.Hold   // a chat's checkout references, lent to a merge it asked
	held   []system.HeldLock
}

func (o *opRun) owner() string { return "op/" + o.q.ID }

// runOp runs q: its locks, Start, its steps, Finish, its locks let go.
func (r *Runner) runOp(work context.Context, q seam.QueuedOp) {
	writes, cancel := context.WithCancel(context.WithoutCancel(work))
	defer cancel()
	stopWrites := context.AfterFunc(work, func() { time.AfterFunc(r.t.writesAfter, cancel) })
	defer stopWrites()
	o := &opRun{r: r, q: q, writes: writes}
	if err := o.lock(work); err != nil {
		// Busy, or its place not the one recorded: nothing started, it
		// stays queued and is tried again (a clean-up: after its backoff).
		r.log.Info("an operation did not take its locks: it stays queued", "op", q.ID, "err", err)
		return
	}
	kept := false // its locks stay held: something of it may still run
	defer func() {
		if !kept {
			o.release()
		}
	}()
	start := seam.OpStart{ID: q.ID, Kind: q.Kind, Tree: q.Tree}
	if q.Kind == seam.OpCleanup {
		start.Version = q.Version
	}
	err := r.retry(writes, "start", func() error { return r.eng.Start(r.d.Fence, start) })
	if refusal, refused := seam.AsRefused(err); refused {
		// The guards refused it: the engine ends it with the refusal.
		r.answer(q.ID, seam.Outcome{State: seam.OpFailed, Reason: refusal.Reason, Words: refusal.Words}, nil)
		return
	}
	if err != nil {
		// Not known to have started: the next pass classifies it.
		return
	}
	out, err := o.act(work)
	if errors.Is(err, seam.ErrFence) {
		r.failStop()
		return
	}
	out.Words = r.d.Masker.Text(out.Words) // a git's or a hook's words may carry a secret
	// Its groups proven gone before anything of it is let go; one that is
	// not is quarantined first, and the locks stay held here until a
	// later round proves it gone (retain.go).
	k := &retained{key: o.owner(), owns: ownedBy(o.owner()), release: o.release}
	if !r.settle(writes, k) {
		kept = true
		r.retain(k)
	}
	if r.holdLost() {
		return
	}
	err = r.retry(writes, "finish", func() error { return r.eng.Finish(r.d.Fence, q.ID, out) })
	if r.holdLost() {
		return
	}
	if err != nil {
		r.log.Warn("an operation's finish was not written: the next pass classifies it", "op", q.ID, "err", err)
		return
	}
	if q.Kind == seam.OpCleanup && out.State == seam.OpDone {
		r.mu.Lock()
		if b := r.cleanups[q.Tree]; b != nil {
			b.done = true
		}
		r.mu.Unlock()
	}
	r.answer(q.ID, out, nil)
}

// act runs the operation's one attempt.
func (o *opRun) act(ctx context.Context) (seam.Outcome, error) {
	r, q := o.r, o.q
	git := r.gitRun(o.owner(), o.held)
	switch q.Kind {
	case seam.OpMerge:
		if q.Merge == nil || q.Source.Common == "" {
			return seam.Outcome{State: seam.OpFailed, Reason: ops.ReasonUnreadable, Words: "the merge names no head, or its folder is no repository"}, nil
		}
		tree := ""
		if dir := r.path(dirWork, q.Tree); dirThere(dir) {
			tree = dir
		}
		if q.Source.AuthMissing {
			return seam.Outcome{State: seam.OpFailed, Reason: ops.ReasonUnreadable, Words: "configured git authentication secret could not be loaded"}, nil
		}
		if q.Source.AuthToken != "" {
			if err := r.registerGitToken(q.Source.AuthToken); err != nil {
				return seam.Outcome{State: seam.OpFailed, Reason: ops.ReasonUnreadable, Words: "git credentials could not be masked"}, nil //nolint:nilerr // operation fails with Outcome rather than fence error
			}
		}
		m := &ops.Merge{
			Engine: r.eng, Fence: r.d.Fence, Op: q.ID,
			Git: git, Env: r.env, HooksEnv: place.ScriptEnv(r.env, nil, r.d.Quadit), AuthToken: q.Source.AuthToken, Mask: r.d.Masker.Text,
			Dir: q.Source.Path, FolderID: q.Source.FolderID, CommonID: q.Source.CommonID, Base: q.Source.Base,
			Key: q.Merge.Key, Branch: q.Branch, Head: q.Merge.Head, BaseCommit: q.BaseOID, Tree: tree, Isolation: q.Isolation,
			Push: q.Source.Push == wire.PushAfterMerge, Ask: q.Merge.Ask, Earlier: q.Merge.Earlier,
			Started: r.d.Clock.Now(), Now: r.d.Clock.Now,
		}
		return m.Run(ctx)
	case seam.OpRemoval, seam.OpCleanup:
		rm := &ops.Removal{Engine: r.eng, Fence: r.d.Fence, Op: q.ID, In: o.inspectInput(git), Made: q.Made, Confirms: q.Confirms}
		return rm.Run(ctx)
	}
	return seam.Outcome{State: seam.OpFailed, Reason: ops.ReasonUnreadable, Words: "no operation of kind " + string(q.Kind)}, nil
}

// inspectInput is the tree's inspection input, for a removal.
func (o *opRun) inspectInput(git place.GitRun) place.InspectInput {
	r, q := o.r, o.q
	return place.InspectInput{Git: git, ID: q.Tree, WorkDir: r.path(dirWork), WorkID: r.workID, RemovedDir: r.path(dirRemoved), RemovedID: r.removedID,
		Common: q.Source.Common, CommonID: q.Source.CommonID, Branch: q.Branch, Isolation: q.Isolation, Env: place.GitEnv(r.env)}
}

// lock takes the operation's locks, waiting for busy ones up to
// opLockWait. It holds none of them between two tries: an operation that
// kept its repository's lock while it waited for a checkout would hold up
// the chat working there, whose own merge needs that lock.
func (o *opRun) lock(ctx context.Context) error {
	wait := o.r.t.opLockWait
	if wait == 0 {
		wait = opLockWait
	}
	deadline := time.Now().Add(wait)
	for {
		err := o.takeLocks(ctx, time.Until(deadline))
		left := time.Until(deadline)
		if !errors.Is(err, locks.ErrBusy) || left <= 0 {
			return err
		}
		if !sleepCtx(ctx, min(opLockRetry, left)) {
			return ctx.Err()
		}
	}
}

// takeLocks takes the operation's locks in §6.2's order, or none of them.
// Only the first may be waited for, up to wait; every other is a try. A
// merge asked by a chat that holds turn(main) takes its own references on
// the chat's turn(main) and presence(main); any other takes them.
func (o *opRun) takeLocks(ctx context.Context, wait time.Duration) error {
	r, q := o.r, o.q
	check := opSourceCheck(q.Source)
	var wants []locks.Want
	var held []system.HeldLock
	src := system.Place{Source: q.Source.ID}
	wt := system.Place{Source: q.Source.ID, Tree: q.Tree}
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
	switch q.Kind {
	case seam.OpMerge:
		mainGit, err := r.gitRun(o.owner(), held).In(q.Source.Path, r.env).Line(ctx, "rev-parse", "--absolute-git-dir")
		if err != nil {
			o.release()
			o.holds = nil
			return err
		}
		turn, presence := locks.Turn(mainGit), locks.Presence(mainGit)
		if lent := r.lendChat(q, turn, presence); lent != nil {
			o.lent = lent
		} else {
			wants = append(wants, locks.Want{Path: turn, Mode: locks.Exclusive, Check: check}, locks.Want{Path: presence, Mode: locks.Shared})
		}
		held = append(held, system.HeldLock{Path: turn, Mode: system.LockExclusive, Place: src}, system.HeldLock{Path: presence, Mode: system.LockShared, Place: src})
		if treeTurn != "" {
			wants = append(wants, locks.Want{Path: treeTurn, Mode: locks.Exclusive})
			held = append(held, system.HeldLock{Path: treeTurn, Mode: system.LockExclusive, Place: wt})
		}
	default:
		if treeTurn != "" {
			wants = append(wants, locks.Want{Path: treeTurn, Mode: locks.Exclusive}, locks.Want{Path: treePresence, Mode: locks.Exclusive})
			held = append(held, system.HeldLock{Path: treeTurn, Mode: system.LockExclusive, Place: wt},
				system.HeldLock{Path: treePresence, Mode: system.LockExclusive, Place: wt})
		}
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
	return nil
}

// release lets go of the operation's references.
func (o *opRun) release() {
	for _, h := range slices.Backward(o.holds) {
		h.Release()
	}
	if o.lent != nil {
		o.lent.Release()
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

// lendChat is the asking chat's references on turn and presence, lent to
// the merge, when that chat's claim runs here and holds them.
func (r *Runner) lendChat(q seam.QueuedOp, turn, presence string) *locks.Hold {
	if q.Merge == nil || q.Merge.Chat == "" {
		return nil
	}
	r.mu.Lock()
	c := r.reserved[q.Merge.Chat]
	r.mu.Unlock()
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
