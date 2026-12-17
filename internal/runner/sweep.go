// The sweep (W11): at start and every while the runner looks at its
// worktrees, tells the server their state, learns which tasks are closed,
// and removes what nothing keeps (W10), checked again under the
// worktree's lock just before. What it keeps it says.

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
)

// gitReady says, once a Serve, whether the git on this computer makes
// worktrees.
func (s *serving) gitReady(ctx context.Context) error {
	s.gitOnce.Do(func() { s.gitErr = checkGit(ctx, s.env) })
	return s.gitErr
}

// fetched notes that the repository was fetched now; fetchDue is whether
// the sweep fetches it again.
func (s *serving) fetched(repo string) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.fetchedAt == nil {
		s.fetchedAt = map[string]time.Time{}
	}
	s.fetchedAt[repo] = time.Now()
}

func (s *serving) fetchDue(repo string) bool {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	at, ok := s.fetchedAt[repo]
	return !ok || time.Since(at) >= s.times.fetchEvery
}

// sweepLoop sweeps at once, then every sweepEvery, until ctx ends.
func (s *serving) sweepLoop(ctx context.Context) {
	for {
		s.sweep(ctx)
		timer := time.NewTimer(s.times.sweepEvery)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// sweep is one look at the worktrees: told, and removed where W10 allows.
// Nothing is asked of a server while this computer holds no worktree and
// has no removal to tell.
func (s *serving) sweep(ctx context.Context) {
	var recs []worktreeRecord
	for _, w := range worktreeRecords(s.cfg.Dir) {
		if w.Machine == s.machine {
			recs = append(recs, w)
		}
	}
	pending := readRemoved(s.cfg.Dir)
	if len(recs) == 0 && len(pending) == 0 {
		return
	}
	if err := s.gitReady(ctx); err != nil {
		s.failing("the sweep of the worktrees", err)
		return
	}
	repos := map[string]bool{}
	for _, w := range recs {
		if repos[w.Repo] || ctx.Err() != nil {
			continue
		}
		repos[w.Repo] = true
		g := gitCall{dir: w.Repo, env: s.env, hooksOff: true}
		if s.fetchDue(w.Repo) && hasOrigin(ctx, g) {
			if err := fetchOrigin(ctx, g); err != nil && ctx.Err() == nil {
				s.say("", "the repository %s could not be fetched, so its worktrees are told as it was last fetched: %s", homeLabel(s.home, w.Repo), gitWords(err))
			}
			s.fetched(w.Repo) // tried: not again before its while
		}
	}
	type looked struct {
		rec  worktreeRecord
		held HeldWorktree
	}
	var all []looked
	var held []HeldWorktree
	for _, w := range recs {
		if ctx.Err() != nil {
			return
		}
		h, ok := s.heldOf(ctx, w, false)
		if !ok {
			continue
		}
		all = append(all, looked{w, h})
		if h.Task != "" {
			held = append(held, h)
		}
	}
	closed := map[string]bool{}
	for i := 0; i == 0 || i < len(held); i += maxHeldReport {
		report := WorktreesReport{Held: held[i:min(i+maxHeldReport, len(held))]}
		if i == 0 {
			report.Removed = pending
		}
		ids, err := s.srv.Worktrees(ctx, report)
		if err != nil {
			s.computerGone(err)
			s.failing("telling the server the worktrees", err)
			return
		}
		for _, id := range ids {
			closed[id] = true
		}
		if i == 0 && len(pending) > 0 {
			s.takeRemoved(ctx, pending)
		}
	}
	var removed []string
	for _, l := range all {
		if !closed[l.rec.Task] || ctx.Err() != nil {
			continue
		}
		kept, words := l.held.Kept, ""
		if kept == "" {
			kept, words = s.removeIfFree(ctx, l.rec)
		}
		if kept == "" {
			removed = append(removed, l.rec.Task)
			s.say(l.rec.Key, "its worktree %s was removed, its task closed%s", l.rec.Label, words)
			continue
		}
		if words == "" {
			words = keptSaid(kept, l.held.Tree)
		}
		s.say(l.rec.Key, "its worktree %s is kept, its task closed: %s", l.rec.Label, words)
	}
	if len(removed) == 0 {
		return
	}
	if err := addRemoved(ctx, s.cfg.Dir, removed); err != nil {
		s.say("", "the worktrees removed could not be written down for the server: %v", err)
	}
	if _, err := s.srv.Worktrees(ctx, WorktreesReport{Removed: removed}); err != nil {
		s.computerGone(err)
		return // told with the next sweep
	}
	s.takeRemoved(ctx, removed)
}

// keptSaid says why a worktree is kept.
func keptSaid(kept string, t Tree) string {
	switch kept {
	case KeptInUse:
		return "a run works in it"
	case KeptStuck:
		return "something of an earlier run may still run in it"
	}
	return keptWords(t)
}

// heldOf is a worktree as the sweep tells it: its tree (of its branch
// when its folder is gone), its size and what keeps it.
func (s *serving) heldOf(ctx context.Context, w worktreeRecord, lockHeld bool) (HeldWorktree, bool) {
	h := HeldWorktree{Task: w.Task, Key: w.Key, Branch: w.Branch, Base: w.Base}
	var err error
	if _, statErr := os.Lstat(w.Path); statErr == nil {
		h.Tree, err = readTree(ctx, gitCall{dir: w.Path, env: s.env}, "HEAD", w.BaseRef, true)
		h.Bytes = treeSize(w.Path, 10*time.Second)
	} else {
		g := gitCall{dir: w.Repo, env: s.env}
		if branchThere(ctx, g, w.Branch) {
			h.Tree, err = readTree(ctx, g, "refs/heads/"+w.Branch, w.BaseRef, false)
		} else {
			h.Tree = Tree{Merged: true} // nothing of it is left anywhere
		}
	}
	if err != nil {
		if ctx.Err() == nil {
			s.say(w.Key, "its worktree %s could not be read: %s", w.Label, gitWords(err))
		}
		return h, false
	}
	h.Kept = s.keptNow(w, h.Tree, lockHeld)
	return h, true
}

// keptNow is what keeps the worktree now: something of a run that may
// still run in it, a run (but for the caller's own lock, lockHeld), or
// what exists only there.
func (s *serving) keptNow(w worktreeRecord, t Tree, lockHeld bool) string {
	key := worktreeLockKey(w.Path)
	if _, stuck, err := stuckOver(s.cfg.Dir, key); stuck || err != nil {
		return KeptStuck
	}
	if _, closed := s.closedOver(key); closed {
		return KeptStuck
	}
	if !lockHeld && lockBusy(s.cfg.Dir, key) {
		return KeptInUse
	}
	return keptFor(t)
}

// lockBusyFor is how long a lock is tried before it is called held: a
// child forked a moment ago holds every file the process had open until
// it starts its program, a lock just let go among them.
const lockBusyFor = time.Second

// takeLock takes the lock of key, tried for lockBusyFor; errLocked when
// something holds it all that while.
func takeLock(dir, key string) (*os.File, error) {
	for until := time.Now().Add(lockBusyFor); ; time.Sleep(20 * time.Millisecond) {
		lock, err := folderLock(dir, key)
		if err != nil {
			return nil, err
		}
		if err = tryLock(lock); err == nil {
			return lock, nil
		}
		lock.Close()
		if !errors.Is(err, errLocked) || time.Now().After(until) {
			return nil, err
		}
	}
}

// lockBusy is whether something holds the lock of key.
func lockBusy(dir, key string) bool {
	lock, err := takeLock(dir, key)
	if err != nil {
		return errors.Is(err, errLocked)
	}
	lock.Close()
	return false
}

// removeIfFree removes a worktree of a closed task under its lock, once
// what keeps it was looked at again (W10). It gives why it is kept ("":
// removed) and a few words more.
func (s *serving) removeIfFree(ctx context.Context, w worktreeRecord) (kept, words string) {
	lockPath := folderState(s.cfg.Dir, worktreeLockKey(w.Path)) + ".lock"
	lock, err := takeLock(s.cfg.Dir, worktreeLockKey(w.Path))
	if errors.Is(err, errLocked) {
		return KeptInUse, ""
	}
	if err != nil {
		return KeptInUse, "its lock could not be taken: " + err.Error()
	}
	defer func() {
		lock.Close()
		if kept == "" {
			removeFreeLock(lockPath)
		}
	}()
	repo, err := waitRepoLock(ctx, s.cfg.Dir, w.Repo, 30*time.Second)
	if err != nil {
		return KeptInUse, "its repository is busy"
	}
	defer repo.Close()
	h, ok := s.heldOf(ctx, w, true)
	if !ok {
		return KeptNotCommitted, "it could not be read again"
	}
	if h.Kept != "" {
		return h.Kept, keptSaid(h.Kept, h.Tree)
	}
	branchKept, err := removeWorktree(ctx, s.env, w, false)
	if err != nil {
		return KeptNotCommitted, "git did not remove it: " + gitWords(err)
	}
	if branchKept != "" {
		return "", fmt.Sprintf("; its branch %s stays (git keeps a branch not merged into what the main checkout is on)", branchKept)
	}
	return "", ""
}

// waitRepoLock takes the lock of a repository's worktrees, waiting at
// most within.
func waitRepoLock(ctx context.Context, dir, repo string, within time.Duration) (*os.File, error) {
	until := time.Now().Add(within)
	for {
		lock, err := folderLock(dir, repoLockKey(repo))
		if err != nil {
			return nil, err
		}
		if err = tryLock(lock); err == nil {
			return lock, nil
		}
		lock.Close()
		if !errors.Is(err, errLocked) || time.Now().After(until) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// removeWorktree removes a worktree and its branch: unlocked, removed
// (with discard, whatever it holds; else git refuses one with changes),
// its branch deleted (with discard, whatever it holds; else only when
// git calls it merged, and kept otherwise: its name is given), and its
// records. The repository's lock is held.
func removeWorktree(ctx context.Context, env []string, w worktreeRecord, discard bool) (branchKept string, err error) {
	g := gitCall{dir: w.Repo, env: env, hooksOff: true}
	_, _ = g.run(ctx, "worktree", "unlock", w.Path)
	if _, statErr := os.Lstat(w.Path); statErr == nil {
		args := []string{"worktree", "remove"}
		if discard {
			args = append(args, "--force")
		}
		if _, err := g.run(ctx, append(args, w.Path)...); err != nil {
			_, _ = g.run(ctx, "worktree", "lock", w.Path)
			return "", err
		}
	} else {
		_, _ = g.run(ctx, "worktree", "prune")
	}
	if branchThere(ctx, g, w.Branch) {
		flag := "-d"
		if discard {
			flag = "-D"
		}
		if _, err := g.run(ctx, "branch", flag, w.Branch); err != nil {
			branchKept = w.Branch
		}
	}
	for _, f := range []string{setupOf(w.Path), recordOf(w.Path)} {
		if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return branchKept, err
		}
	}
	return branchKept, nil
}

// The tasks whose worktree was removed and the server not told yet:
// worktrees/removed.json, under its own lock (a person's removal writes
// it too).
func removedFile(dir string) string { return filepath.Join(worktreesDir(dir), "removed.json") }

func readRemoved(dir string) []string {
	var ids []string
	_ = readJSONFile(removedFile(dir), &ids)
	return ids
}

// changeRemoved changes the list under its lock; a stop asked meanwhile
// does not cut it short.
func changeRemoved(ctx context.Context, dir string, change func([]string) []string) error {
	lock, err := waitRepoLock(context.WithoutCancel(ctx), dir, "removed", 5*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	ids := change(readRemoved(dir))
	if len(ids) == 0 {
		if err := os.Remove(removedFile(dir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeJSONFile(removedFile(dir), ids)
}

func addRemoved(ctx context.Context, dir string, ids []string) error {
	return changeRemoved(ctx, dir, func(have []string) []string {
		for _, id := range ids {
			if id != "" && !slices.Contains(have, id) {
				have = append(have, id)
			}
		}
		return have
	})
}

// takeRemoved drops the ids the server took.
func (s *serving) takeRemoved(ctx context.Context, ids []string) {
	if err := changeRemoved(ctx, s.cfg.Dir, func(have []string) []string {
		return slices.DeleteFunc(have, func(id string) bool { return slices.Contains(ids, id) })
	}); err != nil {
		s.say("", "the worktrees removed could not be written down as told: %v", err)
	}
}
