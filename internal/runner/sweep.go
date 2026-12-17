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
	"strings"
	"time"
)

// gitReady says, once a Serve, whether the git on this computer makes
// worktrees.
func (s *serving) gitReady(ctx context.Context) error {
	s.gitOnce.Do(func() {
		if s.gitErr = checkGit(ctx, s.env); s.gitErr == nil {
			s.hooks, s.gitErr = noHooksDir(s.cfg.Dir)
		}
	})
	return s.gitErr
}

// fetched notes that the base branch of the repository was fetched now;
// fetchDue is whether the sweep fetches it again.
func (s *serving) fetched(repo, base string) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.fetchedAt == nil {
		s.fetchedAt = map[string]time.Time{}
	}
	s.fetchedAt[repo+"\x00"+base] = time.Now()
}

func (s *serving) fetchDue(repo, base string) bool {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	at, ok := s.fetchedAt[repo+"\x00"+base]
	return !ok || time.Since(at) >= s.times.fetchEvery
}

// sweepLoop sweeps at once, then every sweepEvery, until ctx ends.
func (s *serving) sweepLoop(ctx context.Context) {
	for {
		s.sweep(ctx, "")
		timer := time.NewTimer(s.times.sweepEvery)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// sweep is one look at the worktrees, of the folder of that identity
// alone when one is given: told, and removed where W10 allows. Nothing is
// asked of a server while this computer holds no such worktree and has no
// removal to tell.
func (s *serving) sweep(ctx context.Context, folder string) {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	var recs []worktreeRecord
	for _, w := range worktreeRecords(s.cfg.Dir) {
		if w.Machine == s.machine && (folder == "" || w.Folder == folder) {
			recs = append(recs, w)
		}
	}
	if len(recs) == 0 && len(readRemoved(s.cfg.Dir)) == 0 {
		return
	}
	if err := s.gitReady(ctx); err != nil {
		s.failing("the sweep of the worktrees", err)
		return
	}
	s.fetchBases(ctx, recs)
	type looked struct {
		rec  worktreeRecord
		look worktreeLook
		held HeldWorktree
	}
	var all []looked
	var held []HeldWorktree
	told := map[string]bool{} // one entry a task
	for _, w := range recs {
		if ctx.Err() != nil {
			return
		}
		l := lookAt(ctx, s.env, w, true)
		if l.unread != nil && ctx.Err() == nil {
			s.say(w.Key, "its worktree %s could not be read: %s", w.Label, gitWords(l.unread))
		}
		h := HeldWorktree{Task: w.Task, Key: w.Key, Branch: w.Branch, Base: w.Base, Tree: l.tree, Bytes: l.bytes, Kept: s.keptNow(w, l, false)}
		all = append(all, looked{w, l, h})
		if h.Task != "" && !told[h.Task] {
			told[h.Task] = true
			held = append(held, h)
		}
	}
	closed := map[string]bool{}
	for i := 0; i == 0 || i < len(held); i += maxHeldReport {
		report := WorktreesReport{Held: held[i:min(i+maxHeldReport, len(held))]}
		pending := readRemoved(s.cfg.Dir)
		if i == 0 {
			report.Removed = pending
		}
		answer, err := s.srv.Worktrees(ctx, report)
		if err != nil {
			s.computerGone(err)
			s.failing("telling the server the worktrees", err)
			return
		}
		refused := s.sayRefused(answer.Refused)
		for _, id := range answer.Closed {
			closed[id] = !refused[id]
		}
		if i == 0 && len(pending) > 0 {
			s.takeRemoved(ctx, pending)
		}
	}
	removed := false
	for _, l := range all {
		if !closed[l.rec.Task] || ctx.Err() != nil {
			continue
		}
		kept, words := l.held.Kept, ""
		if kept == "" {
			kept, words = s.removeIfFree(ctx, l.rec)
		}
		if kept == "" {
			removed = true
			if l.look.ignored > 0 {
				words += "; with it went " + ignoredWords(l.look.ignored, l.look.ignoredBytes)
			}
			s.say(l.rec.Key, "its worktree %s was removed, its task closed%s", l.rec.Label, words)
			continue
		}
		if words == "" {
			words = keptSaid(kept, l.look)
		}
		s.say(l.rec.Key, "its worktree %s is kept, its task closed: %s", l.rec.Label, words)
	}
	if !removed {
		return
	}
	pending := readRemoved(s.cfg.Dir)
	if _, err := s.srv.Worktrees(ctx, WorktreesReport{Removed: pending}); err != nil {
		s.computerGone(err)
		return // told with the next sweep
	}
	s.takeRemoved(ctx, pending)
}

// fetchBases fetches the base branch of each repository the worktrees are
// of, from origin, when its while is due: that branch alone (fetchBase).
func (s *serving) fetchBases(ctx context.Context, recs []worktreeRecord) {
	for _, w := range recs {
		if ctx.Err() != nil || !strings.HasPrefix(w.BaseRef, "refs/remotes/origin/") || !s.fetchDue(w.Repo, w.Base) {
			continue
		}
		s.fetched(w.Repo, w.Base) // tried: not again before its while
		if err := fetchBase(ctx, gitCall{dir: w.Repo, env: s.env, hooks: s.hooks}, w.Base); err != nil && ctx.Err() == nil {
			s.say("", "%s of the repository %s could not be fetched, so its worktrees are told as it was last fetched: %s", w.Base, homeLabel(s.home, w.Repo), gitWords(err))
		}
	}
}

// sayRefused says, once each, the entries the server refused; it gives
// their tasks.
func (s *serving) sayRefused(refused []RefusedHeld) map[string]bool {
	tasks := map[string]bool{}
	for _, r := range refused {
		tasks[r.Task] = true
		s.localMu.Lock()
		said := s.refusedSaid[r.Task] == r.Why
		if s.refusedSaid == nil {
			s.refusedSaid = map[string]string{}
		}
		s.refusedSaid[r.Task] = r.Why
		s.localMu.Unlock()
		if !said {
			s.say("", "the server did not take the worktree of task %s: %s", r.Task, oneLine(r.Why, 200))
		}
	}
	return tasks
}

// keptSaid says why a worktree is kept.
func keptSaid(kept string, l worktreeLook) string {
	switch kept {
	case KeptInUse:
		return "a run works in it"
	case KeptStuck:
		return "something of an earlier run may still run in it"
	}
	return l.words()
}

// keptNow is what keeps the worktree now: something of a run that may
// still run in it, a run (but for the caller's own lock, lockHeld), or
// what the look found (worktreeLook.kept).
func (s *serving) keptNow(w worktreeRecord, l worktreeLook, lockHeld bool) string {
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
	return l.kept()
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

// removeIfFree removes a worktree of a closed task under its lock and
// its repository's, once its record was read again and what keeps it
// looked at again, sizes aside (W10); pushed is then confirmed with
// origin itself. It gives why it is kept ("": removed) and a few words
// more.
func (s *serving) removeIfFree(ctx context.Context, w worktreeRecord) (kept, words string) {
	lock, err := takeLock(s.cfg.Dir, worktreeLockKey(w.Path))
	if errors.Is(err, errLocked) {
		return KeptInUse, ""
	}
	if err != nil {
		return KeptInUse, "its lock could not be taken: " + err.Error()
	}
	defer lock.Close()
	repo, err := waitRepoLock(ctx, s.cfg.Dir, w.Repo, 30*time.Second)
	if err != nil {
		return KeptInUse, "its repository is busy"
	}
	defer repo.Close()
	if now, err := readWorktree(w.Path); err != nil || now != w {
		return KeptNotCommitted, "its record changed meanwhile"
	}
	l := lookAt(ctx, s.env, w, false)
	if kept := s.keptNow(w, l, true); kept != "" {
		return kept, keptSaid(kept, l)
	}
	if !l.tree.Merged {
		if ok, why := pushedNow(ctx, gitCall{dir: w.Repo, env: s.env}, l.tree.Head); !ok {
			return KeptNotPushed, keptWords(l.tree) + ", not confirmed pushed now: " + why
		}
	}
	branchKept, err := removeWorktree(ctx, s.env, s.hooks, s.cfg.Dir, w, false)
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

// removeWorktree removes a worktree and its branch, the repository's lock
// held: only the repository's own worktree of its branch at its path
// (registration; never forgetting any other); unlocked, removed (with
// discard, whatever it holds; else git refuses one with changes), its
// branch deleted (with discard, whatever it holds; else only when git
// calls it merged, and kept otherwise: its name is given). The removal is
// written down for the server (removed.json), then its records go.
func removeWorktree(ctx context.Context, env []string, hooks, dir string, w worktreeRecord, discard bool) (branchKept string, err error) {
	g := gitCall{dir: w.Repo, env: env, hooks: hooks}
	_, statErr := os.Lstat(w.Path)
	if statErr != nil && !isGone(statErr) {
		return "", fmt.Errorf("%s cannot be looked at (%w): it is kept", w.Label, statErr)
	}
	err = registration(ctx, g, w.Path, w.Branch)
	switch {
	case errors.Is(err, errNotRegistered) && statErr == nil:
		return "", fmt.Errorf("git has no worktree of this repository at %s: Quadit removes nothing there, also with --discard", w.Label)
	case errors.Is(err, errNotRegistered):
	case err != nil:
		return "", fmt.Errorf("%w: Quadit removes no worktree git does not have as it made it, also with --discard; put it back, or remove it with git", err)
	default:
		_, _ = g.run(ctx, "worktree", "unlock", w.Path)
		args := []string{"worktree", "remove"}
		if discard {
			args = append(args, "--force")
		}
		if _, err := g.run(ctx, append(args, w.Path)...); err != nil {
			_, _ = g.run(ctx, "worktree", "lock", w.Path)
			return "", err
		}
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
	if w.Task != "" {
		if err := addRemoved(ctx, dir, []string{w.Task}); err != nil {
			return branchKept, fmt.Errorf("its removal could not be written down for the server (%w): its record stays", err)
		}
	}
	for _, f := range []string{setupOf(w.Path), recordOf(w.Path)} {
		if err := os.Remove(f); err != nil && !isGone(err) {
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
		// Windows removes no file another has open (quadit runner
		// worktrees reading the list): tried again for a moment, or the
		// removals would be told once more with the next look.
		var err error
		for range 20 {
			if err = os.Remove(removedFile(dir)); err == nil || errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
		return err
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
